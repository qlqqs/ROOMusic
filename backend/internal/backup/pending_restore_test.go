package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"
)

func TestPendingRestoreTransitions(t *testing.T) {
	for _, tc := range []struct {
		name, initial, phase, result, reason string
		failDump, failImport, failRollback   bool
		wantDump, wantDrops                  int
		wantImports                          []string
	}{
		{name: "safety_backup_failed", initial: "requested", phase: "finished", result: "failed", reason: "safety_backup", failDump: true, wantDump: 1},
		{name: "restored", initial: "requested", phase: "finished", result: "restored", wantDump: 1, wantDrops: 1, wantImports: []string{"requested"}},
		{name: "rolled_back", initial: "requested", phase: "finished", result: "rolled_back", reason: "restore", failImport: true, wantDump: 1, wantDrops: 2, wantImports: []string{"requested", "safety"}},
		{name: "rollback_failed", initial: "requested", phase: "blocked", result: "failed", reason: "rollback_failed", failImport: true, failRollback: true, wantDump: 1, wantDrops: 2, wantImports: []string{"requested", "safety"}},
		{name: "interrupted_restore", initial: "restoring", phase: "finished", result: "rolled_back", reason: "restore", wantDrops: 1, wantImports: []string{"safety"}},
		{name: "already_blocked", initial: "blocked", phase: "blocked", result: "failed", reason: "rollback_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := testSettings(t.TempDir())
			var drops atomic.Int32
			settings.DatabaseURL = serveRestoreTestDatabase(t, &drops, func() int { return 0 })
			now := instant("2026-11-06T12:00:00Z")
			st := webRequestedState()
			st.Phase = tc.initial
			safety := webSafetyName
			if st.Phase != "requested" {
				writeBackup(t, settings.Directory, safety, now)
				st.SafetyBackup = &safety
			}
			if st.Phase == "blocked" {
				reason := "rollback_failed"
				st.Result, st.Reason, st.FinishedAt = "failed", &reason, &now
			}
			if st.Phase == "requested" {
				writeBackup(t, settings.Directory, st.Name, st.RequestedAt)
			}

			var imports []string
			dumps := 0
			var s *Service
			base := fakeWebArchive(1)
			runner := runnerFunc(func(ctx context.Context, c Command) error {
				if c.Args[0] == "--format=custom" {
					dumps++
					if tc.failDump {
						return errors.New("测试注入安全备份失败")
					}
				}
				if c.Args[0] != "--no-owner" {
					return base.Run(ctx, c)
				}
				state, err := s.readRestoreState()
				if err != nil || state == nil || state.Phase != "restoring" || state.SafetyBackup == nil || *state.SafetyBackup != safety {
					t.Errorf("导入前须已持久化 restoring 与安全备份名，实际 %+v, %v", state, err)
				}
				file, ok := c.Stdin.(interface{ Name() string })
				if !ok {
					return errors.New("测试未收到导入文件")
				}
				if filepath.Base(file.Name()) == safety {
					imports = append(imports, "safety")
					if tc.failRollback {
						return errors.New("测试注入退回导入失败")
					}
				} else {
					imports = append(imports, "requested")
					if tc.failImport {
						return errors.New("测试注入目标导入失败")
					}
				}
				return nil
			})
			opts := []Option{WithClock(func() time.Time { return now }), WithRunner(runner), WithDatabaseAccess(fakeDatabase{})}
			s = NewService(settings, nil, opts...)
			if err := s.saveRestore(&st); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			err := s.RunPendingRestore(ctx)
			if tc.phase == "blocked" {
				requireRestoreReason(t, err, "rollback_failed")
			} else if err != nil {
				t.Fatal(err)
			}
			got, err := s.readRestoreState()
			if err != nil || got == nil {
				t.Fatalf("读取启动结果：%+v, %v", got, err)
			}
			reason := ""
			if got.Reason != nil {
				reason = *got.Reason
			}
			if got.Phase != tc.phase || got.Result != tc.result || reason != tc.reason || got.FinishedAt == nil || !got.FinishedAt.Equal(now) || !got.RequestedAt.Equal(st.RequestedAt) {
				t.Errorf("启动结果 = %+v，原因 %q", got, reason)
			}
			if tc.failDump && got.SafetyBackup != nil {
				t.Errorf("安全备份失败仍记录了文件 %q", *got.SafetyBackup)
			}
			if tc.phase == "blocked" {
				for range 2 {
					restarted := NewService(settings, nil, opts...)
					requireRestoreReason(t, restarted.RunPendingRestore(ctx), "rollback_failed")
				}
			}
			if dumps != tc.wantDump || int(drops.Load()) != tc.wantDrops || !slices.Equal(imports, tc.wantImports) {
				t.Errorf("安全备份次数 %d、删除库次数 %d、导入顺序 %v，期望 %d、%d、%v", dumps, drops.Load(), imports, tc.wantDump, tc.wantDrops, tc.wantImports)
			}
		})
	}
}

