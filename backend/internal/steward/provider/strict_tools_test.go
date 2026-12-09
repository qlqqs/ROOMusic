package provider

import (
	"fmt"
	"io"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"
)

func TestStrictForcedToolWireAndFallback(t *testing.T) {
	const name = "submit_corrections"
	for _, tc := range []struct {
		protocol Protocol
		choice   map[string]any
	}{
		{ProtocolResponses, map[string]any{"type": "function", "name": name}},
		{ProtocolOpenAI, map[string]any{"type": "function", "function": map[string]any{"name": name}}},
		{ProtocolMessages, map[string]any{"type": "tool", "name": name, "disable_parallel_tool_use": true}},
	} {
		for _, status := range []int{http.StatusBadRequest, http.StatusUnprocessableEntity} {
			t.Run(fmt.Sprintf("%s/%d", tc.protocol, status), func(t *testing.T) {
				var calls atomic.Int32
				p := wireModel(t, tc.protocol, func(w http.ResponseWriter, body map[string]any) {
					call := calls.Add(1)
					if !reflect.DeepEqual(body["tool_choice"], tc.choice) {
						t.Errorf("第 %d 次请求的 tool_choice=%v，期望 %v", call, body["tool_choice"], tc.choice)
					}
					raw, _ := body["tools"].([]any)
					if len(raw) != 1 {
						t.Errorf("第 %d 次请求的工具 = %v", call, raw)
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					function, _ := raw[0].(map[string]any)
					if tc.protocol == ProtocolOpenAI {
						function, _ = function["function"].(map[string]any)
					}
					if got, exists := function["strict"]; (call == 1 && got != true) || (call != 1 && exists) {
						t.Errorf("第 %d 次请求的工具 strict=%v（存在 %t）", call, got, exists)
					}
					if call == 1 {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(status)
						io.WriteString(w, `{"error":{"message":"synthetic request rejected"}}`)
						return
					}
					replyModelSuccess(w, tc.protocol)
				})
				req := testRequest()
				req.ForceTool, req.Tools[0].Name, req.Tools[0].Strict = name, name, true
				for range 2 {
					if _, err := collectStream(t, p, req); err != nil {
						t.Fatalf("关闭严格模式后请求应成功，实际 %v", err)
					}
				}
				if !req.Tools[0].Strict || calls.Load() != 3 {
					t.Fatalf("应保留调用方严格模式配置且只重试一次，调用次数 %d，请求 %+v", calls.Load(), req.Tools)
				}
			})
		}
	}
}

func TestStrictForcedToolKeepsStrictAfterMaxTokensRejection(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnprocessableEntity} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			const initialLimit, acceptedLimit = 48000, 16000
			req := testRequest()
			req.MaxOutputTokens = initialLimit
			req.Tools[0].Strict = true
			req.ForceTool = req.Tools[0].Name
			wantChoice := map[string]any{"type": "tool", "name": req.ForceTool, "disable_parallel_tool_use": true}
			var calls atomic.Int32
			p := wireModel(t, ProtocolMessages, func(w http.ResponseWriter, body map[string]any) {
				call := calls.Add(1)
				tools, _ := body["tools"].([]any)
				if len(tools) != 1 {
					t.Errorf("第 %d 次请求的工具 = %v", call, tools)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				tool, _ := tools[0].(map[string]any)
				if tool["strict"] != true || !reflect.DeepEqual(body["tool_choice"], wantChoice) {
					t.Errorf("第 %d 次请求应保持严格工具与强制选择，实际工具 %v，选择 %v", call, tool, body["tool_choice"])
				}
				wantLimit := acceptedLimit
				if call == 1 {
					wantLimit = initialLimit
				}
				if got := body["max_tokens"]; got != float64(wantLimit) {
					t.Errorf("第 %d 次请求的 max_tokens=%v，期望 %d", call, got, wantLimit)
				}
				if call == 1 {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					io.WriteString(w, `{"error":{"param":"max_tokens","message":"Value cannot exceed 16,000"}}`)
					return
				}
				replyModelSuccess(w, ProtocolMessages)
			})
			for range 2 {
				if _, err := collectStream(t, p, req); err != nil {
					t.Fatal(err)
				}
			}
			if calls.Load() != 3 {
				t.Fatalf("一次重试后应缓存输出上限，实际调用 %d 次", calls.Load())
			}
		})
	}
}
