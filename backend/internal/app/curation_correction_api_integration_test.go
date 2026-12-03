package app

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const correctionAPI = curationBase + "/corrections"

func correctionProgress(t *testing.T, f *curationFixture) curation.CorrectionProgress {
	t.Helper()
	var progress curation.Progress
	getJSON(t, f.application, &f.admin, curationBase+"/progress", &progress)
	return progress.Correction
}

func correctionPost(t *testing.T, f *curationFixture, endpoint, key string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return f.application.request(t, http.MethodPost, endpoint, body, &f.admin, map[string]string{
		"Idempotency-Key": key, "X-Request-ID": sampleRequestID,
	})
}

func correctionOK(t *testing.T, r *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if r.Code != http.StatusOK {
		t.Fatalf("HTTP %d：%s", r.Code, r.Body)
	}
	return decodeJSONMap(t, r)
}

func seedCorrectionGateHistory(t *testing.T, f *curationFixture, release string, n, rejected int) {
	t.Helper()
	mustExec(t, f.application, `INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,result,finished_at)
		VALUES('gate-history',ARRAY[$1::uuid],'synthetic-history','done',
		(SELECT jsonb_agg(jsonb_build_object('accepted',i>$3)) FROM generate_series(1,$2) i),now())
		ON CONFLICT(directory_key) DO UPDATE SET result=excluded.result,finished_at=excluded.finished_at`, release, n, rejected)
}

