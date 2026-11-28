package app

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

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
	if loaded["name"] != "admin-queues" || !strings.Contains(content, listTool) || !strings.Contains(content, selectTool) {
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
