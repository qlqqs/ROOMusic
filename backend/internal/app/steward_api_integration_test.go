package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

const stewardAPIConversations = "/api/v1/me/steward/conversations"

type stewardAPIWireCall struct {
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type stewardAPIModelRequest struct {
	Model      string               `json:"model"`
	ToolChoice json.RawMessage      `json:"tool_choice"`
	Tools      []stewardAPIWireCall `json:"tools"`
	Messages   []struct {
		Role    string               `json:"role"`
		Calls   []stewardAPIWireCall `json:"tool_calls"`
		Content json.RawMessage      `json:"content"`
	} `json:"messages"`
}

type stewardAPIStep struct {
	name  string
	input map[string]any
}

type stewardAPIFixture struct {
	app   *integrationTestApplication
	admin integrationTestUser
	store *runtime.Store

	mu    sync.Mutex
	steps [][]stewardAPIWireCall
	wire  []json.RawMessage
}

func newStewardAPIFixture(t *testing.T, app *integrationTestApplication, admin integrationTestUser) *stewardAPIFixture {
	t.Helper()
	return newStewardAPIFixtureWithReview(t, app, admin, "")
}

func newStewardAPIFixtureWithReview(t *testing.T, app *integrationTestApplication, admin integrationTestUser, reviewDecision string) *stewardAPIFixture {
	t.Helper()
	f := &stewardAPIFixture{app: app, admin: admin, store: runtime.NewStore(app.database)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			t.Error(err)
			http.Error(w, "invalid model request", http.StatusBadRequest)
			return
		}
		var request stewardAPIModelRequest
		if err := json.Unmarshal(raw, &request); err != nil {
			t.Error(err)
			http.Error(w, "invalid model request", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.wire = append(f.wire, raw)
		id := "parity-" + strconv.Itoa(len(f.wire))
		var step []stewardAPIWireCall
		if request.Model != "parity-review" && len(f.steps) != 0 {
			step, f.steps = f.steps[0], f.steps[1:]
		}
		f.mu.Unlock()

		if request.Model == "parity-review" && reviewDecision != "" {
			payload, err := decodeStewardAPIReview(request)
			if err != nil {
				t.Error(err)
				http.Error(w, "invalid review request", http.StatusBadRequest)
				return
			}
			args, _ := json.Marshal(map[string]any{"items": []map[string]any{{
				"item_id": payload.Items[0].ID, "decision": reviewDecision, "risk": "low", "reasons": []string{"合成审查结论"},
			}}})
			var call stewardAPIWireCall
			call.Function.Name, call.Function.Arguments = "submit_review", string(args)
			step = []stewardAPIWireCall{call}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if len(step) == 0 {
			fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"完成\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		wireCalls := make([]map[string]any, 0, len(step))
		for i, call := range step {
			callID := id
			if i > 0 {
				callID += "-" + strconv.Itoa(i)
			}
			wireCalls = append(wireCalls, map[string]any{"index": i, "id": callID, "type": "function", "function": call.Function})
		}
		wire, err := json.Marshal(wireCalls)
		if err != nil {
			t.Error(err)
			http.Error(w, "invalid model response", http.StatusInternalServerError)
			return
		}
		fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":%s},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n", wire)
	}))
	t.Cleanup(server.Close)
	settings := map[string]string{"endpoint": server.URL, "model": "parity-main", "review_model": "parity-review", "protocol": "openai"}
	requireStewardAPIStatus(t, app.request(t, http.MethodPut, "/api/v1/me/steward/settings", settings, &admin, nil), http.StatusOK)
	return f
}

func requireStewardAPIStatus(t *testing.T, response *httptest.ResponseRecorder, want int) {
	t.Helper()
	if response.Code != want {
		t.Fatalf("HTTP %d，期望 %d。响应 %s", response.Code, want, response.Body)
	}
}

func (f *stewardAPIFixture) conversation(t *testing.T, mode string) string {
	t.Helper()
	response := f.app.request(t, http.MethodPost, stewardAPIConversations, map[string]string{"mode": mode}, &f.admin, nil)
	requireStewardAPIStatus(t, response, http.StatusCreated)
	id, ok := decodeJSONMap(t, response)["id"].(string)
	if !ok || id == "" {
		t.Fatal("未创建会话")
	}
	return id
}

func (f *stewardAPIFixture) ask(t *testing.T, conversation, name string, input map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	return f.askTool(t, conversation, "call_api", map[string]any{"tool": name, "input": input})
}

func (f *stewardAPIFixture) askTool(t *testing.T, conversation, name string, input map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	return f.askSteps(t, conversation, "验证合成接口操作", stewardAPIStep{name, input})
}

func (f *stewardAPIFixture) askSteps(t *testing.T, conversation, prompt string, steps ...stewardAPIStep) *httptest.ResponseRecorder {
	t.Helper()
	batches := make([][]stewardAPIStep, len(steps))
	for i := range steps {
		batches[i] = steps[i : i+1]
	}
	return f.askBatches(t, conversation, prompt, batches...)
}

func (f *stewardAPIFixture) askBatches(t *testing.T, conversation, prompt string, batches ...[]stewardAPIStep) *httptest.ResponseRecorder {
	t.Helper()
	calls := make([][]stewardAPIWireCall, len(batches))
	for i, batch := range batches {
		calls[i] = make([]stewardAPIWireCall, len(batch))
		for j, step := range batch {
			args, err := json.Marshal(step.input)
			if err != nil {
				t.Fatal(err)
			}
			calls[i][j].Function.Name, calls[i][j].Function.Arguments = step.name, string(args)
		}
	}
	f.mu.Lock()
	f.steps = calls
	f.mu.Unlock()
	response := f.app.request(t, http.MethodPost, stewardAPIConversations+"/"+conversation+"/messages", map[string]string{"text": prompt}, &f.admin, nil)
	requireStewardAPIStatus(t, response, http.StatusOK)
	return response
}

func stewardAPIEvent(t *testing.T, response *httptest.ResponseRecorder, match func(runtime.Event) bool) runtime.Event {
	t.Helper()
	for _, line := range strings.Split(response.Body.String(), "\n") {
		payload, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var event runtime.Event
		if err := json.Unmarshal([]byte(payload), &event); err != nil {
			t.Fatal(err)
		}
		if match(event) {
			return event
		}
	}
	t.Fatalf("事件未出现。响应 %s", response.Body)
	return runtime.Event{}
}

func (f *stewardAPIFixture) plan(t *testing.T, response *httptest.ResponseRecorder, name string) runtime.Plan {
	t.Helper()
	event := stewardAPIEvent(t, response, func(e runtime.Event) bool { return e.Plan != nil })
	if len(event.Plan.Items) != 1 || event.Plan.Items[0].Tool != name || event.Plan.Items[0].Label == "" {
		t.Fatalf("方案卡未显示真实工具及用途 %+v", event.Plan)
	}
	stewardAPIEvent(t, response, func(e runtime.Event) bool { return e.End != nil && e.End.Reason == runtime.EndAwaitingConfirmation })
	return *event.Plan
}

func (f *stewardAPIFixture) confirm(t *testing.T, conversation string, plan runtime.Plan, tools []string, values map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	item := plan.Items[0]
	decision := runtime.PlanDecision{Digest: plan.Digest, AcceptedItemIDs: []string{item.ID}, AutoApproveTools: tools}
	if values != nil {
		decision.UserValues = map[string]map[string]string{item.ID: values}
	}
	return f.app.request(t, http.MethodPost, stewardAPIConversations+"/"+conversation+"/plans/"+plan.ID+"/decision", decision, &f.admin, nil)
}

func (f *stewardAPIFixture) detail(t *testing.T, conversation string) runtime.ConversationDetail {
	t.Helper()
	detail, err := f.store.GetConversation(t.Context(), f.admin.id, conversation)
	if err != nil {
		t.Fatal(err)
	}
	return detail
}

func (f *stewardAPIFixture) call(t *testing.T, conversation, name string) runtime.ToolCall {
	t.Helper()
	detail := f.detail(t, conversation)
	for i := len(detail.Messages) - 1; i >= 0; i-- {
		for _, call := range detail.Messages[i].ToolCalls {
			if call.Name == name {
				return call
			}
		}
	}
	t.Fatalf("持久化记录缺少真实工具名 %s。记录 %+v", name, detail.Messages)
	return runtime.ToolCall{}
}

func stewardAPICallOutput(t *testing.T, call runtime.ToolCall) map[string]any {
	t.Helper()
	if call.Status != "succeeded" {
		t.Fatalf("工具 %s 状态 %s，结果 %s", call.Name, call.Status, call.Output)
	}
	var output map[string]any
	if err := json.Unmarshal(call.Output, &output); err != nil {
		t.Fatal(err)
	}
	return output
}

func (f *stewardAPIFixture) modelRequests() []json.RawMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]json.RawMessage(nil), f.wire...)
}

