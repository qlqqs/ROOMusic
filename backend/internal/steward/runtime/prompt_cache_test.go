package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

type promptCachePlanStore struct {
	backgroundRunStore
}

func (s *promptCachePlanStore) CreatePlan(ctx context.Context, user, conversation string, items []PlanItem, background ...bool) (Plan, error) {
	plan, err := s.backgroundRunStore.CreatePlan(ctx, user, conversation, items, background...)
	if err == nil {
		last := &s.detail.Messages[len(s.detail.Messages)-1]
		last.ToolCalls[0].Status = "awaiting_confirmation"
	}
	return plan, err
}

func (s *promptCachePlanStore) DecidePlan(ctx context.Context, user, conversation string, decision PlanDecision) error {
	if err := CheckPlanDecision(s.detail, decision); err != nil {
		return err
	}
	if err := s.AcquireConversation(ctx, user, conversation); err != nil {
		return err
	}
	plan := &s.detail.Plans[0]
	plan.Status = "applied"
	plan.Items[0].Decision = "accepted"
	return nil
}

func (s *promptCachePlanStore) PendingExecutions(context.Context, string, string) ([]PlanItem, error) {
	return s.detail.Plans[0].Items, nil
}

func TestPromptCacheConversationWirePrefix(t *testing.T) {
	for _, protocol := range []provider.Protocol{provider.ProtocolResponses, provider.ProtocolOpenAI, provider.ProtocolMessages} {
		t.Run(string(protocol), func(t *testing.T) {
			store := &promptCachePlanStore{}
			registry := runtimeRegistry(t)
			if err := registry.Register(AskUserTool()); err != nil {
				t.Fatal(err)
			}
			executed := 0
			if err := registry.Register(tool.Definition{
				Name: "synthetic_change", MinRole: tool.RoleAdmin, Scope: tool.ScopeShared, Revertible: true,
				Input: json.RawMessage(`{"type":"object","additionalProperties":false}`), Output: json.RawMessage(`{"type":"object"}`),
				Preview: func(context.Context, tool.Caller, json.RawMessage) (tool.Preview, error) {
					return tool.Preview{Target: "合成发行"}, nil
				},
				Handler: func(context.Context, tool.Caller, json.RawMessage) (json.RawMessage, error) {
					executed++
					return json.RawMessage(`{"changed":true}`), nil
				},
			}); err != nil {
				t.Fatal(err)
			}

			respond := func(text string) []provider.Event {
				return []provider.Event{{Type: provider.EventText, Text: text}, modelDone(provider.FinishNormal)}
			}
			replies := [][]provider.Event{
				{modelCall("lookup", `{"query":"合成曲目"}`), modelDone(provider.FinishToolCalls)},
				respond("找到合成曲目"),
				{modelCall(askUserName, `{"question":"选择哪个版本？","options":[{"label":"甲版"},{"label":"乙版"}]}`), modelDone(provider.FinishToolCalls)},
				{modelCall("synthetic_change", `{}`), modelDone(provider.FinishToolCalls)},
				respond("已按方案整理"),
			}
			switch protocol {
			case provider.ProtocolMessages:
				replies[0][1].ProviderBlocks = []provider.OpaqueBlock{
					{Protocol: protocol, Data: json.RawMessage(`{"type":"thinking","thinking":"synthetic","signature":"signed"}`)},
					{Protocol: protocol, Data: json.RawMessage(`{"type":"tool_use","id":"call-lookup","name":"lookup","input":{"query":"合成曲目"}}`)},
				}
			case provider.ProtocolResponses:
				replies[0][1].ProviderBlocks = []provider.OpaqueBlock{
					{Protocol: protocol, Data: json.RawMessage(`{"type":"reasoning","id":"rs-lookup","encrypted_content":"synthetic","summary":[]}`)},
					{Protocol: protocol, Data: json.RawMessage(`{"type":"function_call","call_id":"call-lookup","name":"lookup","arguments":"{\"query\":\"合成曲目\"}"}`)},
				}
			}
			model := &fakeProvider{next: func(_ context.Context, call int, _ provider.Request) ([]provider.Event, error) {
				if call > len(replies) {
					t.Fatalf("意外的模型请求 %d", call)
				}
				return replies[call-1], nil
			}}
			runner := NewRunner(store, registry, slog.New(slog.NewTextHandler(io.Discard, nil)))
			params := runParams(model)
			params.Protocol, params.Endpoint, params.Caller.User.Role = protocol, "http://127.0.0.1", "admin"
			run := func(want EndReason) {
				t.Helper()
				var end EndReason
				if err := runner.Run(t.Context(), params, func(event Event) {
					if event.Type == EventDone {
						end = event.End.Reason
					}
				}); err != nil || end != want {
					t.Fatalf("运行 %q 结束原因 %q，期望 %q；错误 %v", params.Text, end, want, err)
				}
			}

			params.Text, params.Context = "第一轮合成问题", json.RawMessage(`{"page":{"kind":"other","path":"/page-a"}}`)
			run(EndCompleted)
			params.Text, params.Context = "第二轮合成问题", json.RawMessage(`{"page":{"kind":"other","path":"/page-b"}}`)
			run(EndAwaitingAnswer)
			if !awaitingAnswer(store.detail.Messages) {
				t.Fatal("ask_user 的结果未保存为等待作答")
			}
			params.Text, params.Context = "我选甲版", json.RawMessage(`{"page":{"path":"/page-b","kind":"other"}}`)
			run(EndAwaitingConfirmation)
			if len(store.detail.Plans) != 1 || len(store.detail.Plans[0].Items) != 1 || executed != 0 {
				t.Fatalf("确认前方案状态错误：%+v，执行 %d 次", store.detail.Plans, executed)
			}
			plan := store.detail.Plans[0]
			params.Text, params.Context, params.Continue = "", nil, true
			params.Decision = &PlanDecision{PlanID: plan.ID, Digest: plan.Digest, AcceptedItemIDs: []string{plan.Items[0].ID}}
			run(EndCompleted)
			if executed != 1 || len(model.requests) != len(replies) {
				t.Fatalf("确认后执行 %d 次，模型请求 %d 次", executed, len(model.requests))
			}

			var previous promptCacheWireRequest
			for i, request := range model.requests {
				if request.PromptCacheKey != params.ConversationID {
					t.Errorf("第 %d 次请求缓存键 = %q，期望会话 ID %q", i+1, request.PromptCacheKey, params.ConversationID)
				}
				wire := encodePromptCacheHistory(t, protocol, params.Endpoint, request)
				if i > 0 {
					if !bytes.Equal(previous.system, wire.system) || !bytes.Equal(previous.tools, wire.tools) {
						t.Errorf("第 %d、%d 次请求的系统提示或工具定义发生变化", i, i+1)
					}
					if len(previous.messages) >= len(wire.messages) {
						t.Errorf("第 %d、%d 次请求的消息数 = %d、%d，期望严格追加", i, i+1, len(previous.messages), len(wire.messages))
					} else {
						for j, message := range previous.messages {
							if !bytes.Equal(message, wire.messages[j]) {
								t.Errorf("第 %d、%d 次请求的第 %d 条消息破坏前缀\n前：%s\n后：%s", i, i+1, j+1, message, wire.messages[j])
							}
						}
					}
				}
				previous = wire
			}
			assertPromptCachePageContext(t, model.requests[len(model.requests)-1].Messages)
		})
	}
}

