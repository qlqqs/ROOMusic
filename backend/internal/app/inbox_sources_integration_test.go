package app

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

const inboxSourceSamples = "inbox-sources"

func TestPostgreSQLInboxSourcesAPISamples(t *testing.T) {
	const third = "plugin:third-archive"
	f := newLookupFixture(t, identFirst, identSecond, third)
	app := f.integrationTestApplication
	f.enable(t, identSecond, false)
	order := readSourceOrder(t, f.call(t, "GET", sourceOrderAPI, nil, 200), sources.Identification)
	wantOrder := []string{"musicbrainz", third, identSecond, identFirst}
	f.call(t, "PUT", sourceOrderAPI+"/identification", sourceOrderWrite{order.Version, wantOrder}, 200)
	mustExec(t, app, `UPDATE users SET username=$2 WHERE id=$1`, f.admin.id, inboxUsername)
	samples := inboxSampleRecorder(t, app, f.admin)
	samples.scope = inboxSourceSamples

	// 第三个插件查询出错；MusicBrainz 先没认出，重查时碰上限流，在等重试。
	id := f.album(t, identTitle, "musicbrainz", answerNone, identFirst, answerNone, third, answerBroken)
	f.settle(t, "release", map[string]string{id: "unmatched"})
	f.follow(t, time.Second, "plugin_release", map[string]string{id: "query_error"})
	f.set("musicbrainz", identTitle, answerLimited)
	f.forget(t)
	requireStewardAPIStatus(t, f.post(t, id, "recheck", nil), http.StatusAccepted)
	f.follow(t, time.Second, "release", map[string]string{id: "try_later"})
	f.follow(t, time.Second, "plugin_release", map[string]string{id: "query_error"})
	f.set(identFirst, identTitle, answerMatch)
	path := curationBase + "/releases/" + id
	post := func(path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		r := app.request(t, http.MethodPost, path, body, &f.admin, idempotencyHeader(uuid.New()))
		requireStewardAPIStatus(t, r, http.StatusOK)
		return r
	}
	at := f.clock.options().Now()

	readMatches := func(sample string, filled ...string) []curation.ReleaseMatchResult {
		t.Helper()
		r := f.call(t, http.MethodGet, path+"/match-results", nil, http.StatusOK)
		var result struct {
			Sources []curation.MatchSource
			Results []curation.ReleaseMatchResult
		}
		requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &result))
		gotOrder := make([]string, 0, len(result.Sources))
		for _, source := range result.Sources {
			gotOrder = append(gotOrder, source.ID)
			inactive := source.ID == identSecond
			if source.Name == "" || source.Enabled == inactive || source.Active == inactive || (source.InactiveReason != nil) != inactive {
				t.Errorf("识别来源状态有误：%+v", source)
			}
		}
		if !slices.Equal(gotOrder, wantOrder) {
			t.Errorf("识别来源顺序 %v，期望 %v", gotOrder, wantOrder)
		}
		concluded := map[string]bool{"musicbrainz": true, identFirst: true}
		for _, source := range filled {
			concluded[source] = true
		}
		got := map[string]bool{}
		for _, row := range result.Results {
			got[row.Source] = true
		}
		if len(result.Results) != len(concluded) || !maps.Equal(got, concluded) {
			t.Fatalf("应有结论的来源 %v，实际 %+v", concluded, result.Results)
		}
		if sample != "" {
			samples.record(inboxSourceSamples+"/"+sample, r, 200)
		}
		return result.Results
	}
	readSourceQueue := func(state string) {
		t.Helper()
		page, _ := readInbox(t, app, &f.admin, "?category=source")
		if state != "" {
			requireInboxKeys(t, page, "release:"+id)
			if got := page.Items[0].Open.Source.State; got != state {
				t.Errorf("待处理的来源状态 %q，期望 %q", got, state)
			}
		} else {
			requireInboxKeys(t, page)
		}
	}
	before := readMatches("match-results")
	f.checkLookup(t, id, "musicbrainz", expectedLookup{conclusion: "unmatched", state: "try_later", reason: "rate_limited"})
	f.checkLookup(t, id, third, expectedLookup{state: "query_error", reason: "invalid_response"})
	readSourceQueue("query_error")
	input := map[string]string{"entity": "release", "source": identFirst, "external_id": "album-1"}
	preview := f.call(t, "POST", path+"/external-match/preview", input, 200)
	samples.record(inboxSourceSamples+"/external-match-preview", preview, 200)
	var proposed curation.ExternalMatchPreview
	requireCurationOK(t, json.Unmarshal(preview.Body.Bytes(), &proposed))
	if proposed.Source != identFirst || proposed.ExternalID != "album-1" || proposed.Level != "release" || proposed.Edition.TrackCount != len(identSongs) {
		t.Fatalf("插件预览：%s", preview.Body)
	}
	f.count(t, 0, `SELECT count(*) FROM external_links WHERE object_id=$1`, id)

	applied := post(path+"/external-match", input)
	samples.record(inboxSourceSamples+"/external-match", applied, 200)
	var receipt program.ExternalMatchResult
	requireCurationOK(t, json.Unmarshal(applied.Body.Bytes(), &receipt))
	op := receipt.OperationID
	if !uuid.Valid(op) || receipt.Source != identFirst || receipt.ExternalID != "album-1" || receipt.Level != "release" {
		t.Fatalf("插件点名收据：%s", applied.Body)
	}
	f.count(t, 1, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1 AND source=$2 AND external_id='album-1' AND operation_id=$3`, id, identFirst, op)
	matched := readMatches("match-results-selected")
	if selection := matched[1].Selection; matched[1].Status != "matched" || selection == nil || selection.OperationID != op || selection.ExternalID != "album-1" {
		t.Errorf("点名详情缺少当前选择：%+v", matched[1])
	} else {
		requireInboxActor(t, selection.By, "user", f.admin.id, "")
	}
	readSourceQueue("")
	post(revertPath(op), nil)
	if rows := readMatches(""); !reflect.DeepEqual(before, rows) {
		t.Errorf("撤销点名后的结论 %+v，点名前 %+v", rows, before)
	}
	f.count(t, 0, `SELECT count(*) FROM external_links WHERE object_id=$1 AND source=$2`, id, identFirst)
	f.checkLookup(t, id, third, expectedLookup{state: "query_error", reason: "invalid_response"})
	readSourceQueue("query_error")

	// 使用冲突、未匹配与查询出错三类来源，同时保留待核对的无法识别问题。
	seedUnidentifiedMetadataIssue(t, app, id)
	mustExec(t, app, `UPDATE curation_release_match_results SET status='conflict' WHERE release_id=$1 AND source='musicbrainz'`, id)
	issuePath := "/api/v1/releases/" + id + "/issues"
	var issues governance.ReleaseIssues
	getJSON(t, app, &f.admin, issuePath, &issues)
	if issues.Unidentified == nil || issues.Unidentified.Status != "open" {
		t.Fatalf("缺少待核对的无法识别问题：%+v", issues.Unidentified)
	}
	const reason = "几个来源都没有对应的合成发行"
	dismiss := post(path+"/match-dismissal", map[string]string{"scope": "release", "reason": reason})
	samples.record(inboxSourceSamples+"/match-dismissal", dismiss, 200)
	dismissOp := unmatchedDismissalReceipt(t, dismiss)
	for _, row := range readMatches("match-results-dismissed", third) {
		if row.Dismissal == nil || row.Dismissal.OperationID != dismissOp || row.Dismissal.Reason != reason {
			t.Errorf("来源 %s 缺少同一整张忽略的收据：%+v", row.Source, row.Dismissal)
			continue
		}
		requireInboxActor(t, row.Dismissal.By, "user", f.admin.id, "")
	}
	readSourceQueue("")
	done, r := readInbox(t, app, &f.admin, "?view=done&category=ignored")
	requireInboxKeys(t, done, "release:"+id)
	samples.record(inboxSourceSamples+"/done-release-ignored", r, 200)
	if done.Summary["open"]["all"] != 1 || done.Summary["open"]["artwork"] != 1 || done.Summary["done"]["all"] != 1 || len(done.Items[0].Done) != 2 {
		t.Errorf("整张忽略后应有一条含忽略与核对的记录：%+v", done)
	}
	for _, entry := range done.Items[0].Done {
		wantCount := map[string]int{"ignored": 3, "reviewed": 1}[entry.Category]
		if wantCount == 0 || wantCount != entry.Count {
			t.Errorf("整张忽略的类别及条数：%+v", entry)
		}
		requireInboxActor(t, entry.By, "user", f.admin.id, "")
	}
	issueResponse := f.call(t, "GET", issuePath, nil, 200)
	samples.record(inboxSourceSamples+"/issues-reviewed", issueResponse, 200)
	requireCurationOK(t, json.Unmarshal(issueResponse.Body.Bytes(), &issues))
	if review := issues.Unidentified.Review; issues.Unidentified.Status != "reviewed" || review == nil || review.OperationID != dismissOp {
		t.Fatalf("无法识别没有随忽略一起核对：%+v", issues.Unidentified)
	} else {
		requireInboxActor(t, review.By, "user", f.admin.id, "")
	}

	post(revertPath(dismissOp), nil)
	for _, row := range readMatches("") {
		if row.Dismissal != nil {
			t.Errorf("撤销后仍有 %s 的忽略：%+v", row.Source, row.Dismissal)
		}
	}
	readSourceQueue("conflict")
	done, _ = readInbox(t, app, &f.admin, "?view=done")
	requireInboxKeys(t, done)
	issues = governance.ReleaseIssues{}
	getJSON(t, app, &f.admin, issuePath, &issues)
	if issues.Unidentified == nil || issues.Unidentified.Status != "open" || issues.Unidentified.Review != nil {
		t.Fatalf("撤销整张忽略未恢复无法识别问题：%+v", issues.Unidentified)
	}
	seedInboxPluginResult(t, app, id, identSecond, "unmatched", at)
	readMatches("")

	// 候选查询会保存快照，放在点名和撤销之后录制。
	f.mock.mu.Lock()
	f.mock.nameSearchAnyCount = true
	f.mock.mu.Unlock()
	candidateResponse := f.call(t, "GET", path+"/plugin-candidates?source="+identFirst, nil, 200)
	f.mock.mu.Lock()
	f.mock.nameSearchAnyCount = false
	f.mock.mu.Unlock()
	var candidates struct {
		Items []struct {
			DiscCount  json.RawMessage `json:"disc_count"`
			TrackCount *int            `json:"track_count"`
		} `json:"items"`
	}
	requireCurationOK(t, json.Unmarshal(candidateResponse.Body.Bytes(), &candidates))
	if len(candidates.Items) == 0 {
		t.Fatalf("缺少插件候选：%s", candidateResponse.Body)
	}
	for i, item := range candidates.Items {
		if string(item.DiscCount) != "null" || item.TrackCount == nil {
			t.Fatalf("插件候选 %d 的碟数应为 null、曲目数应为整数：%s", i, candidateResponse.Body)
		}
	}
	samples.record(inboxSourceSamples+"/plugin-candidates", candidateResponse, 200)
	if !t.Failed() {
		samples.finish()
	}
}

func TestPostgreSQLInboxRecheck(t *testing.T) {
	f := newIdentificationFixture(t, "inbox-group")
	app := f.integrationTestApplication
	f.enable(t, "musicbrainz", true)
	id, _ := f.release(t, identTitle, false)
	at := f.clock.options().Now()
	seedUnmatchedResult(t, app, id, &at)
	seedInboxPluginResult(t, app, id, identFirst, "unmatched", at)
	mustExec(t, app, `UPDATE curation_work_states SET needs_work=false,manual_requested_at=NULL,next_attempt_at=now()+interval '1 day',retry_count=2
		WHERE target_id=$1 AND subject IN ('release','plugin_release')`, id)
	path := curationBase + "/releases/" + id + "/recheck"
	f.call(t, http.MethodPost, path, nil, 202)
	f.count(t, 2, `SELECT count(*) FROM curation_work_states WHERE target_id=$1 AND subject IN ('release','plugin_release')
		AND needs_work AND manual_requested_at IS NOT NULL AND (next_attempt_at IS NULL OR next_attempt_at<=now())`, id)
	f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE target_id=$1 AND subject='plugin_release'
		AND status='pending' AND generation=5 AND retry_count=0 AND result='{}'`, id)
	stamps := programString(t, app, `SELECT count(DISTINCT manual_requested_at)::text FROM curation_work_states
		WHERE target_id=$1 AND subject IN ('release','plugin_release')`, id)
	if stamps != "1" {
		t.Errorf("两类工作应使用同一手动请求时间，实际有 %s 个时间", stamps)
	}

	f.enable(t, identFirst, false)
	disabled, _ := f.release(t, "停用插件对照", false)
	seedUnmatchedResult(t, app, disabled, &at)
	f.call(t, http.MethodPost, curationBase+"/releases/"+disabled+"/recheck", nil, 202)
	f.count(t, 0, `SELECT count(*) FROM curation_work_states WHERE target_id=$1 AND subject='plugin_release' AND manual_requested_at IS NOT NULL`, disabled)
}
