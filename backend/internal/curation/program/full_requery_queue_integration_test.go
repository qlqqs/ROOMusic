package program

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/httpapi"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func testRequeryState(t *testing.T, f pendingRefreshFixture, release, status, method string) {
	t.Helper()
	f.exec(t, `INSERT INTO curation_work_states
		(subject,target_id,queue_release_id,rule_version,input_digest,file_digest,status,attempts,result)
		VALUES ('release',$1,$1,$2,'fixture',curation_release_file_digest($1),$3,1,jsonb_build_object('method',$4::text))`,
		release, MatchRuleVersion, status, method)
}

func testRequeryLink(t *testing.T, f pendingRefreshFixture, release, provider, method, confirmedBy string, viaHint bool) {
	t.Helper()
	kind := "source"
	if method == "model" {
		kind = "model"
	}
	_, err := f.writer.ApplyLinks(t.Context(), curation.LinkRequest{
		ReleaseID: release, ExternalSource: "musicbrainz", Method: method, Confidence: "certain", Key: uuid.New(),
		Source: curation.Source{Kind: kind, Provider: provider}, ConfirmedBy: confirmedBy,
		Links: []curation.LinkIntent{{ObjectType: "release", ObjectID: release, ExternalID: uuid.New(), ExternalGroupID: uuid.New()}},
	})
	requirePendingRefreshOK(t, err)
	requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(t.Context(), f.db, release, curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "matched", FoundViaHint: viaHint,
	}))
	testRequeryState(t, f, release, "matched", method)
}

func testRequeryConflict(t *testing.T, f pendingRefreshFixture, release string, candidates ...Candidate) string {
	t.Helper()
	snapshot := uuid.New()
	requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(t.Context(), f.db, release, curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "conflict", Reason: "ambiguous_editions", SnapshotID: snapshot,
		Conflicts: []string{"ambiguous_editions"}, Candidates: jsonValue(append([]Candidate{}, candidates...)),
	}))
	return snapshot
}

func testRequeryDismiss(t *testing.T, f pendingRefreshFixture, release, snapshot string) {
	t.Helper()
	_, err := f.writer.DismissMatchConflict(t.Context(), release, f.adminID, uuid.New(), curation.MatchDismissal{
		Source: "musicbrainz", SnapshotID: snapshot, Reason: "合成证据不足",
	}, uuid.New())
	requirePendingRefreshOK(t, err)
}

func assertRequeryTargets(t *testing.T, f pendingRefreshFixture, redo bool, want ...string) {
	t.Helper()
	rows, err := f.db.QueryContext(t.Context(), `SELECT target_id::text FROM curation_work_states
		WHERE subject='release' AND needs_work AND manual_requested_at IS NOT NULL
		AND (NOT $1 OR manual_requested_at=redo_requested_at) ORDER BY target_id`, redo)
	requirePendingRefreshOK(t, err)
	defer rows.Close()
	var got []string
	for rows.Next() {
		var id string
		requirePendingRefreshOK(t, rows.Scan(&id))
		got = append(got, id)
	}
	requirePendingRefreshOK(t, rows.Err())
	want = slices.Clone(want)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("重查队列的发行实际为 %v，期望 %v", got, want)
	}
}

func queueRequeryForTest(t *testing.T, f pendingRefreshFixture, scope string, stamp time.Time, want int64) {
	t.Helper()
	ctx := t.Context()
	tx, err := f.db.BeginTx(ctx, nil)
	requirePendingRefreshOK(t, err)
	defer tx.Rollback()
	result, err := curation.QueueRequery(ctx, tx, scope, stamp)
	requirePendingRefreshOK(t, err)
	count, err := result.RowsAffected()
	requirePendingRefreshOK(t, err)
	if count != want {
		t.Fatalf("范围 %s 入队 %d 张，期望 %d", scope, count, want)
	}
	requirePendingRefreshOK(t, tx.Commit())
}

func assertRequeryRemaining(t *testing.T, f pendingRefreshFixture, stamp time.Time, want int) {
	t.Helper()
	count, err := curation.RequeryRemaining(t.Context(), f.db, &stamp)
	requirePendingRefreshOK(t, err)
	if count != want {
		t.Fatalf("RequeryRemaining(%v) = %d，期望 %d", stamp, count, want)
	}
}

