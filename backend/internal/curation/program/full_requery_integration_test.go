package program

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func TestPostgreSQLRequeryAll(t *testing.T) {
	t.Run("管理员接口与范围", testRequeryHTTP)
	t.Run("优先级", testRequeryPriority)
	t.Run("未定范围与阶段剩余", testRequeryUnsettled)
	t.Run("同一发行刷新检查时间", testRequerySameRelease)
	t.Run("同组换版", testRequerySameGroup)
	t.Run("跨组分歧", testRequeryDisagreement)
	t.Run("取证失败后重试", testRequeryFailure)
	t.Run("查询期间人工驳回", func(t *testing.T) { testRequeryHumanDecision(t, false) })
	t.Run("查询期间人工选定", func(t *testing.T) { testRequeryHumanDecision(t, true) })
}

func assertRequeryFinished(t *testing.T, f *editionReviewFixture) {
	t.Helper()
	state := testQueueWorkState(t, f.worker, "release", f.releaseID)
	if state.Status != "matched" || state.ManualRequestedAt != nil || state.RedoRequestedAt != nil || state.RetryCount != 0 {
		t.Fatalf("已匹配发行完成重查后的工作状态为 %+v", state)
	}
	f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1
		AND NOT needs_work AND NOT result ? 'full_requery'`, f.releaseID)
	assertRequeryRemaining(t, f.pendingRefreshFixture, nil, 0)
}

func runLinkedRequery(t *testing.T, f *editionReviewFixture) {
	t.Helper()
	queueRequeryForTest(t, f.pendingRefreshFixture, apicontract.RequeryAll, f.now, 1)
	if err := f.worker.processQueueItem(t.Context(), f.queue(t)); !errors.Is(err, errReleaseChanged) {
		t.Fatalf("重查写入后应刷新发行的队列投影，实际 %v", err)
	}
	assertRequeryFinished(t, f)
}

func assertRequeryKeptLink(t *testing.T, f *editionReviewFixture) {
	t.Helper()
	f.count(t, 1, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1
		AND source='musicbrainz' AND external_id=$2 AND operation_id=$3`, f.releaseID, f.remote.ID, f.oldOwner)
	f.count(t, 2, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND operation_id=$2`,
		f.releaseID, f.oldFields)
	f.count(t, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id IN ($1,$2)`, f.oldOwner, f.oldFields)
}

