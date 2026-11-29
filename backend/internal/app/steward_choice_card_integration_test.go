package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/memory"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestPostgreSQLStewardQuestionRound(t *testing.T) {
	env := newGroupEnvironment(t)
	f := newStewardAPIFixture(t, env.application, env.admin)
	const question = "同类合成专辑采用哪一个年份？"
	ask := stewardAPIStep{"ask_user", map[string]any{"question": question, "options": []map[string]string{{"label": "首发年份"}, {"label": "版本年份"}}}}
	extra := stewardAPIStep{"ask_user", map[string]any{"question": "第二个问题", "options": ask.input["options"]}}
	specialized := stewardAPIStep{"correct_release", map[string]any{
		"release_id": env.a, "expected_revision": 1, "changes": map[string]any{"title": setChange("不应写入的标题")},
	}}
	apiInput := correctionBody(1, map[string]any{"title": setChange("不应调用的接口")})
	apiInput["id"] = env.a
	api := stewardAPIStep{"call_api", map[string]any{"tool": "api_correct_release", "input": apiInput}}
	for _, mode := range []string{"assistant", "steward"} {
		t.Run(mode, func(t *testing.T) {
			id := f.conversation(t, mode)
			before := len(f.modelRequests())
			beforeOperations := countRows(t, env.application, "SELECT count(*) FROM operations")
			response := f.askBatches(t, id, "请确认年份", []stewardAPIStep{specialized, ask, api, extra})
			events := choiceRunEvents(t, response)
			done := events[len(events)-1]
			if done.End == nil || done.End.Reason != runtime.EndAwaitingAnswer || done.Step != 1 {
				t.Fatalf("提问后应结束第一步：%s", response.Body)
			}
			if len(f.modelRequests()) != before+1 {
				t.Fatal("收到用户答案前请求了后续模型步骤")
			}
			var firstRequest stewardAPIModelRequest
			if err := json.Unmarshal(f.modelRequests()[before], &firstRequest); err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(firstRequest.Tools, func(definition stewardAPIWireCall) bool { return definition.Function.Name == "ask_user" }) {
				t.Fatal("主模型工具列表缺少 ask_user")
			}
			detail := f.detail(t, id)
			if len(detail.Plans) != 0 || countRows(t, env.application, "SELECT count(*) FROM operations") != beforeOperations {
				t.Fatalf("提问同一步生成了方案或写入：%+v", detail.Plans)
			}
			type callState struct{ name, status, code, message string }
			var calls []callState
			for _, message := range detail.Messages {
				for _, call := range message.ToolCalls {
					state := callState{name: call.Name, status: call.Status}
					if call.ErrorCode != nil {
						state.code = *call.ErrorCode
						var output struct{ Message string }
						if err := json.Unmarshal(call.Output, &output); err != nil {
							t.Fatal(err)
						}
						state.message = output.Message
					}
					if call.Name == "ask_user" && call.Status == "succeeded" && (!call.Untrusted || !bytes.Contains(call.Input, []byte(question)) || string(call.Output) != `{"awaiting_answer":true}`) {
						t.Fatalf("成功提问的存储记录错误：%+v，结果 %s", call, call.Output)
					}
					calls = append(calls, state)
				}
			}
			const writeBlocked = "提问的步骤不能同时写入，请等待用户回答"
			want := []callState{
				{"correct_release", "failed", string(tool.CodeInvalidInput), writeBlocked},
				{"ask_user", "succeeded", "", ""},
				{"api_correct_release", "failed", string(tool.CodeInvalidInput), writeBlocked},
				{"ask_user", "failed", string(tool.CodeInvalidInput), "每轮只能问一个问题"},
			}
			if !slices.Equal(calls, want) {
				t.Fatalf("同一步的工具结果为 %+v，期望 %+v", calls, want)
			}

			requireAPIError(t, env.application.request(t, http.MethodPost, stewardAPIConversations+"/"+id+"/continue", nil, &env.admin, nil), http.StatusConflict, "nothing_to_continue")
			if len(f.modelRequests()) != before+1 {
				t.Fatal("继续接口在等待回答时请求了模型")
			}

			answer := "首发年份"
			if mode == "steward" {
				answer = "这一批用作品首发年份"
			}
			response = f.askBatches(t, id, answer)
			stewardAPIEvent(t, response, func(e runtime.Event) bool { return e.End != nil && e.End.Reason == runtime.EndCompleted })
			requests := f.modelRequests()
			if len(requests) != before+2 {
				t.Fatalf("回答后模型请求数为 %d，原有 %d", len(requests), before)
			}
			var request stewardAPIModelRequest
			if err := json.Unmarshal(requests[before+1], &request); err != nil {
				t.Fatal(err)
			}
			if len(request.Messages) == 0 {
				t.Fatal("回答后模型请求没有消息")
			}
			hasQuestion := false
			for _, message := range request.Messages {
				for _, call := range message.Calls {
					if message.Role == "assistant" && call.Function.Name == "ask_user" && strings.Contains(call.Function.Arguments, question) {
						hasQuestion = true
					}
				}
			}
			last := request.Messages[len(request.Messages)-1]
			var userText string
			if err := json.Unmarshal(last.Content, &userText); err != nil || last.Role != "user" || userText != answer || !hasQuestion {
				t.Fatalf("模型历史缺少提问或普通用户回答：%s，解码错误 %v", requests[before+1], err)
			}
		})
	}
}

