package catalog

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// queryTrace 记录一个连接池执行的全部语句，包括只读快照里的。intercept 可以拦下一条语句，或返回已取消的上下文让它失败。
type queryTrace struct {
	mu         sync.Mutex
	statements []string
	intercept  func(context.Context, string) context.Context
}

func (q *queryTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	q.mu.Lock()
	q.statements = append(q.statements, data.SQL)
	intercept := q.intercept
	q.mu.Unlock()
	if intercept != nil {
		return intercept(ctx, data.SQL)
	}
	return ctx
}

func (*queryTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (q *queryTrace) setIntercept(intercept func(context.Context, string) context.Context) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.intercept = intercept
}

// failOn 让包含 part 的语句失败。
func (q *queryTrace) failOn(part string) {
	q.setIntercept(func(ctx context.Context, statement string) context.Context {
		if !strings.Contains(statement, part) {
			return ctx
		}
		failed, cancel := context.WithCancel(ctx)
		cancel()
		return failed
	})
}

func (q *queryTrace) reset() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.statements = nil
}

// matching 返回上次清空以来包含 part 的语句。
func (q *queryTrace) matching(part string) []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	var found []string
	for _, statement := range q.statements {
		if strings.Contains(statement, part) {
			found = append(found, statement)
		}
	}
	return found
}

// newTracedStore 对夹具的同一个 schema 另开连接池，返回记录语句的 Store。
func newTracedStore(t *testing.T, f *placementFixture) (*Store, *queryTrace) {
	t.Helper()
	conn, err := f.database.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var config *pgx.ConnConfig
	if err := conn.Raw(func(raw any) error {
		config = raw.(*stdlib.Conn).Conn().Config()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	trace := &queryTrace{}
	config.Tracer = trace
	database := stdlib.OpenDB(*config)
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	return NewStore(database), trace
}
