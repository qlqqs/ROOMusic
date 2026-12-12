package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/embedded"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

func TestPostgreSQLEmbeddedBuiltinLocale(t *testing.T) {
	newEmbeddedPostgresFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	code, err := embedded.Run(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), func(ctx context.Context) int {
		address, err := config.DatabaseURL()
		if err != nil {
			t.Error(err)
			return 1
		}
		db, err := postgres.Connect(ctx, address)
		if err != nil {
			t.Error(err)
			return 1
		}
		defer db.Close()
		var provider, collation, locale string
		if err := db.QueryRowContext(ctx, "SELECT datlocprovider, datcollate, datlocale FROM pg_database WHERE datname = current_database()").Scan(&provider, &collation, &locale); err != nil {
			t.Error(err)
			return 1
		}
		if provider != "b" || collation != "C.UTF-8" || locale != "C.UTF-8" {
			t.Errorf("新库排序 = %q/%q/%q，预期 b/C.UTF-8/C.UTF-8", provider, collation, locale)
			return 1
		}
		return 0
	})
	if err != nil || code != 0 {
		t.Fatalf("启动内置库 = %d, %v", code, err)
	}
}

func TestPostgreSQLEmbeddedExitsWhenParentKilled(t *testing.T) {
	fixture := newEmbeddedPostgresFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	ready := filepath.Join(fixture.base, "ready")
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestEmbeddedPostgresChild$")
	child.Env = append(os.Environ(), "ROOMUSIC_TEST_PDEATHSIG_READY="+ready)
	log, err := os.Create(filepath.Join(fixture.base, "parent.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	child.Stdout, child.Stderr = log, log
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	defer func() {
		_ = child.Process.Kill()
		<-done
	}()
	t.Cleanup(func() {
		if _, err := os.Stat(filepath.Join(fixture.target, "postmaster.pid")); err != nil {
			return
		}
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer stopCancel()
		cmd := exec.CommandContext(stopCtx, filepath.Join(fixture.bin, "pg_ctl"), "-D", fixture.target, "-w", "-t", "10", "-m", "immediate", "stop")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("清理测试 PostgreSQL：%v\n%s", err, output)
		}
	})

	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			done <- err
			output, _ := os.ReadFile(log.Name())
			t.Fatalf("测试父进程提前退出：%v\n%s", err, output)
		case <-ctx.Done():
			output, _ := os.ReadFile(log.Name())
			t.Fatalf("内置库未启动：%v\n%s", ctx.Err(), output)
		case <-ticker.C:
		}
	}
	data, err := os.ReadFile(filepath.Join(fixture.target, "postmaster.pid"))
	if err != nil {
		t.Fatal(err)
	}
	line, _, _ := strings.Cut(string(data), "\n")
	pid, err := strconv.Atoi(line)
	if err != nil || pid <= 1 {
		t.Fatalf("无效的 postgres PID %q", line)
	}
	fd, err := unix.PidfdOpen(pid, 0)
	if errors.Is(err, unix.ENOSYS) {
		t.Skip("内核缺少 pidfd，无法等待非子进程退出")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	wait := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for {
		_, err := unix.Poll(wait, 100)
		if err != nil && !errors.Is(err, unix.EINTR) {
			t.Fatal(err)
		}
		if wait[0].Revents&unix.POLLIN != 0 {
			return
		}
		if ctx.Err() != nil {
			t.Fatal("父进程遭 SIGKILL 后 postgres 仍在运行")
		}
	}
}

func TestEmbeddedPostgresChild(t *testing.T) {
	ready := os.Getenv("ROOMUSIC_TEST_PDEATHSIG_READY")
	if ready == "" {
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	code, err := embedded.Run(ctx, slog.New(slog.NewTextHandler(os.Stderr, nil)), func(ctx context.Context) int {
		if err := os.WriteFile(ready, nil, 0600); err != nil {
			t.Error(err)
			return 1
		}
		<-ctx.Done()
		return 0
	})
	if err != nil || code != 0 {
		t.Fatalf("启动测试内置库 = %d, %v", code, err)
	}
}

type embeddedPostgresFixture struct {
	base, bin, passwordFile, target string
}

func newEmbeddedPostgresFixture(t *testing.T) embeddedPostgresFixture {
	t.Helper()
	postgrestest.BaseURL(t)
	if os.Geteuid() == 0 {
		t.Skip("initdb 需要普通用户")
	}
	bin := os.Getenv("ROOMUSIC_TEST_PG_BIN_DIR")
	if bin == "" {
		t.Fatal("需要集成脚本提供 ROOMUSIC_TEST_PG_BIN_DIR")
	}
	if _, err := os.Stat(filepath.Join(bin, "initdb")); errors.Is(err, os.ErrNotExist) {
		t.Skip("ROOMUSIC_TEST_PG_BIN_DIR 只有客户端工具，需提供 PostgreSQL 18 的完整 bin 目录")
	} else if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	passwordFile := filepath.Join(base, "secrets", "postgres_password")
	socket := embeddedTestSocket(t)
	hba := filepath.Join(base, "pg_hba.conf")
	if err := os.WriteFile(hba, []byte("local all all scram-sha-256\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pgRoot := filepath.Join(base, "pgdata")
	for key, value := range map[string]string{
		"ROOMUSIC_DATABASE_URL":            "",
		"ROOMUSIC_DATA_DIR":                filepath.Join(base, "data"),
		"ROOMUSIC_DB_PASSWORD_FILE":        passwordFile,
		"ROOMUSIC_PG_BIN_DIR":              bin,
		"ROOMUSIC_PG_DATA_ROOT":            pgRoot,
		"ROOMUSIC_PG_HBA_FILE":             hba,
		"ROOMUSIC_PG_SOCKET_DIR":           socket,
		"ROOMUSIC_PG_SHARED_BUFFERS":       "16MB",
		"ROOMUSIC_PG_WORK_MEM":             "1MB",
		"ROOMUSIC_PG_MAINTENANCE_WORK_MEM": "16MB",
		"ROOMUSIC_PG_MAX_WAL_SIZE":         "128MB",
	} {
		t.Setenv(key, value)
	}
	return embeddedPostgresFixture{base: base, bin: bin, passwordFile: passwordFile, target: filepath.Join(pgRoot, "roomusic")}
}

func embeddedTestSocket(t *testing.T) string {
	t.Helper()
	socket, err := os.MkdirTemp("", "p g")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(socket); err != nil {
			t.Error(err)
		}
	})
	if len(socket+"/.s.PGSQL.5432") > 107 {
		t.Fatalf("测试临时目录过长，无法创建 PostgreSQL 套接字：%s", socket)
	}
	return socket
}