func TestPostgreSQLStewardRememberRunsDirectly(t *testing.T) {
	env := newGroupEnvironment(t)
	f := newStewardAPIFixture(t, env.application, env.admin)
	const memoriesPath = "/api/v1/me/steward/memories"
	for _, mode := range []string{"assistant", "steward"} {
		t.Run(mode, func(t *testing.T) {
			id := f.conversation(t, mode)
			var before memory.List
			getJSON(t, env.application, &env.admin, memoriesPath, &before)
			content := mode + " 下统一按作品首发年份排序，便于核对。"
			save := func(input map[string]any) string {
				t.Helper()
				requestCount := len(f.modelRequests())
				response := f.askTool(t, id, "remember", input)
				events := choiceRunEvents(t, response)
				for _, event := range events {
					if event.Plan != nil || event.Type == runtime.EventReviewStarted || event.Type == runtime.EventReviewFinished {
						t.Fatalf("保存个人记忆进入了方案或审查：%s", response.Body)
					}
				}
				if done := events[len(events)-1].End; done == nil || done.Reason != runtime.EndCompleted {
					t.Fatalf("保存后未完成本轮：%s", response.Body)
				}
				if len(f.modelRequests()) != requestCount+2 || len(f.detail(t, id).Plans) != 0 {
					t.Fatal("保存后应直接把结果交回主模型且不生成方案")
				}
				call := f.call(t, id, "remember")
				item := stewardAPICallOutput(t, call)
				key, ok := item["id"].(string)
				if !ok || !uuid.Valid(key) || item["content"] != input["content"] {
					t.Fatalf("记忆结果与输入不符：%v", item)
				}
				return key
			}
			key := save(map[string]any{"content": content})
			updated := content + "保留版本注记。"
			if got := save(map[string]any{"id": key, "content": updated}); got != key {
				t.Fatalf("更新应保留编号 %s，得到 %s", key, got)
			}
			var after memory.List
			getJSON(t, env.application, &env.admin, memoriesPath, &after)
			if len(after.Items) != len(before.Items)+1 || !slices.ContainsFunc(after.Items, func(item memory.Item) bool {
				return item.ID == key && item.Content == updated
			}) {
				t.Fatalf("记忆列表未保存新增和更新：%+v", after.Items)
			}
		})
	}
}

func TestPostgreSQLStewardBackgroundOmitsQuestionAndMemory(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	const preference = "合成后台记忆标记"
	requireStewardAPIStatus(t, app.request(t, http.MethodPost, "/api/v1/me/steward/memories", map[string]string{"content": preference}, &admin, nil), http.StatusCreated)
	store := runtime.NewStore(app.database)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	conversation, err := store.CreateCurationConversation(ctx, admin.id, "合成后台会话", "synthetic-model")
	if err != nil {
		t.Fatal(err)
	}
	model := &choiceBackgroundModel{}
	run, err := app.app.steward.Start(ctx, runtime.RunParams{
		Background: true, SkipMemory: true, ConversationID: conversation.ID, Text: "检查合成整理项",
		Caller:   tool.Caller{User: identity.User{ID: admin.id, Role: "admin"}, Source: tool.SourceCuration, Mode: "steward"},
		Provider: model, Model: "synthetic-model",
	})
	if err != nil {
		t.Fatal(err)
	}
	end, err := run.Wait(ctx)
	if err != nil || end.Reason != runtime.EndCompleted {
		t.Fatalf("后台模型未完成：%+v，错误 %v", end, err)
	}
	if len(model.requests) != 1 {
		t.Fatalf("后台模型请求数 %d，期望 1", len(model.requests))
	}
	request := model.requests[0]
	for _, definition := range request.Tools {
		if definition.Name == "ask_user" || definition.Name == "remember" {
			t.Errorf("后台模型提供了个人工具 %s", definition.Name)
		}
	}
	wire, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(wire, []byte(preference)) {
		t.Fatal("后台模型请求包含本人记忆")
	}
}

type choiceBackgroundModel struct{ requests []provider.Request }

func (m *choiceBackgroundModel) Stream(ctx context.Context, request provider.Request) (provider.Stream, error) {
	m.requests = append(m.requests, request)
	return (c10SampleModel{}).Stream(ctx, request)
}

