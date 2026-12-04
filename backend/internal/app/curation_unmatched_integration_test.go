package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const unmatchedPath = curationBase + "/unmatched"

type unmatchedTestDisc struct {
	Position   int `json:"position"`
	TrackCount int `json:"track_count"`
}

type unmatchedTestPage struct {
	Items []struct {
		ReleaseID     string                         `json:"release_id"`
		GroupID       string                         `json:"group_id"`
		Title         string                         `json:"title"`
		Artist        string                         `json:"artist"`
		Directory     string                         `json:"directory"`
		Source        string                         `json:"source"`
		Status        string                         `json:"status"`
		CheckedAt     *time.Time                     `json:"checked_at"`
		SnapshotID    *string                        `json:"snapshot_id"`
		FileDigest    *string                        `json:"file_digest"`
		TrackCount    int                            `json:"track_count"`
		DiscCount     int                            `json:"disc_count"`
		Discs         []unmatchedTestDisc            `json:"discs"`
		Barcode       *string                        `json:"barcode"`
		CatalogNumber *string                        `json:"catalog_number"`
		HasDiscID     bool                           `json:"has_disc_id"`
		Method        *string                        `json:"method"`
		Mode          *string                        `json:"mode"`
		Fingerprint   *string                        `json:"fingerprint"`
		Artwork       *catalog.ReleaseArtwork        `json:"artwork"`
		Dismissal     *curation.ActiveMatchDismissal `json:"dismissal"`
	}
	Pagination struct {
		Page     int `json:"page"`
		PageSize int `json:"page_size"`
		Total    int `json:"total"`
	}
	Summary struct{ Total, Dismissed int }
}

func seedMatchListResult(t *testing.T, app *integrationTestApplication, releaseID string, result curation.ReleaseMatchResult, state curation.WorkState) string {
	t.Helper()
	state.Subject, state.TargetID = "release", releaseID
	state.FileDigest = programString(t, app, `SELECT curation_release_file_digest($1)`, releaseID)
	requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, state))
	requireCurationOK(t, curation.SaveReleaseMatchResult(t.Context(), app.database, releaseID, result))
	return state.FileDigest
}

func seedUnmatchedResult(t *testing.T, app *integrationTestApplication, releaseID string, checkedAt *time.Time) string {
	t.Helper()
	return seedMatchListResult(t, app, releaseID,
		curation.ReleaseMatchResult{Source: "musicbrainz", Status: "unmatched", CheckedAt: checkedAt},
		curation.WorkState{RuleVersion: program.MatchRuleVersion, MatchRuleVersion: program.MatchRuleVersion, Status: "unmatched",
			Result: json.RawMessage(`{"method":"search","mode":"album","fingerprint":"not_reached"}`)})
}

func seedUnmatchedMultiDisc(t *testing.T, f *curationFixture, id string) (string, catalog.ReleaseArtwork) {
	t.Helper()
	app := f.application
	const title = "合成双碟未匹配发行"
	firstTrack, secondTrack := uuid.New(), uuid.New()
	_, group := insertGroupedRelease(t, app, f.rootID, groupedRelease{id: id, title: title, artist: "合成扫描艺人",
		tracks: []string{"present", "present", "missing"}, trackIDs: []string{firstTrack, secondTrack, uuid.New()}})
	secondDisc := uuid.New()
	mustExec(t, app, `INSERT INTO media(id,release_id,position) VALUES($1,$2,2)`, secondDisc, id)
	mustExec(t, app, `UPDATE tracks SET medium_id=$2,disc_number=2,position=1 WHERE id=$1`, secondTrack, secondDisc)
	programTag(t, app, firstTrack, "mb_disc", "synthetic-disc-id")
	mustExec(t, app, `UPDATE releases SET album_artist='合成专辑艺人',barcode='001234567890',catalog_number='SYN-002' WHERE id=$1`, id)
	return group, seedCurationListArtwork(t, app, id)
}

func checkUnmatchedPage(t *testing.T, got unmatchedTestPage, page, size, total, open, dismissed int, ids ...string) {
	t.Helper()
	if got.Items == nil || got.Pagination.Page != page || got.Pagination.PageSize != size || got.Pagination.Total != total ||
		got.Summary.Total != open || got.Summary.Dismissed != dismissed {
		t.Fatalf("未匹配分页或摘要错误：%+v，期望页码 %d、每页 %d、筛选总数 %d、未处理 %d、已确认 %d",
			got, page, size, total, open, dismissed)
	}
	var actual []string
	for _, item := range got.Items {
		actual = append(actual, item.ReleaseID)
	}
	if !slices.Equal(actual, ids) {
		t.Fatalf("未匹配发行顺序为 %v，期望 %v", actual, ids)
	}
}

