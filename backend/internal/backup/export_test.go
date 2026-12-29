package backup

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeSizedBackup(t *testing.T, dir, name string, at time.Time, size int64) {
	t.Helper()
	writeBackup(t, dir, name, at)
	path := filepath.Join(dir, name)
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// countDumps 记录真正开始导出的次数，--version 探测不算。
func countDumps(dumps *int, next Runner) Runner {
	return runnerFunc(func(ctx context.Context, c Command) error {
		if filepath.Base(c.Path) == "pg_dump" && c.Args[0] != "--version" {
			*dumps++
		}
		return next.Run(ctx, c)
	})
}

func requireDiskFull(t *testing.T, s *Service, err error) {
	t.Helper()
	var failed *Error
	if !errors.As(err, &failed) || failed.Stage != "pg_dump" || failed.Reason != "disk_full" {
		t.Fatalf("空间不足应记为 pg_dump/disk_full，得到 %v", err)
	}
	overview, err := s.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if overview.Status.LastFailure == nil || overview.Status.LastFailure.Stage != "pg_dump" {
		t.Fatalf("概览没有记录失败：%+v", overview.Status)
	}
	assertNoPartial(t, s.settings.Directory)
}

// 磁盘被过期备份占满：清理先于空间检查，腾出空间后这次备份就能成功。
func TestExportRecoversFromDiskFilledByExpiredBackups(t *testing.T) {
	dir := t.TempDir()
	now := instant("2026-11-06T12:00:00Z")
	latest, expired := "roomusic-20261105-030000.dump", "roomusic-20261001-030000.dump"
	writeSizedBackup(t, dir, latest, now.Add(-33*time.Hour), 1000)
	writeSizedBackup(t, dir, expired, now.Add(-36*24*time.Hour), 1500)
	s := NewService(testSettings(dir), nil, WithClock(func() time.Time { return now }), WithRunner(fakeRunner("")), WithDatabaseAccess(fakeDatabase{}))
	const capacity = 2500
	s.hasSpace = func(_ string, size int64) (bool, error) {
		files, err := s.listFiles()
		if err != nil {
			return false, err
		}
		free := int64(capacity)
		for _, file := range files {
			free -= file.SizeBytes
		}
		return size <= free, nil
	}
	file, err := s.RunNow(context.Background(), nil, SourceScheduled)
	if err != nil {
		t.Fatalf("清理过期文件后空间足够，备份应成功：%v", err)
	}
	requireBackupExists(t, dir, latest, file.Name)
	requireBackupMissing(t, dir, expired)
}

func TestExportSpaceThreshold(t *testing.T) {
	now := instant("2026-11-06T12:00:00Z")
	for _, tc := range []struct {
		name         string
		size, needed int64
	}{
		{"偶数大小", 1000, 1500},
		{"奇数大小向上取整", 1001, 1502},
	} {
		for _, short := range []int64{0, 1} {
			name := tc.name + map[int64]string{0: "恰好足够", 1: "少一字节"}[short]
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				// 较大的旧备份不影响估计，只看最近一份。
				writeSizedBackup(t, dir, "roomusic-20261104-030000.dump", now.Add(-57*time.Hour), 9000)
				writeSizedBackup(t, dir, "roomusic-20261105-030000.dump", now.Add(-33*time.Hour), tc.size)
				dumps := 0
				s := NewService(testSettings(dir), nil, WithClock(func() time.Time { return now }), WithRunner(countDumps(&dumps, fakeRunner(""))), WithDatabaseAccess(fakeDatabase{}))
				s.hasSpace = func(directory string, size int64) (bool, error) {
					if directory != dir {
						t.Errorf("检查了别的目录：%s", directory)
					}
					return size <= tc.needed-short, nil
				}
				_, err := s.RunNow(context.Background(), nil, SourceManual)
				if short == 0 {
					if err != nil || dumps != 1 {
						t.Fatalf("空间恰好足够时应照常导出：%v，导出 %d 次", err, dumps)
					}
					return
				}
				requireDiskFull(t, s, err)
				if dumps != 0 {
					t.Error("空间不足时仍开始了导出")
				}
				if overview, _ := s.Overview(context.Background()); overview.Total != 2 {
					t.Errorf("空间不足时改动了已有备份：%+v", overview.Backups)
				}
			})
		}
	}
}

func TestExportSpaceUsesLatestDatabaseBackup(t *testing.T) {
	now := instant("2026-11-06T12:00:00Z")
	type existing struct {
		name string
		age  time.Duration
		size int64
	}
	uploaded := existing{"roomusic-20261106-110000-uploaded.dump", time.Hour, 1 << 40}
	for _, tc := range []struct {
		name  string
		files []existing
		want  int64 // 0 表示不检查。
	}{
		{"没有备份", nil, 0},
		{"只有上传的备份", []existing{uploaded}, 0},
		{"最近一份大小为零", []existing{{"roomusic-20261106-100000-manual.dump", 2 * time.Hour, 0}, {"roomusic-20261105-030000.dump", 33 * time.Hour, 1000}}, 0},
		{"跳过较新的上传备份", []existing{uploaded, {"roomusic-20261105-030000.dump", 33 * time.Hour, 1000}}, 1500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, file := range tc.files {
				writeSizedBackup(t, dir, file.name, now.Add(-file.age), file.size)
			}
			s := NewService(testSettings(dir), nil, WithClock(func() time.Time { return now }), WithRunner(fakeRunner("")), WithDatabaseAccess(fakeDatabase{}))
			var asked []int64
			s.hasSpace = func(_ string, size int64) (bool, error) {
				asked = append(asked, size)
				return size <= tc.want, nil
			}
			if _, err := s.RunNow(context.Background(), nil, SourceManual); err != nil {
				t.Fatalf("应照常导出：%v", err)
			}
			if tc.want == 0 && len(asked) != 0 || tc.want != 0 && (len(asked) != 1 || asked[0] != tc.want) {
				t.Errorf("检查的大小 %v，期望 %d", asked, tc.want)
			}
		})
	}
}