func TestPendingRestoreCanceledWaitResumesOnNextStart(t *testing.T) {
	settings := testSettings(t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var drops, others atomic.Int32
	settings.DatabaseURL = serveRestoreTestDatabase(t, &drops, func() int {
		count := int(others.Load())
		if count > 0 {
			cancel()
		}
		return count
	})
	now := instant("2026-11-06T12:00:00Z")
	st := webRequestedState()
	writeBackup(t, settings.Directory, st.Name, st.RequestedAt)

	dumps, imports := 0, 0
	base := fakeWebArchive(1)
	runner := runnerFunc(func(ctx context.Context, c Command) error {
		switch c.Args[0] {
		case "--no-owner":
			imports++
			return nil
		case "--format=custom":
			dumps++
			if dumps == 1 {
				others.Store(1)
			}
		}
		return base.Run(ctx, c)
	})
	opts := []Option{WithClock(func() time.Time { return now }), WithRunner(runner), WithDatabaseAccess(fakeDatabase{})}
	s := NewService(settings, nil, opts...)
	if err := s.saveRestore(&st); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(settings.Directory, restoreStateName)
	requested, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.RunPendingRestore(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("等待其他程序断开时取消，返回 %v，期望 context.Canceled", err)
	}
	if dumps != 1 {
		t.Errorf("取消前的恢复前备份次数 = %d，期望 1", dumps)
	}
	if got, err := os.ReadFile(statePath); err != nil || !bytes.Equal(got, requested) {
		t.Errorf("取消后状态文件 = %s, %v，期望仍为 %s", got, err, requested)
	}
	if drops.Load() != 0 || imports != 0 {
		t.Errorf("取消后删除库 %d 次、导入 %d 次，期望都没有执行", drops.Load(), imports)
	}

	others.Store(0)
	// 备份文件名精确到秒，重名时会等到下一秒；时钟不往后拨，第二次的恢复前备份就一直重名。
	now = now.Add(time.Minute)
	restartCtx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	restarted := NewService(settings, nil, opts...)
	if err := restarted.RunPendingRestore(restartCtx); err != nil {
		t.Fatalf("再次启动时恢复失败：%v", err)
	}
	got, err := restarted.readRestoreState()
	if err != nil || got == nil {
		t.Fatalf("读取再次启动的结果：%+v, %v", got, err)
	}
	if got.Phase != "finished" || got.Result != "restored" {
		t.Errorf("再次启动的结果 = %+v，期望恢复完成", got)
	}
	if drops.Load() != 1 || imports != 1 {
		t.Errorf("再次启动后删除库 %d 次、导入 %d 次，期望各 1 次", drops.Load(), imports)
	}
}

// 启动阶段机直接打开 pgx 连接。只应答阶段机的查询，让单元测试独立于 PostgreSQL 实例。
// connections 给出其他程序的连接数，每次查询时调用。
func serveRestoreTestDatabase(t *testing.T, drops *atomic.Int32, connections func() int) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var serving sync.WaitGroup
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			serving.Go(func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(6 * time.Second))
				serveRestoreTestConnection(t, conn, drops, connections)
			})
		}
	}()
	t.Cleanup(func() {
		listener.Close()
		<-acceptDone
		serving.Wait()
	})
	return fmt.Sprintf("postgres://test@%s/restore_test?sslmode=disable&default_query_exec_mode=simple_protocol", listener.Addr())
}

