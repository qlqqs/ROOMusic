package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/token"
)

const stewardSourceKeyTool = "api_set_source_key"

func TestPostgreSQLStewardAPISensitiveConfirmation(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	f := newStewardAPIFixture(t, app, admin)
	const value = "synth-source-secret-Z927"
	input := map[string]any{"id": "fanarttv", "name": "project"}
	values := map[string]string{"key": value}
	countKeys := func() int {
		t.Helper()
		return countRows(t, app, `SELECT count(*) FROM curation_source_keys WHERE source='fanarttv' AND name='project'`)
	}

	for _, mode := range []string{"steward", "operator", "assistant"} {
		t.Run(mode, func(t *testing.T) {
			conversation := f.conversation(t, mode)
			requestCount := len(f.modelRequests())
			response := f.ask(t, conversation, stewardSourceKeyTool, input)
			plan := f.plan(t, response, stewardSourceKeyTool)
			item := plan.Items[0]
			if !item.Sensitive || len(item.UserFields) != 1 || item.UserFields[0].Name != "key" || !item.UserFields[0].Secret {
				t.Fatalf("敏感方案卡缺少必填密钥字段 %+v", item)
			}
			if countKeys() != 0 {
				t.Fatal("用户确认前已修改数据源密钥")
			}
			if mode == "steward" {
				detail := f.detail(t, conversation)
				review := detail.Plans[0].Review
				if review == nil || len(review.Items) != 1 || review.Items[0].Decision != "needs_human_confirmation" ||
					review.Items[0].Source != "policy" || !slices.Contains(review.Items[0].Reasons, "敏感操作需要你本人确认") {
					t.Fatalf("敏感项未由后端直接转人工 %+v", review)
				}
				for _, raw := range f.modelRequests()[requestCount:] {
					var request stewardAPIModelRequest
					if err := json.Unmarshal(raw, &request); err != nil {
						t.Fatal(err)
					}
					if request.Model == "parity-review" {
						t.Error("敏感项进入可被模型批准的独立审查")
					}
				}
			}
			if mode != "assistant" {
				return
			}
			requireAPIError(t, f.confirm(t, conversation, plan, nil, nil), http.StatusBadRequest, "invalid_input")
			requireAPIError(t, f.confirm(t, conversation, plan, []string{stewardSourceKeyTool}, values), http.StatusBadRequest, "invalid_input")
			if countKeys() != 0 {
				t.Fatal("非法确认更新了数据源密钥")
			}
			confirmed := f.confirm(t, conversation, plan, nil, values)
			requireStewardAPIStatus(t, confirmed, http.StatusOK)
			event := stewardAPIEvent(t, confirmed, func(e runtime.Event) bool { return e.ToolFinished != nil })
			if event.ToolFinished.Status != "succeeded" {
				t.Fatalf("本人确认未成功执行 %+v", event.ToolFinished)
			}
			if countKeys() != 1 || slices.Contains(f.detail(t, conversation).Conversation.AutoApprovedTools, stewardSourceKeyTool) {
				t.Fatal("密钥未按确认保存，或被加入免确认名单")
			}
			call := f.call(t, conversation, stewardSourceKeyTool)
			var result struct {
				Keys []struct {
					Name     string `json:"name"`
					LastFour string `json:"last_four"`
				} `json:"keys"`
			}
			stewardAPICallOutput(t, call)
			if err := json.Unmarshal(call.Output, &result); err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(result.Keys, func(key struct {
				Name     string `json:"name"`
				LastFour string `json:"last_four"`
			}) bool {
				return key.Name == "project" && key.LastFour == "[redacted]"
			}) {
				t.Errorf("密钥尾号未按接口声明打码 %s", call.Output)
			}
			if strings.Contains(confirmed.Body.String(), value) || strings.Contains(confirmed.Body.String(), "Z927") {
				t.Error("确认结果泄露本人填写的数据")
			}
		})
	}
	for _, raw := range f.modelRequests() {
		if strings.Contains(string(raw), value) || strings.Contains(string(raw), "Z927") {
			t.Error("模型请求泄露本人填写的数据")
		}
	}
	requireStewardAPIValueAbsent(t, app, value)
}

