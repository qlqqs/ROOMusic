package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/embedded"
)

const legacyMusicShare = "/shares/ROOMusic 音乐"

func TestPostgreSQLMigrateLegacyDB(t *testing.T) {
	fixture := newEmbeddedPostgresFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	from := filepath.Join(fixture.base, "postgres", "18")
	source := filepath.Join(from, "roomusic")
	if err := os.MkdirAll(from, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(fixture.passwordFile), 0700); err != nil {
		t.Fatal(err)
	}
	const password = "synthetic-migration-password\n"
	if err := os.WriteFile(fixture.passwordFile, []byte(password), 0600); err != nil {
		t.Fatal(err)
	}
	initLegacyMigrationSource(t, ctx, fixture.bin, source, password)
	originalDir, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(source, "PG_VERSION")
	originalMarker, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}

	original := readMigrationDatabase(t, ctx, from, func(db *sql.DB) error {
		if _, err := db.ExecContext(ctx, legacyMigrationSeed); err != nil {
			return err
		}
		return nil
	})
	if len(original.Roots) != 4 || len(original.Batches) != 2 || len(original.Tracks) != 3 {
		t.Fatalf("合成旧库行数错误：%+v", original)
	}
	checkSource := func() {
		t.Helper()
		dir, err := os.Stat(source)
		if err != nil || !os.SameFile(originalDir, dir) {
			t.Fatalf("旧库应保留在原目录：%v", err)
		}
		version, err := os.ReadFile(marker)
		if err != nil || string(version) != string(originalMarker) {
			t.Fatalf("旧库 PG_VERSION 应保持原样：%v", err)
		}
		if got := readMigrationDatabase(t, ctx, from, nil); !reflect.DeepEqual(got, original) {
			t.Fatalf("旧库行被改动，实际 %+v，预期 %+v", got, original)
		}
	}

	backupDir := filepath.Join(fixture.base, "backups")
	if err := os.Mkdir(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ROOMUSIC_BACKUP_DIR", backupDir)
	t.Setenv("ROOMUSIC_TIMEZONE", "UTC")
	run := func(prefix string) ([]byte, error) {
		t.Helper()
		t.Setenv("ROOMUSIC_PG_DATA_ROOT", filepath.Dir(fixture.target))
		command := webRestoreProcess(ctx, os.Environ(), "migrate-legacy-db", "--from", from, "--music-prefix", "/music="+prefix)
		return command.CombinedOutput()
	}

	// 共享路径与旧库中已登记的授权目录冲突，在归档导入完成后的路径改写阶段失败。
	output, err := run("/shares/Authorized")
	var failure *exec.ExitError
	if !errors.As(err, &failure) || failure.ExitCode() != 1 || !strings.Contains(string(output), "改写旧音乐目录失败") ||
		!strings.Contains(string(output), "23505") {
		t.Fatalf("预期恢复后路径改写因唯一约束失败：%v\n%s", err, output)
	}
	assertLegacyMigrationPathAbsent(t, fixture.target)
	assertLegacyMigrationPathAbsent(t, fixture.target+".init")
	checkSource()
	beforeRetry, err := filepath.Glob(filepath.Join(backupDir, "roomusic-legacy-migration-*.dump"))
	if err != nil {
		t.Fatal(err)
	}

	if output, err := run(legacyMusicShare); err != nil {
		t.Fatalf("迁移重试：%v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(fixture.target, "PG_VERSION")); err != nil {
		t.Fatal(err)
	}
	assertLegacyMigrationPathAbsent(t, fixture.target+".init")
	archives, err := filepath.Glob(filepath.Join(backupDir, "roomusic-legacy-migration-*.dump"))
	if err != nil || len(archives) != len(beforeRetry)+1 {
		t.Fatalf("成功迁移应生成一份迁移归档，迁移前后为 %d/%d 份，错误 %v", len(beforeRetry), len(archives), err)
	}
	for _, archive := range archives {
		cmd := exec.CommandContext(ctx, filepath.Join(fixture.bin, "pg_restore"), "--list", archive)
		if output, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(output), "TABLE DATA public tracks") {
			t.Fatalf("归档无法读取或缺少曲目数据：%v\n%s", err, output)
		}
	}
	checkSource()

	want := legacyMigrationRows{
		Roots: []legacyMigrationRoot{
			{Path: legacyMusicShare, Writeback: true},
			{Path: legacyMusicShare + "/a"},
			{Path: "/musicx", Writeback: true},
			{Path: "/shares/Authorized"},
		},
		Batches: []string{legacyMusicShare + "/a", "/shares/Authorized"},
		Tracks:  original.Tracks,
	}
	if got := readMigrationDatabase(t, ctx, filepath.Dir(fixture.target), nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("迁移后的数据 = %+v，预期 %+v", got, want)
	}
}

func initLegacyMigrationSource(t *testing.T, ctx context.Context, bin, source, password string) {
	t.Helper()
	args := []string{"--username=roomusic", "--auth=scram-sha-256", "--encoding=UTF8", "--locale-provider=libc"}
	image := os.Getenv("ROOMUSIC_TEST_LEGACY_PG_IMAGE")
	var init *exec.Cmd
	if image == "" {
		init = exec.CommandContext(ctx, filepath.Join(bin, "initdb"), append(args, "-D", source, "--locale=C.UTF-8", "--pwfile=/dev/stdin")...)
	} else {
		// 使用旧发行镜像的 musl 工具初始化，之后由宿主机的 glibc PostgreSQL 读库。
		uid, gid := strconv.Itoa(os.Geteuid()), strconv.Itoa(os.Getegid())
		command := `set -eu
printf 'roomusic-test:x:%s:%s::/legacy:/sbin/nologin\n' "$1" "$2" >/etc/passwd
owner="$1:$2"
shift 2
umask 077
cat > /tmp/roomusic-pw
chown "$owner" /tmp/roomusic-pw
exec su-exec "$owner" initdb "$@" --pwfile=/tmp/roomusic-pw`
		docker := []string{"run", "--rm", "-i", "--network", "none", "--user", "0:0",
			"--mount", "type=bind,source=" + filepath.Dir(source) + ",target=/legacy",
			"--entrypoint", "/bin/sh", image, "-c", command, "initdb", uid, gid}
		init = exec.CommandContext(ctx, "docker", append(append(docker, args...), "-D", "/legacy/roomusic", "--locale=en_US.utf8")...)
	}
	init.Stdin = strings.NewReader(password)
	if output, err := init.CombinedOutput(); err != nil {
		t.Fatalf("initdb 创建合成旧库：%v\n%s", err, output)
	}
}