func TestPostgreSQLCorrectionRejectionGate(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	_, err := f.writer.SyncModelConfig(t.Context(), "config-old", "model-old")
	requireCurationOK(t, err)
	release, _ := seedCorrectionRelease(t, f.application, f.rootID, "闸门目录", "闸门扫描")
	for _, tc := range []struct {
		fields, rejected int
		paused           bool
	}{
		{99, 26, false},
		{100, 25, false},
		{100, 26, true},
	} {
		projectCorrections(t, f.application, release)
		mustExec(t, f.application, `UPDATE curation_correction_scopes SET status='waiting' WHERE directory_key<>'gate-history'`)
		seedCorrectionGateHistory(t, f, f.b, tc.fields, tc.rejected)
		run, item := claimCorrection(t, f.writer)
		completeCorrection(t, f, run, f.batch(t, "model"), item)
		got := correctionProgress(t, f)
		if got.RejectionRate == nil || *got.RejectionRate != float64(tc.rejected)/float64(tc.fields) ||
			(got.PauseReason != nil) != tc.paused || (got.ReasonDetail != nil) != tc.paused {
			t.Fatalf("%d 个字段中拒绝 %d 个，期望暂停 %t，实际 %+v", tc.fields, tc.rejected, tc.paused, got)
		}
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_model_state WHERE correction_pause='correction_rejections'`)
	_, err = f.writer.SyncModelConfig(t.Context(), "config-new", "model-new")
	requireCurationOK(t, err)
	if got := correctionProgress(t, f); got.PauseReason != nil || got.RejectionRate != nil {
		t.Fatalf("更换模型后应开始新的统计窗口，实际 %+v", got)
	}
	b3RequireCount(t, f.application, 2, `SELECT count(*) FROM curation_correction_scopes WHERE status='done'`)
	mustExec(t, f.application, `UPDATE curation_correction_scopes SET status='waiting' WHERE directory_key<>'gate-history'`)
	seedCorrectionGateHistory(t, f, f.b, 100, 26)
	run, item := claimCorrection(t, f.writer)
	completeCorrection(t, f, run, f.batch(t, "model"), item)
	if got := correctionProgress(t, f); got.PauseReason == nil {
		t.Fatalf("新窗口应独立触发暂停，实际 %+v", got)
	}
	correctionOK(t, correctionPost(t, f, correctionAPI+"/retry", uuid.New(), nil))
	if got := correctionProgress(t, f); got.PauseReason != nil || got.RejectionRate != nil {
		t.Fatalf("手动重试后应开始新的统计窗口，实际 %+v", got)
	}
}

func TestPostgreSQLCorrectionManagement(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	a, _ := seedCorrectionRelease(t, f.application, f.rootID, "修正专辑", "扫描甲")
	b, _ := seedCorrectionRelease(t, f.application, f.rootID, "修正专辑", "扫描乙")
	projectCorrections(t, f.application, a, b)
	if got := correctionProgress(t, f); got.Waiting != 1 || got.InProgress != 0 {
		t.Fatalf("共享范围只计一个等待项：%+v", got)
	}
	run, item := claimCorrection(t, f.writer)
	if got := correctionProgress(t, f); got.Waiting != 0 || got.InProgress != 1 {
		t.Fatalf("领取后应计一个进行中的范围：%+v", got)
	}
	fields := []curation.FillField{correctionPathAlbum(item.Releases[0]), correctionPathAlbum(item.Releases[1])}
	batch := f.batch(t, "model")
	completeCorrection(t, f, run, batch, item, fields...)
	if got := correctionProgress(t, f); got.CorrectedReleases != 2 || got.WrittenFields != 2 || got.Waiting != 0 || got.InProgress != 0 || got.Shelved != 0 || got.RejectionRate == nil || *got.RejectionRate != 0 {
		t.Fatalf("两张发行的修正进度 %+v", got)
	}
	wantArtwork := seedCurationListArtwork(t, f.application, a)
	type correctionSummary struct{ Active, Inactive int }
	type correctionItem struct {
		ReleaseID string                  `json:"release_id"`
		Artwork   *catalog.ReleaseArtwork `json:"artwork"`
		Fields    []struct{ Active bool }
	}
	check := func(query string, summary correctionSummary, total int, active bool) []correctionItem {
		t.Helper()
		var list struct {
			Items      []correctionItem
			Pagination struct{ Total int }
			Summary    correctionSummary
		}
		getJSON(t, f.application, &f.admin, correctionAPI+query, &list)
		if list.Items == nil || len(list.Items) != min(total, 1) || list.Pagination.Total != total || list.Summary != summary {
			t.Fatalf("修正列表 %s 返回 %+v，期望总数 %d、统计 %+v", query, list, total, summary)
		}
		for _, row := range list.Items {
			if len(row.Fields) != 1 || row.Fields[0].Active != active {
				t.Fatalf("修正列表 %s 的发行 %s 字段为 %+v，期望一条且 active=%t", query, row.ReleaseID, row.Fields, active)
			}
			if row.ReleaseID == a && (row.Artwork == nil || *row.Artwork != wantArtwork) || row.ReleaseID == b && row.Artwork != nil {
				t.Fatalf("修正发行 %s 的封面错误：%+v", row.ReleaseID, row.Artwork)
			}
		}
		return list.Items
	}
	bothActive := correctionSummary{Active: 2}
	seen := map[string]bool{}
	for _, page := range []string{"1", "2"} {
		row := check("?page_size=1&page="+page, bothActive, 2, true)[0]
		seen[row.ReleaseID] = true
	}
	if !seen[a] || !seen[b] {
		t.Fatalf("默认生效列表分页得到 %v，期望发行 %s、%s", seen, a, b)
	}
	check("?state=inactive", bothActive, 0, false)
	requireAPIError(t, f.application.request(t, http.MethodGet, correctionAPI+"?state=unknown", nil, &f.admin, nil), http.StatusBadRequest, "invalid_input")
	key := uuid.New()
	single := map[string]string{"scope": "release", "release_id": a}
	for range 2 {
		resp := correctionOK(t, correctionPost(t, f, correctionAPI+"/revert", key, single))
		if resp["reverted"] != float64(1) || len(resp["skipped"].([]any)) != 0 {
			t.Fatalf("单发行撤销和重放应各返回同一结果：%v", resp)
		}
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM operations WHERE operation_type='model_correction_withdrawal'`)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND field='title'`, b)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND field='title'`, a)
	split := correctionSummary{Active: 1, Inactive: 1}
	if got := check("?state=active", split, 1, true)[0].ReleaseID; got != b {
		t.Fatalf("生效列表的发行是 %s，期望 %s", got, b)
	}
	if got := check("?state=inactive", split, 1, false)[0].ReleaseID; got != a {
		t.Fatalf("失效列表的发行是 %s，期望 %s", got, a)
	}
	all := map[string]string{"scope": "all"}
	requireAPIError(t, correctionPost(t, f, correctionAPI+"/revert", key, all), 409, "idempotency_conflict")
	requireAPIError(t, correctionPost(t, f, correctionAPI+"/revert", uuid.New(), map[string]string{"scope": "unknown"}), 400, "invalid_input")
	requireAPIError(t, correctionPost(t, f, curationBase+"/releases/"+uuid.New()+"/correction", uuid.New(), nil), 404, "not_found")
	resp := correctionOK(t, correctionPost(t, f, correctionAPI+"/revert", uuid.New(), all))
	if resp["reverted"] != float64(1) || len(resp["skipped"].([]any)) != 0 {
		t.Fatalf("全部撤销应撤销剩余发行：%v", resp)
	}
	refill := correctionOK(t, correctionPost(t, f, curationBase+"/releases/"+a+"/correction", uuid.New(), nil))
	if refill["count"] != float64(1) {
		t.Fatalf("手动重填应重排共享范围：%v", refill)
	}
	run, item = claimCorrection(t, f.writer)
	completeCorrection(t, f, run, batch, item, fields...)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id IN ($1,$2) AND field='title'`, a, b)
	b3RequireCount(t, f.application, 2, `SELECT count(*) FROM curation_correction_values WHERE withdrawn_by IS NOT NULL`)

	mustExec(t, f.application, `UPDATE curation_correction_scopes SET status='shelved',attempts=3,last_error='missing_row'`)
	if got := correctionProgress(t, f); got.Shelved != 1 {
		t.Fatalf("搁置进度 %+v", got)
	}
	key = uuid.New()
	for range 2 {
		if got := correctionOK(t, correctionPost(t, f, correctionAPI+"/retry", key, nil)); got["count"] != float64(1) {
			t.Fatalf("重试和重放应各返回已重新排队的范围数：%v", got)
		}
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE status='waiting' AND attempts=0 AND last_error IS NULL`)
}

