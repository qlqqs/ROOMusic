package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

type failRestoreImports struct{ attempts int }

func (r *failRestoreImports) Run(ctx context.Context, c backup.Command) error {
	if filepath.Base(c.Path) == "pg_restore" && c.Args[0] == "--no-owner" {
		r.attempts++
		return errors.New("测试注入归档导入失败")
	}
	return (backup.ExecRunner{}).Run(ctx, c)
}

func TestPostgreSQLWebRestoreBlockedStartupAndCLIRecovery(t *testing.T) {
	address := postgrestest.NewDatabase(t, "web_restore_cli_")
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	db, err := postgres.Open(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "CREATE TABLE public.restore_probe(value text); INSERT INTO public.restore_probe VALUES('备份时的数据')"); err != nil {
		t.Fatal(err)
	}
	settings := config.Backup{
		DatabaseURL: address, Directory: t.TempDir(), PGBinDirectory: os.Getenv("ROOMUSIC_TEST_PG_BIN_DIR"),
		Location: time.UTC, KeepDays: 14,
	}
	if settings.PGBinDirectory == "" {
		t.Fatal("需要隔离测试脚本提供固定 PostgreSQL 工具")
	}
	service := backup.NewService(settings, nil)
	archive, err := service.RunNow(ctx, db, backup.SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE public.restore_probe SET value='恢复前的数据'"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RequestRestore(ctx, db, archive.Name, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	runner := &failRestoreImports{}
	startup := backup.NewService(settings, nil, backup.WithRunner(runner))
	var restoreErr *backup.RestoreError
	if err := startup.RunPendingRestore(ctx); !errors.As(err, &restoreErr) || restoreErr.Reason != "rollback_failed" || runner.attempts != 2 {
		t.Fatalf("目标导入和退回均失败时须阻止启动，实际 %v，导入次数 %d", err, runner.attempts)
	}
	overview, err := service.Overview(ctx)
	if err != nil || overview.Total != 2 || overview.LastRestore != nil || overview.Backups[0].Source != backup.SourcePreRestore {
		t.Fatalf("缺少安全备份或错误展示 blocked 状态：%+v, %v", overview, err)
	}
	safety := overview.Backups[0].Name
	inspection, err := service.InspectBackup(ctx, safety)
	if err != nil {
		t.Fatal(err)
	}
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"ROOMUSIC_DATABASE_URL=" + address,
		"ROOMUSIC_DATA_DIR=" + t.TempDir(),
		"ROOMUSIC_BACKUP_DIR=" + settings.Directory,
		"ROOMUSIC_PG_BIN_DIR=" + settings.PGBinDirectory,
		"ROOMUSIC_HTTP_ADDR=0.0.0.0:0",
		"ROOMUSIC_TIMEZONE=UTC",
		"ROOMUSIC_INSIGHTS_DISABLED=true",
		"ROOMUSIC_UPDATE_CHECK_DISABLED=true",
		"ROOMUSIC_FFMPEG_PATH=" + os.Getenv("ROOMUSIC_TEST_FFMPEG"),
		"ROOMUSIC_FPCALC_PATH=" + os.Getenv("ROOMUSIC_TEST_FPCALC"),
	}
	commandHint := "docker compose run --rm app restore " + safety
	for range 2 {
		child := webRestoreProcess(ctx, env)
		out, err := child.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || !bytes.Contains(out, []byte(commandHint)) || !bytes.Contains(out, []byte("backup.restore.startup_failed")) || bytes.Contains(out, []byte("platform.server.starting")) {
			t.Fatalf("blocked 启动未拒绝或缺少恢复命令：%v\n%s", err, out)
		}
		probe, err := postgres.Connect(ctx, address)
		if err != nil {
			t.Fatal(err)
		}
		var migrated bool
		err = probe.QueryRowContext(ctx, "SELECT to_regclass('public.schema_migrations') IS NOT NULL").Scan(&migrated)
		probe.Close()
		if err != nil || migrated {
			t.Fatalf("blocked 启动执行了迁移：%t, %v", migrated, err)
		}
	}

	dbURL, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	child := webRestoreProcess(ctx, env, "restore", safety)
	child.Stdin = strings.NewReader(strings.TrimPrefix(dbURL.Path, "/") + "\n")
	out, err := child.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("已恢复")) {
		t.Fatalf("CLI 恢复失败：%v\n%s", err, out)
	}
	overview, err = service.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	last := overview.LastRestore
	if last == nil || last.Result != "restored" || last.Name != safety || last.SafetyBackup != nil || !last.BackupCreatedAt.Equal(inspection.CreatedAt) || overview.Total != 2 {
		t.Fatalf("CLI 未用实际归档时间解除 blocked 或生成了额外备份：%+v", overview)
	}
	restored, err := postgres.Connect(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	var value string
	queryErr := restored.QueryRowContext(ctx, "SELECT value FROM public.restore_probe").Scan(&value)
	if err := restored.Close(); err != nil {
		t.Fatal(err)
	}
	if queryErr != nil || value != "恢复前的数据" {
		t.Fatalf("CLI 未恢复安全备份数据：%q, %v", value, queryErr)
	}

	testWebRestoreServerReady(t, ctx, env)
}

// 重用测试二进制以运行真正的 main 和 CLI。
func webRestoreProcess(ctx context.Context, env []string, args ...string) *exec.Cmd {
	child := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestWebRestoreChildProcess$", "--"}, args...)...)
	child.Env = append(env[:len(env):len(env)], "ROOMUSIC_TEST_WEB_RESTORE_CHILD=1")
	return child
}

func TestWebRestoreChildProcess(t *testing.T) {
	if os.Getenv("ROOMUSIC_TEST_WEB_RESTORE_CHILD") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			os.Args = append(os.Args[:1], os.Args[i+1:]...)
			main()
			return
		}
	}
	t.Fatal("缺少子进程参数分隔符")
}

func testWebRestoreServerReady(t *testing.T, ctx context.Context, env []string) {
	t.Helper()
	listener, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(listener.Addr().String())
	listener.Close()
	if err != nil {
		t.Fatal(err)
	}
	child := webRestoreProcess(ctx, env)
	child.Env = append(child.Env, "ROOMUSIC_HTTP_ADDR=0.0.0.0:"+port)
	var logs bytes.Buffer
	child.Stdout, child.Stderr = &logs, &logs
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = child.Wait()
		close(done)
	}()
	defer func() {
		_ = child.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-ctx.Done():
			_ = child.Process.Kill()
			<-done
		}
	}()
	client := &http.Client{Timeout: time.Second}
	defer client.CloseIdleConnections()
	deadline, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		req, err := http.NewRequestWithContext(deadline, http.MethodGet, "http://127.0.0.1:"+port+"/readyz", nil)
		if err != nil {
			t.Fatal(err)
		}
		if response, err := client.Do(req); err == nil {
			body, readErr := io.ReadAll(response.Body)
			response.Body.Close()
			if response.StatusCode == http.StatusOK && readErr == nil && bytes.Contains(body, []byte(`"status":"ready"`)) {
				return
			}
		}
		select {
		case <-done:
			t.Fatalf("CLI 恢复后服务进程退出：%v\n%s", waitErr, logs.String())
		case <-deadline.Done():
			_ = child.Process.Kill()
			<-done
			t.Fatalf("CLI 恢复后服务未就绪：%v\n%s", deadline.Err(), logs.String())
		case <-ticker.C:
		}
	}
}
