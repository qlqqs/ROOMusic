package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"testing"
)

func wireModel(t *testing.T, protocol Protocol, reply func(http.ResponseWriter, map[string]any)) Provider {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			http.Error(w, "invalid synthetic request", http.StatusBadRequest)
			return
		}
		reply(w, body)
	}))
	t.Cleanup(server.Close)
	if protocol == ProtocolResponses {
		p, err := NewResponses(server.Client(), server.URL, syntheticKey)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	return makeProvider(t, protocol, server.Client(), server.URL)
}

func checkWireFields(t *testing.T, body, want map[string]any) {
	t.Helper()
	for _, name := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens", "reasoning_effort", "reasoning", "output_config", "thinking", "tool_choice"} {
		got, exists := body[name]
		value, expected := want[name]
		if exists != expected || !reflect.DeepEqual(got, value) {
			t.Errorf("%s = %v（存在 %t），期望 %v（存在 %t）", name, got, exists, value, expected)
		}
	}
}

func replyModelSuccess(w http.ResponseWriter, protocol Protocol) {
	switch protocol {
	case ProtocolMessages:
		io.WriteString(w, textResponse(ProtocolMessages, false))
	case ProtocolResponses:
		io.WriteString(w, c8ResponseEnd())
	default:
		io.WriteString(w, openAIEnd("stop"))
	}
}

func TestModelLimitAndEffortWireFields(t *testing.T) {
	for _, tc := range []struct {
		protocol       Protocol
		output, effort string
	}{
		{ProtocolOpenAI, "max_tokens", "reasoning_effort"},
		{ProtocolResponses, "max_output_tokens", "reasoning"},
		{ProtocolMessages, "max_tokens", "output_config"},
	} {
		for _, effort := range []string{"low", "medium", "high", ""} {
			for _, limit := range []int{0, 3500} {
				t.Run(fmt.Sprintf("%s/%s/%d", tc.protocol, effort, limit), func(t *testing.T) {
					req := testRequest()
					req.MaxOutputTokens, req.ReasoningEffort = limit, effort
					want := map[string]any{}
					if effort != "" {
						want[tc.effort] = map[string]any{"effort": effort}
						if tc.protocol == ProtocolOpenAI {
							want[tc.effort] = effort
						}
						if tc.protocol == ProtocolMessages {
							want["thinking"] = map[string]any{"type": "adaptive"}
						}
					}
					if limit > 0 {
						want[tc.output] = float64(limit)
					} else if tc.protocol == ProtocolMessages {
						want[tc.output] = float64(128000)
					}
					p := wireModel(t, tc.protocol, func(w http.ResponseWriter, body map[string]any) {
						checkWireFields(t, body, want)
						replyModelSuccess(w, tc.protocol)
					})
					if _, err := collectStream(t, p, req); err != nil {
						t.Fatal(err)
					}
				})
			}
		}
	}
}

func TestMessagesOutputLimitNegotiation(t *testing.T) {
	for _, tc := range []struct {
		name, rejection string
		attempts        []int
		wantError       bool
	}{
		{"explicit_limit", "max_tokens cannot exceed 48,000", []int{128000, 48000}, false},
		{"fallback", "max_tokens exceeds the allowed output limit", []int{128000, 64000, 32000, 8192}, false},
		{"unrelated", "context window exceeded", []int{128000}, true},
		{"explicit_limit_still_rejected", "max_tokens cannot exceed 48,000", []int{128000, 48000}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var calls []int
			p := wireModel(t, ProtocolMessages, func(w http.ResponseWriter, body map[string]any) {
				mu.Lock()
				defer mu.Unlock()
				limit := int(body["max_tokens"].(float64))
				calls = append(calls, limit)
				if body["model"] == "synthetic-model" && (tc.wantError || limit != tc.attempts[len(tc.attempts)-1]) {
					w.WriteHeader(http.StatusBadRequest)
					json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"type": "invalid_request_error", "message": tc.rejection}})
					return
				}
				replyModelSuccess(w, ProtocolMessages)
			})
			req := testRequest()
			req.MaxOutputTokens = 0
			if _, err := collectStream(t, p, req); (err != nil) != tc.wantError {
				t.Fatalf("上游错误 = %v", err)
			}
			want := slices.Clone(tc.attempts)
			if !tc.wantError {
				if _, err := collectStream(t, p, req); err != nil {
					t.Fatal(err)
				}
				want = append(want, tc.attempts[len(tc.attempts)-1])
				req.Model = "synthetic-other-model"
				if _, err := collectStream(t, p, req); err != nil {
					t.Fatal(err)
				}
				want = append(want, 128000)
				otherEndpoint := wireModel(t, ProtocolMessages, func(w http.ResponseWriter, body map[string]any) {
					checkWireFields(t, body, map[string]any{"max_tokens": float64(128000)})
					replyModelSuccess(w, ProtocolMessages)
				})
				req.Model = "synthetic-model"
				if _, err := collectStream(t, otherEndpoint, req); err != nil {
					t.Fatal(err)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(calls, want) {
				t.Fatalf("输出上限请求历史 %v，期望 %v", calls, want)
			}
		})
	}
}