func TestExportSpaceCheckError(t *testing.T) {
	dir := t.TempDir()
	now := instant("2026-11-06T12:00:00Z")
	writeBackup(t, dir, "roomusic-20261105-030000.dump", now.Add(-33*time.Hour))
	s := NewService(testSettings(dir), nil, WithClock(func() time.Time { return now }), WithRunner(fakeRunner("")), WithDatabaseAccess(fakeDatabase{}))
	s.hasSpace = func(string, int64) (bool, error) { return false, errors.New("statfs") }
	_, err := s.RunNow(context.Background(), nil, SourceManual)
	requireBackupReason(t, err, "not_writable")
	assertNoPartial(t, dir)
}

// 恢复前备份失败时恢复不会进行，用户选的旧备份不能先被清理掉。
func TestSafetyBackupKeepsArchiveBeingRestored(t *testing.T) {
	for _, stage := range []string{"pg_dump", "verify", ""} {
		t.Run("失败阶段="+stage, func(t *testing.T) {
			dir := t.TempDir()
			now := instant("2026-11-06T12:00:00Z")
			latest, chosen, expired := "roomusic-20261105-030000.dump", "roomusic-20261002-030000.dump", "roomusic-20261001-030000.dump"
			writeBackup(t, dir, latest, now.Add(-33*time.Hour))
			writeBackup(t, dir, chosen, now.Add(-35*24*time.Hour))
			writeBackup(t, dir, expired, now.Add(-36*24*time.Hour))
			s := NewService(testSettings(dir), nil, WithClock(func() time.Time { return now }), WithRunner(fakeRunner(stage)), WithDatabaseAccess(fakeDatabase{}))
			session := &RestoreSession{service: s, Preview: RestorePreview{Name: chosen, CurrentMigrations: MigrationSummary{Version: 1, Rows: 1}}}
			file, err := session.safetyBackup(context.Background())
			requireBackupMissing(t, dir, expired)
			requireBackupExists(t, dir, latest)
			if stage != "" {
				if err == nil {
					t.Fatal("失败注入没有生效")
				}
				requireBackupExists(t, dir, chosen)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			// 成功后的清理与其他备份相同，只保留刚生成的一份。
			requireBackupExists(t, dir, file.Name)
			requireBackupMissing(t, dir, chosen)
		})
	}
}

// 命令行恢复失败后库是空的，按上一份备份估计会挡住用恢复前备份还原。
func TestSafetyBackupSkipsSpaceCheckForEmptyDatabase(t *testing.T) {
	for _, tc := range []struct {
		name    string
		current MigrationSummary
		full    bool
	}{
		{"没有迁移记录", MigrationSummary{}, false},
		{"有迁移记录", MigrationSummary{Version: 1, Rows: 1}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			now := instant("2026-11-06T12:00:00Z")
			const chosen = "roomusic-20261105-030000.dump"
			writeBackup(t, dir, chosen, now.Add(-33*time.Hour))
			s := NewService(testSettings(dir), nil, WithClock(func() time.Time { return now }), WithRunner(fakeRunner("")), WithDatabaseAccess(fakeDatabase{}))
			s.hasSpace = func(string, int64) (bool, error) { return false, nil }
			session := &RestoreSession{service: s, Preview: RestorePreview{Name: chosen, CurrentMigrations: tc.current}}
			file, err := session.safetyBackup(context.Background())
			if tc.full {
				requireDiskFull(t, s, err)
				return
			}
			if err != nil {
				t.Fatalf("空库不应检查空间：%v", err)
			}
			requireBackupExists(t, dir, chosen, file.Name)
		})
	}
}

func TestDirectoryHasSpace(t *testing.T) {
	dir := t.TempDir()
	if enough, err := directoryHasSpace(dir, 1); err != nil || !enough {
		t.Errorf("一字节应当写得下：%t %v", enough, err)
	}
	if enough, err := directoryHasSpace(dir, math.MaxInt64); err != nil || enough {
		t.Errorf("最大声明值不能因溢出而通过：%t %v", enough, err)
	}
	if _, err := directoryHasSpace(filepath.Join(dir, "不存在"), 1); err == nil {
		t.Error("目录不存在时应返回错误")
	}
}

// 上传按声明大小检查，不加导出用的余量，原因也与导出不同。
func TestUploadSpaceUsesDeclaredSize(t *testing.T) {
	dir := t.TempDir()
	s := NewService(testSettings(dir), nil)
	const available = 1000
	s.hasSpace = func(directory string, size int64) (bool, error) {
		if directory != dir {
			t.Errorf("检查了别的目录：%s", directory)
		}
		return size <= available, nil
	}
	_, err := s.StartUpload(available + 1)
	requireBackupReason(t, err, "insufficient_storage")
	requireEmptyUploadDirectory(t, dir)
	upload, err := s.StartUpload(available)
	if err != nil {
		t.Fatalf("恰好放得下时应允许上传：%v", err)
	}
	if err := s.CancelUpload(upload.ID); err != nil {
		t.Fatal(err)
	}
	s.hasSpace = func(string, int64) (bool, error) { return false, errors.New("statfs") }
	if _, err := s.StartUpload(1); !errors.Is(err, ErrNotWritable) {
		t.Fatalf("无法读取可用空间时应报目录不可写：%v", err)
	}
}
