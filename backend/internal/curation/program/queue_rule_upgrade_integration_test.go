package program

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func TestPostgreSQLQueueRuleUpgradeBatchPreservesBranches(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	now := time.Now().UTC().Truncate(time.Microsecond)
	future := now.Add(90 * 24 * time.Hour)
	old := MatchRuleVersion - 1
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	cache := &sources.Release{ID: uuid.New(), Artists: []sources.Credit{{ArtistID: uuid.New(), Name: "合成缓存署名"}}}
	var cacheReads []string
	w := NewWorker(traceQueueDatabase(t, f.db), f.writer,
		curation.NewSources(f.db, curation.SourceRegistration{Declaration: musicbrainz.Declaration()}),
		func(context.Context) (bool, error) { return false, nil }, nil, Options{
			Now: func() time.Time { return now },
			CachedReleaseCredits: func(id string) (*sources.Release, error) {
				cacheReads = append(cacheReads, id)
				if id == cache.ID {
					return cache, nil
				}
				return nil, nil
			},
		})

	cases := []struct {
		name, status, setup string
		wantBatch, wantWork bool
		wantRecheck         bool
	}{
		{name: "安静结论一", status: "done", wantBatch: true},
		{name: "安静结论二", status: "done", wantBatch: true},
		{name: "确定版本", status: "matched", setup: "exact", wantBatch: true},
		{name: "未匹配", status: "unmatched", wantWork: true, wantRecheck: true},
		{name: "冲突", status: "conflict", wantWork: true, wantRecheck: true},
		{name: "查询出错", status: "query_error", wantWork: true, wantRecheck: true},
		{name: "待重查", status: "matched", setup: "recheck", wantWork: true, wantRecheck: true},
		{name: "组级匹配", status: "matched", setup: "group", wantWork: true, wantRecheck: true},
		{name: "版本存疑", status: "matched", setup: "uncertain", wantWork: true, wantRecheck: true},
		{name: "摘要变化", status: "matched", setup: "digest", wantWork: true},
		{name: "撤回对应", status: "matched", setup: "withdrawn", wantWork: true},
		{name: "结清旧识别待定项", status: "matched", setup: "pending", wantBatch: true},
		{name: "缓存署名回填", status: "matched", setup: "backfill", wantWork: true},
		{name: "已确认不对应", status: "unmatched", setup: "dismissed"},
		{name: "来源断点", status: "try_later", setup: "retry", wantWork: true},
	}
	ids := make([]string, len(cases))
	var page []catalog.CurationCursor
	for i, c := range cases {
		id, track := f.release(t, c.name, "合成艺人")
		ids[i] = id
		seedQueueTiedCandidates(t, f, id)
		f.exec(t, `UPDATE tracks SET duration_seconds=123 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, id)
		f.refreshLayers(t, id)
		if slices.Contains([]string{"exact", "group", "uncertain", "withdrawn", "backfill"}, c.setup) {
			kind, groupID := "release", uuid.New()
			if c.setup == "group" {
				kind, groupID = "release_group_match", ""
			}
			externalID := uuid.New()
			if c.setup == "backfill" {
				externalID = cache.ID
			}
			_, err := f.writer.ApplyLinks(ctx, curation.LinkRequest{
				ReleaseID: id, ExternalSource: "musicbrainz", Method: "search", Confidence: "certain", Key: uuid.New(),
				Source:        curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成匹配"},
				Links:         []curation.LinkIntent{{ObjectType: kind, ObjectID: id, ExternalID: externalID, ExternalGroupID: groupID}},
				CheckEvidence: func(context.Context, *sql.Tx) error { return nil },
			})
			requirePendingRefreshOK(t, err)
			var differences []string
			if c.setup == "uncertain" || c.setup == "withdrawn" {
				differences = []string{"barcode_mismatch"}
			}
			requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(ctx, f.db, id, curation.ReleaseMatchResult{
				Source: "musicbrainz", Status: "matched", CheckedAt: &now, AcceptedDifferences: differences,
			}))
		}
		if c.setup == "backfill" {
			applied, err := f.writer.Apply(ctx, curation.Request{
				ReleaseID: id, Key: uuid.New(),
				Fields: map[string]catalog.CorrectionIntent{"album_artist": {Mode: "set", Value: cache.Artists[0].Name}},
				Source: curation.Source{Kind: "model", Provider: "synthetic", Basis: "合成历史署名"},
			})
			requirePendingRefreshOK(t, err)
			if !slices.Equal(applied.Written, []string{"album_artist"}) {
				t.Fatalf("合成自动署名应已写入，实际 %+v", applied)
			}
		}
		rows, err := f.writer.LoadCurationEvidence(ctx, []string{id})
		requirePendingRefreshOK(t, err)
		if c.setup == "backfill" && !w.hasCachedCreditInput(rows[id]) {
			t.Fatalf("回填夹具需包含版本对应和模型署名，实际对应 %q、自动字段 %v", rows[id].ExternalID, rows[id].Automatic)
		}
		state := curation.WorkState{
			Subject: "release", TargetID: id, Status: c.status, RuleVersion: old, MatchRuleVersion: old,
			AlbumTypeVersion: AlbumTypeRuleVersion, Attempts: 3, Generation: 7, NextAttemptAt: &future,
			Result: jsonValue(map[string]any{"method": "search", "level": "release", "track_fields": "done", "artist_links": "done", "release_merge": "done"}),
		}
		releaseInputs(rows[id]).record(&state)
		switch c.setup {
		case "recheck":
			state.RequeryMatchVersion = old
		case "retry":
			state.RetryCount = 2
			state.Result = jsonValue(map[string]any{"retry": map[string]string{"source": "musicbrainz", "step": "release"}})
		case "digest":
			f.exec(t, `UPDATE tracks SET title='更改后的标题' WHERE id=$1`, track)
			f.refreshLayers(t, id)
		case "withdrawn":
			f.exec(t, `DELETE FROM external_links WHERE source='musicbrainz' AND object_type='release' AND object_id=$1`, id)
		case "pending":
			requirePendingRefreshOK(t, curation.UpsertPendingItem(ctx, f.db, curation.PendingItem{
				TargetID: id, Kind: "release_match", RuleVersion: old, MatchRuleVersion: old,
				InputDigest: state.InputDigest, IdentityDigest: state.IdentityDigest,
				Evidence: jsonValue(map[string]bool{"fixture": true}), Candidates: jsonValue([]string{}),
			}))
		case "dismissed":
			requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(ctx, f.db, id, curation.ReleaseMatchResult{
				Source: "musicbrainz", Status: "unmatched", CheckedAt: &now,
			}))
			op := uuid.New()
			f.exec(t, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
 VALUES($1,$2,'curation_match_dismissal','release',$3,gen_random_uuid(),'fixture',1,2,'{}','{}','{}','fixture')`, op, f.adminID, id)
			f.exec(t, `INSERT INTO curation_match_dismissals(release_id,source,file_digest,reason,operation_id)
 VALUES($1,'musicbrainz',$2,'合成确认不对应',$3)`, id, state.FileDigest, op)
		}
		requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))
		page = append(page, catalog.CurationCursor{ID: id, AddedAt: now})
	}
	var calls []*scaleSQL
	traced := context.WithValue(ctx, scaleTraceKey{}, &calls)
	opts, err := w.projectionOptions(ctx)
	requirePendingRefreshOK(t, err)
	requirePendingRefreshOK(t, w.projectReleasePage(traced, page, opts))
	if n := countQueueSQL(calls, "UPDATE curation_work_states s SET match_rule_version=$2,local_rule_version=$3"); n != 1 {
		t.Fatalf("规则升版应在本页只发一条批量 UPDATE，实际 %d 条", n)
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			id := ids[i]
			state := testQueueWorkState(t, w, "release", id)
			var needs bool
			requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT needs_work FROM curation_work_states
 WHERE subject='release' AND target_id=$1`, id).Scan(&needs))
			version := old
			if c.wantBatch {
				version = MatchRuleVersion
			}
			status, generation := c.status, 7
			if c.setup == "retry" {
				status, generation = "pending", 8
			}
			if state.MatchRuleVersion != version || state.RuleVersion != old || state.Status != status ||
				state.Generation != generation || state.Attempts != 3 || needs != c.wantWork {
				t.Errorf("升级投影结果 %+v，needs_work=%t，期望版本 %d、状态 %s、代次 %d、needs_work=%t", state, needs, version, status, generation, c.wantWork)
			}
			if c.setup == "retry" {
				if state.NextAttemptAt != nil || state.RetryCount != 0 || state.InputDigest != "" {
					t.Errorf("升级应重开来源断点，实际 %+v", state)
				}
				return
			}
			if state.NextAttemptAt == nil || !state.NextAttemptAt.Equal(future) {
				t.Errorf("下次尝试时间应保留为 %s，实际 %v", future, state.NextAttemptAt)
			}
			if c.setup == "group" || c.setup == "uncertain" {
				if state.RequeryMatchVersion != MatchRuleVersion {
					t.Fatalf("在用组级或存疑对应应立即登记重查，实际 %+v", state)
				}
			}
			if c.setup == "pending" {
				var itemVersion int16
				var itemStatus, resolution string
				var evidencePreserved bool
				requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT match_rule_version,status,resolution,evidence @> '{"fixture":true}'
 FROM curation_pending_items WHERE target_id=$1 AND kind='release_match'`, id).Scan(&itemVersion, &itemStatus, &resolution, &evidencePreserved))
				if itemVersion != old || itemStatus != "resolved" || resolution != "superseded" || !evidencePreserved {
					t.Errorf("旧待定项应结清并保留依据，版本 %d，状态 %s，结论 %s，依据保留=%t", itemVersion, itemStatus, resolution, evidencePreserved)
				}
			}
			if !c.wantWork {
				return
			}
			rows, err := f.writer.LoadCurationEvidence(t.Context(), []string{id})
			requirePendingRefreshOK(t, err)
			e := rows[id]
			deferred, match, err := w.prepareRelease(t.Context(), e, releaseInputs(e), &state)
			requirePendingRefreshOK(t, err)
			if !deferred || match != nil || (state.RequeryMatchVersion == MatchRuleVersion) != c.wantRecheck ||
				state.InputDigest != ReleaseDigest(e) || state.Generation != generation {
				t.Errorf("逐项离线升级实际 %+v，暂缓=%t，匹配=%+v，期望重查=%t", state, deferred, match, c.wantRecheck)
			}
			if c.setup == "backfill" && !slices.Equal(cacheReads, []string{cache.ID}) {
				t.Errorf("缓存署名应走逐项核对，实际缓存读取 %v", cacheReads)
			}
		})
	}
}