func testRequerySameRelease(t *testing.T) {
	f := newEditionReviewFixture(t, editionReviewCase{identifier: "barcode", releaseLevel: true})
	same := f.edition
	same.ID = f.remote.ID
	f.query.byBarcode = editionPage(same)

	runLinkedRequery(t, f)
	assertRequeryKeptLink(t, f)
	f.count(t, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1
		AND source='musicbrainz' AND status='matched' AND checked_at=$2 AND match_operation_id=$3
		AND accepted_differences=ARRAY['barcode_mismatch']`, f.releaseID, f.now, f.oldOwner)
}

func testRequerySameGroup(t *testing.T) {
	f := newEditionReviewFixture(t, editionReviewCase{identifier: "barcode", releaseLevel: true, fieldTakenOver: true})
	runLinkedRequery(t, f)
	e := f.evidence(t)
	if e.ExternalID != f.edition.ID || e.ExternalGroupID != f.edition.Group.ID || e.ReleaseGroupMatchID != "" {
		t.Fatalf("应切换为同组的具体版本，实际发行 %s、外部组 %s、组级对应 %s", e.ExternalID, e.ExternalGroupID, e.ReleaseGroupMatchID)
	}
	var owner string
	requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT operation_id FROM external_links
		WHERE object_type='release' AND object_id=$1 AND source='musicbrainz' AND method='barcode' AND external_id=$2`,
		f.releaseID, f.edition.ID).Scan(&owner))
	f.count(t, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND source='musicbrainz'
		AND status='matched' AND checked_at=$2 AND match_operation_id=$3 AND NOT multiple_editions AND accepted_differences='{}'`,
		f.releaseID, f.now, owner)
	f.count(t, 0, `SELECT count(*) FROM external_links WHERE operation_id=$1`, f.oldOwner)
	f.count(t, 0, `SELECT count(*) FROM catalog_automatic_values WHERE operation_id=$1`, f.oldFields)
	f.count(t, 2, `SELECT count(*) FROM operations WHERE reverts_operation_id IN ($1,$2)
		AND origin->>'basis'='全部重新查询后认到同组确切版本'`, f.oldOwner, f.oldFields)
	f.count(t, 0, `SELECT count(*) FROM curation_suppressions`)
	f.count(t, 1, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1
		AND field='album_artist' AND operation_id=$2 AND text_value='较新署名'`, f.releaseID, f.newerField)
	f.count(t, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND year=2022 AND label=$2 AND barcode=$3 AND catalog_number=$4`,
		f.releaseID, f.edition.Labels[0].Name, f.edition.Barcode, f.edition.Labels[0].CatalogNumber)
	// 外部版本说明作为新版本的来源证据保存。
	f.count(t, 1, `SELECT count(*) FROM release_external_values a JOIN operations_match_writes d USING(operation_id)
		JOIN external_snapshots s ON s.id=a.snapshot_id WHERE a.release_id=$1 AND d.match_operation_id=$2
		AND s.entity_id=$3 AND a.field='edition' AND a.value=to_jsonb($4::text)`,
		f.releaseID, owner, f.edition.ID, f.edition.Disambiguation)
	requireEffectiveAlbumTypes(t, f.db, f.releaseID, []string{"Album"})
}

func testRequeryDisagreement(t *testing.T) {
	f := newEditionReviewFixture(t, editionReviewCase{identifier: "barcode", releaseLevel: true})
	oldGroup := f.edition.Group.ID
	other := f.edition
	other.Group.ID = uuid.New()
	f.query.byBarcode = editionPage(other)
	for range 2 {
		runLinkedRequery(t, f)
		assertRequeryKeptLink(t, f)
		raw, err := f.writer.MatchConflicts(t.Context(), 1, 20)
		requirePendingRefreshOK(t, err)
		var list struct {
			Items []struct {
				curation.ReleaseMatchResult
				ReleaseID string `json:"release_id"`
			} `json:"items"`
			Pagination struct{ Total int } `json:"pagination"`
		}
		requirePendingRefreshOK(t, json.Unmarshal(raw, &list))
		if list.Pagination.Total != 1 || len(list.Items) != 1 {
			t.Fatalf("同一分歧应只保留一条冲突，实际 %s", raw)
		}
		row := list.Items[0]
		if row.ReleaseID != f.releaseID || row.Source != "musicbrainz" || row.Status != "conflict" ||
			row.Reason != "requery_disagrees" || !slices.Equal(row.Conflicts, []string{"requery_disagrees"}) ||
			row.CheckedAt == nil || !row.CheckedAt.Equal(f.now) {
			t.Fatalf("本次冲突应刷新同一张发行的记录，实际 %s", raw)
		}
		var candidates []Candidate
		requirePendingRefreshOK(t, json.Unmarshal(row.Candidates, &candidates))
		if len(candidates) != 2 || candidates[0].ExternalID != f.remote.ID || candidates[0].ReleaseGroupID != oldGroup ||
			candidates[1].ExternalID != other.ID || candidates[1].ReleaseGroupID != other.Group.ID {
			t.Fatalf("跨组冲突应列出原对应和新选择，实际 %s", row.Candidates)
		}
		f.now = f.now.Add(time.Hour)
	}
}

func testRequeryFailure(t *testing.T) {
	f := newEditionReviewFixture(t, editionReviewCase{identifier: "barcode", releaseLevel: true})
	same := f.edition
	same.ID = f.remote.ID
	f.query.byBarcode = editionPage(same)
	f.query.queryError = sources.ErrInvalidResponse

	stamp := f.now
	queueRequeryForTest(t, f.pendingRefreshFixture, apicontract.RequeryAll, stamp, 1)
	if err := f.worker.processQueueItem(t.Context(), f.queue(t)); !errors.Is(err, errAlbumWaiting) {
		t.Fatalf("取证失败应等待自动重试，实际 %v", err)
	}
	assertRequeryKeptLink(t, f)
	f.count(t, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND status='matched'
		AND checked_at=$2 AND match_operation_id=$3`, f.releaseID, f.checkedAt, f.oldOwner)
	state := testQueueWorkState(t, f.worker, "release", f.releaseID)
	if state.Status != "try_later" || state.RetryCount != 1 || state.NextAttemptAt == nil || !state.NextAttemptAt.After(f.now) ||
		state.RedoRequestedAt == nil || !state.RedoRequestedAt.Equal(stamp) {
		t.Fatalf("取证失败后的退避和重查标记不完整：%+v", state)
	}
	f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1
		AND result->'retry'->>'reason'='invalid_response' AND manual_requested_at=redo_requested_at`, f.releaseID)
	assertRequeryRemaining(t, f.pendingRefreshFixture, &stamp, 1)
	_, found, err := f.worker.nextQueueItem(t.Context(), "release")
	requirePendingRefreshOK(t, err)
	if found {
		t.Fatal("退避到期前不应再次领取")
	}

	f.now = *state.NextAttemptAt
	f.query.queryError = nil
	if err := f.worker.processQueueItem(t.Context(), f.queue(t)); !errors.Is(err, errReleaseChanged) {
		t.Fatalf("重试成功后应刷新发行的队列投影，实际 %v", err)
	}
	assertRequeryFinished(t, f)
	assertRequeryKeptLink(t, f)
	f.count(t, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND status='matched'
		AND checked_at=$2 AND match_operation_id=$3`, f.releaseID, f.now, f.oldOwner)
}

