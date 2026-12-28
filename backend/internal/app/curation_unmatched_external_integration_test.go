package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func TestPostgreSQLCurationUnmatchedExternalMatch(t *testing.T) {
	for _, origin := range []string{"web", "chat"} {
		t.Run(origin, func(t *testing.T) {
			sample := stewardMatchAlbum("合成待点名发行", 2)
			f := newStewardMatchFixture(t, []metricSample{sample}, nil)
			app := f.application
			in := f.input(t, sample)
			checked := time.Date(2026, 1, 6, 10, 0, 0, 0, time.UTC)
			due := checked.Add(90 * 24 * time.Hour)
			seed := func() string {
				t.Helper()
				return seedMatchListResult(t, app, in.ReleaseID, curation.ReleaseMatchResult{
					Source: "musicbrainz", Status: "unmatched", CheckedAt: &checked, Reason: "合成未找到候选",
				}, curation.WorkState{
					RuleVersion: program.MatchRuleVersion, MatchRuleVersion: program.MatchRuleVersion, Status: "unmatched",
					Generation: 7, InputDigest: "unmatched-input", NextAttemptAt: &due,
					Result: json.RawMessage(`{"method":"isrc_spread","mode":"album","fingerprint":"unavailable"}`),
				})
			}
			digest := seed()
			path := curationBase + "/releases/" + in.ReleaseID
			post := func(suffix, externalID string) *httptest.ResponseRecorder {
				t.Helper()
				input := map[string]string{"entity": in.Entity, "source": "musicbrainz", "external_id": externalID}
				return app.request(t, http.MethodPost, path+"/external-match"+suffix, input, &f.admin, idempotencyHeader(uuid.New()))
			}
			checkWebRejection := func() {
				t.Helper()
				for _, suffix := range []string{"/preview", ""} {
					requireAPIError(t, post(suffix, in.MBID), http.StatusConflict, "item_stale")
				}
			}
			if origin == "web" {
				dismissal := app.request(t, http.MethodPost, path+"/match-dismissal", map[string]string{
					"source": "musicbrainz", "file_digest": digest, "reason": "查不到对应的外部发行",
				}, &f.admin, idempotencyHeader(uuid.New()))
				operationID := unmatchedDismissalReceipt(t, dismissal)
				checkWebRejection()
				f.undo(t, operationID)
			}
			read := func(state string) unmatchedTestPage {
				t.Helper()
				var page unmatchedTestPage
				getJSON(t, app, &f.admin, unmatchedPath+"?state="+state, &page)
				return page
			}
			open := read("open")
			checkUnmatchedPage(t, open, 1, 20, 1, 1, 0, in.ReleaseID)
			matches := func() []curation.ReleaseMatchResult {
				t.Helper()
				rows, err := f.writer.ReleaseMatchResults(t.Context(), in.ReleaseID)
				requireCurationOK(t, err)
				return rows
			}
			beforeResult := matches()
			beforeWork := b3WorkState(t, app, "release", in.ReleaseID)

			var out curation.ExternalMatchResult
			if origin == "web" {
				for _, suffix := range []string{"", "/preview"} {
					for _, entity := range []string{"release-group", "recording"} {
						r := post(suffix, "https://musicbrainz.org/"+entity+"/"+in.MBID)
						requireAPIError(t, r, http.StatusBadRequest, "invalid_input")
					}
					old := map[string]string{"entity": "release", "mbid": in.MBID}
					r := app.request(t, http.MethodPost, path+"/external-match"+suffix, old, &f.admin, idempotencyHeader(uuid.New()))
					requireAPIError(t, r, http.StatusBadRequest, "invalid_json")
				}
				previewResponse := post("/preview", in.MBID)
				requireStewardAPIStatus(t, previewResponse, http.StatusOK)
				var preview curation.ExternalMatchPreview
				requireCurationOK(t, json.Unmarshal(previewResponse.Body.Bytes(), &preview))
				if preview.Level != "release" || preview.MatchedMBID != in.MBID {
					t.Fatalf("未匹配发行应能预览点名版本：%+v", preview)
				}
				if !reflect.DeepEqual(read("open"), open) {
					t.Fatal("预览改变了未匹配列表")
				}
				response := post("", "https://musicbrainz.org/release/"+in.MBID)
				requireStewardAPIStatus(t, response, http.StatusOK)
				requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &out))
			} else {
				model := newStewardAPIFixture(t, app, f.admin)
				conversation := model.conversation(t, "assistant")
				response := model.askTool(t, conversation, stewardMatchTool, map[string]any{
					"release_id": in.ReleaseID, "entity": in.Entity, "mbid": in.MBID,
				})
				event := stewardAPIEvent(t, response, func(event runtime.Event) bool { return event.Plan != nil })
				plan := *event.Plan
				if len(plan.Items) != 1 || plan.Items[0].Tool != stewardMatchTool || !plan.Items[0].Revertible {
					t.Fatalf("点名应生成一项可撤销的确认方案：%+v", plan)
				}
				requireStewardAPIStatus(t, model.confirm(t, conversation, plan, nil, nil), http.StatusOK)
				call := model.call(t, conversation, stewardMatchTool)
				stewardAPICallOutput(t, call)
				requireCurationOK(t, json.Unmarshal(call.Output, &out))
			}
			if out.Level != "release" || out.MatchedMBID != in.MBID || !uuid.Valid(out.OperationID) {
				t.Fatalf("未匹配点名没有返回所选发行的收据：%+v", out)
			}
			b3RequireCount(t, app, 1, `SELECT count(*) FROM external_links l JOIN operations o ON o.id=l.operation_id
				WHERE l.object_type='release' AND l.source='musicbrainz' AND l.object_id=$1
				AND l.external_id=$2 AND l.operation_id=$3 AND o.origin->>'source'=$4`, in.ReleaseID, in.MBID, out.OperationID, origin)
			checkUnmatchedPage(t, read("open"), 1, 20, 0, 0, 0)
			checkUnmatchedPage(t, read("dismissed"), 1, 20, 0, 0, 0)
			rows := matches()
			if len(rows) != 1 || rows[0].Status != "matched" || b3WorkState(t, app, "release", in.ReleaseID).Status != "matched" {
				t.Fatalf("点名后应结案为已匹配，来源结论：%+v", rows)
			}

			f.undo(t, out.OperationID)
			b3RequireCount(t, app, 0, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1`, in.ReleaseID)
			if got := matches(); !reflect.DeepEqual(got, beforeResult) {
				t.Fatalf("撤销后来源结论为 %+v，期望 %+v", got, beforeResult)
			}
			work := b3WorkState(t, app, "release", in.ReleaseID)
			if work.Status != beforeWork.Status || work.FileDigest != beforeWork.FileDigest || work.InputDigest != beforeWork.InputDigest ||
				work.MatchRuleVersion != beforeWork.MatchRuleVersion || work.NextAttemptAt == nil || !work.NextAttemptAt.Equal(due) ||
				string(work.Result) != string(beforeWork.Result) {
				t.Fatalf("撤销后工作状态或查询经过为 %+v，期望恢复 %+v", work, beforeWork)
			}
			if got := read("open"); !reflect.DeepEqual(got, open) {
				t.Fatalf("撤销后未匹配列表为 %+v，期望恢复 %+v", got, open)
			}
		})
	}
}

// 文件变化后旧结论不再作数，但专辑仍没有对应，粘贴编号照样可以预览和写入。
func TestPostgreSQLExternalMatchAfterFileChange(t *testing.T) {
	sample := stewardMatchAlbum("合成待点名发行", 2)
	f := newStewardMatchFixture(t, []metricSample{sample}, nil)
	app := f.application
	in := f.input(t, sample)
	seedUnmatchedResult(t, app, in.ReleaseID, nil)
	mustExec(t, app, `UPDATE tracks SET source_size=coalesce(source_size,0)+1
		WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, in.ReleaseID)
	for i, suffix := range []string{"/preview", ""} {
		b3RequireCount(t, app, 0, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1`, in.ReleaseID)
		response := app.request(t, http.MethodPost, curationBase+"/releases/"+in.ReleaseID+"/external-match"+suffix,
			map[string]string{"entity": in.Entity, "source": "musicbrainz", "external_id": in.MBID}, &f.admin, idempotencyHeader(uuid.New()))
		requireStewardAPIStatus(t, response, http.StatusOK)
		var out curation.ExternalMatchResult
		requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &out))
		if out.MatchedMBID != in.MBID || out.Level != "release" || uuid.Valid(out.OperationID) != (i == 1) {
			t.Fatalf("文件变化后粘贴编号%s 返回 %s", suffix, response.Body)
		}
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1 AND external_id=$2`, in.ReleaseID, in.MBID)
}
