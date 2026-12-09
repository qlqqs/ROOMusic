package writegate

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

func gatePool(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", postgrestest.NewSchema(t, "catalog_gate_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func gateTransaction(t *testing.T, ctx context.Context, db *sql.DB) *sql.Tx {
	t.Helper()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback() })
	return tx
}

func TestPostgreSQLWriteGateSeparatesSchemas(t *testing.T) {
	first, second := gatePool(t), gatePool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	owner, other := gateTransaction(t, ctx, first), gateTransaction(t, ctx, second)
	if err := Lock(ctx, owner); err != nil {
		t.Fatal(err)
	}
	// 第一份事务仍持锁，另一 schema 必须独立取得自己的 CATP。
	if err := Lock(ctx, other); err != nil {
		t.Fatalf("跨 schema 的目录写者互相阻塞：%v", err)
	}
}

func TestPostgreSQLWriteGateSameSchemaAndTransactionRelease(t *testing.T) {
	for _, commit := range []bool{false, true} {
		name := "rollback"
		if commit {
			name = "commit"
		}
		t.Run(name, func(t *testing.T) {
			db := gatePool(t)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			owner, contender := gateTransaction(t, ctx, db), gateTransaction(t, ctx, db)
			if err := Lock(ctx, owner); err != nil {
				t.Fatal(err)
			}
			try := func(want bool) {
				t.Helper()
				var acquired bool
				if err := contender.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock($1::integer,hashtext(current_schema()))`, 0x43415450).Scan(&acquired); err != nil || acquired != want {
					t.Fatalf("同 schema CATP acquired=%v，期望 %v，错误：%v", acquired, want, err)
				}
			}
			try(false)
			var err error
			if commit {
				err = owner.Commit()
			} else {
				err = owner.Rollback()
			}
			if err != nil {
				t.Fatal(err)
			}
			try(true)
		})
	}
}

type gateCallTracer struct {
	calls int
}

func (tr *gateCallTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if strings.Contains(q.SQL, "pg_advisory_xact_lock(") {
		tr.calls++
	}
	return ctx
}

func (*gateCallTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestPostgreSQLWriteGateBatchContext(t *testing.T) {
	cfg, err := pgx.ParseConfig(postgrestest.NewSchema(t, "catalog_gate_batch_"))
	if err != nil {
		t.Fatal(err)
	}
	trace := new(gateCallTracer)
	cfg.Tracer = trace
	db := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { db.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	owner, contender := gateTransaction(t, ctx, db), gateTransaction(t, ctx, db)

	batch := BatchContext(owner)
	ownerCtx := batch(ctx)
	for _, step := range []context.Context{ownerCtx, batch(ctx), BatchContext(owner)(ownerCtx)} {
		if err := Lock(step, owner); err != nil {
			t.Fatal(err)
		}
	}
	if trace.calls != 1 {
		t.Fatalf("同一事务的三步操作共请求目录锁 %d 次，期望 1 次", trace.calls)
	}
	var acquired bool
	if err := contender.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock($1::integer,hashtext(current_schema()))`, 0x43415450).Scan(&acquired); err != nil || acquired {
		t.Fatalf("持锁事务提交前另一事务取锁=%v，错误=%v", acquired, err)
	}
	if err := owner.Commit(); err != nil {
		t.Fatal(err)
	}
	contenderCtx := BatchContext(contender)(ownerCtx)
	for range 2 {
		if err := Lock(contenderCtx, contender); err != nil {
			t.Fatal(err)
		}
	}
	if trace.calls != 2 {
		t.Fatalf("两个事务合计请求目录锁 %d 次，期望分别请求一次", trace.calls)
	}
	if err := contender.Commit(); err != nil {
		t.Fatal(err)
	}
}