func TestPostgreSQLStewardAPIReadWriteParityAndHistory(t *testing.T) {
	env := newGroupEnvironment(t)
	f := newStewardAPIFixture(t, env.application, env.admin)
	conversation := f.conversation(t, "assistant")
	const readTool = "api_get_curation_settings"
	read := f.ask(t, conversation, readTool, map[string]any{})
	stewardAPIEvent(t, read, func(e runtime.Event) bool { return e.ToolStarted != nil && e.ToolStarted.Name == readTool })
	webRead := env.application.request(t, http.MethodGet, curationBase+"/settings", nil, &env.admin, nil)
	requireStewardAPIStatus(t, webRead, http.StatusOK)
	if got, want := stewardAPICallOutput(t, f.call(t, conversation, readTool)), decodeJSONMap(t, webRead); !reflect.DeepEqual(got, want) {
		t.Errorf("设置读取与网页不同，工具 %v，网页 %v", got, want)
	}

	const writeTool = "api_correct_release"
	input := correctionBody(1, map[string]any{"title": setChange("合成接口修正标题")})
	input["id"] = env.a
	before := countRows(t, env.application, "SELECT count(*) FROM operations")
	proposal := f.ask(t, conversation, writeTool, input)
	stewardAPIEvent(t, proposal, func(e runtime.Event) bool { return e.ToolStarted != nil && e.ToolStarted.Name == writeTool })
	plan := f.plan(t, proposal, writeTool)
	detail := f.detail(t, conversation)
	if len(detail.Plans) != 1 || detail.Plans[0].Items[0].Tool != writeTool {
		t.Fatalf("数据库中的方案工具不符 %+v", detail.Plans)
	}
	pending := f.call(t, conversation, writeTool)
	if pending.Status != "awaiting_confirmation" || countRows(t, env.application, "SELECT count(*) FROM operations") != before {
		t.Fatalf("确认前已执行，调用 %+v", pending)
	}
	confirmed := f.confirm(t, conversation, plan, nil, nil)
	requireStewardAPIStatus(t, confirmed, http.StatusOK)
	stewardAPIEvent(t, confirmed, func(e runtime.Event) bool { return e.ToolFinished != nil && e.ToolFinished.Status == "succeeded" })
	toolCall := f.call(t, conversation, writeTool)
	got := stewardAPICallOutput(t, toolCall)
	delete(input, "id")
	path := "/api/v1/releases/" + env.a + "/corrections"
	replay := env.application.request(t, http.MethodPatch, path, input, &env.admin, idempotencyHeader(toolCall.IdempotencyKey))
	requireStewardAPIStatus(t, replay, http.StatusOK)
	if want := decodeJSONMap(t, replay); !reflect.DeepEqual(got, want) {
		t.Errorf("用方案幂等键从网页重放返回不同的收据，工具 %v，网页 %v", got, want)
	}
	if countRows(t, env.application, "SELECT count(*) FROM operations") != before+1 {
		t.Error("确认与网页同键重放没有产生恰好一条操作记录")
	}
	after := env.application.request(t, http.MethodGet, "/api/v1/releases/"+env.a, nil, &env.admin, nil)
	requireStewardAPIStatus(t, after, http.StatusOK)
	if title := decodeJSONMap(t, after)["title"]; title != "合成接口修正标题" {
		t.Errorf("网页读取到的标题 %v", title)
	}

	// 按需加载的目录工具只经 call_api 调用，不进模型的工具列表。
	deferred := map[string]bool{}
	for _, d := range apitools.Definitions(http.NewServeMux(), nil, nil, nil) {
		if d.Deferred {
			deferred[d.Name] = true
		}
	}
	if !deferred[readTool] || !deferred[writeTool] {
		t.Fatalf("%s 或 %s 不是延迟定义", readTool, writeTool)
	}
	sawRead, sawWrite := false, false
	for _, raw := range f.modelRequests() {
		var request stewardAPIModelRequest
		if err := json.Unmarshal(raw, &request); err != nil {
			t.Fatal(err)
		}
		names := map[string]bool{}
		for _, item := range request.Tools {
			name := item.Function.Name
			names[name] = true
			if deferred[name] {
				t.Errorf("延迟定义进入模型工具列表 %s", name)
			}
		}
		if !names["find_api"] || !names["call_api"] {
			t.Error("模型工具列表缺少 find_api 或 call_api")
		}
		for _, message := range request.Messages {
			for _, call := range message.Calls {
				if call.Function.Name != "call_api" {
					t.Errorf("模型历史中的函数名 %q，期望 call_api", call.Function.Name)
					continue
				}
				var arguments struct {
					Tool  string         `json:"tool"`
					Input map[string]any `json:"input"`
				}
				if err := json.Unmarshal([]byte(call.Function.Arguments), &arguments); err != nil || arguments.Input == nil {
					t.Fatalf("模型调用没有保留包装。参数 %s，错误 %v", call.Function.Arguments, err)
				}
				switch arguments.Tool {
				case readTool:
					sawRead = true
				case writeTool:
					sawWrite = true
					if arguments.Input["id"] != env.a {
						t.Errorf("历史写入缺目标 %v", arguments)
					}
				}
			}
		}
	}
	if !sawRead || !sawWrite {
		t.Errorf("未观察到当轮读接口与持久化写接口的历史重放，读 %t，写 %t", sawRead, sawWrite)
	}
}