func requireStewardAPIValueAbsent(t *testing.T, app *integrationTestApplication, value string) {
	t.Helper()
	b3RequireCount(t, app, 0, `SELECT count(*) FROM (
		SELECT to_jsonb(m) AS body FROM steward_messages m
		UNION ALL SELECT to_jsonb(c) FROM steward_tool_calls c
		UNION ALL SELECT to_jsonb(i) FROM steward_plan_items i
		UNION ALL SELECT to_jsonb(p) FROM steward_plans p
		UNION ALL SELECT to_jsonb(k) FROM curation_source_keys k
	) rows WHERE strpos(body::text, $1) > 0`, value)
}

func TestPostgreSQLStewardAPILostUserFieldAndModelInput(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	f := newStewardAPIFixture(t, app, admin)
	conversation := f.conversation(t, "assistant")
	const modelValue = "synth-model-supplied-key-J927"
	response := f.ask(t, conversation, stewardSourceKeyTool, map[string]any{"id": "fanarttv", "name": "project", "key": modelValue})
	event := stewardAPIEvent(t, response, func(e runtime.Event) bool { return e.ToolFinished != nil })
	if event.ToolFinished.Status != "failed" || event.ToolFinished.ErrorCode != "validation_failed" || !strings.Contains(string(event.ToolFinished.Output), "key") {
		t.Fatalf("模型填写用户字段时未返回字段错误 %+v", event.ToolFinished)
	}
	if strings.Contains(response.Body.String(), modelValue) {
		t.Error("模型填写的用户字段进入事件流")
	}
	requireStewardAPIValueAbsent(t, app, modelValue)
	for _, raw := range f.modelRequests() {
		if strings.Contains(string(raw), modelValue) {
			t.Error("模型填写的用户字段进入后续模型请求")
		}
	}

	plan := f.plan(t, f.ask(t, conversation, stewardSourceKeyTool, map[string]any{"id": "fanarttv", "name": "project"}), stewardSourceKeyTool)
	item := plan.Items[0].ID
	const lost = "synth-lost-source-key-R936"
	decision := runtime.PlanDecision{PlanID: plan.ID, Digest: plan.Digest, AcceptedItemIDs: []string{item}, UserValues: map[string]map[string]string{item: {"key": lost}}}
	if err := f.store.DecidePlan(t.Context(), admin.id, conversation, decision); err != nil {
		t.Fatal(err)
	}
	// 模拟确认落库后进程退出，仅恢复持久化的运行状态，再走网页继续入口。
	if _, err := f.store.ResetRunningConversations(t.Context()); err != nil {
		t.Fatal(err)
	}
	resumed := app.request(t, http.MethodPost, stewardAPIConversations+"/"+conversation+"/continue", nil, &admin, nil)
	requireStewardAPIStatus(t, resumed, http.StatusOK)
	finished := stewardAPIEvent(t, resumed, func(e runtime.Event) bool { return e.ToolFinished != nil }).ToolFinished
	call := f.call(t, conversation, stewardSourceKeyTool)
	if finished.Status != "failed" || finished.ErrorCode != "user_values_expired" || !strings.Contains(string(finished.Output), "请重新发起") ||
		call.Status != "failed" || call.ErrorCode == nil || *call.ErrorCode != "user_values_expired" {
		t.Fatalf("值丢失后该项未明确失败。事件 %+v，记录 %+v", finished, call)
	}
	b3RequireCount(t, app, 0, "SELECT count(*) FROM curation_source_keys")
	requireStewardAPIValueAbsent(t, app, lost)
}

