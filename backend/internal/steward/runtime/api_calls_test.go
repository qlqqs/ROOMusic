package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func apiReplayRegistry(t *testing.T) *tool.Registry {
	t.Helper()
	mux := http.NewServeMux()
	for _, pattern := range []string{"GET /api/v1/system/version", "GET /api/v1/system/about"} {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"synthetic":true}`) })
	}
	registry := runtimeRegistry(t)
	for _, definition := range apitools.Definitions(mux, nil, nil, nil) {
		if err := registry.Register(definition); err != nil {
			t.Fatal(err)
		}
	}
	return registry
}

const (
	apiReplayVersion = "api_get_system_version"
	apiReplayAbout   = "api_get_system_about"
	apiReplayKey     = "api_set_source_key"
)

type messagesAPIBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Text      string          `json:"text,omitempty"`
	Thinking  string          `json:"thinking,omitempty"`
	Signature string          `json:"signature,omitempty"`
}

type messagesAPIView struct {
	Thinking *struct {
		Type string `json:"type"`
	} `json:"thinking"`
	Messages []struct {
		Role    string             `json:"role"`
		Content []messagesAPIBlock `json:"content"`
	} `json:"messages"`
}

func messagesAPIReply(w io.Writer, reason string, blocks ...messagesAPIBlock) {
	fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{}}\n\n")
	for i, block := range blocks {
		raw, _ := json.Marshal(block)
		fmt.Fprintf(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":%d,\"content_block\":%s}\n\n", i, raw)
		fmt.Fprintf(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":%d}\n\n", i)
	}
	fmt.Fprintf(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":%q}}\n\n", reason)
	fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
}

func TestPostgreSQLStewardAPIMessagesReplayAndSecretThinking(t *testing.T) {
	_, store, _, admin := runtimeDatabase(t)
	conversation, err := store.CreateConversation(t.Context(), admin, "合成协议历史", "synthetic-model")
	mustStore(t, err)

	const value = "synthetic-model-filled-Z832"
	signed := messagesAPIBlock{Type: "thinking", Thinking: "合成思考", Signature: "signed-original"}
	var mu sync.Mutex
	var wire []json.RawMessage
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			t.Error(err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		mu.Lock()
		wire = append(wire, raw)
		step := len(wire)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		switch step {
		case 1:
			messagesAPIReply(w, "tool_use", signed,
				messagesAPIBlock{Type: "text", Text: "前置说明"},
				messagesAPIBlock{Type: "tool_use", ID: "wrapped-1", Name: "call_api", Input: json.RawMessage(`{"tool":"api_get_system_version","input":{}}`)},
				messagesAPIBlock{Type: "tool_use", ID: "ordinary-2", Name: "lookup", Input: json.RawMessage(`{"query":"合成"}`)},
				messagesAPIBlock{Type: "tool_use", ID: "direct-3", Name: apiReplayAbout, Input: json.RawMessage(`{}`)})
		case 3:
			messagesAPIReply(w, "tool_use",
				messagesAPIBlock{Type: "thinking", Thinking: "将被丢弃的思考", Signature: "discarded-signature"},
				messagesAPIBlock{Type: "tool_use", ID: "user-only-4", Name: "call_api", Input: json.RawMessage(`{"tool":"api_set_source_key","input":{"id":"fanarttv","name":"project","key":"` + value + `"}}`)})
		default:
			messagesAPIReply(w, "end_turn", messagesAPIBlock{Type: "text", Text: "合成回复"})
		}
	}))
	defer server.Close()
	model, err := provider.NewMessages(server.Client(), server.URL, "")
	mustStore(t, err)
	params := runParams(model)
	params.Caller.User = identity.User{ID: admin, Role: "admin"}
	params.ConversationID, params.Protocol, params.Endpoint, params.ReasoningEffort = conversation.ID, provider.ProtocolMessages, server.URL, "high"
	runner := NewRunner(store, apiReplayRegistry(t), slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, prompt := range []string{"正常的工具调用", "错误填写用户字段", "下一条用户消息"} {
		params.Text = prompt
		var end EndReason
		mustStore(t, runner.Run(t.Context(), params, func(event Event) {
			if event.End != nil {
				end = event.End.Reason
			}
			encoded, err := json.Marshal(event)
			if err != nil || bytes.Contains(encoded, []byte(value)) {
				t.Errorf("事件包含秘密或无法编码，错误 %v", err)
			}
		}))
		if end != EndCompleted {
			t.Fatalf("运行未结束，原因 %s", end)
		}
	}

	mu.Lock()
	requests := append([]json.RawMessage(nil), wire...)
	mu.Unlock()
	if len(requests) != 5 {
		t.Fatalf("期望五次模型请求，得到 %d", len(requests))
	}
	for i, raw := range requests {
		if bytes.Contains(raw, []byte(value)) || bytes.Contains(raw, []byte("discarded-signature")) {
			t.Errorf("第 %d 次请求包含已丢弃的秘密或思考签名", i+1)
		}
		var req messagesAPIView
		mustStore(t, json.Unmarshal(raw, &req))
		adaptive := req.Thinking != nil && req.Thinking.Type == "adaptive"
		if adaptive != (i != 3) {
			t.Errorf("第 %d 次请求 adaptive=%t", i+1, adaptive)
		}
		if i >= 1 {
			assertSignedAPIReplay(t, req, signed)
		}
	}
	var rejected messagesAPIView
	mustStore(t, json.Unmarshal(requests[3], &rejected))
	foundFailure := false
	for _, message := range rejected.Messages {
		for _, block := range message.Content {
			foundFailure = foundFailure || block.Type == "tool_result" && block.ToolUseID == "user-only-4"
		}
	}
	if !foundFailure {
		t.Error("已脱敏调用的结果 ID 丢失")
	}

	detail, err := store.GetConversation(t.Context(), admin, conversation.ID)
	mustStore(t, err)
	var storedNames []string
	for _, message := range detail.Messages {
		for _, call := range message.ToolCalls {
			storedNames = append(storedNames, call.Name)
			if call.Name == apiReplayKey && (call.Status != "failed" || call.ErrorCode == nil || *call.ErrorCode != "validation_failed" || len(message.ProviderBlocks) != 0 ||
				bytes.Contains(call.Input, []byte(value)) || bytes.Contains(message.Content, []byte(value))) {
				t.Errorf("禁止的用户字段值或协议块进入持久化记录，调用状态 %s，协议块长度 %d", call.Status, len(message.ProviderBlocks))
			}
		}
	}
	if !slices.Equal(storedNames, []string{apiReplayVersion, "lookup", apiReplayAbout, apiReplayKey}) {
		t.Errorf("持久化调用名称或顺序不符 %v", storedNames)
	}
}

func assertSignedAPIReplay(t *testing.T, req messagesAPIView, signed messagesAPIBlock) {
	t.Helper()
	var original []messagesAPIBlock
	var ids []string
	for _, message := range req.Messages {
		for _, block := range message.Content {
			if block.ID == "wrapped-1" {
				original = message.Content
			}
			if slices.Contains([]string{"wrapped-1", "ordinary-2", "direct-3"}, block.ToolUseID) {
				ids = append(ids, block.ToolUseID)
			}
		}
	}
	if len(original) != 5 || !reflect.DeepEqual(original[0], signed) || original[1].Type != "text" || original[1].Text != "前置说明" {
		t.Fatalf("签名或文本在重放中变化，历史块 %v", original)
	}
	for i, want := range []struct{ id, name, endpoint string }{
		{"wrapped-1", "call_api", apiReplayVersion},
		{"ordinary-2", "lookup", ""},
		{"direct-3", "call_api", apiReplayAbout},
	} {
		call := original[i+2]
		if call.Type != "tool_use" || call.ID != want.id || call.Name != want.name {
			t.Errorf("重放调用顺序或函数名错误，得到 %+v，期望 %+v", call, want)
		}
		if want.endpoint != "" {
			assertReplayEnvelope(t, call.Input, want.endpoint)
		}
	}
	if !slices.Equal(ids, []string{"wrapped-1", "ordinary-2", "direct-3"}) {
		t.Errorf("结果 ID 或顺序变化 %v", ids)
	}
}

func assertReplayEnvelope(t *testing.T, raw json.RawMessage, want string) {
	t.Helper()
	var input struct {
		Tool  string          `json:"tool"`
		Input json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(raw, &input); err != nil || input.Tool != want || string(input.Input) != "{}" {
		t.Errorf("重放调用参数 %s，期望 %s 及空参数对象，错误 %v", raw, want, err)
	}
}

func TestStewardAPICompactedModelHistory(t *testing.T) {
	history := c10History(t, 0)
	history[7].Content = oversizedHistoryText(t, provider.RoleAssistant, "较早的大批量查询", 103000)
	// 第 4 回合保留在压缩后的历史中。这里用旧协议块模拟早期保存的真实工具名。
	const retained = 13
	var content messageContent
	mustStore(t, json.Unmarshal(history[retained].Content, &content))
	content.Origin = providerOrigin{Protocol: provider.ProtocolMessages, Endpoint: "http://synthetic.invalid", Model: "synthetic-model"}
	content.Content[0].ToolCall.Name = apiReplayVersion
	content.Content[0].ToolCall.Arguments = json.RawMessage(`{}`)
	content.ProviderBlocks = []provider.OpaqueBlock{
		{Protocol: provider.ProtocolMessages, Data: json.RawMessage(`{"type":"thinking","thinking":"合成旧思考","signature":"legacy-signature"}`)},
		{Protocol: provider.ProtocolMessages, Data: json.RawMessage(`{"type":"tool_use","id":"call-4","name":"api_get_system_version","input":{}}`)},
	}
	oldInput, err := messageInput(content, provider.Usage{}, nil)
	mustStore(t, err)
	history[retained].Content, history[retained].ProviderBlocks = oldInput.Content, oldInput.ProviderBlocks
	store := &c10SummaryStore{memoryRunStore: memoryRunStore{detail: ConversationDetail{Messages: history}}}

	var mainRequests int
	model := c7ProviderFunc(func(_ context.Context, req provider.Request) (provider.Stream, error) {
		if req.System == SummarySystemPrompt {
			return &fakeStream{events: []provider.Event{{Type: provider.EventText, Text: "合成摘要"}, modelDone(provider.FinishNormal)}}, nil
		}
		mainRequests++
		var call, result, signature, summary bool
		for _, message := range req.Messages {
			for _, block := range message.Content {
				if block.Type == provider.BlockToolCall && block.ToolCall.ID == "call-4" {
					call = block.ToolCall.Name == "call_api"
					assertReplayEnvelope(t, block.ToolCall.Arguments, apiReplayVersion)
				}
				if block.Type == provider.BlockToolResult && block.ToolResult.CallID == "call-4" {
					result = true
				}
				if block.Type == provider.BlockOpaque && bytes.Contains(block.Opaque.Data, []byte("legacy-signature")) {
					signature = true
				}
				if block.Type == provider.BlockText && strings.Contains(block.Text, "合成摘要") {
					summary = true
				}
				if block.Type == provider.BlockText && strings.Contains(block.Text, "旧回合1") {
					t.Error("被压缩的原始回合仍在主模型历史中")
				}
			}
		}
		if !call || !result || !signature || !summary {
			t.Errorf("压缩重放缺少包装=%t、结果 ID=%t、签名=%t 或摘要=%t", !call, !result, !signature, !summary)
		}
		return &fakeStream{events: []provider.Event{modelDone(provider.FinishNormal)}}, nil
	})
	params := runParams(model)
	params.Caller.User.Role, params.Protocol, params.Endpoint = "admin", provider.ProtocolMessages, content.Origin.Endpoint
	runner := NewRunner(store, apiReplayRegistry(t), slog.New(slog.NewTextHandler(io.Discard, nil)))
	mustStore(t, runner.Run(t.Context(), params, func(Event) {}))
	if store.saved != 1 || mainRequests != 1 || !bytes.Equal(store.detail.Messages[retained].ProviderBlocks, oldInput.ProviderBlocks) ||
		!bytes.Equal(store.detail.Messages[retained].Content, oldInput.Content) {
		t.Error("压缩没有保存摘要，或更改了原始持久化记录")
	}
}
