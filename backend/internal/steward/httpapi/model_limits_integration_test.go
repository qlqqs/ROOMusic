package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func TestPostgreSQLStewardReasoningEffortSettings(t *testing.T) {
	f := newAPIFixture(t)
	const path = "me/steward/settings"
	decode := func(w *httptest.ResponseRecorder) settingsResponse {
		t.Helper()
		apiStatus(t, w, 200, "")
		var settings settingsResponse
		if err := json.Unmarshal(w.Body.Bytes(), &settings); err != nil {
			t.Fatal(err)
		}
		return settings
	}
	if got := decode(f.request("admin", "GET", path, nil)); got.ReasoningEffort != "medium" {
		t.Fatalf("初始设置=%+v", got)
	}
	f.configure(t, "admin", "http://127.0.0.1:1", "openai")
	// 模拟之前已完成的一次探测，独立验证数据库中的能力结论。
	if _, err := f.db.ExecContext(t.Context(), `UPDATE steward_user_settings SET probe_result='{"protocol":"openai","tool_support":"supported","reasoning_effort":"unsupported"}',probed_at=now() WHERE user_id=$1`, f.users["admin"]); err != nil {
		t.Fatal(err)
	}
	saved := decode(f.request("admin", "GET", path, nil))
	if len(saved.ProbeResult) == 0 || saved.ProbedAt == nil {
		t.Fatalf("缺少已保存的合成探测报告：%+v", saved)
	}
	for _, effort := range []string{"low", "medium", "high"} {
		wrote := decode(f.request("admin", "PUT", path, map[string]any{"reasoning_effort": effort}))
		read := decode(f.request("admin", "GET", path, nil))
		for _, got := range []settingsResponse{wrote, read} {
			if got.ReasoningEffort != effort || !bytes.Equal(got.ProbeResult, saved.ProbeResult) || got.ProbedAt == nil || !got.ProbedAt.Equal(*saved.ProbedAt) {
				t.Fatalf("保存 %q 后设置=%+v", effort, got)
			}
		}
	}
	for _, invalid := range []any{"", "extra_high", 2, true, []string{"low"}} {
		apiStatus(t, f.request("admin", "PUT", path, map[string]any{"reasoning_effort": invalid}), 400, "invalid_input")
	}
	kept := decode(f.request("admin", "PUT", path, map[string]any{"reasoning_effort": nil}))
	sibling := decode(f.request("other", "GET", path, nil))
	if kept.ReasoningEffort != "high" || sibling.ReasoningEffort != "medium" {
		t.Fatalf("空值保存或用户隔离错误，当前=%q，其他用户=%q", kept.ReasoningEffort, sibling.ReasoningEffort)
	}
}

func TestPostgreSQLStewardProbedUnsupportedEffortOmitted(t *testing.T) {
	f := newAPIFixture(t)
	const path = "me/steward/settings"
	requests := make(chan map[string]any, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- request
		io.WriteString(w, apiModelResponse("openai", 3, false))
	}))
	defer server.Close()
	f.configure(t, "admin", server.URL, "openai")
	apiStatus(t, f.request("admin", "PUT", path, map[string]any{"reasoning_effort": "high", "overrides": map[string]string{"tool_support": "supported"}}), 200, "")
	if _, err := f.db.ExecContext(t.Context(), `UPDATE steward_user_settings SET probe_result='{"protocol":"openai","models":[{"id":"synthetic-model"}],"tool_support":"supported","reasoning_effort":"unsupported"}',probed_at=now() WHERE user_id=$1`, f.users["admin"]); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		model, want string
	}{{"synthetic-model", ""}, {"synthetic-other-model", "high"}} {
		id := f.conversation(t, "admin")
		conversation := "me/steward/conversations/" + id
		apiStatus(t, f.request("admin", "PATCH", conversation, map[string]string{"model": tc.model}), 200, "")
		assertDone(t, f.request("admin", "POST", conversation+"/messages", map[string]string{"text": "合成强度检查"}), runtime.EndCompleted)
		select {
		case request := <-requests:
			_, exists := request["reasoning_effort"]
			if request["model"] != tc.model || exists != (tc.want != "") || (exists && request["reasoning_effort"] != tc.want) {
				t.Fatalf("模型=%v，思考强度=%v（存在 %t），期望 %s/%q", request["model"], request["reasoning_effort"], exists, tc.model, tc.want)
			}
		default:
			t.Fatal("模拟上游未收到请求")
		}
	}
	if len(requests) != 0 {
		t.Fatalf("多余的模型请求 %d", len(requests))
	}
}