func TestPostgreSQLStewardAPIMCPIsolation(t *testing.T) {
	f := newC3AppFixture(t)
	server := httptest.NewServer(f.mux)
	t.Cleanup(server.Close)
	for _, scope := range []token.Scope{token.ScopeRead, token.ScopeReadWrite} {
		t.Run(string(scope), func(t *testing.T) {
			ctx := t.Context()
			_, plaintext, err := f.tokens.Issue(ctx, f.users["admin"].ID, token.IssueInput{Name: "合成接口隔离测试", Scope: scope})
			if err != nil {
				t.Fatal(err)
			}
			client := sdk.NewClient(&sdk.Implementation{Name: "synthetic-api-isolation", Version: "1"}, nil)
			session, err := client.Connect(ctx, &sdk.StreamableClientTransport{
				Endpoint: server.URL + "/api/v1/mcp", HTTPClient: &http.Client{Transport: c3BearerTransport{plaintext, server.Client().Transport}},
				DisableStandaloneSSE: true, MaxRetries: -1,
			}, &sdk.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			listed, err := session.ListTools(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(listed.Tools, func(def *sdk.Tool) bool { return def.Name == "list_albums" }) {
				t.Fatal("普通 MCP 只读工具缺失")
			}
			for _, def := range listed.Tools {
				if def.Name == "find_api" || def.Name == "call_api" || strings.HasPrefix(def.Name, "api_") {
					t.Errorf("MCP 列出接口工具 %s", def.Name)
				}
			}
			for _, name := range []string{"find_api", "call_api", "api_get_curation_settings", stewardSourceKeyTool} {
				result, err := session.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: map[string]any{}})
				if err != nil || result == nil || !result.IsError || len(result.Content) != 1 {
					t.Errorf("MCP 直调 %s 未返回工具级拒绝，结果 %v，错误 %v", name, result, err)
					continue
				}
				body, ok := result.Content[0].(*sdk.TextContent)
				if !ok || !strings.Contains(body.Text, "permission_denied") {
					t.Errorf("MCP 直调 %s 返回 %v，期望权限错误", name, result.Content)
				}
			}
		})
	}
}

func TestPostgreSQLStewardAPIBackgroundIsolation(t *testing.T) {
	f := newControlledArtistWebSearch(t, nil)
	artist := f.addArtist(t, "合成后台工具乐团")
	f.queue(t, http.MethodPost)
	request := f.next(t, false)
	item := f.artistItem(t, artist)
	requireCurationRuleItems(t, request, item.ID)
	var hasIdentity, hasSearch bool
	for _, definition := range request.Tools {
		name := definition.Function.Name
		if name == "find_api" || name == "call_api" || strings.HasPrefix(name, "api_") {
			t.Errorf("艺人联网模型收到会话接口工具 %s", name)
		}
		if name == "submit_artist_media" {
			t.Error("手动查身份获得了写资料工具")
		}
		hasIdentity = hasIdentity || name == "resolve_artist_identity"
		hasSearch = hasSearch || name == "web_search"
	}
	if !hasSearch || !hasIdentity {
		t.Errorf("艺人联网工具缺失，web_search=%t，resolve_artist_identity=%t", hasSearch, hasIdentity)
	}
	// 已登记但对后台隐藏的工具会返回权限错误，未注册的工具才返回 tool_not_found。
	calls := []struct{ name, arguments string }{
		{"find_api", `{"query":"冲突"}`},
		{"call_api", `{"tool":"api_get_system_version","input":{}}`},
		{"api_get_system_version", `{}`},
	}
	var reply []map[string]any
	for i, call := range calls {
		reply = append(reply, map[string]any{"index": i, "id": uuid.New(), "type": "function",
			"function": map[string]string{"name": call.name, "arguments": call.arguments}})
	}
	request.reply <- request.frame(t, map[string]any{"tool_calls": reply}, "tool_calls")
	next := f.next(t, false)
	next.tool(t, "shelve_pending_item", map[string]string{"item_id": item.ID, "reason": "合成任务结束"})
	f.waitArtistResolution(t, item.ID, "no_result")
	for _, call := range calls {
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM steward_tool_calls
			WHERE tool_name=$1 AND status='failed' AND error_code='tool_not_found'`, call.name)
	}
}