func TestPostgreSQLStewardAPIFailureAndExclusions(t *testing.T) {
	env := newGroupEnvironment(t)
	f := newStewardAPIFixture(t, env.application, env.admin)
	before := countRows(t, env.application, "SELECT count(*) FROM operations")
	const readTool = "api_preview_release_merge"
	unknown := uuid.New()
	page := env.application.request(t, http.MethodGet, "/api/v1/releases/"+unknown+"/merge-preview?source="+env.b, nil, &env.admin, nil)
	requireStewardAPIStatus(t, page, http.StatusNotFound)
	var failure httpserver.APIError
	if err := json.Unmarshal(page.Body.Bytes(), &failure); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		label, requested, stored, code, message string
		input                                   map[string]any
	}{
		{"接口 404", readTool, readTool, failure.Error.Code, failure.Error.Message, map[string]any{"id": unknown, "source": env.b}},
		{"schema 字段错误", "api_correct_release", "api_correct_release", "validation_failed", `["changes"]["title"]["mode"]`, map[string]any{"id": env.a, "expected_revision": 1, "changes": map[string]any{"title": map[string]any{"mode": "unsupported"}}}},
		{"清单外 JSON 接口", "api_get_catalog_stats", "call_api", "validation_failed", "find_api", map[string]any{}},
		{"非 JSON 接口", "api_preview_plugin", "call_api", "validation_failed", "find_api", map[string]any{}},
		{"专用工具不能通过包装间接调用", "correct_release", "call_api", "validation_failed", "find_api", map[string]any{}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			conversation := f.conversation(t, "assistant")
			response := f.ask(t, conversation, tc.requested, tc.input)
			event := stewardAPIEvent(t, response, func(e runtime.Event) bool { return e.ToolFinished != nil })
			call := f.call(t, conversation, tc.stored)
			if event.ToolFinished.Status != "failed" || event.ToolFinished.ErrorCode != tc.code ||
				call.Status != "failed" || call.ErrorCode == nil || *call.ErrorCode != tc.code {
				t.Fatalf("失败未传播。事件 %+v，记录 %+v", event.ToolFinished, call)
			}
			var result struct{ Message string }
			if err := json.Unmarshal(call.Output, &result); err != nil || !strings.Contains(result.Message, tc.message) {
				t.Fatalf("错误未说明字段或业务原因，结果 %s，期望 %q，解析错误 %v", call.Output, tc.message, err)
			}
			if tc.label == "接口 404" && result.Message != tc.message {
				t.Errorf("HTTP 错误消息发生变化，得到 %q，期望 %q", result.Message, tc.message)
			}
			if len(f.detail(t, conversation).Plans) != 0 {
				t.Error("失败调用生成了方案")
			}
		})
	}
	if countRows(t, env.application, "SELECT count(*) FROM operations") != before {
		t.Error("失败调用写入了操作记录")
	}
}

