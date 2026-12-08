package backup

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
)

func TestPostgreSQLWebRestoreOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, result, reason  string
		safety, replaced      bool
		failDump, failImport  bool
		newer, holdConnection bool
	}{
		{name: "from_list", result: "restored", safety: true, replaced: true},
		{name: "safety_backup_failure", result: "failed", reason: "safety_backup", failDump: true},
		{name: "import_failure", result: "rolled_back", reason: "restore", safety: true, replaced: true, failImport: true},
		{name: "newer_version", newer: true},
		{name: "other_connection_timeout", result: "failed", reason: "connections", holdConnection: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, address := integrationDB(t)
			settings := integrationSettings(t, address)
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()

			version := int64(1)
			if tc.newer {
				latest, err := postgres.LatestMigrationVersion()
				if err != nil {
					t.Fatal(err)
				}
				version = latest + 1
			}
			if _, err := db.ExecContext(ctx, "CREATE TABLE public.schema_migrations(version bigint PRIMARY KEY)"); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, "INSERT INTO public.schema_migrations VALUES($1)", version); err != nil {
				t.Fatal(err)
			}
			backupAt := instant("2026-11-06T11:00:00Z")
			creator := NewService(settings, nil, WithClock(func() time.Time { return backupAt }))
			dumpStarted := time.Now().Truncate(time.Second)
			if _, err := creator.RunNow(ctx, db, SourceManual); err != nil {
				t.Fatal(err)
			}
			overview, err := creator.Overview(ctx)
			if err != nil || len(overview.Backups) != 1 {
				t.Fatalf("备份列表：%+v, %v", overview, err)
			}
			name := overview.Backups[0].Name
			inspection, err := creator.InspectBackup(ctx, name)
			if err != nil {
				t.Fatal(err)
			}
			if inspection.CreatedAt.Before(dumpStarted) || inspection.CreatedAt.After(time.Now()) {
				t.Errorf("归档时间 %v 不在本次 pg_dump 的执行区间内", inspection.CreatedAt)
			}
			const beforeRestore = "恢复前的内容"
			if _, err := db.ExecContext(ctx, "UPDATE public.backup_probe SET title=$1 WHERE id=1", beforeRestore); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, "UPDATE public.schema_migrations SET version=1"); err != nil {
				t.Fatal(err)
			}
			var originalOID int64
			if err := db.QueryRowContext(ctx, "SELECT oid::bigint FROM pg_database WHERE datname=current_database()").Scan(&originalOID); err != nil {
				t.Fatal(err)
			}

			now := backupAt.Add(time.Hour)
			clock := WithClock(func() time.Time { return now })
			requester := NewService(settings, nil, clock)
			requestedAt, err := requester.RequestRestore(ctx, db, name, "admin")
			if tc.newer {
				requireRestoreReason(t, err, "newer_version")
				if !requestedAt.IsZero() {
					t.Errorf("拒绝恢复却返回请求时间 %v", requestedAt)
				}
				if st, err := requester.readRestoreState(); st != nil || err != nil {
					t.Fatalf("拒绝恢复仍留下状态：%+v, %v", st, err)
				}
			} else if err != nil {
				t.Fatal(err)
			}

			if !tc.holdConnection {
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			dumpFailed, importFailed := false, false
			startup := NewService(settings, nil, clock, WithRunner(runnerFunc(func(ctx context.Context, c Command) error {
				if tc.failDump && c.Args[0] == "--format=custom" {
					dumpFailed = true
					return errors.New("测试注入安全备份失败")
				}
				if tc.failImport && c.Args[0] == "--no-owner" && filepath.Base(c.Stdin.(interface{ Name() string }).Name()) == name {
					importFailed = true
					return errors.New("测试注入目标归档导入失败")
				}
				return (ExecRunner{}).Run(ctx, c)
			})))
			start := time.Now()
			if err := startup.RunPendingRestore(ctx); err != nil {
				t.Fatalf("启动被阻止：%v", err)
			}
			if tc.holdConnection && time.Since(start) < 29*time.Second {
				t.Error("其他连接仍在时未等到连接检查超时")
			}
			if dumpFailed != tc.failDump || importFailed != tc.failImport {
				t.Errorf("故障注入未生效：安全备份=%t，目标导入=%t", dumpFailed, importFailed)
			}

			restored, err := postgres.Connect(ctx, address)
			if err != nil {
				t.Fatal(err)
			}
			defer restored.Close()
			var value string
			var databaseOID int64
			if err := restored.QueryRowContext(ctx, "SELECT title, (SELECT oid::bigint FROM pg_database WHERE datname=current_database()) FROM public.backup_probe WHERE id=1").Scan(&value, &databaseOID); err != nil {
				t.Fatal(err)
			}
			want := beforeRestore
			if tc.result == "restored" {
				want = "合成数据"
			}
			if value != want || (databaseOID != originalOID) != tc.replaced {
				t.Errorf("启动后内容 %q，数据库 OID %d → %d；期望内容 %q，重新建库 %t", value, originalOID, databaseOID, want, tc.replaced)
			}

			overview, err = startup.Overview(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if tc.newer {
				if overview.LastRestore != nil || overview.Total != 1 {
					t.Errorf("拒绝恢复修改了概览：%+v", overview)
				}
				return
			}
			last := overview.LastRestore
			if last == nil || last.Name != name || last.Result != tc.result || !last.RequestedAt.Equal(requestedAt) || last.FinishedAt == nil || !last.BackupCreatedAt.Equal(inspection.CreatedAt) {
				t.Fatalf("概览缺少恢复结果：%+v", last)
			}
			reason := ""
			if last.Reason != nil {
				reason = *last.Reason
			}
			if reason != tc.reason || (last.SafetyBackup != nil) != tc.safety {
				t.Errorf("概览原因 %q，安全备份 %v", reason, last.SafetyBackup)
			}
			if tc.safety {
				if last.SafetyBackup == nil || overview.Total != 2 || overview.Backups[0].Source != SourcePreRestore || overview.Backups[0].Name != *last.SafetyBackup {
					t.Fatalf("列表未新增恢复前备份：%+v", overview)
				}
				if _, err := startup.InspectBackup(ctx, *last.SafetyBackup); err != nil {
					t.Fatalf("恢复前备份无法检查：%v", err)
				}
			} else if overview.Total != 1 {
				t.Errorf("失败仍发布了安全备份：%+v", overview.Backups)
			}
			assertNoPartial(t, settings.Directory)
		})
	}
}
