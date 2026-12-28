package program

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// tracedSQL 执行一次生产调用，取出其中含 fragment 的那一句和它的参数。
func tracedSQL(t *testing.T, fragment string, call func(context.Context) error) *scaleSQL {
	t.Helper()
	var calls []*scaleSQL
	requirePendingRefreshOK(t, call(context.WithValue(t.Context(), scaleTraceKey{}, &calls)))
	i := slices.IndexFunc(calls, func(c *scaleSQL) bool { return strings.Contains(c.query, fragment) })
	if i < 0 {
		t.Fatalf("没有执行含“%s”的语句", fragment)
	}
	return calls[i]
}

func queryPlan(t *testing.T, db *sql.DB, call *scaleSQL) string {
	t.Helper()
	plan, err := readCatalogPlan(db.QueryContext(t.Context(), "EXPLAIN "+call.query, call.args...))
	requirePendingRefreshOK(t, err)
	return plan
}

// 工作状态、操作和修正范围都有大量无关的行时，主循环与列表各自只沿对应的部分索引找行。
func TestPostgreSQLMainLoopQueriesUsePartialIndexes(t *testing.T) {
	f := enabledRefreshFixture(t)
	album, _ := f.release(t, "合成专辑", "合成艺人")
	f.exec(t, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,next_attempt_at,queue_release_id)
 SELECT 'release',gen_random_uuid(),1,'digest','unmatched',now()+n*interval '1 minute',gen_random_uuid() FROM generate_series(1,20000) n
 UNION ALL SELECT 'artist_media',gen_random_uuid(),1,'digest','done',NULL,gen_random_uuid() FROM generate_series(1,20000) n
 UNION ALL SELECT 'plugin_release',gen_random_uuid(),1,'digest','query_error',now()+n*interval '1 minute',gen_random_uuid() FROM generate_series(1,20) n`)
	f.exec(t, `INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,verify_version)
 SELECT 'scope-'||n,ARRAY[gen_random_uuid()],'digest','done',$1 FROM generate_series(1,20000) n`, curation.FillVerifyVersion)
	f.exec(t, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
 SELECT gen_random_uuid(),$1,CASE WHEN n<=20 THEN 'curation_match_dismissal' ELSE 'release_correction' END,'release',gen_random_uuid(),gen_random_uuid(),'main-loop',1,2,'{}',
 '{"scope":"release","reason":"合成","sources":["musicbrainz"],"file_digest":"x"}','{}','main-loop' FROM generate_series(1,20000) n`, f.adminID)
	f.exec(t, `INSERT INTO curation_release_match_results(release_id,source,status,checked_at) VALUES($1,'musicbrainz','unmatched',now())`, album)
	postgrestest.AnalyzeSchema(t, t.Context(), f.db)

	traced := traceQueueDatabase(t, f.db)
	writer := curation.NewWriter(traced, t.TempDir(), nil)
	w := NewWorker(traced, writer, nil, notScanning, nil, Options{})
	unmatched := func(ctx context.Context) error {
		_, err := writer.UnmatchedReleases(ctx, MatchRuleVersion, 1, 20, nil)
		return err
	}
	conflicts := func(ctx context.Context) error {
		_, err := writer.MatchConflictsByState(ctx, 1, 20, nil, nil)
		return err
	}
	for _, tc := range []struct {
		name, fragment, index, table string
		call                         func(context.Context) error
	}{
		{"有没有待复核的修正", "SELECT EXISTS(", "correction_scope_reverify_idx", "curation_correction_scopes", writer.ReverifyCorrections},
		{"最近的重试时间", "SELECT least(", "curation_query_error_due_idx", "curation_work_states",
			func(ctx context.Context) error { _, err := w.nextDelay(ctx); return err }},
		{"来源恢复后叫醒", "subject='plugin_release'", "curation_query_error_due_idx", "curation_work_states",
			func(ctx context.Context) error { return w.wakeSourceWaits(ctx, []string{"musicbrainz"}) }},
		{"发行变化找艺人资料", "queue_release_id=ANY(", "curation_artist_media_release_idx", "curation_work_states",
			func(ctx context.Context) error {
				return w.refreshChangedPage(ctx, []string{album}, nil, nil, projectionOptions{})
			}},
		{"未匹配列表找忽略", "unmatched AS (", "operations_match_dismissal_idx", "operations", unmatched},
		{"冲突列表找忽略", "conflicts AS (", "operations_match_dismissal_idx", "operations", conflicts},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := queryPlan(t, f.db, tracedSQL(t, tc.fragment, tc.call))
			if !strings.Contains(plan, tc.index) || strings.Contains(plan, "Seq Scan on "+tc.table+" ") {
				t.Errorf("应沿 %s 查找，不顺序读 %s：\n%s", tc.index, tc.table, plan)
			}
		})
	}
}

