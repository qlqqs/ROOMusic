package provider

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
)

func TestModelReportedContextWindow(t *testing.T) {
	for _, tc := range []struct {
		data string
		want int64
	}{
		{`{"id":"one","context_length":32768}`, 32768},
		{`{"id":"two","max_model_len":16384}`, 16384},
		{`{"id":"three","max_input_tokens":200000,"max_tokens":8192}`, 200000},
		{`{"id":"four","context_length":131072,"max_model_len":65536}`, 65536},
		{`{"id":"old","max_output_tokens":8192}`, 0},
		{`{"id":"unknown","context_length":"unknown","max_model_len":-3}`, 0},
	} {
		var model, stored Model
		if err := json.Unmarshal([]byte(tc.data), &model); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(model)
		if err != nil || json.Unmarshal(raw, &stored) != nil || stored.ContextLength != tc.want {
			t.Errorf("模型窗口 %s 保存为 %s，期望 %d", tc.data, raw, tc.want)
		}
	}
}

func TestInputOverflowClassification(t *testing.T) {
	const refusal = `{"error":{"code":"context_length_exceeded","message":"Input too long"}}`
	const responsesRefusal = `{"type":"response.failed","response":{"error":{"code":"context_length_exceeded","message":"Input too long"}}}`
	for _, tc := range []struct {
		name      string
		protocol  Protocol
		status    int
		body      string
		wantRetry bool
	}{
		{"聊天协议拒收", ProtocolOpenAI, 400, `{"error":{"code":"context_length_exceeded","message":"Input exceeds the context window"}}`, true},
		{"聊天协议只上报输入用量", ProtocolOpenAI, 200, dataFrame(`{"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":0}}`) + dataFrame(refusal), true},
		{"Responses 首帧拒收", ProtocolResponses, 200, namedFrame("response.failed", `{"type":"response.failed","response":{"error":{"code":"context_length_exceeded","message":"Input too long"}}}`), true},
		{"Responses 纯 data 开场后拒收", ProtocolResponses, 200, dataFrame(`{"type":"response.created"}`) + dataFrame(`{"type":"response.in_progress"}`) + dataFrame(responsesRefusal), true},
		{"Messages 纯 data 开场后拒收", ProtocolMessages, 200, dataFrame(`{"type":"ping"}`) + dataFrame(`{"type":"message_start","message":{"usage":{"input_tokens":7}}}`) + dataFrame(refusal), true},
		{"Responses 纯 data 已开始推理", ProtocolResponses, 200, dataFrame(`{"type":"response.output_item.added","item":{"type":"reasoning"},"output_index":0}`) + dataFrame(responsesRefusal), false},
		{"Messages 拒收", ProtocolMessages, 400, `{"error":{"type":"invalid_request_error","message":"prompt is too long: 12000 tokens > 8192 maximum"}}`, true},
		{"Responses 原生搜索已开始", ProtocolResponses, 200, namedFrame("response.output_item.added", `{"type":"response.output_item.added","output_index":0,"item":{"type":"web_search_call","id":"s","status":"in_progress"}}`) + namedFrame("response.failed", `{"type":"response.failed","response":{"error":{"code":"context_length_exceeded","message":"Input too long"}}}`), false},
		{"窗口外的参数拒绝", ProtocolOpenAI, 400, `{"error":{"message":"Unsupported parameter: search_depth"}}`, false},
		{"输出额度", ProtocolResponses, 400, `{"error":{"message":"max_output_tokens is too large"}}`, false},
		{"鉴权", ProtocolMessages, 403, `{"error":{"code":"context_length_exceeded","message":"Access denied"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests int
			p := wireModel(t, tc.protocol, func(w http.ResponseWriter, body map[string]any) {
				requests++
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			_, err := collectStream(t, p, testRequest())
			var e *Error
			if !errors.As(err, &e) || e.CanRetryInputOverflow() != tc.wantRetry || requests != 1 {
				t.Errorf("错误=%v，请求数=%d，期望允许缩短重试=%t", err, requests, tc.wantRetry)
			}
		})
	}
}