func assertNoRequeryMarks(t *testing.T, f pendingRefreshFixture) {
	t.Helper()
	var count int
	requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT count(*) FROM curation_work_states WHERE redo_requested_at IS NOT NULL`).Scan(&count))
	if count != 0 {
		t.Fatalf("还有 %d 个重查标记，期望没有", count)
	}
}

func testRequeryHTTP(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)

	program, _ := f.release(t, "程序确定", "合成艺人")
	testRequeryLink(t, f, program, "musicbrainz", "search", "", false)
	unmatched, _ := f.release(t, "未匹配", "合成艺人")
	testRequeryState(t, f, unmatched, "unmatched", "search")
	newRelease, _ := f.release(t, "尚未建立工作状态", "合成艺人")
	human, _ := f.release(t, "人工选定", "合成艺人")
	testRequeryLink(t, f, human, "musicbrainz", "search", f.adminID, false)
	dismissed, _ := f.release(t, "人工驳回", "合成艺人")
	testRequeryState(t, f, dismissed, "conflict", "search")
	testRequeryDismiss(t, f, dismissed, testRequeryConflict(t, f, dismissed))
	steward, _ := f.release(t, "管家写入", "合成艺人")
	testRequeryLink(t, f, steward, "steward", "search", "", false)
	hint, _ := f.release(t, "模型线索找到", "合成艺人")
	testRequeryLink(t, f, hint, "musicbrainz", "search", "", true)
	model, _ := f.release(t, "模型认定", "合成艺人")
	testRequeryLink(t, f, model, "synthetic", "model", "", false)
	overlap, _ := f.release(t, "管家写入且由人工确认", "合成艺人")
	testRequeryLink(t, f, overlap, "steward", "search", f.adminID, true)

	hidden, _ := f.release(t, "已缺失", "合成艺人")
	f.exec(t, `UPDATE tracks SET source_status='missing' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, hidden)
	podcast, _ := f.release(t, "播客", "合成艺人")
	f.exec(t, `UPDATE tracks SET scan_tags='{"podcast":true}' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, podcast)

	counts, err := f.writer.RequeryCounts(ctx)
	requirePendingRefreshOK(t, err)
	var eligible int
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM (`+catalog.VisibleReleaseIDsSQL+`) v
		JOIN curation_eligible_releases e USING(id)`).Scan(&eligible))
	if counts.All != 3 || counts.Excluded != 6 || eligible != 9 || counts.All+counts.Excluded != eligible {
		t.Fatalf("重查计数 %+v，可见且可整理 %d 张，期望重查 3 张、排除 6 张、合计 9 张", counts, eligible)
	}

	member := uuid.New()
	f.exec(t, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'curation-member','test-only','user')`, member)
	session := func(actor string) string {
		token := identity.GenerateSessionToken()
		f.exec(t, `INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')`,
			identity.HashSessionToken(token), actor)
		return token
	}
	adminSession, memberSession := session(f.adminID), session(member)
	mux := http.NewServeMux()
	httpapi.New(f.writer, nil, nil, nil, nil, nil, nil, curation.RuleVersions{}, identity.NewGuardWithSameHost(f.db), slog.Default()).Register(mux)
	post := func(token, key, scope string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(ctx, http.MethodPost, "http://example.com/api/v1/admin/curation/requery",
			strings.NewReader(`{"scope":"`+scope+`"}`))
		r.Header.Set("Origin", "http://example.com")
		r.Header.Set("Content-Type", "application/json")
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		r.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: token})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}

	key := uuid.New()
	for _, tc := range []struct {
		name, token, key, scope, code string
		status                        int
	}{
		{"普通成员", memberSession, key, "all", "forbidden", http.StatusForbidden},
		{"缺少幂等键", adminSession, "", "all", "invalid_input", http.StatusBadRequest},
		{"无效幂等键", adminSession, "invalid", "all", "invalid_input", http.StatusBadRequest},
		{"无效范围", adminSession, key, "unknown", "invalid_input", http.StatusBadRequest},
		{"独立入口拒绝未定范围", adminSession, key, "unsettled", "invalid_input", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := post(tc.token, tc.key, tc.scope)
			var body struct {
				Error struct{ Code string }
			}
			requirePendingRefreshOK(t, json.Unmarshal(got.Body.Bytes(), &body))
			if got.Code != tc.status || body.Error.Code != tc.code {
				t.Fatalf("响应 %d %s，期望 %d %s", got.Code, got.Body, tc.status, tc.code)
			}
		})
	}
	assertNoRequeryMarks(t, f)

	assertCount := func(want int) {
		t.Helper()
		got := post(adminSession, key, "all")
		var body struct{ Count int }
		requirePendingRefreshOK(t, json.Unmarshal(got.Body.Bytes(), &body))
		if got.Code != http.StatusOK || body.Count != want {
			t.Fatalf("响应 %d %s，期望 200 且 count=%d", got.Code, got.Body, want)
		}
	}
	assertCount(counts.All)
	assertRequeryTargets(t, f, true, program, unmatched, newRelease)
	var stamp time.Time
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT redo_requested_at FROM curation_work_states
		WHERE subject='release' AND target_id=$1 AND status='pending'`, newRelease).Scan(&stamp))

	f.release(t, "首次提交后新增", "合成艺人")
	after, err := f.writer.RequeryCounts(ctx)
	requirePendingRefreshOK(t, err)
	if after.All != counts.All+1 {
		t.Fatalf("新增发行后应有 %d 张可重查，实际 %+v", counts.All+1, after)
	}
	assertCount(counts.All)
	assertRequeryTargets(t, f, true, program, unmatched, newRelease)
	assertRequeryRemaining(t, f, stamp, counts.All)
}

func testRequeryPriority(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	f.exec(t, `UPDATE curation_settings SET queue_baseline_at=$1 WHERE id=1`, now.Add(-time.Hour))
	redo, _ := f.release(t, "全部重新查询", "合成艺人")
	queueRequeryForTest(t, f, apicontract.RequeryAll, now, 1)
	f.exec(t, `UPDATE curation_work_states SET queue_added_at=$1,queue_class='has_gaps' WHERE target_id=$2`, now, redo)

	newWork, _ := f.release(t, "正常新工作", "合成艺人")
	f.exec(t, `INSERT INTO curation_work_states
		(subject,target_id,queue_release_id,rule_version,input_digest,status,needs_work,queue_added_at,queue_class)
		VALUES ('release',$1,$1,$2,'fixture','pending',true,$3,'has_gaps')`, newWork, MatchRuleVersion, now.Add(-time.Minute))
	manual, _ := f.release(t, "单张重新查询", "合成艺人")
	testRequeryState(t, f, manual, "unmatched", "search")
	requirePendingRefreshOK(t, f.writer.RecheckUnlisted(ctx, manual))

	gate := curation.NewSources(f.db, curation.SourceRegistration{Declaration: musicbrainz.Declaration()})
	w := NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil, Options{
		Now: func() time.Time { return now },
	})
	for _, want := range []struct {
		release string
		rank    int
	}{{manual, 0}, {newWork, 1}, {redo, 5}} {
		item := requireQueueItem(t, w, "release")
		if item.TargetID != want.release || item.Rank != want.rank {
			t.Fatalf("期望领取发行 %s（第 %d 档），实际 %+v", want.release, want.rank, item)
		}
		requirePendingRefreshOK(t, w.acknowledgeQueueItem(ctx, item))
	}
}

func testRequeryUnsettled(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	matched, _ := f.release(t, "已确定", "合成艺人")
	testRequeryLink(t, f, matched, "musicbrainz", "search", "", false)
	edition, _ := f.release(t, "版本存疑", "合成艺人")
	testRequeryLink(t, f, edition, "musicbrainz", "search", "", false)
	f.exec(t, `UPDATE curation_release_match_results SET multiple_editions=true WHERE release_id=$1`, edition)
	unmatched, _ := f.release(t, "未匹配", "合成艺人")
	testRequeryState(t, f, unmatched, "unmatched", "search")
	conflicted, _ := f.release(t, "有冲突", "合成艺人")
	testRequeryState(t, f, conflicted, "conflict", "search")
	shelved, _ := f.release(t, "已搁置", "合成艺人")
	testRequeryState(t, f, shelved, "done", "search")
	requirePendingRefreshOK(t, curation.UpsertPendingItem(ctx, f.db, curation.PendingItem{
		TargetID: shelved, Kind: "release_match", Route: "select", InputDigest: "fixture", IdentityDigest: "fixture",
		Evidence: json.RawMessage("{}"),
	}))
	f.exec(t, `UPDATE curation_pending_items SET status='shelved',shelved_reason='unhandled' WHERE target_id=$1`, shelved)
	dismissed, _ := f.release(t, "已人工驳回", "合成艺人")
	testRequeryState(t, f, dismissed, "conflict", "search")
	testRequeryDismiss(t, f, dismissed, testRequeryConflict(t, f, dismissed))
	noState, _ := f.release(t, "未处理", "合成艺人")

	want := []string{edition, unmatched, conflicted, shelved, dismissed}
	legacy, err := f.writer.RetryCuration(ctx, f.adminID, uuid.New(), "releases")
	requirePendingRefreshOK(t, err)
	if legacy != len(want) {
		t.Fatalf("既有未定重查排队 %d 张，期望 %d", legacy, len(want))
	}
	assertRequeryTargets(t, f, false, want...)
	counts, err := f.writer.RequeryCounts(ctx)
	requirePendingRefreshOK(t, err)
	if counts.Unsettled != legacy {
		t.Fatalf("未定重查的预览为 %d 张，既有重查排队 %d 张", counts.Unsettled, legacy)
	}
	f.exec(t, `UPDATE curation_work_states SET manual_requested_at=NULL,needs_work=false`)

	first := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	second := first.Add(time.Minute)
	queueRequeryForTest(t, f, apicontract.RequeryAll, first, 6)
	assertRequeryRemaining(t, f, first, 6)
	queueRequeryForTest(t, f, apicontract.RequeryUnsettled, second, int64(len(want)))
	assertRequeryTargets(t, f, true, append(want, matched, noState)...)
	assertRequeryRemaining(t, f, first, 2)
	assertRequeryRemaining(t, f, second, len(want))

	var raw []byte
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT jsonb_agg(target_id::text ORDER BY target_id) FROM curation_work_states
		WHERE subject='release' AND redo_requested_at=$1 AND NOT result ? 'full_requery'`, second).Scan(&raw))
	var remainingAtSecond []string
	requirePendingRefreshOK(t, json.Unmarshal(raw, &remainingAtSecond))
	slices.Sort(want)
	if !slices.Equal(remainingAtSecond, want) {
		t.Fatalf("未定阶段标记实际为 %v，期望 %v", remainingAtSecond, want)
	}
}