// 换成可用索引的写法后，有没有、先领哪一个与改前的条件逐项相同。
func TestPostgreSQLReverifyClaimMatchesFormerCondition(t *testing.T) {
	f := enabledRefreshFixture(t)
	traced := traceQueueDatabase(t, f.db)
	writer := curation.NewWriter(traced, t.TempDir(), nil)
	insert := func(key, status string, version int, claimed, redo bool) {
		f.exec(t, `INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,verify_version,run_id,claimed_at,redo_requested_at)
 VALUES($1,ARRAY[gen_random_uuid()],'digest',$2,$3,CASE WHEN $4 THEN gen_random_uuid() END,CASE WHEN $4 THEN now() END,CASE WHEN $5 THEN now() END)`,
			key, status, version, claimed, redo)
	}
	// 发行已不存在的范围核对时会删掉，每取一句重新放一个。
	insert("probe", "done", curation.FillVerifyVersion-1, false, false)
	pending := tracedSQL(t, "SELECT EXISTS(", writer.ReverifyCorrections)
	insert("probe", "done", curation.FillVerifyVersion-1, false, false)
	claim := tracedSQL(t, "FOR UPDATE SKIP LOCKED", writer.ReverifyCorrections)

	const former = `run_id IS NULL AND (verify_version=0 OR status='done' AND redo_requested_at IS NULL AND verify_version<$1)`
	check := func(label string) string {
		t.Helper()
		var got, want bool
		requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), pending.query, pending.args...).Scan(&got))
		requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT EXISTS(SELECT FROM curation_correction_scopes WHERE `+former+`)`, curation.FillVerifyVersion).Scan(&want))
		var next, formerNext sql.NullString
		requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `WITH next AS (`+claim.query+`) SELECT (SELECT directory_key FROM next)`, claim.args...).Scan(&next))
		requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT (SELECT directory_key FROM curation_correction_scopes WHERE `+former+` ORDER BY verify_version,directory_key LIMIT 1)`, curation.FillVerifyVersion).Scan(&formerNext))
		if got != want || next != formerNext || got != next.Valid {
			t.Errorf("%s：有没有 %t、下一个 %v；改前 %t、%v", label, got, next, want, formerNext)
		}
		return next.String
	}
	type row struct {
		status        string
		version       int
		claimed, redo bool
	}
	var rows []row
	for _, status := range []string{"waiting", "in_progress", "done", "shelved"} {
		for _, version := range []int{0, 1, curation.FillVerifyVersion - 1, curation.FillVerifyVersion, curation.FillVerifyVersion + 1} {
			for _, claimed := range []bool{false, true} {
				// 表约束：没做完的范围，进行中和已领取必须一致。
				if status != "done" && claimed != (status == "in_progress") {
					continue
				}
				for _, redo := range []bool{false, true} {
					rows = append(rows, row{status, version, claimed, redo})
				}
			}
		}
	}
	for _, r := range rows {
		insert("only", r.status, r.version, r.claimed, r.redo)
		check(fmt.Sprintf("单独一行 %+v", r))
		f.exec(t, `DELETE FROM curation_correction_scopes`)
	}
	for i, r := range rows {
		// 键的次序与版本次序错开。
		insert(fmt.Sprintf("%03d", (i*37)%101), r.status, r.version, r.claimed, r.redo)
	}
	claimed := 0
	for ; claimed <= len(rows); claimed++ {
		key := check(fmt.Sprintf("已领取 %d 个", claimed))
		if key == "" {
			break
		}
		f.exec(t, `DELETE FROM curation_correction_scopes WHERE directory_key=$1`, key)
	}
	// 版本 0 没被领取的 6 行（等待、做完、搁置各两行），旧版本做完且没要求重做的 2 行。
	if claimed != 8 {
		t.Errorf("一共领取 %d 个，期望 8 个", claimed)
	}
}

// 三种状态分开取最近时间，与改前合在一个条件里的结果相同。
func TestPostgreSQLNextDelayMatchesFormerQuery(t *testing.T) {
	f := enabledRefreshFixture(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const poll = 1000 * time.Hour
	w := NewWorker(f.db, f.writer, nil, notScanning, nil, Options{Now: func() time.Time { return now }, PollInterval: poll})
	check := func(label string) (scheduled bool) {
		t.Helper()
		var due sql.NullTime
		requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT least((SELECT min(next_attempt_at) FROM curation_work_states WHERE status='try_later' AND next_attempt_at>$1),
 (SELECT min(next_attempt_at) FROM curation_work_states WHERE subject IN ('release','plugin_release') AND status IN ('unmatched','query_error') AND next_attempt_at>$1))`, now).Scan(&due))
		want := poll
		if due.Valid {
			want = due.Time.Sub(now)
		}
		got, err := w.nextDelay(t.Context())
		requirePendingRefreshOK(t, err)
		if got != want {
			t.Errorf("%s：等 %s，改前 %s", label, got, want)
		}
		return due.Valid
	}
	insert := func(subject, status string, at any) {
		f.exec(t, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,next_attempt_at) VALUES($1,$2,1,'digest',$3,$4)`, subject, uuid.New(), status, at)
	}
	subjects := []string{"release", "plugin_release", "artist_media", "artwork"}
	statuses := []string{"try_later", "unmatched", "query_error", "conflict", "matched", "done"}
	times := []any{nil, now.Add(-time.Minute), now, now.Add(time.Minute), now.Add(time.Hour)}
	scheduled := 0
	for _, subject := range subjects {
		for _, status := range statuses {
			for _, at := range times {
				insert(subject, status, at)
				if check(fmt.Sprintf("%s %s %v", subject, status, at)) {
					scheduled++
				}
				f.exec(t, `DELETE FROM curation_work_states`)
			}
		}
	}
	// 稍后再试不分对象，未匹配和查询出错只算发行；各有两个还没到的时间。
	if scheduled != 16 {
		t.Errorf("单独一行时有 %d 种组合排了下次时间，期望 16 种", scheduled)
	}
	random := rand.New(rand.NewPCG(1, 2))
	for round := range 40 {
		for range 6 {
			insert(subjects[random.IntN(len(subjects))], statuses[random.IntN(len(statuses))], now.Add(time.Duration(random.IntN(240)-60)*time.Minute))
		}
		check(fmt.Sprintf("第 %d 组", round))
		f.exec(t, `DELETE FROM curation_work_states`)
	}
}
