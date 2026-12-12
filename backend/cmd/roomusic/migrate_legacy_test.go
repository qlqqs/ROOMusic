package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateLegacyDBArgumentValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"缺少 --from", []string{"--music-prefix", "/music=/shares/music"}},
		{"旧根是相对路径", []string{"--from", "postgres/18", "--music-prefix", "/music=/shares/music"}},
		{"共享目录是相对路径", []string{"--from", "/postgres/18", "--music-prefix", "/music=shares/music"}},
		{"前缀格式错误", []string{"--from", "/postgres/18", "--music-prefix", "/audio=/shares/music"}},
		{"共享目录为根目录", []string{"--from", "/postgres/18", "--music-prefix", "/music=/"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, output := invokeLegacyMigration(tc.args...)
			if code != 2 || !strings.Contains(output, "用法") {
				t.Fatalf("预期退出码 2 和用法提示，实际 %d，输出 %q", code, output)
			}
		})
	}
}

func TestMigrateLegacyDBRejectsExistingTarget(t *testing.T) {
	base := t.TempDir()
	from := filepath.Join(base, "legacy")
	dir := filepath.Join(base, "pgdata")
	t.Setenv("ROOMUSIC_DATABASE_URL", "")
	t.Setenv("ROOMUSIC_DATA_DIR", base)
	t.Setenv("ROOMUSIC_PG_DATA_ROOT", dir)
	t.Setenv("ROOMUSIC_PG_SOCKET_DIR", "")
	t.Setenv("ROOMUSIC_PG_BIN_DIR", "")
	for _, root := range []string{from, dir} {
		if err := os.MkdirAll(filepath.Join(root, "roomusic"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(dir, "roomusic")
	before, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}

	code, output := invokeLegacyMigration("--from", from, "--music-prefix", "/music=/shares/music")
	if code != 1 || !strings.Contains(output, "新数据库目录已存在") {
		t.Fatalf("预期拒绝覆盖新库，实际退出码 %d，输出 %q", code, output)
	}
	after, err := os.Stat(target)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("目标目录应保留，实际 %v", err)
	}
	assertLegacyMigrationPathAbsent(t, target+".init")
}

func TestMigrateLegacyDBReportsInaccessibleSource(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("此用例需要普通用户触发旧库访问权限错误")
	}
	base := t.TempDir()
	from := filepath.Join(base, "legacy")
	if err := os.MkdirAll(filepath.Join(from, "docker"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(from, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(from, 0700); err != nil {
			t.Error(err)
		}
	})
	dir := filepath.Join(base, "pgdata")
	t.Setenv("ROOMUSIC_DATABASE_URL", "")
	t.Setenv("ROOMUSIC_PG_DATA_ROOT", dir)
	t.Setenv("ROOMUSIC_PG_SOCKET_DIR", "")
	t.Setenv("ROOMUSIC_PG_BIN_DIR", "")

	code, output := invokeLegacyMigration("--from", from, "--music-prefix", "/music=/shares/music")
	if code != 1 || !strings.Contains(output, "旧数据库不属于当前应用用户") || !strings.Contains(output, "v0.8.27") {
		t.Fatalf("预期旧库属主错误和 v0.8.27 升级提示，实际退出码 %d，输出 %q", code, output)
	}
	assertLegacyMigrationPathAbsent(t, dir)
}

func invokeLegacyMigration(args ...string) (int, string) {
	var stderr bytes.Buffer
	code := runCommand(append([]string{"migrate-legacy-db"}, args...), resetPasswordEnv{stdout: io.Discard, stderr: &stderr})
	return code, stderr.String()
}

func assertLegacyMigrationPathAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s 应不存在，实际 %v", filepath.Base(path), err)
	}
}
