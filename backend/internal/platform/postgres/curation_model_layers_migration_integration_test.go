package postgres

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLCurationModelLayersMigration(t *testing.T) {
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	before, after := migrationPrefix(available, 183), migrationPrefix(available, 184)
	for _, tc := range []struct {
		name          string
		enabledBefore bool
	}{
		{"fresh", false},
		{"previously-enabled", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openMigrationTestDatabase(t)
			rollbackApply(t, db, before)
			if tc.enabledBefore {
				rollbackExec(t, db, "UPDATE curation_settings SET enabled_at=now() WHERE id=1")
			}
			snapshot := func() postgrestest.SchemaSnapshot {
				result := rollbackSnapshot(t, db)
				// 迁移执行器会更新目录读版本，与 0184 的业务配置无关。
				delete(result.Data, "catalog_read_revisions")
				return result
			}
			old := snapshot()
			check := func() {
				t.Helper()
				var got [4]bool
				want := [4]bool{tc.enabledBefore, false, tc.enabledBefore, false}
				err := db.QueryRow("SELECT correction_enabled, correction_paused, judgement_enabled, judgement_paused FROM curation_settings WHERE id=1").
					Scan(&got[0], &got[1], &got[2], &got[3])
				if err != nil || got != want {
					t.Fatalf("0184 分层设置 = %v，期望 %v，错误 %v", got, want, err)
				}
			}
			rollbackApply(t, db, after)
			check()
			upgraded := snapshot()
			rollbackExec(t, db, "UPDATE curation_settings SET correction_paused=true, judgement_paused=true WHERE id=1")
			rollbackApply(t, db, before)
			if diff := postgrestest.Diff(old, snapshot()); len(diff) != 0 {
				t.Fatalf("0184 回退差异 = %v", diff)
			}
			rollbackApply(t, db, after)
			check()
			if diff := postgrestest.Diff(upgraded, snapshot()); len(diff) != 0 {
				t.Fatalf("0184 再升级差异 = %v", diff)
			}
		})
	}
}
