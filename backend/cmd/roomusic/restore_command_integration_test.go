package main

import (
	"bytes"
	"context"
	"database/sql"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

type restoreCommandFixture struct {
	settings config.Backup
	database string
	archive  string
}

// newRestoreCommandFixture 建一个小库并备份，随后把库改成与备份不同的内容。
func newRestoreCommandFixture(t *testing.T, ctx context.Context) restoreCommandFixture {
	t.Helper()
	address := postgrestest.NewDatabase(t, "restore_cli_")
	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	f := restoreCommandFixture{database: strings.TrimPrefix(parsed.Path, "/"), settings: config.Backup{
		DatabaseURL: address, Directory: t.TempDir(), PGBinDirectory: os.Getenv("ROOMUSIC_TEST_PG_BIN_DIR"),
		Location: time.UTC, KeepDays: 14,
	}}
	if f.settings.PGBinDirectory == "" {
		t.Fatal("需要隔离测试脚本提供固定 PostgreSQL 工具")
	}
	db := f.connect(t, ctx)
	defer db.Close()
	if _, err := db.ExecContext(ctx, `CREATE TABLE schema_migrations(version bigint PRIMARY KEY); INSERT INTO schema_migrations VALUES(1);
CREATE TABLE restore_probe(id int PRIMARY KEY, value text NOT NULL);
INSERT INTO restore_probe SELECT g, string_agg(md5(g::text || ':' || part::text), '') FROM generate_series(1,2000) g, generate_series(1,8) part GROUP BY g;
CREATE INDEX restore_probe_value ON restore_probe(left(value, 8))`); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Hour)
	file, err := backup.NewService(f.settings, nil, backup.WithClock(func() time.Time { return at })).RunNow(ctx, db, backup.SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	f.archive = file.Name
	if _, err := db.ExecContext(ctx, `UPDATE restore_probe SET value='恢复前的数据' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f restoreCommandFixture) connect(t *testing.T, ctx context.Context) *sql.DB {
	t.Helper()
	db, err := postgres.Connect(ctx, f.settings.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func (f restoreCommandFixture) objects(t *testing.T, ctx context.Context) int {
	t.Helper()
	db := f.connect(t, ctx)
	defer db.Close()
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pg_class WHERE relnamespace='public'::regnamespace`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func (f restoreCommandFixture) restore(ctx context.Context, name string, runner backup.Runner) (int, string) {
	var output bytes.Buffer
	code := runRestore(ctx, name, backupCommandEnv{
		stdin: strings.NewReader(f.database + "\n"), stdout: &output, stderr: &output,
		load: func() (config.Backup, error) { return f.settings, nil },
		newService: func(settings config.Backup, logger *slog.Logger, options ...backup.Option) *backup.Service {
			return backup.NewService(settings, logger, append(options, backup.WithRunner(runner))...)
		},
	})
	return code, output.String()
}

// requireRecoverable 核对失败后库是空的，再按提示的命令用恢复前备份还原。
func (f restoreCommandFixture) requireRecoverable(t *testing.T, ctx context.Context, code int, output string) {
	t.Helper()
	hint := regexp.MustCompile(`(?m)^  roomusic restore (\S+-pre-restore\.dump)$`).FindStringSubmatch(output)
	if code != 1 || hint == nil {
		t.Fatalf("失败后应提示用恢复前备份还原，退出码 %d\n%s", code, output)
	}
	if left := f.objects(t, ctx); left != 0 {
		t.Fatalf("恢复失败后目标库应为空，还有 %d 个对象\n%s", left, output)
	}
	if code, output := f.restore(ctx, hint[1], backup.ExecRunner{}); code != 0 {
		t.Fatalf("用恢复前备份还原失败，退出码 %d\n%s", code, output)
	}
	db := f.connect(t, ctx)
	defer db.Close()
	var value string
	var rows, indexes int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT value FROM restore_probe WHERE id=1), (SELECT count(*) FROM restore_probe),
 (SELECT count(*) FROM pg_indexes WHERE tablename='restore_probe')`).Scan(&value, &rows, &indexes); err != nil {
		t.Fatal(err)
	}
	if value != "恢复前的数据" || rows != 2000 || indexes != 2 {
		t.Errorf("没有回到恢复前的状态：%q，%d 行，%d 个索引", value, rows, indexes)
	}
}

type restoreRunnerFunc func(context.Context, backup.Command) error

func (f restoreRunnerFunc) Run(ctx context.Context, c backup.Command) error { return f(ctx, c) }

func isRestoreImport(c backup.Command) bool {
	return filepath.Base(c.Path) == "pg_restore" && c.Args[0] == "--no-owner"
}

func TestPostgreSQLRestoreCommandCorruptedArchive(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	defer cancel()
	f := newRestoreCommandFixture(t, ctx)
	path := filepath.Join(f.settings.Directory, f.archive)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// 文件大部分是 restore_probe 的数据，损坏它不影响目录和迁移记录。
	for i := range 16 {
		data[len(data)/2+i] ^= 0xff
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	partial := 0
	code, output := f.restore(ctx, f.archive, restoreRunnerFunc(func(ctx context.Context, c backup.Command) error {
		err := (backup.ExecRunner{}).Run(ctx, c)
		if isRestoreImport(c) && err != nil {
			partial = f.objects(t, ctx)
		}
		return err
	}))
	if partial == 0 {
		t.Fatalf("没有在导入中途失败，测不到清空：退出码 %d\n%s", code, output)
	}
	f.requireRecoverable(t, ctx, code, output)
}

// 取消时并行导入的会话可能还没退出，用一个未关闭的连接代替它，清空时要能断开。
func TestPostgreSQLRestoreCommandCanceled(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	defer cancel()
	f := newRestoreCommandFixture(t, ctx)
	interrupted, interrupt := context.WithCancel(ctx)
	defer interrupt()
	var lingering *sql.DB
	code, output := f.restore(interrupted, f.archive, restoreRunnerFunc(func(runCtx context.Context, c backup.Command) error {
		err := (backup.ExecRunner{}).Run(runCtx, c)
		if !isRestoreImport(c) {
			return err
		}
		if err != nil {
			t.Errorf("取消之前的导入应成功：%v", err)
		}
		lingering = f.connect(t, ctx)
		if err := lingering.PingContext(ctx); err != nil {
			t.Error(err)
		}
		interrupt()
		return runCtx.Err()
	}))
	if lingering == nil {
		t.Fatalf("没有执行到导入：退出码 %d\n%s", code, output)
	}
	defer lingering.Close()
	f.requireRecoverable(t, ctx, code, output)
}