func TestPostgreSQLCurationUnmatchedList(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	const first, second = "c1380000-0000-4000-8000-000000000001", "c1380000-0000-4000-8000-000000000002"
	checked := time.Date(2026, 1, 6, 9, 0, 0, 0, time.UTC)
	group, artwork := seedUnmatchedMultiDisc(t, f, first)
	digest := seedUnmatchedResult(t, app, first, &checked)
	wantSnapshot := uuid.New()
	create := func(title, id string) string {
		t.Helper()
		release, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{id: id, title: title, artist: "合成艺人", tracks: []string{"present"}})
		return release
	}
	create("合成历史未匹配发行", second)
	seedMatchListResult(t, app, second,
		curation.ReleaseMatchResult{Source: "musicbrainz", Status: "unmatched", CheckedAt: &checked, SnapshotID: wantSnapshot},
		curation.WorkState{RuleVersion: program.MatchRuleVersion, Status: "unmatched",
			Result: json.RawMessage(`{"method":"","mode":"single","fingerprint":"used"}`)})
	seedMatchListResult(t, app, f.a, curation.ReleaseMatchResult{Source: "musicbrainz", Status: "unmatched"},
		curation.WorkState{RuleVersion: program.MatchRuleVersion - 1, MatchRuleVersion: program.MatchRuleVersion, Status: "unmatched"})
	mustExec(t, app, `UPDATE curation_work_states SET file_digest=NULL WHERE subject='release' AND target_id=$1`, f.a)

	old := create("合成旧规则发行", "")
	seedMatchListResult(t, app, old, curation.ReleaseMatchResult{Source: "musicbrainz", Status: "unmatched", CheckedAt: &checked},
		curation.WorkState{RuleVersion: program.MatchRuleVersion, MatchRuleVersion: program.MatchRuleVersion - 1, Status: "unmatched"})
	podcast := create("合成播客", "")
	track, _ := externalTrack(t, app, podcast)
	mustExec(t, app, `UPDATE tracks SET scan_tags='{"podcast":true}' WHERE id=$1`, track)
	seedUnmatchedResult(t, app, podcast, &checked)
	seedUnmatchedResult(t, app, f.hidden, &checked)
	for _, status := range []string{"try_later", "query_error"} {
		release := create("合成暂时状态 "+status, "")
		seedMatchListResult(t, app, release, curation.ReleaseMatchResult{Source: "musicbrainz", Status: "unmatched", CheckedAt: &checked},
			curation.WorkState{RuleVersion: program.MatchRuleVersion, MatchRuleVersion: program.MatchRuleVersion, Status: status})
	}

	read := func(query string) unmatchedTestPage {
		t.Helper()
		var result unmatchedTestPage
		getJSON(t, app, &f.admin, unmatchedPath+query, &result)
		return result
	}
	open := read("")
	checkUnmatchedPage(t, open, 1, 20, 3, 3, 0, first, second, f.a)
	item := open.Items[0]
	if item.GroupID != group || item.Title != "合成双碟未匹配发行" || item.Artist != "合成专辑艺人" || item.Directory != item.Title ||
		item.Source != "musicbrainz" || item.Status != "unmatched" || item.CheckedAt == nil || !item.CheckedAt.Equal(checked) ||
		item.SnapshotID != nil || item.FileDigest == nil || *item.FileDigest != digest || item.Dismissal != nil ||
		item.Artwork == nil || *item.Artwork != artwork {
		t.Fatalf("未匹配双碟发行信息错误：%+v", item)
	}
	if item.TrackCount != 2 || item.DiscCount != 2 || !slices.Equal(item.Discs, []unmatchedTestDisc{{1, 1}, {2, 1}}) ||
		item.Barcode == nil || *item.Barcode != "001234567890" || item.CatalogNumber == nil || *item.CatalogNumber != "SYN-002" || !item.HasDiscID {
		t.Fatalf("未匹配发行的碟曲或本地版本标识错误：%+v", item)
	}
	if item.Method == nil || *item.Method != "search" || item.Mode == nil || *item.Mode != "album" ||
		item.Fingerprint == nil || *item.Fingerprint != "not_reached" {
		t.Fatalf("未匹配查询经过错误：%+v", item)
	}
	legacy := open.Items[1]
	if legacy.SnapshotID == nil || *legacy.SnapshotID != wantSnapshot || legacy.Method == nil || *legacy.Method != "" ||
		legacy.Mode == nil || *legacy.Mode != "single" || legacy.Fingerprint == nil || *legacy.Fingerprint != "used" {
		t.Fatalf("历史规则或历史查询经过投影错误：%+v", legacy)
	}
	unidentified := open.Items[2]
	if unidentified.CheckedAt != nil || unidentified.SnapshotID != nil || unidentified.FileDigest != nil ||
		unidentified.Barcode != nil || unidentified.CatalogNumber != nil || unidentified.HasDiscID || unidentified.Artwork != nil ||
		unidentified.Method != nil || unidentified.Mode != nil || unidentified.Fingerprint != nil {
		t.Fatalf("缺少本地版本标识和查询经过的发行应带空值：%+v", unidentified)
	}
	checkUnmatchedPage(t, read("?state=open&page=1&page_size=1"), 1, 1, 3, 3, 0, first)
	checkUnmatchedPage(t, read("?state=open&page=2&page_size=1"), 2, 1, 3, 3, 0, second)
	checkUnmatchedPage(t, read("?state=open&page=3&page_size=1"), 3, 1, 3, 3, 0, f.a)
	checkUnmatchedPage(t, read("?state=open&page=4&page_size=1"), 4, 1, 3, 3, 0)
	checkUnmatchedPage(t, read("?state=dismissed"), 1, 20, 0, 3, 0)

	for _, invalid := range []string{"?state=", "?state=unknown", "?state=open&state=dismissed", "?page=0", "?page=abc", "?page_size=101"} {
		t.Run(invalid, func(t *testing.T) {
			requireAPIError(t, app.request(t, http.MethodGet, unmatchedPath+invalid, nil, &f.admin, nil), http.StatusBadRequest, "invalid_input")
		})
	}
	requireAPIError(t, app.request(t, http.MethodGet, unmatchedPath, nil, &f.ordinary, nil), http.StatusForbidden, "forbidden")
	requireAPIError(t, app.request(t, http.MethodGet, unmatchedPath, nil, nil, nil), http.StatusUnauthorized, "unauthorized")
	var progress curation.Progress
	getJSON(t, app, &f.admin, curationBase+"/progress", &progress)
	if progress.Releases.TryLater != 1 || progress.Releases.QueryError != 1 {
		t.Fatalf("暂时状态应继续进进度计数：%+v", progress.Releases)
	}
}