func TestPostgreSQLStewardWriteFlags(t *testing.T) {
	env := newGroupEnvironment(t)
	f := newStewardAPIFixtureWithReview(t, env.application, env.admin, "approved")
	id := f.conversation(t, "steward")
	const preference = "合成审查记忆标记"
	requireStewardAPIStatus(t, env.application.request(t, http.MethodPost, "/api/v1/me/steward/memories", map[string]string{"content": preference}, &env.admin, nil), http.StatusCreated)

	verify := func(name string, response *httptest.ResponseRecorder, write bool, count int) {
		t.Helper()
		events := choiceRunEvents(t, response)
		var starts []int
		approvedAt, finishedAt := -1, -1
		for i, event := range events {
			if event.Started != nil && event.Started.Name == name {
				starts = append(starts, i)
				if (event.Started.Write != nil) != write || (write && !*event.Started.Write) {
					t.Fatalf("%s 的 tool_started 写入标记不符：%s", name, response.Body)
				}
			}
			if event.Review != nil && slices.ContainsFunc(event.Review.Items, func(item runtime.ReviewItem) bool { return item.Decision == "approved" }) {
				approvedAt = i
			}
			if event.ToolFinished != nil && event.ToolFinished.Status == "succeeded" {
				finishedAt = i
			}
		}
		if len(starts) != count {
			t.Fatalf("%s 的开始事件数为 %d，期望 %d：%s", name, len(starts), count, response.Body)
		}
		if count == 2 && !(starts[0] < approvedAt && approvedAt < starts[1] && starts[1] < finishedAt) {
			t.Fatalf("批准后实际写入应发第二次 tool_started 并成功结束：%s", response.Body)
		}
		var detail struct {
			Messages []struct {
				ToolCalls []struct {
					Name  string `json:"name"`
					Write *bool  `json:"write"`
				} `json:"tool_calls"`
			} `json:"messages"`
		}
		getJSON(t, env.application, &env.admin, stewardAPIConversations+"/"+id, &detail)
		for _, message := range detail.Messages {
			for _, call := range message.ToolCalls {
				if call.Name == name {
					if (call.Write != nil) != write || (write && !*call.Write) {
						t.Fatalf("%s 的历史写入标记不符：%+v", name, call)
					}
					return
				}
			}
		}
		t.Fatalf("历史缺少 %s", name)
	}

	verify("correct_release", f.askTool(t, id, "correct_release", map[string]any{
		"release_id": env.a, "expected_revision": 1, "changes": map[string]any{"title": setChange("专用工具修正标题")},
		"basis": map[string]string{"source": "external", "note": "合成标题依据"},
	}), true, 2)
	apiInput := correctionBody(1, map[string]any{"title": setChange("接口工具修正标题")})
	apiInput["id"] = env.b
	verify("api_correct_release", f.ask(t, id, "api_correct_release", apiInput), true, 2)
	verify("api_preview_artist_link", f.ask(t, id, "api_preview_artist_link", map[string]any{
		"id": uuid.New(), "url": "https://musicbrainz.org/artist/" + uuid.New(),
	}), false, 1)
	verify("api_get_curation_settings", f.ask(t, id, "api_get_curation_settings", map[string]any{}), false, 1)
	verify("remember", f.askTool(t, id, "remember", map[string]any{"content": "检查写入标记用的合成记忆"}), false, 1)
	verify("control_playback", f.askTool(t, id, "control_playback", map[string]any{"zone_id": uuid.New(), "action": "pause"}), false, 1)

	reviews, sawMainMemory := 0, false
	for _, raw := range f.modelRequests() {
		var request stewardAPIModelRequest
		if err := json.Unmarshal(raw, &request); err != nil {
			t.Fatal(err)
		}
		if request.Model != "parity-review" {
			sawMainMemory = sawMainMemory || bytes.Contains(raw, []byte(preference))
			continue
		}
		reviews++
		if bytes.Contains(raw, []byte(preference)) || len(request.Tools) != 1 || request.Tools[0].Function.Name != "submit_review" {
			t.Errorf("独立审查收到个人记忆或额外工具：%s", raw)
		}
	}
	if reviews != 2 || !sawMainMemory {
		t.Fatalf("独立审查数为 %d，主模型收到记忆 %t", reviews, sawMainMemory)
	}
}

type choiceRunEvent struct {
	runtime.Event
	Started *struct {
		Name  string `json:"name"`
		Write *bool  `json:"write"`
	} `json:"tool_started"`
}

func choiceRunEvents(t *testing.T, response *httptest.ResponseRecorder) []choiceRunEvent {
	t.Helper()
	var events []choiceRunEvent
	for _, line := range strings.Split(response.Body.String(), "\n") {
		if raw, ok := strings.CutPrefix(line, "data: "); ok {
			var event choiceRunEvent
			if err := json.Unmarshal([]byte(raw), &event); err != nil {
				t.Fatal(err)
			}
			events = append(events, event)
		}
	}
	if len(events) == 0 {
		t.Fatalf("没有运行事件：%s", response.Body)
	}
	return events
}
