package stewardtools

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

type stewardQueryResult struct {
	Columns   []string            `json:"columns"`
	Rows      [][]json.RawMessage `json:"rows"`
	Truncated bool                `json:"truncated"`
	RowCount  int                 `json:"row_count"`
}

func TestPostgreSQLStewardReaderQueryTool(t *testing.T) {
	ctx := t.Context()
	databaseURL := postgrestest.NewSchema(t, "steward_query_")
	app, err := postgres.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	reader, err := postgres.OpenStewardReadOnly(ctx, app, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	var role string
	if err := reader.QueryRowContext(ctx, "SELECT current_user").Scan(&role); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = reader.Close()
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		name := pgx.Identifier{role}.Sanitize()
		if _, err := app.ExecContext(cleanup, "DROP OWNED BY "+name); err != nil {
			t.Errorf("撤销测试账号授权：%v", err)
		}
		if _, err := app.ExecContext(cleanup, "DROP ROLE "+name); err != nil {
			t.Errorf("清理测试账号：%v", err)
		}
	})
	registry := newInstanceTestRegistry(t, &diagnostics.Service{ReadOnlyDatabase: reader})

	const passwordHash = "synthetic-test-password-hash"
	if _, err := app.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, role)
		VALUES (gen_random_uuid(), 'synthetic-steward', $1, 'user')`, passwordHash); err != nil {
		t.Fatal(err)
	}
	t.Run("屏蔽视图", func(t *testing.T) {
		_, err := invokeInstanceTestTool(t, registry, "query_database", map[string]any{"sql": "SELECT * FROM users"})
		checkInstanceError(t, err, "42501", "_masked")

		result := runStewardQuery(t, registry, "SELECT * FROM users_masked", 0)
		presentIndex := slices.Index(result.Columns, "password_hash_present")
		if presentIndex < 0 || slices.Contains(result.Columns, "password_hash") {
			t.Fatalf("屏蔽视图列：%v", result.Columns)
		}
		if len(result.Rows) != 1 || len(result.Rows[0]) != len(result.Columns) ||
			string(result.Rows[0][presentIndex]) != "true" || slices.ContainsFunc(result.Rows[0], func(cell json.RawMessage) bool { return strings.Contains(string(cell), passwordHash) }) {
			t.Fatal("合成用户的屏蔽行应返回 password_hash_present=true")
		}
	})
	t.Run("拒绝多条语句", func(t *testing.T) {
		_, err := invokeInstanceTestTool(t, registry, "query_database", map[string]any{"sql": "SELECT 1; SELECT 2"})
		checkInstanceError(t, err, "42601", "")
	})
	t.Run("超时", func(t *testing.T) {
		start := time.Now()
		_, err := invokeInstanceTestTool(t, registry, "query_database", map[string]any{"sql": "SELECT pg_sleep(6)"})
		checkInstanceError(t, err, "57014", "")
		if elapsed := time.Since(start); elapsed < 4*time.Second || elapsed > 7*time.Second {
			t.Errorf("超时返回耗时 %s，期望约 5 秒", elapsed)
		}
	})
	t.Run("行数上限", func(t *testing.T) {
		for _, tc := range []struct {
			limit, count int
			truncated    bool
		}{
			{limit: 2, count: 2, truncated: true},
			{limit: 3, count: 3, truncated: false},
			{count: 3, truncated: false},
		} {
			result := runStewardQuery(t, registry, "SELECT n FROM generate_series(1, 3) AS n ORDER BY n", tc.limit)
			if len(result.Rows) != tc.count || result.RowCount != tc.count || result.Truncated != tc.truncated {
				t.Fatalf("limit=%d：实际行数 %d，row_count=%d，truncated=%t",
					tc.limit, len(result.Rows), result.RowCount, result.Truncated)
			}
			for i, row := range result.Rows {
				if len(row) != 1 || string(row[0]) != fmt.Sprint(i+1) {
					t.Errorf("第 %d 行为 %s，期望数字 %d", i+1, row, i+1)
				}
			}
		}
	})
	t.Run("单元格显示", func(t *testing.T) {
		result := runStewardQuery(t, registry, `SELECT decode(repeat('01ab', 20), 'hex') AS sample,
			repeat('诊', 2001) || '不可见尾部' AS long_text`, 0)
		if len(result.Rows) != 1 || len(result.Rows[0]) != 2 {
			t.Fatal("期望一行两列")
		}
		var binary struct {
			Length    int    `json:"length"`
			HexPrefix string `json:"hex_prefix"`
		}
		decodeInstanceTestJSON(t, result.Rows[0][0], &binary)
		if binary.Length != 40 || binary.HexPrefix != strings.Repeat("01ab", 16) {
			t.Errorf("bytea 得到 %+v，期望 40 字节及前 32 字节的十六进制", binary)
		}
		var longText string
		decodeInstanceTestJSON(t, result.Rows[0][1], &longText)
		prefix, marked := strings.CutSuffix(longText, "… [truncated]")
		if !marked || !utf8.ValidString(prefix) || prefix != strings.Repeat("诊", 2000) {
			t.Errorf("长文本截断标志=%t，正文字符数=%d，期望有标志且保留前 2000 个汉字", marked, utf8.RuneCountInString(prefix))
		}
	})
	t.Run("锁等待可见", func(t *testing.T) { checkStewardLockWait(t, app, registry) })
}

func runStewardQuery(t *testing.T, registry *tool.Registry, statement string, limit int) stewardQueryResult {
	t.Helper()
	input := map[string]any{"sql": statement}
	if limit > 0 {
		input["limit"] = limit
	}
	raw, err := invokeInstanceTestTool(t, registry, "query_database", input)
	if err != nil {
		t.Fatalf("query_database %q：%v", statement, err)
	}
	var result stewardQueryResult
	decodeInstanceTestJSON(t, raw, &result)
	return result
}

func checkStewardLockWait(t *testing.T, app *sql.DB, registry *tool.Registry) {
	t.Helper()
	ctx := t.Context()
	holder, err := app.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback()
	// 每次生成独立锁键，避免测试之间或与应用迁移共享锁。
	var key int64
	if err := holder.QueryRowContext(ctx, "SELECT hashtextextended(gen_random_uuid()::text, 0)").Scan(&key); err != nil {
		t.Fatal(err)
	}
	if _, err := holder.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", key); err != nil {
		t.Fatal(err)
	}
	waiter, err := app.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer waiter.Close()
	var pid int
	if err := waiter.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	done := make(chan struct{})
	var waitErr error
	go func() {
		defer close(done)
		_, waitErr = waiter.ExecContext(waitCtx, "SELECT pg_advisory_xact_lock($1)", key)
	}()
	defer func() {
		cancel()
		<-done
	}()

	deadline := time.Now().Add(4 * time.Second)
	for {
		result := runStewardQuery(t, registry, fmt.Sprintf(`
			SELECT wait_event_type, wait_event, EXTRACT(EPOCH FROM now() - query_start)::float8 AS wait_seconds
			FROM pg_stat_activity WHERE pid = %d`, pid), 0)
		if len(result.Rows) != 1 || len(result.Rows[0]) != 3 {
			t.Fatalf("pg_stat_activity 应返回排队连接 %d 的一行三列，得到 %v/%v", pid, result.Columns, result.Rows)
		}
		row := result.Rows[0]
		if string(row[0]) == `"Lock"` && string(row[1]) == `"advisory"` {
			var seconds float64
			decodeInstanceTestJSON(t, row[2], &seconds)
			if seconds > 0 {
				break
			}
		}
		select {
		case <-done:
			t.Fatalf("连接 B 在连接 A 释放锁前结束：%v", waitErr)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("未看到连接 %d 等待 advisory 锁及正等待时长，最近一行 %s", pid, row)
		}
		time.Sleep(20 * time.Millisecond)
	}
	locks := runStewardQuery(t, registry, fmt.Sprintf(`
		SELECT locktype, granted FROM pg_locks WHERE pid = %d AND locktype = 'advisory'`, pid), 0)
	if len(locks.Rows) != 1 || len(locks.Rows[0]) != 2 ||
		string(locks.Rows[0][0]) != `"advisory"` || string(locks.Rows[0][1]) != "false" {
		t.Fatalf("pg_locks 应返回连接 %d 未获授的 advisory 锁，得到 %v", pid, locks.Rows)
	}
	if err := holder.Rollback(); err != nil {
		t.Fatal(err)
	}
	<-done
	if waitErr != nil {
		t.Fatalf("连接 A 释放锁后，连接 B 获取锁失败：%v", waitErr)
	}
}
