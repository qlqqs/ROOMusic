package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLCurationMatchDismissal(t *testing.T) {
	f, _, choice, _ := selectionFixture(t)
	app := f.application
	unmatchedID, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{
		title: "合成未匹配发行", artist: "合成艺人", tracks: []string{"present"},
	})
	seedUnmatchedResult(t, app, unmatchedID, nil)
	const conflicts = curationBase + "/conflicts"
	path := curationBase + "/releases/" + f.a + "/match-dismissal"
	in := curation.MatchDismissal{Source: choice.Source, SnapshotID: choice.SnapshotID, Reason: "现有证据无法确认与任何候选对应"}
	post := func(input curation.MatchDismissal, key string) *httptest.ResponseRecorder {
		t.Helper()
		return app.request(t, http.MethodPost, path, input, &f.admin, idempotencyHeader(key))
	}
	matchResultDismissal := func() json.RawMessage {
		t.Helper()
		var response struct {
			Results []struct {
				Source    string          `json:"source"`
				Status    string          `json:"status"`
				Dismissal json.RawMessage `json:"dismissal"`
			}
		}
		getJSON(t, app, &f.admin, curationBase+"/releases/"+f.a+"/match-results", &response)
		for _, result := range response.Results {
			if result.Source == in.Source && result.Status == "conflict" {
				return result.Dismissal
			}
		}
		t.Fatal("匹配结果缺少该来源的冲突")
		return nil
	}
	checkList := func(state string, open, dismissed int, operationID string) int {
		t.Helper()
		var result struct {
			Items []struct {
				ReleaseID  string                         `json:"release_id"`
				SnapshotID string                         `json:"snapshot_id"`
				Dismissal  *curation.ActiveMatchDismissal `json:"dismissal"`
			}
			Pagination struct{ Total int }
			Summary    struct {
				Total      int
				Dismissed  *int
				Categories map[string]int
			}
		}
		path := conflicts
		wantItems := open
		if state != "" {
			path += "?state=" + state
		}
		if state == "dismissed" {
			wantItems = dismissed
		}
		getJSON(t, app, &f.admin, path, &result)
		if result.Summary.Dismissed == nil || *result.Summary.Dismissed != dismissed ||
			result.Summary.Total != open || result.Summary.Categories["grouping"] != open {
			t.Fatalf("%q 的统计 %+v，期望未处理 %d、已忽略 %d，归组类别只统计未处理", state, result.Summary, open, dismissed)
		}
		if result.Items == nil || len(result.Items) != wantItems || result.Pagination.Total != wantItems {
			t.Fatalf("%q 的列表为 %+v，总数 %d，期望 %d 条", state, result.Items, result.Pagination.Total, wantItems)
		}
		if wantItems == 0 {
			return result.Summary.Total
		}
		item := result.Items[0]
		if item.ReleaseID != f.a || item.SnapshotID != choice.SnapshotID {
			t.Fatalf("%q 的冲突发行或快照错误：%+v", state, item)
		}
		if state == "dismissed" {
			if d := item.Dismissal; d == nil || d.OperationID != operationID || d.Reason != in.Reason || d.CreatedAt.IsZero() {
				t.Fatalf("已忽略记录应提供操作编号、原因和时间，得到 %+v", d)
			}
			var projected *curation.ActiveMatchDismissal
			requireCurationOK(t, json.Unmarshal(matchResultDismissal(), &projected))
			if projected == nil || projected.OperationID != item.Dismissal.OperationID || projected.Reason != item.Dismissal.Reason || !projected.CreatedAt.Equal(item.Dismissal.CreatedAt) {
				t.Fatalf("匹配结果的忽略记录 %+v 与冲突列表 %+v 不一致", projected, item.Dismissal)
			}
		} else if item.Dismissal != nil {
			t.Fatalf("未处理冲突含忽略记录：%+v", item.Dismissal)
		}
		return result.Summary.Total
	}
	checkProgress := func(conflictTotal int) {
		t.Helper()
		var unmatched unmatchedTestPage
		getJSON(t, app, &f.admin, unmatchedPath, &unmatched)
		checkUnmatchedPage(t, unmatched, 1, 20, 1, 1, 0, unmatchedID)

		var progress curation.Progress
		getJSON(t, app, &f.admin, curationBase+"/progress", &progress)
		if progress.Releases.Conflict != int64(conflictTotal) || progress.Releases.Unmatched != int64(unmatched.Summary.Total) ||
			progress.Releases.Processed != 2 {
			t.Fatalf("进度发行统计 %+v，期望冲突列表总数 %d、未匹配列表总数 %d、已处理 2",
				progress.Releases, conflictTotal, unmatched.Summary.Total)
		}
	}

	checkProgress(checkList("", 1, 0, ""))
	requireAPIError(t, app.request(t, http.MethodPost, path, in, &f.ordinary, idempotencyHeader(uuid.New())), http.StatusForbidden, "forbidden")
	t.Run("快照过期", func(t *testing.T) {
		stale := in
		stale.SnapshotID = uuid.New()
		key := uuid.New()
		requireAPIError(t, post(stale, key), http.StatusConflict, "item_stale")
		f.assertCount(t, 0, `SELECT count(*) FROM operations WHERE idempotency_key=$1`, key)
	})

	key := uuid.New()
	first := post(in, key)
	if first.Code != http.StatusOK {
		t.Fatalf("确认不对应返回 %d：%s", first.Code, first.Body)
	}
	var receipt struct {
		OperationID string `json:"operation_id"`
	}
	requireCurationOK(t, json.Unmarshal(first.Body.Bytes(), &receipt))
	if !uuid.Valid(receipt.OperationID) {
		t.Fatalf("确认不对应缺少有效收据：%s", first.Body)
	}
	// 用旧版的三字段请求重建已落库的指纹，验证新增摘要字段后仍可重放。
	legacyInput := struct {
		Source     string `json:"source"`
		SnapshotID string `json:"snapshot_id"`
		Reason     string `json:"reason"`
	}{in.Source, in.SnapshotID, in.Reason}
	legacyFingerprint := operations.Fingerprint([]any{operations.TypeMatchDismissal, f.a, legacyInput})
	mustExec(t, app, `UPDATE operations SET fingerprint=$2 WHERE id=$1`, receipt.OperationID, legacyFingerprint)
	checkReplay := func() {
		t.Helper()
		replay := post(in, key)
		if replay.Code != http.StatusOK || !bytes.Equal(first.Body.Bytes(), replay.Body.Bytes()) {
			t.Fatalf("同键应返回原收据 %s，实际 %d：%s", first.Body, replay.Code, replay.Body)
		}
	}
	checkReplay()
	requireAPIError(t, post(in, uuid.New()), http.StatusConflict, "conflict")
	checkProgress(checkList("", 0, 1, ""))
	checkList("open", 0, 1, "")
	checkList("dismissed", 0, 1, receipt.OperationID)

	f.undo(t, receipt.OperationID)
	checkReplay()
	checkProgress(checkList("open", 1, 0, ""))
	checkList("dismissed", 1, 0, "")
	if got := matchResultDismissal(); string(got) != "null" {
		t.Fatalf("撤销后 dismissal 应为显式 null，得到 %s", got)
	}

	t.Run("文件摘要过期", func(t *testing.T) {
		mustExec(t, app, `UPDATE tracks SET source_size=coalesce(source_size,0)+1
 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.a)
		key := uuid.New()
		requireAPIError(t, post(in, key), http.StatusConflict, "item_stale")
		f.assertCount(t, 0, `SELECT count(*) FROM operations WHERE idempotency_key=$1`, key)
	})
	checkList("open", 1, 0, "")
}

func TestPostgreSQLCurationUnidentifiedConflict(t *testing.T) {
	f, matcher, choice, _ := selectionFixture(t)
	app := f.application
	track, _ := externalTrack(t, app, f.a)
	mustExec(t, app, `DELETE FROM track_identifiers WHERE track_id=$1 AND kind='mb_release'`, track)
	path := curationBase + "/releases/" + f.a
	readResult := func() *httptest.ResponseRecorder {
		t.Helper()
		return app.request(t, http.MethodGet, path+"/match-results", nil, &f.admin, nil)
	}
	before := readResult()
	result := assertMatchCandidateProjection(t, app, f.a, "results", before, 1)
	var candidates []program.Candidate
	requireCurationOK(t, json.Unmarshal(result.Candidates, &candidates))
	if result.Status != "conflict" || result.SnapshotID != choice.SnapshotID || candidates[0].ExternalID != choice.ExternalID {
		t.Fatalf("详情应保留原结论、快照和候选：%s", before.Body)
	}

	checkList := func(state string, open, dismissed int, wantIDs ...string) {
		t.Helper()
		var got struct {
			Items []struct {
				ReleaseID  string `json:"release_id"`
				SnapshotID string `json:"snapshot_id"`
			}
			Pagination struct{ Total int }
			Summary    struct{ Total, Dismissed int }
		}
		getJSON(t, app, &f.admin, curationBase+"/conflicts?state="+state, &got)
		ids := make([]string, 0, len(got.Items))
		for _, item := range got.Items {
			ids = append(ids, item.ReleaseID)
			if item.SnapshotID != choice.SnapshotID {
				t.Fatalf("列表改写了原快照：%+v", item)
			}
		}
		if got.Items == nil || !slices.Equal(ids, wantIDs) || got.Pagination.Total != len(wantIDs) ||
			got.Summary.Total != open || got.Summary.Dismissed != dismissed {
			t.Fatalf("%s 列表 = %+v，期望发行 %v、未处理 %d、已忽略 %d", state, got, wantIDs, open, dismissed)
		}
	}
	changes := map[string]any{"barcode": setChange("123456789012")}
	checkList("open", 1, 0, f.a)
	var progress curation.Progress
	for _, kind := range []string{"release_match", "recording_match"} {
		requireCurationOK(t, curation.UpsertPendingItem(t.Context(), app.database, curation.PendingItem{
			TargetID: f.a, Kind: kind, RuleVersion: program.MatchRuleVersion - 1, InputDigest: "historical-match",
			Evidence: json.RawMessage(`{}`),
		}))
	}
	getJSON(t, app, &f.admin, curationBase+"/progress", &progress)
	if progress.Releases.Conflict != 1 || progress.Releases.Unmatched != 0 || progress.Pending.WaitingModel != 2 {
		t.Fatalf("无版本标识的冲突及其历史待办计数错误：%+v %+v", progress.Releases, progress.Pending)
	}
	var unmatched unmatchedTestPage
	getJSON(t, app, &f.admin, unmatchedPath, &unmatched)
	if unmatched.Items == nil || len(unmatched.Items) != 0 || unmatched.Summary.Total != 0 {
		t.Fatalf("冲突混入未匹配列表：%+v", unmatched)
	}
	mustExec(t, app, `UPDATE curation_pending_items SET status='shelved',shelved_reason='unhandled' WHERE target_id=$1`, f.a)
	var shelved struct {
		Items []struct {
			ReleaseID string `json:"release_id"`
		}
		Pagination struct{ Total int }
	}
	getJSON(t, app, &f.admin, curationBase+"/shelved", &shelved)
	if len(shelved.Items) != 2 || shelved.Pagination.Total != 2 ||
		shelved.Items[0].ReleaseID != f.a || shelved.Items[1].ReleaseID != f.a {
		t.Fatalf("搁置列表应保留两类历史识别项：%+v", shelved)
	}
	correction, revision := f.correct(t, f.a, 1, changes)
	checkList("open", 1, 0, f.a)
	if after := readResult(); after.Code != http.StatusOK || !bytes.Equal(before.Body.Bytes(), after.Body.Bytes()) {
		t.Fatalf("补条码改变了详情：%d %s", after.Code, after.Body)
	}
	f.undo(t, correction)
	checkList("open", 1, 0, f.a)
	if after := readResult(); after.Code != http.StatusOK || !bytes.Equal(before.Body.Bytes(), after.Body.Bytes()) {
		t.Fatalf("撤销条码改变了详情：%d %s", after.Code, after.Body)
	}

	in := curation.MatchDismissal{Source: choice.Source, SnapshotID: choice.SnapshotID, Reason: "合成候选无法确认"}
	response := app.request(t, http.MethodPost, path+"/match-dismissal", in, &f.admin, idempotencyHeader(uuid.New()))
	if response.Code != http.StatusOK {
		t.Fatalf("无标识冲突的人工忽略返回 HTTP %d：%s", response.Code, response.Body)
	}
	var receipt struct {
		OperationID string `json:"operation_id"`
	}
	requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &receipt))
	checkList("dismissed", 0, 1, f.a)
	correction, _ = f.correct(t, f.a, revision+1, changes)
	checkList("open", 0, 1)
	checkList("dismissed", 0, 1, f.a)

	f.undo(t, correction)
	f.undo(t, receipt.OperationID)
	checkList("open", 1, 0, f.a)
	selected, err := matcher.SelectMatch(t.Context(), f.a, f.admin.id, uuid.New(), choice)
	requireCurationOK(t, err)
	if selected.Status != "matched" || selected.Selection == nil || selected.Selection.ExternalID != choice.ExternalID {
		t.Fatalf("无标识冲突的人工选择未建立对应：%+v", selected)
	}
	f.assertCount(t, 1, `SELECT count(*) FROM external_links WHERE object_type='release'
 AND object_id=$1 AND source='musicbrainz' AND external_id=$2`, f.a, choice.ExternalID)
}

// other 是另一张有冲突结论的发行，用来录整张发行的确认不匹配。
func recordMatchDismissalSamples(t *testing.T, samples *apiSampleRecorder, f *programFixture, choice curation.MatchChoice, other string) {
	t.Helper()
	app := f.application
	mustExec(t, app, `UPDATE users SET username='合成管理员' WHERE id=$1`, f.admin.id)
	const conflicts = curationBase + "/conflicts"
	const path = "/match-dismissal"
	post := func(in curation.MatchDismissal) *httptest.ResponseRecorder {
		t.Helper()
		return app.request(t, http.MethodPost, curationBase+"/releases/"+f.a+path, in, &f.admin,
			map[string]string{"Idempotency-Key": uuid.New(), "X-Request-ID": sampleRequestID})
	}
	in := curation.MatchDismissal{Source: choice.Source, SnapshotID: choice.SnapshotID, Reason: "候选的信息不足以确认对应"}
	invalid := in
	invalid.Reason = ""
	response := post(invalid)
	requireAPIError(t, response, http.StatusBadRequest, "invalid_input")
	samples.record("errors/curation-match-dismissal-invalid", response, http.StatusBadRequest)
	stale := in
	stale.SnapshotID = uuid.New()
	response = post(stale)
	requireAPIError(t, response, http.StatusConflict, "item_stale")
	samples.record("errors/curation-match-dismissal-stale", response, http.StatusConflict)
	response = app.request(t, http.MethodGet, conflicts+"?state=unknown", nil, &f.admin, map[string]string{"X-Request-ID": sampleRequestID})
	requireAPIError(t, response, http.StatusBadRequest, "invalid_input")
	samples.record("errors/curation-conflicts-invalid-state", response, http.StatusBadRequest)

	response = post(in)
	samples.record("curation/match-dismissal", response, http.StatusOK)
	var saved struct {
		OperationID string `json:"operation_id"`
	}
	requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &saved))
	samples.record("curation/conflicts-dismissed", app.request(t, http.MethodGet, conflicts+"?state=dismissed", nil, &f.admin, nil), http.StatusOK)
	samples.record("curation/match-results-dismissed", app.request(t, http.MethodGet, curationBase+"/releases/"+f.a+"/match-results", nil, &f.admin, nil), http.StatusOK)

	// 操作记录：针对一个来源与针对整张发行的确认不匹配，以及两条撤销；这段之间不写其他操作，最新的几条就是它们。
	whole := app.request(t, http.MethodPost, curationBase+"/releases/"+other+path, map[string]string{"scope": "release", "reason": "合成发行在所有来源都没有对应"}, &f.admin, idempotencyHeader(uuid.New()))
	if whole.Code != http.StatusOK {
		t.Fatalf("整张发行确认不匹配：%d %s", whole.Code, whole.Body)
	}
	var release struct {
		OperationID string `json:"operation_id"`
	}
	requireCurationOK(t, json.Unmarshal(whole.Body.Bytes(), &release))
	operations := func(name string, size int) []map[string]any {
		t.Helper()
		response := app.request(t, http.MethodGet, fmt.Sprintf("/api/v1/operations?page_size=%d", size), nil, &f.admin, nil)
		samples.record(name, response, http.StatusOK)
		var page struct{ Items []map[string]any }
		requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &page))
		return page.Items
	}
	if items := operations("operations/match-dismissals", 2); len(items) != 2 || items[0]["id"] != release.OperationID || items[1]["id"] != saved.OperationID {
		t.Fatalf("操作列表应依次是整张发行与单个来源的确认不匹配：%v", items)
	}
	f.undo(t, release.OperationID)
	f.undo(t, saved.OperationID)
	if items := operations("operations/match-dismissals-reverted", 4); len(items) != 4 || items[0]["type"] != "revert" || items[1]["type"] != "revert" ||
		items[2]["reverted_by"] == nil || items[3]["reverted_by"] == nil {
		t.Fatalf("撤销后的操作列表不符：%v", items)
	}
}

func recordConflictExternalMatchSamples(t *testing.T, samples *apiSampleRecorder) {
	t.Helper()
	sample := stewardMatchAlbum("合成同组双版本", 2)
	first := sample.External.Releases[0]
	second := first
	second.ID, second.Date = uuid.New(), "2020"
	second.Tracks = slices.Clone(first.Tracks)
	for i := range second.Tracks {
		second.Tracks[i].TrackID = uuid.New()
	}
	sample.External.Releases = append(sample.External.Releases, second)
	f := newStewardMatchFixture(t, []metricSample{sample}, nil)
	app := f.application
	samples.forbid(f.admin.token)
	entry := stewardMatchScan(t, app, sample)
	releaseID := entry.ids[0]
	path := curationBase + "/releases/" + releaseID + "/external-match"
	input := map[string]string{"entity": "release", "source": "musicbrainz", "external_id": first.ID}
	post := func(suffix string, key string) *httptest.ResponseRecorder {
		t.Helper()
		headers := map[string]string{"X-Request-ID": sampleRequestID}
		if key != "" {
			headers["Idempotency-Key"] = key
		}
		return app.request(t, http.MethodPost, path+suffix, input, &f.admin, headers)
	}
	evidence, err := f.writer.LoadCurationEvidence(t.Context(), []string{releaseID})
	requireCurationOK(t, err)
	e := evidence[releaseID]
	checkedAt := time.Date(2026, 1, 5, 8, 30, 0, 0, time.UTC)
	due := checkedAt.Add(90 * 24 * time.Hour)
	requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, curation.WorkState{
		Subject: "release", TargetID: releaseID, Status: "conflict", InputDigest: program.ReleaseDigest(e),
		FileDigest: e.FileDigest, RuleVersion: program.MatchRuleVersion, MatchRuleVersion: program.MatchRuleVersion, NextAttemptAt: &due,
	}))
	candidates, err := json.Marshal([]program.Candidate{
		{Source: "musicbrainz", Method: "search", Entity: "release", ExternalID: first.ID, ReleaseGroupID: first.Group, Title: first.Title, Date: first.Date, TrackCount: 2},
		{Source: "musicbrainz", Method: "search", Entity: "release", ExternalID: second.ID, ReleaseGroupID: second.Group, Title: second.Title, Date: second.Date, TrackCount: 2},
	})
	requireCurationOK(t, err)
	requireCurationOK(t, curation.SaveReleaseMatchResult(t.Context(), app.database, releaseID, curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "conflict", CheckedAt: &checkedAt, SnapshotID: uuid.New(),
		Reason: "ambiguous_editions", Conflicts: []string{"ambiguous_editions"}, Candidates: candidates,
	}))
	readSnapshot := func() string {
		t.Helper()
		return programString(t, app, `SELECT to_jsonb(m)::text FROM curation_release_match_results m
 WHERE release_id=$1 AND source='musicbrainz'`, releaseID)
	}
	before := readSnapshot()

	previewResponse := post("/preview", "")
	samples.record("curation/external-match-preview", previewResponse, http.StatusOK)
	var preview curation.ExternalMatchPreview
	requireCurationOK(t, json.Unmarshal(previewResponse.Body.Bytes(), &preview))
	if preview.Level != "release" || preview.MatchedMBID != first.ID {
		t.Fatalf("同组有两个版本时应预览所选发行 %s，实际 %+v", first.ID, preview)
	}
	if got := readSnapshot(); got != before {
		t.Fatalf("预览改变了冲突快照：%s → %s", before, got)
	}

	response := post("", uuid.New())
	samples.record("curation/external-match", response, http.StatusOK)
	var result curation.ExternalMatchResult
	requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &result))
	if result.Level != preview.Level || result.MatchedMBID != preview.MatchedMBID || !uuid.Valid(result.OperationID) {
		t.Fatalf("执行应与所选发行的预览一致并返回操作编号，预览 %+v，实际 %+v", preview, result)
	}
	requireSelectedPrefixLinks(t, app, entry, first, result.OperationID)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_release_match_results
 WHERE release_id=$1 AND source='musicbrainz' AND status='matched'`, releaseID)
	// 已经有对应的发行不能再粘贴编号。
	stalePreview := post("/preview", "")
	requireAPIError(t, stalePreview, http.StatusConflict, "item_stale")
	samples.record("errors/curation-external-match-preview-stale", stalePreview, http.StatusConflict)
	staleApply := post("", uuid.New())
	requireAPIError(t, staleApply, http.StatusConflict, "item_stale")
	samples.record("errors/curation-external-match-stale", staleApply, http.StatusConflict)

	f.undo(t, result.OperationID)
	if got := readSnapshot(); got != before {
		t.Fatalf("撤销应恢复原冲突快照及两个候选，期望 %s，实际 %s", before, got)
	}
	b3RequireCount(t, app, 0, `SELECT count(*) FROM external_links WHERE operation_id=$1`, result.OperationID)
	var open struct {
		Items []struct {
			ReleaseID string `json:"release_id"`
		}
	}
	getJSON(t, app, &f.admin, curationBase+"/conflicts?state=open", &open)
	if len(open.Items) != 1 || open.Items[0].ReleaseID != releaseID {
		t.Fatalf("撤销后无本地版本标识的发行应回到未处理列表，实际 %+v", open.Items)
	}
}
