package app

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
)

func TestPostgreSQLStewardAdminQueuesConflictPlan(t *testing.T) {
	fixture, _, choice, _ := selectionFixture(t)
	app := fixture.application
	model := newStewardAPIFixture(t, app, fixture.admin)
	conversation := model.conversation(t, "assistant")
	const listTool = "api_list_conflicts"
	const selectTool = "api_select_match"
	before := countRows(t, app, "SELECT count(*) FROM operations")

	response := model.askSteps(t, conversation, "处理外部匹配页有冲突的专辑",
		stewardAPIStep{"load_skill", map[string]any{"name": "admin-queues"}},
		stewardAPIStep{"find_api", map[string]any{"query": "冲突", "page": "外部匹配"}},
		stewardAPIStep{"call_api", map[string]any{"tool": listTool, "input": map[string]any{"page": 1, "page_size": 10}}},
		stewardAPIStep{"call_api", map[string]any{"tool": selectTool, "input": map[string]any{
			"id": fixture.a, "source": choice.Source, "snapshot_id": choice.SnapshotID, "external_id": choice.ExternalID,
		}}},
	)
	plan := model.plan(t, response, selectTool)

	loaded := stewardAPICallOutput(t, model.call(t, conversation, "load_skill"))
	content, _ := loaded["text"].(string)
	if loaded["name"] != "admin-queues" || !strings.Contains(content, listTool) || !strings.Contains(content, "match_release_external") {
		t.Fatalf("加载结果缺少外部匹配处理步骤 %v", loaded)
	}

	search := model.call(t, conversation, "find_api")
	stewardAPICallOutput(t, search)
	var found struct{ Items []apitools.Endpoint }
	if err := json.Unmarshal(search.Output, &found); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{listTool, selectTool} {
		if !slices.ContainsFunc(found.Items, func(endpoint apitools.Endpoint) bool { return endpoint.Tool == name }) {
			t.Errorf("find_api 缺少 %s", name)
		}
	}

	list := model.call(t, conversation, listTool)
	stewardAPICallOutput(t, list)
	var conflicts struct {
		Items []struct {
			ReleaseID string `json:"release_id"`
		}
		Pagination struct{ Total int }
	}
	if err := json.Unmarshal(list.Output, &conflicts); err != nil {
		t.Fatal(err)
	}
	if conflicts.Pagination.Total != 1 || len(conflicts.Items) != 1 || conflicts.Items[0].ReleaseID != fixture.a {
		t.Fatalf("冲突列表应只包含合成发行 %s，实际 %s", fixture.a, list.Output)
	}

	detail := model.detail(t, conversation)
	if len(detail.Plans) != 1 || detail.Plans[0].ID != plan.ID || len(detail.Plans[0].Items) != 1 || detail.Plans[0].Items[0].Tool != selectTool {
		t.Fatalf("落库方案应保留真实接口工具名 %s，实际 %+v", selectTool, detail.Plans)
	}
	if countRows(t, app, "SELECT count(*) FROM operations") != before {
		t.Error("方案确认前出现了写入操作")
	}
}

func TestPostgreSQLStewardAdminQueuesDismissalPlan(t *testing.T) {
	f, _, choice, _ := selectionFixture(t)
	app := f.application
	model := newStewardAPIFixture(t, app, f.admin)
	conversation := model.conversation(t, "assistant")
	const (
		dismissTool = "api_dismiss_match_conflict"
		listTool    = "api_list_conflicts"
		reason      = "标题或艺人有差异，曲目不足以支持对应"
	)
	response := model.askSteps(t, conversation, "这张合成发行的标题或艺人与候选不一致，处理外部匹配冲突",
		stewardAPIStep{"call_api", map[string]any{"tool": listTool, "input": map[string]any{"state": "open"}}},
		stewardAPIStep{"call_api", map[string]any{"tool": dismissTool, "input": map[string]any{
			"id": f.a, "source": choice.Source, "snapshot_id": choice.SnapshotID, "reason": reason,
		}}},
	)
	plan := model.plan(t, response, dismissTool)
	if !plan.Items[0].Revertible {
		t.Fatalf("确认不对应方案应标为可撤销，实际 %+v", plan.Items[0])
	}
	f.assertCount(t, 0, `SELECT count(*) FROM curation_match_dismissals WHERE release_id=$1`, f.a)
	requireStewardAPIStatus(t, model.confirm(t, conversation, plan, nil, nil), http.StatusOK)
	out := stewardAPICallOutput(t, model.call(t, conversation, dismissTool))
	operationID, _ := out["operation_id"].(string)
	if !uuid.Valid(operationID) {
		t.Fatalf("确认方案未返回有效收据：%v", out)
	}
	f.assertCount(t, 1, `SELECT count(*) FROM curation_active_match_dismissals
 WHERE release_id=$1 AND operation_id=$2 AND reason=$3`, f.a, operationID, reason)

	model.ask(t, conversation, listTool, map[string]any{"state": "dismissed"})
	list := model.call(t, conversation, listTool)
	stewardAPICallOutput(t, list)
	var result struct {
		Items []struct {
			ReleaseID string `json:"release_id"`
		}
	}
	requireCurationOK(t, json.Unmarshal(list.Output, &result))
	if len(result.Items) != 1 || result.Items[0].ReleaseID != f.a {
		t.Fatalf("工具应转发 state=dismissed 并列出刚忽略的发行 %s，实际 %s", f.a, list.Output)
	}
	f.undo(t, operationID)
	f.assertCount(t, 0, `SELECT count(*) FROM curation_match_dismissals WHERE release_id=$1`, f.a)
}