func TestPostgreSQLStewardAPIExternalIdentityAndOrigin(t *testing.T) {
	env := newGroupEnvironment(t)
	const pathSuffix = "/corrections"
	path := "/api/v1/releases/" + env.a + pathSuffix
	input := correctionBody(1, map[string]any{"title": setChange("合成伪造请求")})
	for _, tc := range []struct {
		name, origin, code string
		user               *integrationTestUser
		status             int
	}{
		{"缺失来源", "", "origin_required", &env.admin, http.StatusForbidden},
		{"未经允许的来源", "http://other.example", "origin_forbidden", &env.admin, http.StatusForbidden},
		{"无会话", env.application.origin, "unauthorized", nil, http.StatusUnauthorized},
		{"普通成员", env.application.origin, "forbidden", &env.ordinary, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := idempotencyHeader(uuid.New())
			headers["Origin"] = tc.origin
			headers["X-Request-ID"] = uuid.New()
			headers["X-Internal-User"] = env.admin.id
			headers["X-User-ID"] = env.admin.id
			headers["X-User-Role"] = "admin"
			requireAPIError(t, env.application.request(t, http.MethodPatch, path, input, tc.user, headers), tc.status, tc.code)
		})
	}
	if got := countRows(t, env.application, "SELECT count(*) FROM operations"); got != 0 {
		t.Errorf("被拒绝的外部请求留下 %d 条记录", got)
	}
}