func TestRuntimeEffortRejection(t *testing.T) {
	for _, tc := range []struct {
		name                string
		protocol            Protocol
		field, parameter    string
		firstSSE, delivered bool
	}{
		{"chat_http", ProtocolOpenAI, "reasoning_effort", "reasoning_effort", false, false},
		{"responses_http", ProtocolResponses, "reasoning", "reasoning.effort", false, false},
		{"messages_sse", ProtocolMessages, "output_config", "output_config.effort", true, false},
		{"messages_after_text", ProtocolMessages, "output_config", "output_config.effort", true, true},
		{"unrelated_http", ProtocolOpenAI, "reasoning_effort", "messages", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var sent []bool
			p := wireModel(t, tc.protocol, func(w http.ResponseWriter, body map[string]any) {
				mu.Lock()
				defer mu.Unlock()
				_, hasEffort := body[tc.field]
				sent = append(sent, hasEffort)
				if !hasEffort && tc.protocol == ProtocolMessages {
					if _, exists := body["thinking"]; exists {
						t.Error("重发仍包含 thinking")
					}
				}
				if !hasEffort || body["model"] == "synthetic-other-model" {
					replyModelSuccess(w, tc.protocol)
					return
				}
				if tc.delivered {
					io.WriteString(w, namedFrame("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"已发送的合成内容"}}`))
				}
				if tc.firstSSE {
					body := fmt.Sprintf(`{"type":"error","error":{"type":"invalid_request_error","message":"unsupported parameter %s"}}`, tc.parameter)
					io.WriteString(w, namedFrame("error", body))
					return
				}
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprintf(w, `{"error":{"type":"invalid_request_error","param":%q,"message":"unsupported parameter %s"}}`, tc.parameter, tc.parameter)
			})
			req := testRequest()
			req.ReasoningEffort = "high"
			events, err := collectStream(t, p, req)
			wantError := tc.delivered || tc.name == "unrelated_http"
			if (err != nil) != wantError {
				t.Fatalf("上游错误 = %v", err)
			}
			want := []bool{true}
			if tc.delivered && (len(events) == 0 || events[0].Text != "已发送的合成内容") {
				t.Fatalf("已交付内容 = %+v", events)
			}
			if !wantError {
				if _, err := collectStream(t, p, req); err != nil {
					t.Fatal(err)
				}
				req.Model = "synthetic-other-model"
				if _, err := collectStream(t, p, req); err != nil {
					t.Fatal(err)
				}
				want = []bool{true, false, false, true}
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(sent, want) {
				t.Fatalf("强度字段发送记录 %v，期望 %v", sent, want)
			}
		})
	}
}

func TestMessagesForceToolFallback(t *testing.T) {
	var mu sync.Mutex
	var calls int
	p := wireModel(t, ProtocolMessages, func(w http.ResponseWriter, body map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		want := map[string]any{"max_tokens": float64(128), "output_config": map[string]any{"effort": "high"}}
		if calls == 1 {
			want["tool_choice"] = map[string]any{"type": "tool", "name": "submit_review", "disable_parallel_tool_use": true}
			checkWireFields(t, body, want)
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"forced tool_choice is unsupported"}}`)
			return
		}
		want["tool_choice"] = map[string]any{"type": "auto"}
		want["thinking"] = map[string]any{"type": "adaptive"}
		checkWireFields(t, body, want)
		wantSystem := markedMessagesSystem(testRequest().System + "\n必须调用工具 submit_review 提交结果。")
		if !reflect.DeepEqual(body["system"], wantSystem) {
			t.Errorf("系统提示 = %v，期望 %v", body["system"], wantSystem)
		}
		io.WriteString(w, messageCalls(1, true, "submit_review"))
	})
	req := testRequest()
	req.ForceTool, req.Tools[0].Name, req.ReasoningEffort = "submit_review", "submit_review", "high"
	for range 2 {
		events, err := collectStream(t, p, req)
		if err != nil || !slices.ContainsFunc(events, func(event Event) bool {
			return event.ToolCall != nil && event.ToolCall.Name == "submit_review"
		}) {
			t.Fatalf("审查工具事件 = %+v，错误 = %v", events, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 3 {
		t.Fatalf("上游收到 %d 次请求，期望 3", calls)
	}
}