func unmatchedDismissalReceipt(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var receipt struct {
		OperationID string `json:"operation_id"`
	}
	requireStewardAPIStatus(t, response, http.StatusOK)
	requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &receipt))
	if !uuid.Valid(receipt.OperationID) {
		t.Fatalf("确认不对应缺少有效操作编号：%s", response.Body)
	}
	return receipt.OperationID
}

func TestPostgreSQLCurationUnmatchedDismissal(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	digest := seedUnmatchedResult(t, app, f.a, nil)
	const reason = "查不到对应的外部发行"
	path := curationBase + "/releases/" + f.a + "/match-dismissal"
	post := func(input map[string]any, key string) *httptest.ResponseRecorder {
		t.Helper()
		return app.request(t, http.MethodPost, path, input, &f.admin, idempotencyHeader(key))
	}
	read := func(state string) unmatchedTestPage {
		t.Helper()
		var page unmatchedTestPage
		getJSON(t, app, &f.admin, unmatchedPath+"?state="+state, &page)
		return page
	}
	checkProgress := func(wantUnmatched int64) {
		t.Helper()
		var progress curation.Progress
		getJSON(t, app, &f.admin, curationBase+"/progress", &progress)
		if progress.Releases.Unmatched != wantUnmatched || progress.Releases.Processed != 1 {
			t.Fatalf("进度发行统计 %+v，期望待处理未匹配 %d、已处理 1", progress.Releases, wantUnmatched)
		}
	}
	changeFile := func() {
		t.Helper()
		mustExec(t, app, `UPDATE tracks SET source_size=coalesce(source_size,0)+1
			WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.a)
	}
	checkUnmatchedPage(t, read("open"), 1, 20, 1, 1, 0, f.a)
	checkProgress(1)
	t.Run("缺摘要或摘要过期", func(t *testing.T) {
		requireAPIError(t, post(map[string]any{"source": "musicbrainz", "reason": reason}, uuid.New()), http.StatusBadRequest, "invalid_input")
		requireAPIError(t, post(map[string]any{"source": "musicbrainz", "reason": reason, "file_digest": "过期摘要"}, uuid.New()), http.StatusConflict, "item_stale")
	})
	input := map[string]any{"source": "musicbrainz", "reason": " " + reason + " ", "file_digest": digest}
	t.Run("提交前文件变化", func(t *testing.T) {
		changeFile()
		requireAPIError(t, post(input, uuid.New()), http.StatusConflict, "item_stale")
		b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_match_dismissals WHERE release_id=$1`, f.a)
		digest = seedUnmatchedResult(t, app, f.a, nil)
		input["file_digest"] = digest
	})
	key := uuid.New()
	first := post(input, key)
	operationID := unmatchedDismissalReceipt(t, first)
	input["snapshot_id"] = nil
	input["reason"] = reason
	checkReplay := func() {
		t.Helper()
		replay := post(input, key)
		if replay.Code != http.StatusOK || !bytes.Equal(replay.Body.Bytes(), first.Body.Bytes()) {
			t.Fatalf("同键确认应返回原收据 %s，实际 HTTP %d：%s", first.Body, replay.Code, replay.Body)
		}
	}
	checkReplay()
	requireAPIError(t, post(input, uuid.New()), http.StatusConflict, "conflict")
	checkUnmatchedPage(t, read("open"), 1, 20, 0, 0, 1)
	dismissed := read("dismissed")
	checkUnmatchedPage(t, dismissed, 1, 20, 1, 0, 1, f.a)
	item := dismissed.Items[0]
	if item.SnapshotID != nil || item.Dismissal == nil || item.Dismissal.OperationID != operationID ||
		item.Dismissal.Reason != reason || item.Dismissal.CreatedAt.IsZero() {
		t.Fatalf("无快照的确认信息错误：%+v", item)
	}
	checkProgress(0)
	f.undo(t, operationID)
	checkReplay()
	checkUnmatchedPage(t, read("open"), 1, 20, 1, 1, 0, f.a)
	checkUnmatchedPage(t, read("dismissed"), 1, 20, 0, 1, 0)
	checkProgress(1)

	t.Run("带快照的结论及确认后文件变化", func(t *testing.T) {
		snapshotID := uuid.New()
		requireCurationOK(t, curation.SaveReleaseMatchResult(t.Context(), app.database, f.a,
			curation.ReleaseMatchResult{Source: "musicbrainz", Status: "unmatched", SnapshotID: snapshotID}))
		input["snapshot_id"] = uuid.New()
		requireAPIError(t, post(input, uuid.New()), http.StatusConflict, "item_stale")
		input["snapshot_id"] = snapshotID
		delete(input, "file_digest")
		requireAPIError(t, post(input, uuid.New()), http.StatusConflict, "item_stale")
		input["file_digest"] = digest
		saved := unmatchedDismissalReceipt(t, post(input, uuid.New()))
		b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_active_match_dismissals WHERE operation_id=$1 AND snapshot_id=$2`, saved, snapshotID)
		changeFile()
		checkUnmatchedPage(t, read("open"), 1, 20, 1, 1, 0, f.a)
		checkUnmatchedPage(t, read("dismissed"), 1, 20, 0, 1, 0)
		b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_active_match_dismissals WHERE operation_id=$1`, saved)
		b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_match_dismissals WHERE operation_id=$1`, saved)
		requireAPIError(t, post(input, uuid.New()), http.StatusConflict, "item_stale")
	})
}

func recordMatchListCoverageSamples(t *testing.T, samples *apiSampleRecorder) {
	t.Helper()
	f := newCurationFixture(t)
	app := f.application
	mustExec(t, app, `UPDATE users SET username='合成管理员' WHERE id=$1`, f.admin.id)
	samples.forbid(f.admin.token)
	checked := time.Date(2026, 1, 6, 9, 0, 0, 0, time.UTC)
	identified := uuid.New()
	seedUnmatchedMultiDisc(t, f, identified)
	seedUnmatchedResult(t, app, identified, &checked)
	digest := seedUnmatchedResult(t, app, f.a, nil)
	seedMatchListResult(t, app, f.b, curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "conflict", CheckedAt: &checked, Conflicts: []string{"track_count"},
	}, curation.WorkState{Status: "conflict", RuleVersion: program.MatchRuleVersion, MatchRuleVersion: program.MatchRuleVersion})
	path := curationBase + "/releases/" + f.a + "/match-dismissal"
	unmatchedDismissalReceipt(t, app.request(t, http.MethodPost, path, map[string]string{
		"source": "musicbrainz", "file_digest": digest, "reason": "查不到对应的外部发行",
	}, &f.admin, idempotencyHeader(uuid.New())))
	for _, sample := range []struct{ name, path string }{
		{"unmatched-open", unmatchedPath + "?state=open"},
		{"unmatched-dismissed", unmatchedPath + "?state=dismissed"},
		{"conflicts-unidentified", curationBase + "/conflicts?state=open"},
		{"progress-match-list", curationBase + "/progress"},
	} {
		samples.record("curation/"+sample.name, app.request(t, http.MethodGet, sample.path, nil, &f.admin, nil), http.StatusOK)
	}
}