func readMigrationDatabase(t *testing.T, ctx context.Context, root string, seed func(*sql.DB) error) legacyMigrationRows {
	t.Helper()
	t.Setenv("ROOMUSIC_PG_DATA_ROOT", root)
	var rows legacyMigrationRows
	var probeErr error
	code, err := embedded.Run(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), func(ctx context.Context) int {
		rows, probeErr = probeMigrationDatabase(ctx, seed)
		return 0
	})
	if err != nil || code != 0 {
		t.Fatalf("启动迁移测试数据库 = %d, %v", code, err)
	}
	if probeErr != nil {
		t.Fatal(probeErr)
	}
	return rows
}

type legacyMigrationRoot struct {
	Path      string `json:"path"`
	Writeback bool   `json:"writeback"`
}

type legacyMigrationTrack struct {
	ID       string `json:"id"`
	RootID   string `json:"root_id"`
	Relative string `json:"relative"`
	Title    string `json:"title"`
}

type legacyMigrationRows struct {
	Roots   []legacyMigrationRoot
	Batches []string
	Tracks  []legacyMigrationTrack
}

func probeMigrationDatabase(ctx context.Context, seed func(*sql.DB) error) (legacyMigrationRows, error) {
	var rows legacyMigrationRows
	address, err := config.DatabaseURL()
	if err != nil {
		return rows, err
	}
	var db *sql.DB
	if seed != nil {
		db, err = postgres.Open(ctx, address)
	} else {
		db, err = postgres.Connect(ctx, address)
	}
	if err != nil {
		return rows, err
	}
	defer db.Close()
	if seed != nil {
		if err := seed(db); err != nil {
			return rows, err
		}
	}
	var roots, batches, tracks []byte
	err = db.QueryRowContext(ctx, `
		SELECT
			(SELECT json_agg(json_build_object('path', path, 'writeback', tag_writeback_enabled) ORDER BY id) FROM library_roots),
			(SELECT json_agg(root_path ORDER BY id) FROM upload_batches),
			(SELECT json_agg(json_build_object('id', id, 'root_id', source_root_id, 'relative', relative_path, 'title', title) ORDER BY id) FROM tracks)
	`).Scan(&roots, &batches, &tracks)
	if err != nil {
		return rows, err
	}
	for _, part := range []struct {
		data []byte
		dest any
	}{{roots, &rows.Roots}, {batches, &rows.Batches}, {tracks, &rows.Tracks}} {
		if err := json.Unmarshal(part.data, part.dest); err != nil {
			return rows, fmt.Errorf("无法解码迁移验证记录：%w", err)
		}
	}
	return rows, nil
}

const legacyMigrationSeed = `
	INSERT INTO users(id, username, password_hash, role)
	VALUES ('00000000-0000-4000-8000-000000000001', 'migration-test', 'synthetic', 'admin');
	INSERT INTO library_roots(id, path, tag_writeback_enabled) VALUES
		('00000000-0000-4000-8000-000000000011', '/music', true),
		('00000000-0000-4000-8000-000000000012', '/music/a', false),
		('00000000-0000-4000-8000-000000000013', '/musicx', true),
		('00000000-0000-4000-8000-000000000014', '/shares/Authorized', false);
	INSERT INTO upload_batches(id, created_by, root_id, root_path) VALUES
		('00000000-0000-4000-8000-000000000021', '00000000-0000-4000-8000-000000000001', '00000000-0000-4000-8000-000000000012', '/music/a'),
		('00000000-0000-4000-8000-000000000022', '00000000-0000-4000-8000-000000000001', '00000000-0000-4000-8000-000000000014', '/shares/Authorized');
	INSERT INTO release_groups(id) VALUES ('00000000-0000-4000-8000-000000000031');
	INSERT INTO releases(id, group_id, title, artist)
	VALUES ('00000000-0000-4000-8000-000000000032', '00000000-0000-4000-8000-000000000031', '合成发行', '合成艺人');
	INSERT INTO media(id, release_id, position)
	VALUES ('00000000-0000-4000-8000-000000000033', '00000000-0000-4000-8000-000000000032', 1);
	INSERT INTO tracks(id, medium_id, position, title, artist, source_root_id, relative_path, observed_at) VALUES
		('00000000-0000-4000-8000-000000000041', '00000000-0000-4000-8000-000000000033', 1, '曲目一', '合成艺人', '00000000-0000-4000-8000-000000000011', '01.flac', now()),
		('00000000-0000-4000-8000-000000000042', '00000000-0000-4000-8000-000000000033', 2, '曲目二', '合成艺人', '00000000-0000-4000-8000-000000000012', '02.flac', now()),
		('00000000-0000-4000-8000-000000000043', '00000000-0000-4000-8000-000000000033', 3, '曲目三', '合成艺人', '00000000-0000-4000-8000-000000000014', '03.flac', now());
`
