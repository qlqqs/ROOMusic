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
						io.WriteString(w, `{"error":{"message":"synthetic tool schema rejected"}}`)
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