func TestPostgreSQLCorrectionInactiveReasons(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	batch := f.batch(t, "model")
	writeAlbum := func(release string, medium bool) curation.FillItem {
		t.Helper()
		projectCorrections(t, app, release)
		run, item := claimCorrection(t, f.writer)
		input := item.Releases[0]
		fields := []curation.FillField{correctionPathAlbum(input)}
		if medium {
			segment := 0
			fields = append(fields, curation.FillField{Target: release, Field: "medium", Value: "WEB",
				Source: curation.FillCitation{File: input.Files[0].ID, Segment: &segment, Quote: "[WEB]"}})
		}
		completeCorrection(t, f, run, batch, item, fields...)
		return item
	}
	manual, track := seedCorrectionRelease(t, app, f.rootID, "人工覆盖 [WEB]", "扫描甲")
	manualScope := writeAlbum(manual, true)
	reverted, _ := seedCorrectionRelease(t, app, f.rootID, "待撤销目录", "扫描乙")
	writeAlbum(reverted, false)
	superseded, _ := seedCorrectionRelease(t, app, f.rootID, "重做目录", "扫描丙")
	previous := writeAlbum(superseded, false)
	basis := seedLayerEdition(t, f, "旧扫描版本")
	writeScopedEdition(t, f, basis)
	// 重现升级前只写过目录归组名的一轮修正。
	legacy, _ := seedCorrectionRelease(t, app, f.rootID, "旧版目录", "扫描丁")
	writeAlbum(legacy, false)
	mustExec(t, app, `UPDATE curation_correction_values SET field='group',display_field=NULL WHERE release_id=$1`, legacy)
	refreshFixtureLayers(t, app, legacy)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1 AND curation_correction_revertible(operation_id)`, legacy)

	type reasonsByField map[string]string
	type summary struct{ Active, Inactive int }
	checkPage := func(state string, wantSummary summary, want map[string]reasonsByField) {
		t.Helper()
		var page struct {
			Items []struct {
				ReleaseID string `json:"release_id"`
				Fields    []struct {
					Field          string
					Active         json.RawMessage
					InactiveReason json.RawMessage `json:"inactive_reason"`
				}
			}
			Pagination struct{ Total int }
			Summary    summary
		}
		getJSON(t, app, &f.admin, correctionAPI+"?state="+state, &page)
		if page.Summary != wantSummary || page.Pagination.Total != len(want) || len(page.Items) != len(want) {
			t.Fatalf("%s 列表统计 %+v、总数 %d、返回 %d 张，期望统计 %+v、总数和返回数均为 %d",
				state, page.Summary, page.Pagination.Total, len(page.Items), wantSummary, len(want))
		}
		remaining := maps.Clone(want)
		for _, release := range page.Items {
			fields, ok := remaining[release.ReleaseID]
			if !ok || len(release.Fields) != len(fields) {
				t.Fatalf("%s 列表发行 %s 的字段为 %+v，期望 %+v", state, release.ReleaseID, release.Fields, fields)
			}
			delete(remaining, release.ReleaseID)
			fields = maps.Clone(fields)
			for _, field := range release.Fields {
				reason, ok := fields[field.Field]
				wantActive := reason == ""
				wantReason := "null"
				if !wantActive {
					wantReason = strconv.Quote(reason)
				}
				if !ok || string(field.Active) != strconv.FormatBool(wantActive) || string(field.InactiveReason) != wantReason {
					t.Errorf("%s 列表发行 %s 字段 %s 的 active=%q、inactive_reason=%q，期望 active=%t、inactive_reason=%s",
						state, release.ReleaseID, field.Field, field.Active, field.InactiveReason, wantActive, wantReason)
				}
				delete(fields, field.Field)
			}
		}
	}
	initialCounts := summary{Active: 4, Inactive: 1}
	activeFields := map[string]reasonsByField{
		manual: {"album": "", "medium": ""}, reverted: {"album": ""}, superseded: {"album": ""}, basis: {"edition": ""},
	}
	checkPage("active", initialCounts, activeFields)
	f.correct(t, manual, 1, map[string]any{"title": setChange("人工修正专辑")})
	activeFields[manual]["album"] = "manual"
	checkPage("active", initialCounts, activeFields)
	checkPage("inactive", initialCounts, map[string]reasonsByField{legacy: {"group": "basis_invalid"}})

	result := correctionOK(t, correctionPost(t, f, correctionAPI+"/revert", uuid.New(),
		map[string]string{"scope": "release", "release_id": reverted}))
	if result["reverted"] != float64(1) {
		t.Fatalf("应撤销一张发行的修正，实际 %v", result)
	}
	var detail catalog.ReleaseDetail
	getJSON(t, app, &f.admin, "/api/v1/releases/"+reverted, &detail)
	f.correct(t, reverted, int(detail.Revision), map[string]any{"title": setChange("撤销后人工修正")})

	run, current := claimCorrectionAgain(t, f, superseded, previous)
	completeCorrection(t, f, run, batch, current)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1
		AND source_digest=$2 AND operation_id IS NULL AND status='done'`, previous.ID, previous.Digest)

	mustExec(t, app, `UPDATE releases SET edition='新扫描版本' WHERE id=$1`, basis)
	refreshFixtureLayers(t, app, basis)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_values v JOIN curation_correction_scopes s
		ON (s.directory_key,s.source_digest,s.operation_id)=(v.directory_key,v.source_digest,v.operation_id)
		WHERE v.release_id=$1 AND v.release_id=ANY(s.release_ids) AND v.field='edition'`, basis)

	mustExec(t, app, `UPDATE tracks SET relative_path='人工覆盖 [WEB]/改名文件.flac' WHERE id=$1`, track)
	projectCorrections(t, app, manual)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1
		AND source_digest<>$2`, manualScope.ID, manualScope.Digest)

	allInactive := summary{Inactive: 5}
	checkPage("active", allInactive, nil)
	checkPage("inactive", allInactive, map[string]reasonsByField{
		manual: {"album": "manual", "medium": "local_changed"}, reverted: {"album": "reverted"},
		superseded: {"album": "superseded"}, basis: {"edition": "basis_invalid"}, legacy: {"group": "basis_invalid"},
	})
}