type promptCacheWireRequest struct {
	system, tools json.RawMessage
	messages      []json.RawMessage
}

func encodePromptCacheHistory(t *testing.T, protocol provider.Protocol, endpoint string, request provider.Request) promptCacheWireRequest {
	t.Helper()
	raw, err := provider.EncodeRequest(protocol, endpoint, request)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		System       json.RawMessage   `json:"system"`
		Instructions json.RawMessage   `json:"instructions"`
		Tools        json.RawMessage   `json:"tools"`
		Messages     []json.RawMessage `json:"messages"`
		Input        []json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	result := promptCacheWireRequest{system: body.System, tools: body.Tools, messages: body.Messages}
	switch protocol {
	case provider.ProtocolResponses:
		result.system, result.messages = body.Instructions, body.Input
	case provider.ProtocolOpenAI:
		if len(body.Messages) == 0 || !bytes.Contains(body.Messages[0], []byte(`"role":"system"`)) {
			t.Fatalf("缺少 Chat 系统消息：%s", raw)
		}
		result.system, result.messages = body.Messages[0], body.Messages[1:]
	case provider.ProtocolMessages:
		for i, rawMessage := range body.Messages {
			var message map[string]json.RawMessage
			if err := json.Unmarshal(rawMessage, &message); err != nil {
				t.Fatal(err)
			}
			var blocks []map[string]json.RawMessage
			if err := json.Unmarshal(message["content"], &blocks); err != nil {
				t.Fatal(err)
			}
			// 会话每步追加后，消息上的缓存断点随末尾块移动。
			for _, block := range blocks {
				delete(block, "cache_control")
			}
			content, err := json.Marshal(blocks)
			if err != nil {
				t.Fatal(err)
			}
			message["content"] = content
			normalized, err := json.Marshal(message)
			if err != nil {
				t.Fatal(err)
			}
			result.messages[i] = normalized
		}
	}
	if len(result.system) == 0 || len(result.tools) == 0 || len(result.messages) == 0 {
		t.Fatalf("缺少系统提示、工具或对话内容：%s", raw)
	}
	return result
}

