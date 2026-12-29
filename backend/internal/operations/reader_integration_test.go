package operations

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// countTracer 统计经过一个连接池的计数语句，不带筛选与带筛选的分开数。
type countTracer struct{ counts, filtered atomic.Int32 }

func (c *countTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if filter, ok := strings.CutPrefix(data.SQL, "SELECT COUNT(*) FROM operations o"); ok && filter == "" {
		c.counts.Add(1)
	} else if ok {
		c.filtered.Add(1)
	}
	return ctx
}

func (*countTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// traced 用相同的连接配置另开一个连接池，只统计经过它的语句。
func (fixture *runFixture) traced() (*sql.DB, *countTracer) {
	fixture.t.Helper()
	conn, err := fixture.database.Conn(fixture.t.Context())
	if err != nil {
		fixture.t.Fatal(err)
	}
	defer conn.Close()
	var config *pgx.ConnConfig
	if err := conn.Raw(func(driver any) error {
		config = driver.(*stdlib.Conn).Conn().Config().Copy()
		return nil
	}); err != nil {
		fixture.t.Fatal(err)
	}
	tracer := &countTracer{}
	config.Tracer = tracer
	database := stdlib.OpenDB(*config)
	fixture.t.Cleanup(func() { _ = database.Close() })
	return database, tracer
}

const insertRecordsSQL = `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,origin)
 SELECT gen_random_uuid(),$1::uuid,'release_correction','release',$2::uuid,gen_random_uuid(),'f',1,2,'{}','{}','{}','fixture',
 CASE WHEN $3<>'' THEN jsonb_build_object('source','curation','provider',$3::text) END FROM generate_series(1,$4::int)`

func (fixture *runFixture) insertRecords(target, provider string, count int) {
	fixture.t.Helper()
	fixture.exec(insertRecordsSQL, fixture.actorID, target, provider, count)
}

// 不带筛选的总数在两次写入之间只统计一次，写入后立即更新；带筛选的总数每次现算。每一页都与现算总数的 List 相同。
func TestPostgreSQLReaderCountsAllRecordsOncePerRevision(t *testing.T) {
	f := newRunFixture(t)
	f.insertRecords(f.releaseID, "", 5)
	f.insertRecords(uuid.New(), "musicbrainz", 2)
	database, tracer := f.traced()
	reader := NewReader(database)
	checks := int32(0)
	check := func(step string, total int64, counts int32) {
		t.Helper()
		checks++
		for _, tc := range []struct {
			name   string
			params ListParams
			total  int64
		}{
			{"全部", ListParams{Page: 1, PageSize: 3}, total},
			{"按发行", ListParams{Page: 1, PageSize: 3, Targets: []Target{{TargetRelease, f.releaseID}}}, total - 2},
			{"按来源", ListParams{Page: 1, PageSize: 3, Provider: "musicbrainz"}, 2},
			{"全部，第二页", ListParams{Page: 2, PageSize: 3}, total},
			{"全部，越界页", ListParams{Page: 9, PageSize: 3}, total},
		} {
			got, err := reader.List(t.Context(), tc.params)
			if err != nil {
				t.Fatalf("%s，%s：%v", step, tc.name, err)
			}
			want, err := List(t.Context(), f.database, tc.params)
			if err != nil {
				t.Fatal(err)
			}
			if got.Total != tc.total || got.Total != want.Total || !slices.Equal(recordIDs(got), recordIDs(want)) {
				t.Errorf("%s，%s：总数 %d、记录 %v；现算总数 %d、记录 %v；期望总数 %d", step, tc.name, got.Total, recordIDs(got), want.Total, recordIDs(want), tc.total)
			}
		}
		if got := tracer.counts.Load(); got != counts {
			t.Errorf("%s：累计统计全部记录 %d 次，期望 %d 次", step, got, counts)
		}
		if got := tracer.filtered.Load(); got != 2*checks {
			t.Errorf("%s：累计按筛选统计 %d 次，期望 %d 次", step, got, 2*checks)
		}
	}
	check("初始", 7, 1)
	check("没有写入", 7, 1)
	f.insertRecords(f.releaseID, "", 1)
	check("写入一条之后", 8, 2)
}

// 事务里读取的 List 得到包含未提交记录的总数，不受 Reader 缓存影响，也不写进它的缓存。
func TestPostgreSQLListInTransactionKeepsReaderCacheClean(t *testing.T) {
	f := newRunFixture(t)
	f.insertRecords(f.releaseID, "", 3)
	all := ListParams{Page: 1, PageSize: 10}
	warm, cold := NewReader(f.database), NewReader(f.database)
	total := func(name string, reader *Reader, want int64) {
		t.Helper()
		if page, err := reader.List(t.Context(), all); err != nil || page.Total != want || int64(len(page.Items)) != want {
			t.Errorf("%s：总数 %d、%d 条，期望 %d，错误 %v", name, page.Total, len(page.Items), want, err)
		}
	}
	total("事务之前", warm, 3)
	for _, commit := range []bool{false, true} {
		tx, err := f.database.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.Exec(insertRecordsSQL, f.actorID, f.releaseID, "", 1); err != nil {
			t.Fatal(err)
		}
		if page, err := List(t.Context(), tx, all); err != nil || page.Total != 4 || len(page.Items) != 4 {
			t.Fatalf("事务里的总数 %d、%d 条，期望 4，错误 %v", page.Total, len(page.Items), err)
		}
		total("提交之前", warm, 3)
		want := int64(3)
		if commit {
			want = 4
			err = tx.Commit()
		} else {
			err = tx.Rollback()
		}
		if err != nil {
			t.Fatal(err)
		}
		total("事务结束后，已有缓存的读取对象", warm, want)
		total("事务结束后，另一个读取对象", cold, want)
	}
}

// 两个读取对象各有自己的总数：修订号相同、条数不同时互不影响。
func TestPostgreSQLReadersKeepSeparateTotals(t *testing.T) {
	var readers [2]*Reader
	for i := range readers {
		f := newRunFixture(t)
		f.insertRecords(f.releaseID, "", i+1)
		f.exec(`INSERT INTO catalog_read_revisions(domain,revision) OVERRIDING SYSTEM VALUE VALUES('indexes',1000000)`)
		var key string
		if err := f.database.QueryRow(allRecordsCountKeySQL).Scan(&key); err != nil || key != "1000000" {
			t.Fatalf("修订号 %q，期望 1000000，错误 %v", key, err)
		}
		readers[i] = NewReader(f.database)
	}
	for range 2 {
		for i, reader := range readers {
			if page, err := reader.List(t.Context(), ListParams{Page: 1, PageSize: 10}); err != nil || page.Total != int64(i+1) {
				t.Errorf("第 %d 个库的总数 %d，期望 %d，错误 %v", i+1, page.Total, i+1, err)
			}
		}
	}
}