func TestPostgreSQLStewardAdminQueuesUnmatched(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	digest := seedUnmatchedResult(t, app, f.a, nil)
	model := newStewardAPIFixture(t, app, f.admin)
	conversation := model.conversation(t, "assistant")
	const (
		listTool    = "api_list_unmatched"
		dismissTool = "api_dismiss_match_conflict"
		reason      = "没有查到曲目结构吻合的外部发行"
	)
	read := func() unmatchedTestPage {
		t.Helper()
		call := model.call(t, conversation, listTool)
		stewardAPICallOutput(t, call)
		var page unmatchedTestPage
		requireCurationOK(t, json.Unmarshal(call.Output, &page))
		return page
	}
	response := model.askSteps(t, conversation, "处理外部匹配页未匹配的专辑",
		stewardAPIStep{"find_api", map[string]any{"page": "外部匹配"}},
		stewardAPIStep{"call_api", map[string]any{"tool": listTool, "input": map[string]any{"state": "open"}}},
		stewardAPIStep{"call_api", map[string]any{"tool": dismissTool, "input": map[string]any{
			"id": f.a, "source": "musicbrainz", "file_digest": digest, "reason": reason,
		}}},
	)
	plan := model.plan(t, response, dismissTool)
	search := model.call(t, conversation, "find_api")
	stewardAPICallOutput(t, search)
	var found struct{ Items []apitools.Endpoint }
	requireCurationOK(t, json.Unmarshal(search.Output, &found))
	if !slices.ContainsFunc(found.Items, func(endpoint apitools.Endpoint) bool {
		return endpoint.Tool == listTool && endpoint.Page == "外部匹配" && !endpoint.Write
	}) {
		t.Fatalf("外部匹配页检索缺少只读的未匹配列表工具：%s", search.Output)
	}

	open := read()
	checkUnmatchedPage(t, open, 1, 20, 1, 1, 0, f.a)
	if open.Items[0].FileDigest == nil || *open.Items[0].FileDigest != digest || open.Items[0].SnapshotID != nil {
		t.Fatalf("管家列表缺少可提交的文件摘要：%+v", open.Items[0])
	}
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_match_dismissals WHERE release_id=$1`, f.a)
	requireStewardAPIStatus(t, model.confirm(t, conversation, plan, nil, nil), http.StatusOK)
	out := stewardAPICallOutput(t, model.call(t, conversation, dismissTool))
	operationID, _ := out["operation_id"].(string)
	if !uuid.Valid(operationID) || !plan.Items[0].Revertible {
		t.Fatalf("无快照确认应建立可撤销收据：%+v，%v", plan.Items[0], out)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_active_match_dismissals
 WHERE release_id=$1 AND file_digest=$2 AND operation_id=$3 AND reason=$4 AND snapshot_id IS NULL`, f.a, digest, operationID, reason)
	model.ask(t, conversation, listTool, map[string]any{"state": "dismissed"})
	dismissed := read()
	checkUnmatchedPage(t, dismissed, 1, 20, 1, 0, 1, f.a)
	if item := dismissed.Items[0].Dismissal; item == nil || item.OperationID != operationID {
		t.Fatalf("确认后管家列表缺少操作编号：%+v", dismissed.Items[0])
	}
	f.undo(t, operationID)
	model.ask(t, conversation, listTool, map[string]any{"state": "open"})
	checkUnmatchedPage(t, read(), 1, 20, 1, 1, 0, f.a)
}