func serveRestoreTestConnection(t *testing.T, conn net.Conn, drops *atomic.Int32, connections func() int) {
	wire := pgproto3.NewBackend(conn, conn)
	startup, err := wire.ReceiveStartupMessage()
	if _, ok := startup.(*pgproto3.StartupMessage); err != nil || !ok {
		return
	}
	wire.Send(&pgproto3.AuthenticationOk{})
	wire.Send(&pgproto3.ParameterStatus{Name: "server_version", Value: "18.1"})
	wire.Send(&pgproto3.ParameterStatus{Name: "client_encoding", Value: "UTF8"})
	wire.Send(&pgproto3.ParameterStatus{Name: "standard_conforming_strings", Value: "on"})
	wire.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	if wire.Flush() != nil {
		return
	}
	for {
		message, err := wire.Receive()
		if err != nil {
			return
		}
		switch m := message.(type) {
		case *pgproto3.Terminate:
			return
		case *pgproto3.Query:
			restoreTestQuery(t, wire, m.String, drops, connections)
		default:
			t.Errorf("阶段机发出未预期的消息 %T", m)
			return
		}
		wire.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
		if wire.Flush() != nil {
			return
		}
	}
}

func restoreTestQuery(t *testing.T, wire *pgproto3.Backend, query string, drops *atomic.Int32, connections func() int) {
	t.Helper()
	switch {
	case query == "-- ping":
		wire.Send(&pgproto3.EmptyQueryResponse{})
	case strings.HasPrefix(query, "SELECT current_database(), current_user"):
		restoreTestRow(wire, "restore_test", "test", "true")
	case strings.HasPrefix(query, "SELECT current_user, rolsuper OR rolcreatedb"):
		restoreTestRow(wire, "test", "true")
	case strings.HasPrefix(query, "SELECT count(*) FROM pg_stat_activity"):
		restoreTestRow(wire, strconv.Itoa(connections()))
	case strings.HasPrefix(query, "SELECT COALESCE(max(version),0),count(*)"):
		restoreTestRow(wire, "1", "1")
	case strings.HasPrefix(query, "SELECT to_regclass('public.schema_migrations')"):
		restoreTestRow(wire, "true")
	case strings.HasPrefix(query, "SELECT to_regclass("):
		restoreTestRow(wire, "false")
	case query == `DROP DATABASE IF EXISTS "restore_test"`:
		drops.Add(1)
		wire.Send(&pgproto3.CommandComplete{CommandTag: []byte("DROP DATABASE")})
	case query == `CREATE DATABASE "restore_test" OWNER "test"`:
		wire.Send(&pgproto3.CommandComplete{CommandTag: []byte("CREATE DATABASE")})
	default:
		t.Errorf("阶段机发出未预期的查询 %q", query)
		wire.Send(&pgproto3.ErrorResponse{Severity: "ERROR", Code: "XX000", Message: "测试未配置该查询"})
	}
}

func restoreTestRow(wire *pgproto3.Backend, values ...string) {
	fields := make([]pgproto3.FieldDescription, len(values))
	data := make([][]byte, len(values))
	for i, value := range values {
		fields[i] = pgproto3.FieldDescription{Name: []byte("value"), DataTypeOID: 25, DataTypeSize: -1}
		data[i] = []byte(value)
	}
	wire.Send(&pgproto3.RowDescription{Fields: fields})
	wire.Send(&pgproto3.DataRow{Values: data})
	wire.Send(&pgproto3.CommandComplete{CommandTag: []byte("SELECT 1")})
}