func assertPromptCachePageContext(t *testing.T, messages []provider.Message) {
	t.Helper()
	want := []struct{ text, page string }{
		{"第一轮合成问题", "/page-a"},
		{"第二轮合成问题", "/page-b"},
		{"我选甲版", ""},
	}
	var users []provider.Message
	for _, message := range messages {
		if message.Role == provider.RoleUser {
			users = append(users, message)
		}
	}
	if len(users) != len(want) {
		t.Fatalf("用户消息数 = %d，期望 %d", len(users), len(want))
	}
	for i, entry := range want {
		blocks := users[i].Content
		if len(blocks) == 0 || blocks[0].Text != entry.text {
			t.Fatalf("第 %d 条用户消息内容错误：%+v", i+1, blocks)
		}
		if entry.page == "" {
			if len(blocks) != 1 {
				t.Errorf("重复的页面上下文应省略：%+v", blocks)
			}
		} else if len(blocks) != 2 || !strings.Contains(blocks[1].Text, `<roomusic-source kind="page_context">`) ||
			!strings.Contains(blocks[1].Text, `"path":"`+entry.page+`"`) {
			t.Errorf("第 %d 条用户消息未保留原页面上下文 %q：%+v", i+1, entry.page, blocks)
		}
	}
}

func TestPromptCacheSummaryWire(t *testing.T) {
	for _, protocol := range []provider.Protocol{provider.ProtocolResponses, provider.ProtocolOpenAI, provider.ProtocolMessages} {
		t.Run(string(protocol), func(t *testing.T) {
			model := &fakeProvider{next: func(context.Context, int, provider.Request) ([]provider.Event, error) {
				return []provider.Event{{Type: provider.EventText, Text: "合成摘要"}, modelDone(provider.FinishNormal)}, nil
			}}
			params := runParams(model)
			params.Protocol, params.Endpoint = protocol, "http://127.0.0.1"
			state := runState{params: params, logger: slog.New(slog.DiscardHandler)}
			summary, err := state.generateSummary(t.Context(), c10History(t, 0)[:4])
			if err != nil || summary.Text != "合成摘要" || len(model.requests) != 1 {
				t.Fatalf("摘要 = %+v，模型请求数 = %d，错误 = %v", summary, len(model.requests), err)
			}
			assertOneShotPromptCacheWire(t, params, model.requests[0], "steward-summary")
		})
	}
}

func TestPromptCacheReviewWire(t *testing.T) {
	for _, mode := range []struct {
		name       string
		background bool
		end        EndReason
	}{
		{"interactive", false, EndAwaitingConfirmation},
		{"background", true, ""},
	} {
		for _, protocol := range []provider.Protocol{provider.ProtocolResponses, provider.ProtocolOpenAI, provider.ProtocolMessages} {
			t.Run(mode.name+"/"+string(protocol), func(t *testing.T) {
				model := &fakeProvider{next: func(context.Context, int, provider.Request) ([]provider.Event, error) {
					return []provider.Event{
						modelCall("submit_review", `{"items":[{"item_id":"item-1","decision":"needs_human_confirmation","risk":"high","reasons":["需要人工核对"]}]}`),
						modelDone(provider.FinishToolCalls),
					}, nil
				}}
				params := runParams(model)
				params.Protocol, params.Endpoint = protocol, "http://127.0.0.1"
				params.Background, params.Caller.User.Role = mode.background, "admin"
				params.Escalate = func(context.Context, PlanItem, Review, ReviewItem) (string, error) {
					return "synthetic-exception", nil
				}
				store := &backgroundRunStore{}
				plan, err := store.CreatePlan(t.Context(), params.Caller.User.ID, params.ConversationID, []PlanItem{{
					Tool: "synthetic_change", Input: json.RawMessage(`{}`), Revertible: true, CallID: "synthetic-call",
				}}, mode.background)
				if err != nil {
					t.Fatal(err)
				}
				logger := slog.New(slog.DiscardHandler)
				runner := NewRunner(store, backgroundSharedRegistry(t), logger).WithReviewEvidence(func(context.Context, tool.Caller, PlanItem) (ReviewEvidenceFacts, error) {
					return ReviewEvidenceFacts{Targets: json.RawMessage(`[]`)}, nil
				})
				state := runState{Runner: runner, params: params, logger: logger, sink: func(Event) {}}
				_, end, err := state.reviewPlan(t.Context(), plan)
				if err != nil || end != mode.end || len(model.requests) != 1 {
					t.Fatalf("审查结束原因 = %q，期望 %q；模型请求数 = %d，错误 = %v", end, mode.end, len(model.requests), err)
				}
				assertOneShotPromptCacheWire(t, params, model.requests[0], "steward-review")
			})
		}
	}
}