func TestPostgreSQLStewardAPIConversationToolMetadata(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	f := newStewardAPIFixture(t, app, admin)
	conversation := f.conversation(t, "assistant")
	f.askTool(t, conversation, "list_albums", map[string]any{})
	f.ask(t, conversation, "api_get_curation_settings", map[string]any{})
	f.plan(t, f.ask(t, conversation, stewardSourceKeyTool, map[string]any{"id": "fanarttv", "name": "project"}), stewardSourceKeyTool)

	detail := app.request(t, http.MethodGet, stewardAPIConversations+"/"+conversation, nil, &admin, nil)
	requireStewardAPIStatus(t, detail, http.StatusOK)
	var response struct {
		Messages []struct {
			ToolCalls []map[string]json.RawMessage `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	calls := map[string]map[string]json.RawMessage{}
	for _, message := range response.Messages {
		for _, call := range message.ToolCalls {
			var name string
			if err := json.Unmarshal(call["name"], &name); err != nil {
				t.Fatal(err)
			}
			calls[name] = call
		}
	}
	for _, tc := range []struct{ name, label, sensitive string }{
		{"list_albums", "", ""},
		{"api_get_curation_settings", "查看自动整理设置", "false"},
		{stewardSourceKeyTool, "设置来源密钥", "true"},
	} {
		call, ok := calls[tc.name]
		if !ok {
			t.Errorf("会话详情缺少 %s", tc.name)
			continue
		}
		if tc.label == "" {
			if call["label"] != nil || call["sensitive"] != nil {
				t.Errorf("普通工具带有延迟工具的展示字段 %v", call)
			}
			continue
		}
		var label string
		if err := json.Unmarshal(call["label"], &label); err != nil || label != tc.label || string(call["sensitive"]) != tc.sensitive {
			t.Errorf("%s 展示字段不符，label=%q，sensitive=%s，错误 %v", tc.name, label, call["sensitive"], err)
		}
	}
}
