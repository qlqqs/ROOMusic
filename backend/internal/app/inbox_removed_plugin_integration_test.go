package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const inboxRemovedSamples = inboxSourceSamples + "/removed"

func TestPostgreSQLInboxRemovedPluginAPISamples(t *testing.T) {
	f := newIdentificationFixture(t, "inbox-removed-group")
	app := f.integrationTestApplication
	id, _ := f.release(t, identTitle, false)
	f.run(t)
	const readOperation = `SELECT operation_id::text FROM external_links
		WHERE object_type='release' AND object_id=$1 AND source=$2`
	op := programString(t, app, readOperation, id, identFirst)
	if !uuid.Valid(op) {
		t.Fatalf("自动识别缺少操作编号：%q", op)
	}
	const readValues = `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND source=$2`
	values := countRows(t, app, readValues, id, identFirst)
	if values == 0 {
		t.Fatal("合成插件没有写入任何发行补值")
	}
	f.enable(t, "musicbrainz", true)
	f.addPlugin(t, identSecond, "1.0.0")
	at := f.clock.options().Now()
	seedUnmatchedResult(t, app, id, &at)
	unmatched, _ := f.release(t, "已删除来源的未匹配", false)
	conflicting, _ := f.release(t, "已删除来源的冲突", false)
	seedInboxPluginResult(t, app, unmatched, identFirst, "unmatched", at)
	seedInboxPluginResult(t, app, conflicting, identFirst, "conflict", at)

	readSourcePage := func(want int) inboxTestPage {
		t.Helper()
		page, _ := readInbox(t, app, &f.admin, "?category=source")
		if page.Summary["open"]["source"] != want || page.Pagination.Total != want || len(page.Items) != want {
			t.Fatalf("外部来源汇总和列表应有 %d 条，实际 %+v", want, page)
		}
		return page
	}
	page := readSourcePage(2)
	before := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		before = append(before, item.Key)
	}
	want := []string{"release:" + unmatched, "release:" + conflicting}
	slices.Sort(want)
	if !slices.Equal(before, want) {
		t.Fatalf("删除前待处理来源 %v，期望 %v", before, want)
	}

	f.call(t, "DELETE", pluginAPIBase+"/"+strings.TrimPrefix(identFirst, "plugin:"), nil, 204)
	f.count(t, 0, `SELECT count(*) FROM source_plugins WHERE id=$1`, strings.TrimPrefix(identFirst, "plugin:"))
	f.count(t, values, readValues, id, identFirst)
	if kept := programString(t, app, readOperation, id, identFirst); kept != op {
		t.Fatalf("删除插件改变了对应，操作 %q，期望 %q", kept, op)
	}
	readSourcePage(0)
	open, _ := readInbox(t, app, &f.admin, "")
	requireInboxKeys(t, open)
	if open.Summary["open"]["all"] != 0 || open.Pagination.Total != 0 {
		t.Fatalf("仅遗留已删除插件结论的发行不能进入待处理：%+v", open)
	}
	for _, endpoint := range []string{unmatchedPath, curationBase + "/conflicts"} {
		var old unmatchedTestPage
		getJSON(t, app, &f.admin, endpoint, &old)
		if old.Pagination.Total != 0 || len(old.Items) != 0 {
			t.Errorf("删除后旧队列 %s 仍列出条目：%+v", endpoint, old)
		}
	}

	recorder := inboxSampleRecorder(t, app, f.admin)
	recorder.scope = inboxRemovedSamples
	read := func(name, release, status, operation string, wantSnapshotName bool) {
		t.Helper()
		path := curationBase + "/releases/" + release + "/match-results"
		r := f.call(t, "GET", path, nil, 200)
		recorder.record(inboxRemovedSamples+"/"+name, r, 200)
		type resultRow struct {
			Source, Status string
			SourceName     string          `json:"source_name"`
			OperationID    json.RawMessage `json:"operation_id"`
			Selection      json.RawMessage
		}
		var result struct {
			Sources []curation.MatchSource
			Results []resultRow
		}
		requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &result))
		got := make([]string, 0, len(result.Sources))
		for _, source := range result.Sources {
			got = append(got, source.ID)
		}
		if !slices.Equal(got, []string{"musicbrainz", identSecond, identFirst}) {
			t.Fatalf("已删除来源应追加到识别顺序末尾：%v", got)
		}
		removed := result.Sources[2]
		if removed.Active || removed.Enabled || removed.InactiveReason == nil || *removed.InactiveReason != "removed" {
			t.Fatalf("已删除来源的状态：%+v", removed)
		}
		i := slices.IndexFunc(result.Results, func(row resultRow) bool { return row.Source == identFirst })
		if i < 0 {
			t.Fatalf("删除插件后缺少原结论：%s", r.Body)
		}
		row := result.Results[i]
		if row.Status != status || !bytes.Equal(row.Selection, []byte("null")) {
			t.Fatalf("保留的插件结论与预期状态不符：%s", r.Body)
		}
		if wantSnapshotName && (row.SourceName == "" || row.SourceName == identFirst || removed.Name != row.SourceName) ||
			!wantSnapshotName && removed.Name != identFirst {
			t.Fatalf("保留来源名称有误：%+v，原结论名称 %q", removed, row.SourceName)
		}
		for _, resultRow := range result.Results {
			wantOperation := []byte("null")
			if resultRow.Source == identFirst && operation != "" {
				wantOperation, _ = json.Marshal(operation)
			}
			if !bytes.Equal(resultRow.OperationID, wantOperation) {
				t.Errorf("%s 的 operation_id=%s，期望 %s", resultRow.Source, resultRow.OperationID, wantOperation)
			}
		}
	}
	read("matched", id, "matched", op, true)
	read("unmatched", unmatched, "unmatched", "", false)
	read("conflict", conflicting, "conflict", "", false)

	dismiss := func(release string) *httptest.ResponseRecorder {
		t.Helper()
		return app.request(t, http.MethodPost, curationBase+"/releases/"+release+"/match-dismissal",
			map[string]string{"scope": "release", "reason": "合成来源无对应发行"}, &f.admin, idempotencyHeader(uuid.New()))
	}
	requireAPIError(t, dismiss(conflicting), 409, "item_stale")
	seedUnmatchedResult(t, app, conflicting, &at)
	dismissal := unmatchedDismissalReceipt(t, dismiss(conflicting))
	f.count(t, 1, `SELECT count(*) FROM operations WHERE id=$1 AND after_state->'sources'='["musicbrainz"]'`, dismissal)

	reverted := app.request(t, http.MethodPost, revertPath(op), nil, &f.admin, idempotencyHeader(uuid.New()))
	requireStewardAPIStatus(t, reverted, http.StatusOK)
	f.count(t, 0, `SELECT count(*) FROM external_links WHERE object_id=$1 AND source=$2`, id, identFirst)
	f.count(t, 0, readValues, id, identFirst)
	requireInboxKeys(t, readSourcePage(1), "release:"+id)
	recorder.finish()
}