func assertOneShotPromptCacheWire(t *testing.T, params RunParams, request provider.Request, wantKey string) {
	t.Helper()
	raw, err := provider.EncodeRequest(params.Protocol, params.Endpoint, request)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if params.Protocol != provider.ProtocolMessages {
		var key string
		if err := json.Unmarshal(body["prompt_cache_key"], &key); err != nil || key != wantKey {
			t.Errorf("prompt_cache_key = %s，期望 %q", body["prompt_cache_key"], wantKey)
		}
		return
	}
	if key, ok := body["prompt_cache_key"]; ok || request.PromptCacheKey != "" {
		t.Errorf("Messages 请求包含缓存键，内部 = %q，请求体 = %s", request.PromptCacheKey, key)
	}
	var system []struct {
		CacheControl map[string]string `json:"cache_control"`
	}
	if err := json.Unmarshal(body["system"], &system); err != nil || len(system) != 1 ||
		!reflect.DeepEqual(system[0].CacheControl, map[string]string{"type": "ephemeral"}) {
		t.Errorf("Messages 系统提示词缺少 ephemeral 缓存标记：%s", body["system"])
	}
	var messages []struct {
		Content []map[string]json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(body["messages"], &messages); err != nil || len(messages) != 1 || len(messages[0].Content) == 0 {
		t.Fatalf("Messages 一次性请求的消息结构错误：%s", body["messages"])
	}
	for _, block := range messages[0].Content {
		if control, ok := block["cache_control"]; ok {
			t.Errorf("Messages 一次性请求的消息带缓存标记：%s", control)
		}
	}
}

func TestPromptCacheUsageLogAndAssistantMessage(t *testing.T) {
	for _, name := range []string{"known", "missing"} {
		t.Run(name, func(t *testing.T) {
			cached, written, reasoning := int64(19), int64(0), int64(3)
			usage := modelUsage(30, 8)
			wantLog := map[string]any{"cached_input_tokens": nil, "cache_write_tokens": nil, "reasoning_tokens": nil}
			if name == "known" {
				usage.Usage.CachedInputTokens, usage.Usage.CacheWriteTokens, usage.Usage.ReasoningTokens = &cached, &written, &reasoning
				wantLog = map[string]any{
					"cached_input_tokens": float64(cached), "cache_write_tokens": float64(written), "reasoning_tokens": float64(reasoning),
				}
			}
			model := &fakeProvider{next: func(context.Context, int, provider.Request) ([]provider.Event, error) {
				return []provider.Event{{Type: provider.EventText, Text: "合成回复"}, usage, modelDone(provider.FinishNormal)}, nil
			}}
			var logs bytes.Buffer
			var events []*provider.Usage
			store := &memoryRunStore{}
			err := NewRunner(store, tool.NewRegistry(), slog.New(slog.NewJSONHandler(&logs, nil))).Run(t.Context(), runParams(model), func(e Event) {
				if e.Type == EventUsage {
					events = append(events, e.Usage)
				}
			})
			if err != nil || len(events) != 1 || !reflect.DeepEqual(events[0], usage.Usage) || len(store.detail.Messages) != 2 {
				t.Fatalf("运行错误 %v，用量事件 %+v，消息数 %d", err, events, len(store.detail.Messages))
			}
			message := store.detail.Messages[1]
			got := provider.Usage{InputTokens: message.InputTokens, OutputTokens: message.OutputTokens, CachedInputTokens: message.CachedInputTokens,
				CacheWriteTokens: message.CacheWriteTokens, ReasoningTokens: message.ReasoningTokens}
			if message.Role != "assistant" || !reflect.DeepEqual(&got, usage.Usage) {
				t.Errorf("助手消息未保存全部用量：%+v", message)
			}
			count := 0
			for _, line := range bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n")) {
				var record map[string]any
				if err := json.Unmarshal(line, &record); err != nil {
					t.Fatal(err)
				}
				if record["event"] == "steward.run.finished" && (record["input_tokens"] != float64(30) || record["output_tokens"] != float64(8)) {
					t.Errorf("运行用量累计应只按输入和输出计：%v", record)
				}
				if record["event"] != "steward.model.usage" {
					continue
				}
				count++
				for field, want := range wantLog {
					if got, ok := record[field]; !ok || got != want {
						t.Errorf("用量日志 %s = %v（存在 %t），期望 %v", field, got, ok, want)
					}
				}
			}
			if count != 1 {
				t.Errorf("模型用量日志数 = %d，期望 1", count)
			}
		})
	}
}
