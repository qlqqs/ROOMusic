package postgrestest

import (
	"database/sql"
	"testing"
	"time"
)

// 残留会话持有 b 并随后请求 a，与 DROP SCHEMA 先锁 a 再锁 b 形成环；清理必须先结束这类会话。
func TestPostgreSQLNewSchemaCleanupTerminatesLingeringSessions(t *testing.T) {
	parent := t
	var schema string
	var started bool
	done := make(chan error, 1)
	t.Run("lingering session", func(t *testing.T) {
		scoped := NewSchema(t, "cleanup_sessions_")
		db, err := sql.Open("pgx", scoped)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := db.QueryRowContext(t.Context(), `SELECT current_schema()`).Scan(&schema); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(t.Context(), `CREATE TABLE a(id int); CREATE TABLE b(id int)`); err != nil {
			t.Fatal(err)
		}
		// 连接与事务挂在外层测试上，子测试结束时不关闭，模拟断开后仍在数据库端执行的会话。
		holder, err := sql.Open("pgx", scoped)
		if err != nil {
			t.Fatal(err)
		}
		parent.Cleanup(func() { _ = holder.Close() })
		holderTx, err := holder.BeginTx(parent.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		parent.Cleanup(func() { _ = holderTx.Rollback() })
		if _, err := holderTx.Exec(`LOCK TABLE b`); err != nil {
			t.Fatal(err)
		}
		go func() {
			_, err := holderTx.Exec(`DO $$ BEGIN PERFORM pg_sleep(0.5); LOCK TABLE a IN ACCESS EXCLUSIVE MODE; END $$`)
			done <- err
		}()
		started = true
		deadline := time.Now().Add(5 * time.Second)
		for {
			var running bool
			if err := db.QueryRowContext(t.Context(), `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
 WHERE application_name=$1 AND state='active' AND query LIKE 'DO $$%')`, schema).Scan(&running); err != nil {
				t.Fatal(err)
			}
			if running {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("残留会话的语句没有开始执行")
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	if !started {
		return
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("残留会话的语句没有结束")
	}
	admin, err := sql.Open("pgx", BaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var exists bool
	if err := admin.QueryRowContext(t.Context(), `SELECT EXISTS(SELECT 1 FROM pg_namespace WHERE nspname=$1)`, schema).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatalf("schema %s 没有删除", schema)
	}
}