func TestPostgreSQLStewardFillTrialInputBudget(t *testing.T) {
	f := newAPIFixture(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if _, hasLimit := request["max_tokens"]; hasLimit || request["reasoning_effort"] != "high" {
			t.Errorf("试填收到输出字段=%t，强度=%v", hasLimit, request["reasoning_effort"])
		}
		io.WriteString(w, apiModelResponse("openai", 3, false))
	}))
	defer server.Close()
	f.configure(t, "admin", server.URL, "openai")
	apiStatus(t, f.request("admin", "PUT", "me/steward/settings", map[string]any{"reasoning_effort": "high", "overrides": map[string]string{"tool_support": "supported"}}), 200, "")
	const system, input = "合成试填提示", "合成待填输入"
	request := provider.Request{Model: "synthetic-model", System: system, ReasoningEffort: "high", Messages: []provider.Message{{Role: provider.RoleUser, Content: []provider.ContentBlock{{Type: provider.BlockText, Text: input}}}}}
	limit, err := provider.RequestTokens(provider.ProtocolOpenAI, server.URL, request)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = f.api.FillTrialText(t.Context(), f.users["admin"], "", system, input, limit-1)
	var unavailable *ModelUnavailable
	if !errors.As(err, &unavailable) || unavailable.Reason != "request_budget" || calls.Load() != 0 {
		t.Fatalf("超过输入预算一时错误=%v，发送次数=%d", err, calls.Load())
	}
	answer, _, err := f.api.FillTrialText(t.Context(), f.users["admin"], "", system, input, limit)
	if err != nil || answer == "" || calls.Load() != 1 {
		t.Fatalf("等于输入预算时答复=%q，错误=%v，发送次数=%d", answer, err, calls.Load())
	}
}

func TestPostgreSQLStewardContextLimitLifecycle(t *testing.T) {
	f := newAPIFixture(t)
	var summaryCalls, mainCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if bytes.Contains(raw, []byte("对话摘要整理器")) {
			summaryCalls.Add(1)
			io.WriteString(w, apiModelResponse("openai", 3, false))
			return
		}
		mainCalls.Add(1)
		t.Error("压缩后仍超限，不应发送主模型请求")
		io.WriteString(w, apiModelResponse("openai", 3, false))
	}))
	defer server.Close()
	f.configure(t, "admin", server.URL, "openai")
	// 窗口跟随已探测端点的会话模型，默认模型仍可使用自己的容量。
	if _, err := f.db.ExecContext(t.Context(), `UPDATE steward_user_settings SET probe_result='{"protocol":"openai","models":[{"id":"synthetic-model","context_length":262144},{"id":"small","context_length":16384}],"tool_support":"supported"}',probed_at=now() WHERE user_id=$1`, f.users["admin"]); err != nil {
		t.Fatal(err)
	}
	id := f.conversation(t, "admin")
	path := "me/steward/conversations/" + id
	apiStatus(t, f.request("admin", "PATCH", path, map[string]string{"model": "small"}), 200, "")
	for turn := range 7 {
		for _, role := range []provider.Role{provider.RoleUser, provider.RoleAssistant} {
			text := fmt.Sprintf("合成历史 %d %s", turn, role)
			if role == provider.RoleAssistant {
				text += strings.Repeat("甲", 500)
			}
			raw, err := json.Marshal(provider.Message{Role: role, Content: []provider.ContentBlock{{Type: provider.BlockText, Text: text}}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.AppendMessage(t.Context(), f.users["admin"], id, runtime.MessageInput{Role: string(role), Content: raw}); err != nil {
				t.Fatal(err)
			}
		}
	}
	message := "合成超限后的最后一条用户消息" + strings.Repeat("字", 9000)
	sse := f.request("admin", "POST", path+"/messages", map[string]string{"text": message})
	assertDone(t, sse, runtime.EndContextLimit)
	var compactedSeq uint64
	for _, event := range c10Events(t, sse) {
		if event.Type == runtime.EventHistoryCompacted {
			compactedSeq = event.Seq
		}
		if event.Type == runtime.EventDone && event.End.Message == "" {
			t.Errorf("超限提示=%q", event.End.Message)
		}
	}
	if compactedSeq == 0 || summaryCalls.Load() < 1 || mainCalls.Load() != 0 {
		t.Fatalf("压缩事件游标=%d，摘要请求=%d，主请求=%d", compactedSeq, summaryCalls.Load(), mainCalls.Load())
	}
	replay := f.request("admin", "GET", path+"/events?after="+strconv.FormatUint(compactedSeq, 10), nil)
	assertDone(t, replay, runtime.EndContextLimit)
	replayed := c10Events(t, replay)
	if len(replayed) != 1 || replayed[0].Seq <= compactedSeq {
		t.Fatalf("最后一个游标之后的事件=%+v", replayed)
	}
	detail, err := f.store.GetConversation(t.Context(), f.users["admin"], id)
	if err != nil || detail.Conversation.Status != "idle" || !detail.Conversation.Unread || detail.Conversation.LastRunFinishedAt == nil || detail.Summary.ThroughMessageID == nil || len(detail.Messages) != 15 || !bytes.Contains(detail.Messages[len(detail.Messages)-1].Content, []byte(message)) {
		t.Fatalf("超限后会话=%+v，消息数=%d，摘要锚点=%v，错误=%v", detail.Conversation, len(detail.Messages), detail.Summary.ThroughMessageID, err)
	}
	view := f.request("admin", "GET", path, nil)
	apiStatus(t, view, 200, "")
	var result conversationResponse
	if err := json.Unmarshal(view.Body.Bytes(), &result); err != nil || result.RunStatus != "idle" || result.LastRunFinishedAt == nil || !result.Unread {
		t.Fatalf("结束后会话接口=%+v，错误=%v", result, err)
	}
	if !strings.Contains(f.logs.String(), `"reason":"context_limit"`) {
		t.Error("运行日志缺少 context_limit")
	}
}
