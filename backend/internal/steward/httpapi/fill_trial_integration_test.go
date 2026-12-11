package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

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
	_, _, err = f.api.FillTrialText(t.Context(), f.users["admin"], "", system, input, limit-1, -1, 0)
	var unavailable *ModelUnavailable
	if !errors.As(err, &unavailable) || unavailable.Reason != "request_budget" || calls.Load() != 0 {
		t.Fatalf("超过输入预算一时错误=%v，发送次数=%d", err, calls.Load())
	}
	answer, _, err := f.api.FillTrialText(t.Context(), f.users["admin"], "", system, input, limit, -1, 0)
	if err != nil || answer == "" || calls.Load() != 1 {
		t.Fatalf("等于输入预算时答复=%q，错误=%v，发送次数=%d", answer, err, calls.Load())
	}
}
