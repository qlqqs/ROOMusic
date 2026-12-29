package app

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/inbox"
)

// queryTrace 记下一个连接池发出的全部语句和参数。
type queryTrace struct {
	mu      sync.Mutex
	queries []pgx.TraceQueryStartData
}

func (q *queryTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.queries = append(q.queries, data)
	return ctx
}

func (*queryTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (q *queryTrace) take() []pgx.TraceQueryStartData {
	q.mu.Lock()
	defer q.mu.Unlock()
	queries := q.queries
	q.queries = nil
	return queries
}

// seedLookupScale 批量放入编号 from 到 to 的专辑，其中前 failed 张查询出错，MusicBrainz 与插件各半，其余已匹配。
func seedLookupScale(t *testing.T, app *integrationTestApplication, root string, from, to, failed int) {
	t.Helper()
	rule := strconv.Itoa(int(program.MatchRuleVersion))
	for _, query := range []string{
		`INSERT INTO release_groups(id) SELECT md5('scale-group-'||n)::uuid FROM generate_series($1::int,$2::int) n WHERE $3::text<>'' AND $4::int>0`,
		`INSERT INTO releases(id,group_id,title,artist,created_at,source_root_id,relative_directory,candidate_anchor,candidate_kind)
 SELECT md5('scale-release-'||n)::uuid,md5('scale-group-'||n)::uuid,'规模专辑 '||n,'规模艺人','2026-01-01'::timestamptz+n*interval '1 second',$3::text::uuid,'scale/'||n,'scale:v2:'||n,'ordinary_directory'
 FROM generate_series($1::int,$2::int) n WHERE $4::int>0`,
		`INSERT INTO media(id,release_id,position,title) SELECT md5('scale-medium-'||n)::uuid,md5('scale-release-'||n)::uuid,1,'碟' FROM generate_series($1::int,$2::int) n WHERE $3::text<>'' AND $4::int>0`,
		`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,source_identity)
 SELECT md5('scale-track-'||n)::uuid,md5('scale-medium-'||n)::uuid,1,'规模曲目','规模艺人',1,$3::text::uuid,'scale/'||n||'/1.flac','present',now(),'physical','scale:physical:'||n
 FROM generate_series($1::int,$2::int) n WHERE $4::int>0`,
		`INSERT INTO curation_work_states(subject,target_id,queue_release_id,rule_version,match_rule_version,input_digest,status,needs_work,result)
 SELECT 'release',md5('scale-release-'||n)::uuid,md5('scale-release-'||n)::uuid,` + rule + `,` + rule + `,'scale',
 CASE WHEN n>$4::int THEN 'matched' WHEN n%2=0 THEN 'query_error' ELSE 'unmatched' END,false,
 CASE WHEN n<=$4::int AND n%2=0 THEN '{"retry":{"kind":"album","source":"musicbrainz","reason":"invalid_response","since":"2026-01-02T00:00:00Z"}}' ELSE '{}' END::jsonb
 FROM generate_series($1::int,$2::int) n WHERE $3::text<>''`,
		`INSERT INTO curation_work_states(subject,target_id,queue_release_id,rule_version,input_digest,status,needs_work,result)
 SELECT 'plugin_release',md5('scale-release-'||n)::uuid,md5('scale-release-'||n)::uuid,1,'scale',CASE WHEN n>$4::int THEN 'done' WHEN n%2=1 THEN 'query_error' ELSE 'unmatched' END,false,
 CASE WHEN n>$4::int THEN '{}' WHEN n%2=1 THEN '{"plugins":{"` + identFirst + `":{"status":"query_error","failures":3,"retry":{"kind":"album","reason":"invalid_response","since":"2026-01-02T00:00:00Z"}}}}'
 ELSE '{"plugins":{"` + identFirst + `":{"status":"unmatched"}}}' END::jsonb
 FROM generate_series($1::int,$2::int) n WHERE $3::text<>''`,
		`INSERT INTO curation_release_match_results(release_id,source,status,checked_at) SELECT md5('scale-release-'||n)::uuid,'musicbrainz','matched',now()
 FROM generate_series($1::int,$2::int) n WHERE n>$4::int AND $3::text<>''`,
	} {
		mustExec(t, app, query, from, to, root, failed)
	}
}

type planNode struct {
	Type         string  `json:"Node Type"`
	Relationship string  `json:"Parent Relationship"`
	Subplan      string  `json:"Subplan Name"`
	Loops        float64 `json:"Actual Loops"`
	Plans        []planNode
}

// repeated 找出执行次数超过一页条数的子查询，它们是按行重复的。
func (n planNode) repeated(limit float64) (names []string) {
	if n.Relationship == "SubPlan" && n.Loops > limit {
		names = append(names, n.Subplan+" "+n.Type)
	}
	for _, child := range n.Plans {
		names = append(names, child.repeated(limit)...)
	}
	return names
}

func TestPostgreSQLQueryErrorsAtScale(t *testing.T) {
	const small, albums, failed, pageSize = 400, 6500, 300, 50
	f := newLookupFixture(t, identFirst)
	app := f.integrationTestApplication
	conn, err := app.database.Conn(t.Context())
	requireCurationOK(t, err)
	var cfg *pgx.ConnConfig
	requireCurationOK(t, conn.Raw(func(raw any) error {
		cfg = raw.(*stdlib.Conn).Conn().Config()
		return nil
	}))
	requireCurationOK(t, conn.Close())
	trace := &queryTrace{}
	cfg.Tracer = trace
	db := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { _ = db.Close() })
	writer := curation.NewWriter(db, app.dataDirectory, nil)

	measure := func(want int) (list, progress []pgx.TraceQueryStartData) {
		t.Helper()
		mustExec(t, app, `ANALYZE`)
		trace.take()
		reader := inbox.NewReader(db, governance.NewStore(db), program.MatchRuleVersion)
		page, err := reader.List(t.Context(), "open", "source", 1, pageSize)
		requireCurationOK(t, err)
		if page.Pagination.Total != want || page.Summary["open"]["source"] != want || len(page.Items) != pageSize {
			t.Fatalf("待处理 %d 项、本页 %d 项，期望 %d 项", page.Pagination.Total, len(page.Items), want)
		}
		list = trace.take()
		counts, err := writer.Progress(t.Context(), program.MatchRuleVersion, nil)
		requireCurationOK(t, err)
		if counts.Releases.QueryError != int64(want) {
			t.Fatalf("曲库页计入 %d 张查询出错，期望 %d", counts.Releases.QueryError, want)
		}
		return list, trace.take()
	}
	seedLookupScale(t, app, f.root, 1, small, failed)
	smallList, smallProgress := measure(failed)
	seedLookupScale(t, app, f.root, small+1, albums, failed)
	list, progress := measure(failed)
	if len(list) != len(smallList) || len(progress) != len(smallProgress) {
		t.Errorf("专辑从 %d 张增加到 %d 张后，列表的语句 %d→%d 条，计数 %d→%d 条", small, albums, len(smallList), len(list), len(smallProgress), len(progress))
	}

	tx, err := app.database.BeginTx(t.Context(), nil)
	requireCurationOK(t, err)
	defer tx.Rollback()
	checked := 0
	for _, query := range append(list, progress...) {
		if !strings.Contains(query.SQL, "query_error") {
			continue
		}
		checked++
		var raw []byte
		requireCurationOK(t, tx.QueryRowContext(t.Context(), "EXPLAIN (ANALYZE, TIMING OFF, FORMAT JSON) "+query.SQL, query.Args...).Scan(&raw))
		var plans []struct {
			Plan planNode
			Time float64 `json:"Execution Time"`
		}
		requireCurationOK(t, json.Unmarshal(raw, &plans))
		if repeated := plans[0].Plan.repeated(pageSize); len(repeated) != 0 {
			t.Errorf("执行计划里有按行重复的子查询 %q：\n%.300s", repeated, query.SQL)
		}
		t.Logf("%.60s… 执行 %.0f 毫秒", query.SQL, plans[0].Time)
	}
	if checked < 2 {
		t.Fatalf("应检查列表和计数两类语句，实际 %d 条", checked)
	}
}