func TestPostgreSQLCorrectionDirectoryEvidenceRoundTrip(t *testing.T) {
	f := newSchedulerFixture(t)
	const directory = "合成曲库/夜航 [WEB]"
	a, _ := seedCorrectionRelease(t, f.application, f.rootID, directory, "扫描甲")
	b, _ := seedCorrectionRelease(t, f.application, f.rootID, directory, "扫描乙")
	projectCorrections(t, f.application, a, b)
	correctionSchedulerModel(t, f, "mock-model")
	f.enable(t)
	request := f.nextModel(t, "mock-model", false)
	item := correctionRequestItems(t, request, 1)[0]
	if len(item.Releases) != 2 || len(item.Directories) != 1 || item.Directories[0].Path != directory {
		t.Fatalf("期望两张发行共用一份目录出处：%+v", item)
	}
	var album, legacy curation.FillRelease
	for _, release := range item.Releases {
		switch release.Scan["album"] {
		case "扫描甲":
			album = release
		case "扫描乙":
			legacy = release
		}
	}
	if album.ID == "" || len(legacy.Files) != 1 {
		t.Fatalf("请求缺少两张合成发行：%+v", item.Releases)
	}
	segment := 1
	dirID := item.Directories[0].ID
	dirSource := curation.FillCitation{Directory: dirID, Segment: &segment, Quote: "夜航 [WEB]"}
	request.answerItems(t, map[string]any{"item_id": item.ID, "digest": item.Digest, "status": fillTestStatus(item, album.ID+".album", legacy.ID+".medium"), "fields": []curation.FillField{
		{Target: album.ID, Field: "album", Value: "夜航 [WEB]", Source: dirSource},
		{Target: legacy.ID, Field: "medium", Value: "WEB", Source: curation.FillCitation{File: legacy.Files[0].ID, Segment: &segment, Quote: "[WEB]"}},
	}})
	schedulerWait(t, "两张发行的目录修正完成", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='done'`) == 1
	})
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes
		WHERE status='done' AND cardinality(release_ids)=2 AND jsonb_array_length(result)=2
		  AND result @> jsonb_build_array(
		    jsonb_build_object('field','album','target',$1::text,'accepted',true,'source',jsonb_build_object('directory_id',$2::text,'segment',1,'quote','夜航 [WEB]')),
		    '{"field":"medium","accepted":true}'::jsonb)`, a, directory)
	b3RequireCount(t, f.application, 2, `SELECT count(*) FROM curation_correction_values`)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title='夜航 [WEB]'`, a)

	replacement := autoRequest(a, "musicbrainz", f.batch(t, "program"), map[string]any{"title": "外部夜航"})

	external, err := f.writer.Apply(t.Context(), replacement)
	requireCurationOK(t, err)
	if len(external.Written) != 1 || len(external.Skipped) != 0 {
		t.Fatalf("外部值应独立保存：%+v", external)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title='夜航 [WEB]'`, a)

	var page struct {
		Items []struct {
			ReleaseID string `json:"release_id"`
			Fields    []struct {
				Field, After string
				Active       bool
				Sources      []map[string]any
			}
		}
	}
	getJSON(t, f.application, &f.admin, correctionAPI+"?page=1&page_size=10", &page)
	directorySource := map[string]any{"directory": directory, "segment": float64(1), "quote": "夜航 [WEB]"}
	legacyID := programString(t, f.application, `SELECT sources->0->>'file_id' FROM curation_correction_values WHERE release_id=$1 AND field='medium'`, b)
	if legacyID == "" || legacyID == legacy.Files[0].ID {
		t.Fatalf("旧文件出处应持久化真实文件编号，得到 %q", legacyID)
	}
	fileSource := map[string]any{"file_id": legacyID, "path": directory + "/扫描乙.flac", "segment": float64(1), "quote": "[WEB]"}
	type fieldKey struct{ release, field string }
	want := map[fieldKey]struct {
		value  string
		active bool
		source map[string]any
	}{
		{a, "album"}:  {"夜航 [WEB]", true, directorySource},
		{b, "medium"}: {"web", true, fileSource},
	}
	if len(page.Items) != 2 {
		t.Fatalf("修正列表应返回两张发行：%+v", page)
	}
	for _, release := range page.Items {
		for _, field := range release.Fields {
			key := fieldKey{release.ReleaseID, field.Field}
			expected, ok := want[key]
			if !ok || field.After != expected.value || field.Active != expected.active ||
				len(field.Sources) != 1 || !maps.Equal(field.Sources[0], expected.source) {
				t.Errorf("发行字段 %+v：实际 %+v，期望 %+v", key, field, expected)
			}
			delete(want, key)
		}
	}
	if len(want) != 0 {
		t.Errorf("修正列表缺字段：%+v", want)
	}
	f.undo(t, external.OperationID)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title='夜航 [WEB]'`, a)
}

func recordModelCorrectionSamples(t *testing.T, samples *apiSampleRecorder) {
	t.Helper()
	f := newCurationFixture(t)
	f.enable(t)
	get := func(name, endpoint string) {
		t.Helper()
		samples.record("curation/"+name, f.application.request(t, http.MethodGet, endpoint, nil, &f.admin, map[string]string{"X-Request-ID": sampleRequestID}), http.StatusOK)
	}
	post := func(name, endpoint, key string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		response := correctionPost(t, f, endpoint, key, body)
		samples.record("curation/"+name, response, status)
		return response
	}
	a, _ := seedCorrectionRelease(t, f.application, f.rootID, "合成修正 [WEB]", "合成扫描")
	projectCorrections(t, f.application, a)
	run, item := claimCorrection(t, f.writer)
	r := item.Releases[0]
	dir := 0
	file := r.Files[0].ID
	completeCorrection(t, f, run, f.batch(t, "model"), item,
		curation.FillField{Target: a, Field: "album", Value: "合成修正 [WEB]", Source: curation.FillCitation{Directory: "合成修正 [WEB]", Segment: &dir, Quote: "合成修正 [WEB]"}},
		curation.FillField{Target: a, Field: "medium", Value: "WEB", Source: curation.FillCitation{File: file, Segment: &dir, Quote: "[WEB]"}},
	)
	get("progress-correction", curationBase+"/progress")
	remote := autoRequest(a, "musicbrainz", f.batch(t, "program"), map[string]any{"title": "外部合成专辑"})

	external, err := f.writer.Apply(t.Context(), remote)
	requireCurationOK(t, err)
	if len(external.Written) != 1 {
		t.Fatalf("样本需要同时保存外部值与路径修正：%+v", external)
	}
	f.correct(t, a, 1, map[string]any{"title": setChange("人工核对的合成专辑")})
	seedCurationListArtwork(t, f.application, a)
	get("corrections-page", correctionAPI+"?page=1&page_size=1")
	all := map[string]string{"scope": "all"}
	key := uuid.New()
	single := map[string]string{"scope": "release", "release_id": a}
	reverted := post("corrections-revert", correctionAPI+"/revert", key, single, 200)
	if decodeJSONMap(t, reverted)["reverted"] != float64(1) {
		t.Fatalf("样本需要成功撤销：%s", reverted.Body)
	}
	skipped := post("corrections-revert-skipped", correctionAPI+"/revert", uuid.New(), all, 200)
	result := decodeJSONMap(t, skipped)
	if result["reverted"] != float64(0) || len(result["skipped"].([]any)) != 0 {
		t.Fatalf("已撤销的范围应返回空结果：%s", skipped.Body)
	}
	f.undo(t, external.OperationID)
	conflict := post("corrections-error-idempotency-conflict", correctionAPI+"/revert", key, all, 409)
	requireAPIError(t, conflict, 409, "idempotency_conflict")
	invalid := post("corrections-error-invalid-input", correctionAPI+"/revert", uuid.New(), map[string]string{"scope": "unknown"}, 400)
	requireAPIError(t, invalid, 400, "invalid_input")
	missing := post("corrections-error-not-found", curationBase+"/releases/"+uuid.New()+"/correction", uuid.New(), nil, 404)
	requireAPIError(t, missing, 404, "not_found")

	refill := post("corrections-refill", curationBase+"/releases/"+a+"/correction", uuid.New(), nil, 200)
	if decodeJSONMap(t, refill)["count"] != float64(1) {
		t.Fatalf("样本需要重排一个范围：%s", refill.Body)
	}
	seedCorrectionGateHistory(t, f, f.b, 100, 30)
	run, item = claimCorrection(t, f.writer)
	completeCorrection(t, f, run, f.batch(t, "model"), item)
	if got := correctionProgress(t, f); got.PauseReason == nil || *got.PauseReason != "correction_rejections" {
		t.Fatalf("样本需要拒绝暂停：%+v", got)
	}
	get("progress-correction-paused", curationBase+"/progress")
	mustExec(t, f.application, `UPDATE curation_correction_scopes SET status='shelved', attempts=3,last_error='missing_row' WHERE directory_key=$1`, item.ID)
	mustExec(t, f.application, `UPDATE curation_model_state SET correction_pause=NULL,correction_since=now() WHERE id`)
	get("progress-correction-shelved", curationBase+"/progress")
	retry := post("corrections-retry", correctionAPI+"/retry", uuid.New(), nil, 200)
	if decodeJSONMap(t, retry)["count"] != float64(1) {
		t.Fatalf("样本需要重试一个搁置范围：%s", retry.Body)
	}
}

func TestPostgreSQLCorrectionOperationAPISamples(t *testing.T) {
	f := newCurationFixture(t)
	samples := newAPISampleRecorder(t, f.application)
	samples.scope = "model-correction-operations"
	mustExec(t, f.application, `UPDATE users SET username='correction-curator' WHERE id=$1`, f.admin.id)
	f.enable(t)
	a, _ := seedCorrectionRelease(t, f.application, f.rootID, "操作样本修正专辑", "合成甲")
	b, _ := seedCorrectionRelease(t, f.application, f.rootID, "操作样本修正专辑", "合成乙")
	projectCorrections(t, f.application, a, b)
	run, item := claimCorrection(t, f.writer)
	completeCorrection(t, f, run, f.batch(t, "model"), item, correctionPathAlbum(item.Releases[0]), correctionPathAlbum(item.Releases[1]))
	owner := programString(t, f.application, `SELECT operation_id FROM curation_correction_scopes WHERE directory_key=$1`, item.ID)
	record := func(name string) map[string]map[string]any {
		t.Helper()
		response := f.application.request(t, http.MethodGet, "/api/v1/operations?release_id="+a, nil, &f.admin, map[string]string{"X-Request-ID": sampleRequestID})
		samples.record("operations/"+name, response, http.StatusOK, owner)
		byKind := map[string]map[string]any{}
		for _, entry := range decodeJSONMap(t, response)["items"].([]any) {
			op := entry.(map[string]any)
			byKind[op["type"].(string)] = op
		}
		return byKind
	}
	checkCorrection := func(ops map[string]map[string]any, count float64) {
		t.Helper()
		correction := ops["model_correction"]
		changes, ok := correction["changes"].(map[string]any)
		if !ok || changes["kind"] != "model_correction" || changes["fields"] != count ||
			correction["revertible"] != true || correction["reverted_by"] != nil {
			t.Fatalf("修正操作应保留可撤销的剩余字段：%+v", correction)
		}
	}
	checkCorrection(record("model-correction"), 2)
	result := correctionOK(t, correctionPost(t, f, correctionAPI+"/revert", uuid.New(), map[string]string{"scope": "release", "release_id": a}))
	if result["reverted"] != float64(1) {
		t.Fatalf("样本需按发行部分撤销：%+v", result)
	}
	ops := record("model-correction-withdrawal")
	checkCorrection(ops, 1)
	withdrawal := ops["model_correction_withdrawal"]
	changes, ok := withdrawal["changes"].(map[string]any)
	if !ok || changes["kind"] != "model_correction_withdrawal" ||
		withdrawal["revertible"] != false || withdrawal["reverted_by"] != nil {
		t.Fatalf("部分撤销操作状态错误：%+v", withdrawal)
	}
	recordModelCorrectionSamples(t, samples)
	samples.finish()
}
