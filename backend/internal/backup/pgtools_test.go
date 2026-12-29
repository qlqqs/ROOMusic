package backup

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestConnectionArgumentsRedactsCredentialsAndLimitsEnvironment(t *testing.T) {
	address, env, err := connectionArguments("postgres://user:p%40ss@localhost:5432/test?password=query-secret&application_name=untrusted&sslmode=disable&search_path=elsewhere")
	if err != nil {
		t.Fatal(err)
	}
	if address != "postgres://user@localhost:5432/test?sslmode=disable" {
		t.Fatal("TCP 地址未保留主机、端口与数据库")
	}
	if strings.Contains(address, "secret") || strings.Contains(address, "p%40ss") || strings.Contains(address, "search_path") || strings.Contains(address, "application_name") {
		t.Fatalf("连接参数未去敏：%s", address)
	}
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "PGPASSWORD=query-secret") || !strings.Contains(joined, "PGAPPNAME=roomusic-backup") {
		t.Fatalf("子进程环境：%v", env)
	}
	for _, value := range env {
		if !strings.HasPrefix(value, "PGPASSWORD=") && !strings.HasPrefix(value, "PGAPPNAME=") && !strings.HasPrefix(value, "PGCONNECT_TIMEOUT=") && value != "LC_ALL=C" {
			t.Errorf("不应继承额外环境：%s", value)
		}
	}
}

func TestConnectionArgumentsUnixSocket(t *testing.T) {
	const socket = "/tmp/roomusic postgres"
	raw := "postgres://roomusic:synthetic-secret@/roomusic?sslmode=disable&host=" + url.QueryEscape(socket)
	address, env, err := connectionArguments(raw)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal("备份工具的数据库 URL 无法解析")
	}
	if _, present := parsed.User.Password(); present {
		t.Fatal("密码留在备份工具的命令参数中")
	}
	if parsed.Host != "" || parsed.Path != "/roomusic" || parsed.User.Username() != "roomusic" ||
		parsed.Query().Get("host") != socket || parsed.Query().Get("sslmode") != "disable" {
		t.Error("备份工具未保留 Unix 套接字连接参数")
	}
	if !slices.Contains(env, "PGPASSWORD=synthetic-secret") {
		t.Error("密码未通过环境变量传递给备份工具")
	}

	address, env, err = connectionArguments("postgres://roomusic@/roomusic?host=relative/socket")
	if err == nil || address != "" || len(env) != 0 {
		t.Fatal("没有主机名的 URL 应拒绝相对套接字路径")
	}
}

func TestRestoreArchiveArguments(t *testing.T) {
	previous := runtime.GOMAXPROCS(0)
	t.Cleanup(func() { runtime.GOMAXPROCS(previous) })
	file, err := os.Create(filepath.Join(t.TempDir(), "archive.dump"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for processors, jobs := range map[int]string{1: "--jobs=1", 3: "--jobs=3", 4: "--jobs=4", 8: "--jobs=4"} {
		runtime.GOMAXPROCS(processors)
		var got Command
		s := NewService(testSettings(t.TempDir()), nil, WithRunner(runnerFunc(func(_ context.Context, c Command) error {
			got = c
			return nil
		})))
		if err := s.restoreArchive(context.Background(), file); err != nil {
			t.Fatal(err)
		}
		want := []string{"--no-owner", "--no-password", "--exit-on-error", jobs, "--dbname=postgres://test@localhost/test?sslmode=disable", "/proc/self/fd/0"}
		if !slices.Equal(got.Args, want) {
			t.Errorf("GOMAXPROCS=%d 的参数 %q，期望 %q", processors, got.Args, want)
		}
		if got.Stdin != io.Reader(file) {
			t.Error("标准输入必须就是确认时打开的文件，否则子进程拿到的是管道")
		}
	}
}

func TestServiceFailureLogsNeverContainToolOutputOrCredentials(t *testing.T) {
	var logs strings.Builder
	secret := "password authentication failed: secret-pg-error"
	runner := runnerFunc(func(ctx context.Context, c Command) error {
		if len(c.Args) == 1 && c.Args[0] == "--version" {
			_, err := io.WriteString(c.Stdout, "pg (PostgreSQL) 18.1")
			return err
		}
		return errors.New(secret)
	})
	s := NewService(testSettings(t.TempDir()), slog.New(slog.NewJSONHandler(&logs, nil)), WithRunner(runner), WithDatabaseAccess(fakeDatabase{}))
	_, err := s.RunNow(context.Background(), nil, SourceManual)
	if err == nil {
		t.Fatal("失败未注入")
	}
	if strings.Contains(logs.String(), secret) || strings.Contains(logs.String(), "postgres://") || strings.Contains(logs.String(), "secret") {
		t.Fatalf("日志泄漏：%s", logs.String())
	}
	if !strings.Contains(logs.String(), "backup.failed") || !strings.Contains(logs.String(), `"stage":"pg_dump"`) {
		t.Fatalf("缺少分类：%s", logs.String())
	}
}
func TestServiceCancellationRemovesPartialAndKeepsOldBackup(t *testing.T) {
	dir := t.TempDir()
	now := instant("2026-11-06T12:00:00Z")
	old := "roomusic-20261001-030000.dump"
	writeBackup(t, dir, old, now.Add(-30*24*time.Hour))
	entered := make(chan struct{})
	runner := runnerFunc(func(ctx context.Context, c Command) error {
		if len(c.Args) == 1 && c.Args[0] == "--version" {
			_, err := io.WriteString(c.Stdout, "pg (PostgreSQL) 18.1")
			return err
		}
		if _, err := io.WriteString(c.Stdout, "PGDMP-incomplete"); err != nil {
			return err
		}
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	})
	s := NewService(testSettings(dir), nil, WithRunner(runner), WithDatabaseAccess(fakeDatabase{}), WithClock(func() time.Time { return now }))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := s.RunNow(ctx, nil, SourceManual); done <- err }()
	<-entered
	cancel()
	if err := <-done; err == nil {
		t.Fatal("取消应失败")
	}
	assertNoPartial(t, dir)
	if _, err := os.Stat(filepath.Join(dir, old)); err != nil {
		t.Fatal("取消时清理了旧备份")
	}
}
func TestPublishCollisionNeverOverwritesExistingBackup(t *testing.T) {
	dir := t.TempDir()
	start := instant("2026-11-06T12:00:00Z")
	existing := fileName(start, SourceManual, 0)
	writeBackup(t, dir, existing, start)
	partial, err := os.CreateTemp(dir, ".roomusic-collision.partial.*")
	if err != nil {
		t.Fatal(err)
	}
	defer partial.Close()
	defer os.Remove(partial.Name())
	if _, err := partial.WriteString("PGDMP-new"); err != nil {
		t.Fatal(err)
	}
	calls := 0
	clock := func() time.Time {
		calls++
		if calls == 1 {
			return start
		}
		return start.Add(time.Second)
	}
	s := NewService(testSettings(dir), nil, WithClock(clock))
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	published, err := s.publish(ctx, partial, SourceManual, 0)
	if err != nil {
		t.Fatal(err)
	}
	if published.Name == existing || calls < 2 {
		t.Fatal("没有经过文件名冲突重试")
	}
	content, err := os.ReadFile(filepath.Join(dir, existing))
	if err != nil || string(content) != "PGDMP-old" {
		t.Fatalf("覆盖既有文件：%q %v", content, err)
	}
	overview, _ := s.Overview(ctx)
	if overview.Total != 2 {
		t.Fatalf("未保留两份：%+v", overview)
	}
}