// 查询替身在返回候选前提交人工决定，使出站和程序写入之间的顺序确定。
type requeryDecisionFinder struct {
	editionQueryFixture
	decide func()
}

func (f *requeryDecisionFinder) SearchReleasePage(ctx context.Context, q curation.ReleaseSearch) (curation.ReleasePage, error) {
	if decide := f.decide; decide != nil {
		f.decide = nil
		decide()
	}
	return f.editionQueryFixture.SearchReleasePage(ctx, q)
}

func testRequeryHumanDecision(t *testing.T, selectMatch bool) {
	f := newShelvedPendingFixture(t, "release_match")
	ctx := t.Context()
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	adminEdition := f.remote
	adminEdition.Complete = true
	adminEdition.Group.Title, adminEdition.Group.PrimaryType = adminEdition.Title, "Album"
	for i := range adminEdition.Media[0].Tracks {
		adminEdition.Media[0].Tracks[i].Title = []string{"曲1", "曲2"}[i]
	}
	f.finder.releases[adminEdition.ID] = adminEdition
	f.finder.completePage = true
	programEdition := adminEdition
	programEdition.ID, programEdition.Group.ID = uuid.New(), uuid.New()
	f.exec(t, `UPDATE releases SET curation_confirmed=true,barcode=$2 WHERE id=$1`, f.releaseID, programEdition.Barcode)
	f.exec(t, `UPDATE tracks SET duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.releaseID)
	f.refreshLayers(t, f.releaseID)
	testRequeryState(t, f.pendingRefreshFixture, f.releaseID, "conflict", "search")
	candidate := releaseCandidate("search", adminEdition)
	candidate.Entity = "release"
	snapshot := testRequeryConflict(t, f.pendingRefreshFixture, f.releaseID, candidate)

	var selected curation.ReleaseMatchResult
	called := false
	probe := &requeryDecisionFinder{editionQueryFixture: editionQueryFixture{byBarcode: editionPage(programEdition)}, decide: func() {
		called = true
		if selectMatch {
			result, err := f.matcher.SelectMatch(ctx, f.releaseID, f.adminID, uuid.New(), curation.MatchChoice{
				Source: "musicbrainz", SnapshotID: snapshot, ExternalID: adminEdition.ID,
			})
			requirePendingRefreshOK(t, err)
			selected = result
			return
		}
		testRequeryDismiss(t, f.pendingRefreshFixture, f.releaseID, snapshot)
	}}
	gate := curation.NewSources(f.db, curation.SourceRegistration{
		Declaration: musicbrainz.Declaration(), Releases: probe, Recordings: probe,
	})
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	w := NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil,
		Options{Now: func() time.Time { return now }})
	requirePendingRefreshOK(t, w.refreshReleaseQueue(ctx, f.releaseID))
	queueRequeryForTest(t, f.pendingRefreshFixture, apicontract.RequeryAll, now, 1)
	item := requireQueueItem(t, w, "release")
	if err := w.processQueueItem(ctx, item); !errors.Is(err, errReleaseChanged) {
		t.Fatalf("程序重查应检测到出站期间的人工决定，实际 %v", err)
	}
	if !called {
		t.Fatal("程序未发起查询，人工决定未在查询期间提交")
	}
	rows, err := f.writer.ReleaseMatchResults(ctx, f.releaseID)
	requirePendingRefreshOK(t, err)
	if len(rows) != 1 {
		t.Fatalf("应保留一条来源结论，实际 %+v", rows)
	}
	var raw []byte
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT coalesce(jsonb_agg(external_id ORDER BY external_id),'[]')
		FROM external_links WHERE object_type IN ('release','release_group_match') AND object_id=$1 AND source='musicbrainz'`, f.releaseID).Scan(&raw))
	var links []string
	requirePendingRefreshOK(t, json.Unmarshal(raw, &links))
	if selectMatch {
		got := rows[0]
		if got.Status != "matched" || got.Selection == nil || selected.Selection == nil ||
			got.Selection.SelectedBy != f.adminID || got.Selection.ExternalID != adminEdition.ID ||
			!slices.Equal(got.Selection.OperationIDs, selected.Selection.OperationIDs) || !slices.Equal(links, []string{adminEdition.ID}) {
			t.Fatalf("应保留人工选定的发行和操作，实际结论 %+v，对应 %v", got, links)
		}
		return
	}
	var active bool
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_active_match_dismissals
		WHERE release_id=$1 AND snapshot_id=$2)`, f.releaseID, snapshot).Scan(&active))
	if !active || rows[0].Status != "conflict" || rows[0].SnapshotID != snapshot || len(links) != 0 {
		t.Fatalf("应保留人工驳回的原冲突，实际驳回 %v、结论 %+v、对应 %v", active, rows[0], links)
	}
}
