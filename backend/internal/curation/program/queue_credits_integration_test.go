package program

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
)

func TestPostgreSQLQueueCreditedTargetsParityAndExplain(t *testing.T) {
	base := newPendingRefreshFixture(t)
	f := seedCurationScale(t, base.db).pendingRefreshFixture
	ctx := t.Context()
	db := traceQueueDatabase(t, f.db)
	w := NewWorker(db, f.writer, curation.NewSources(f.db), nil, nil, Options{})
	var first, second, releaseArtist, trackArtist, missingArtist, redirected string
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT scale_id('r',1),scale_id('r',2),scale_id('a',2),
 scale_id('a',6501),scale_id('a',1),scale_id('a',13)`).Scan(&first, &second, &releaseArtist, &trackArtist, &missingArtist, &redirected))
	// 首张发行的首曲目缺失。另一首曲目保留已并入家族的旧主署名，作曲署名应排除。
	f.exec(t, `UPDATE artist_effective_credits SET artist_id=scale_id('a',23013) WHERE credit_id=scale_id('tc',13001)`)
	f.exec(t, `UPDATE artist_credits SET role='composer' WHERE id=scale_id('tc',19501)`)
	f.exec(t, `UPDATE artist_effective_credits SET role='composer' WHERE credit_id=scale_id('tc',19501)`)
	f.exec(t, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
 VALUES(gen_random_uuid(),'musicbrainz','artist',scale_id('a',23013),gen_random_uuid()::text,'search','certain')`)
	// 变化标记同时覆盖无批次、非程序批次、完成扫描和人工请求。
	f.exec(t, `INSERT INTO curation_batches(id,tier,actor_id,closed_at)
 SELECT scale_id('batch',n),CASE WHEN n%2=0 THEN 'model' ELSE 'program' END,$1,now()
 FROM generate_series(1,12) n`, f.adminID)
	f.exec(t, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,batch_id,idempotency_key,
 fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,created_at)
 SELECT scale_id('marker-op',n),$1,'artist_link','artist',scale_id('a',n),
 CASE WHEN n%4<>0 THEN scale_id('batch',1+n%12) END,gen_random_uuid(),'marker',1,2,'{}','{}','{}','fixture',
 now()-n*interval '1 second' FROM generate_series(1,4000) n`, f.adminID)
	f.exec(t, `INSERT INTO scan_runs(id,status,started_at,finished_at,feedback_version,report_state)
 SELECT scale_id('marker-scan',n),'succeeded',now()-n*interval '1 minute',now()-n*interval '1 minute',1,'ready'
 FROM generate_series(1,1000) n`)
	f.exec(t, `INSERT INTO scan_catalog_changes(scan_run_id,entity_kind,entity_id,existed_before,present_before,present_after,change_mask,classification)
 VALUES(scale_id('marker-scan',7),'release',scale_id('r',7),true,true,true,1,'updated')`)
	f.exec(t, `UPDATE curation_work_states SET manual_requested_at=now() WHERE subject='release' AND target_id=scale_id('r',3)`)
	f.exec(t, `ANALYZE artists, artist_overrides, artist_credits, artist_effective_credits, tracks, media, external_links,
 curation_work_states, curation_pending_items, curation_batches, operations, scan_runs`)

	var calls []*scaleSQL
	traced := context.WithValue(ctx, scaleTraceKey{}, &calls)
	oldTargets := func(query string, ids []string) []string {
		t.Helper()
		rows, err := f.db.QueryContext(ctx, query, ids)
		requirePendingRefreshOK(t, err)
		defer rows.Close()
		var result []string
		for rows.Next() {
			var id string
			requirePendingRefreshOK(t, rows.Scan(&id))
			result = append(result, id)
		}
		requirePendingRefreshOK(t, rows.Err())
		return result
	}
	got, err := w.creditedTargets(traced, "release_id", []string{first})
	requirePendingRefreshOK(t, err)
	want := oldTargets(curation.ArtistReleaseCreditsSQL+`SELECT DISTINCT artist_id FROM credits WHERE release_id=ANY($1::uuid[]) ORDER BY artist_id`, []string{first})
	if !slices.Equal(got, want) || !slices.Contains(got, releaseArtist) || !slices.Contains(got, trackArtist) ||
		!slices.Contains(got, redirected) || slices.Contains(got, missingArtist) {
		t.Errorf("发行与曲目主署名应保持原结果，实际 %v，原结果 %v", got, want)
	}
	got, err = w.creditedTargets(traced, "release_id", []string{first, second, first})
	requirePendingRefreshOK(t, err)
	want = oldTargets(curation.ArtistReleaseCreditsSQL+`SELECT DISTINCT artist_id FROM credits WHERE release_id=ANY($1::uuid[]) ORDER BY artist_id`, []string{first, second, first})
	if !slices.Equal(got, want) {
		t.Errorf("多发行去重结果不同，实际 %v，原结果 %v", got, want)
	}
	for _, artist := range []string{releaseArtist, trackArtist, redirected, missingArtist} {
		got, err := w.creditedTargets(ctx, "artist_id", []string{artist})
		requirePendingRefreshOK(t, err)
		want := oldTargets(curation.ArtistReleaseCreditsSQL+`SELECT DISTINCT release_id FROM credits WHERE artist_id=ANY($1::uuid[]) ORDER BY release_id`, []string{artist})
		if !slices.Equal(got, want) {
			t.Errorf("艺人 %s 的发行结果不同，实际 %v，原结果 %v", artist, got, want)
		}
	}

	// 剥离其余署名后，家族成员的 MB 对应应覆盖首张发行的唯一主署名。
	f.exec(t, `DELETE FROM artist_effective_credits c WHERE c.release_id=$1 OR c.track_id IN (
 SELECT t.id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1 AND t.id<>scale_id('t',13001))`, first)
	links, err := catalog.CurationMissingArtistLinks(traced, db, []string{first, second})
	requirePendingRefreshOK(t, err)
	if links[first] || !links[second] {
		t.Errorf("旧艺人家族已有对应，其他发行缺少对应，实际 %v", links)
	}

	var pending string
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT scale_id('p',1)`).Scan(&pending))
	writer := curation.NewWriter(db, t.TempDir(), nil)
	keys, err := writer.ModelTargetKeys(traced, []string{pending})
	requirePendingRefreshOK(t, err)
	wantKeys := []string{"artist/" + redirected, "release/" + first, "name/合成艺人2"}
	slices.Sort(keys)
	slices.Sort(wantKeys)
	if !slices.Equal(keys, wantKeys) {
		t.Errorf("待定项冲突键 %v，期望 %v", keys, wantKeys)
	}

	_, err = curation.LoadProgramProjectionChanges(traced, db)
	requirePendingRefreshOK(t, err)
	_, err = w.queueCandidateIDs(traced, "release", nil)
	requirePendingRefreshOK(t, err)

	if len(calls) != 6 {
		t.Fatalf("应捕获六条业务查询，实际 %d", len(calls))
	}
	for _, plan := range []struct {
		name string
		call *scaleSQL
	}{
		{"单发行主署名", calls[0]}, {"发行家族缺少关联", calls[2]}, {"待定项冲突键", calls[3]},
		{"投影变化标记", calls[4]}, {"发行候选页", calls[5]},
	} {
		t.Run(plan.name, func(t *testing.T) {
			explainQueueQuery(t, f.db, plan.call, plan.name)
		})
	}
}

func explainQueueQuery(t *testing.T, db *sql.DB, call *scaleSQL, name string) {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF) `+call.query, call.args...)
	requirePendingRefreshOK(t, err)
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line string
		requirePendingRefreshOK(t, rows.Scan(&line))
		lines = append(lines, line)
	}
	requirePendingRefreshOK(t, rows.Err())
	t.Logf("%s执行计划\n%s", name, strings.Join(lines, "\n"))
	if name == "单发行主署名" || name == "发行家族缺少关联" || name == "待定项冲突键" {
		for _, line := range lines {
			if strings.Contains(line, "Seq Scan on artist_effective_credits ") || strings.Contains(line, "Seq Scan on artists ") {
				t.Errorf("范围读取含全表顺序扫描节点：%s", line)
			}
		}
	}
}
