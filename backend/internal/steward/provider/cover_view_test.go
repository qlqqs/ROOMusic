package provider

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCoverViewToolResultRequests(t *testing.T) {
	for _, tc := range []struct {
		protocol  Protocol
		plain     string
		withImage string
	}{
		{
			protocol: ProtocolOpenAI,
			plain: `{"max_tokens":128,"messages":[
				{"content":"查看封面","role":"user"},
				{"content":"","role":"assistant","tool_calls":[{"function":{"arguments":"{}","name":"lookup"},"id":"cover","type":"function"},{"function":{"arguments":"{}","name":"lookup"},"id":"notes","type":"function"}]},
				{"content":"封面信息","role":"tool","tool_call_id":"cover"},
				{"content":"目录说明","role":"tool","tool_call_id":"notes"}
			],"model":"synthetic-model","stream":true,"stream_options":{"include_usage":true}}`,
			withImage: `{"max_tokens":128,"messages":[
				{"content":"查看封面","role":"user"},
				{"content":"","role":"assistant","tool_calls":[{"function":{"arguments":"{}","name":"lookup"},"id":"cover","type":"function"},{"function":{"arguments":"{}","name":"lookup"},"id":"notes","type":"function"}]},
				{"content":"封面信息","role":"tool","tool_call_id":"cover"},
				{"content":"目录说明","role":"tool","tool_call_id":"notes"},
				{"content":[{"text":"（工具结果附带的图片：cover.png）","type":"text"},{"image_url":{"url":"data:image/png;base64,AQID"},"type":"image_url"}],"role":"user"}
			],"model":"synthetic-model","stream":true,"stream_options":{"include_usage":true}}`,
		},
		{
			protocol: ProtocolResponses,
			plain: `{"include":["reasoning.encrypted_content"],"input":[
				{"content":"查看封面","role":"user"},
				{"arguments":"{}","call_id":"cover","name":"lookup","type":"function_call"},
				{"arguments":"{}","call_id":"notes","name":"lookup","type":"function_call"},
				{"call_id":"cover","output":"封面信息","type":"function_call_output"},
				{"call_id":"notes","output":"目录说明","type":"function_call_output"}
			],"max_output_tokens":128,"model":"synthetic-model","store":false,"stream":true}`,
			withImage: `{"include":["reasoning.encrypted_content"],"input":[
				{"content":"查看封面","role":"user"},
				{"arguments":"{}","call_id":"cover","name":"lookup","type":"function_call"},
				{"arguments":"{}","call_id":"notes","name":"lookup","type":"function_call"},
				{"call_id":"cover","output":"封面信息","type":"function_call_output"},
				{"content":[{"text":"（工具结果附带的图片：cover.png）","type":"input_text"},{"image_url":"data:image/png;base64,AQID","type":"input_image"}],"role":"user"},
				{"call_id":"notes","output":"目录说明","type":"function_call_output"}
			],"max_output_tokens":128,"model":"synthetic-model","store":false,"stream":true}`,
		},
		{
			protocol: ProtocolMessages,
			plain: `{"max_tokens":128,"messages":[
				{"role":"user","content":[{"text":"查看封面","type":"text"}]},
				{"role":"assistant","content":[{"id":"cover","input":{},"name":"lookup","type":"tool_use"},{"id":"notes","input":{},"name":"lookup","type":"tool_use"}]},
				{"role":"user","content":[{"content":"封面信息","is_error":false,"tool_use_id":"cover","type":"tool_result"},{"cache_control":{"type":"ephemeral"},"content":"目录说明","is_error":false,"tool_use_id":"notes","type":"tool_result"}]}
			],"model":"synthetic-model","stream":true,"system":[{"cache_control":{"type":"ephemeral"},"text":"合成系统提示","type":"text"}]}`,
			withImage: `{"max_tokens":128,"messages":[
				{"role":"user","content":[{"text":"查看封面","type":"text"}]},
				{"role":"assistant","content":[{"id":"cover","input":{},"name":"lookup","type":"tool_use"},{"id":"notes","input":{},"name":"lookup","type":"tool_use"}]},
				{"role":"user","content":[{"content":[{"text":"封面信息","type":"text"},{"source":{"data":"AQID","media_type":"image/png","type":"base64"},"type":"image"}],"is_error":false,"tool_use_id":"cover","type":"tool_result"},{"cache_control":{"type":"ephemeral"},"content":"目录说明","is_error":false,"tool_use_id":"notes","type":"tool_result"}]}
			],"model":"synthetic-model","stream":true,"system":[{"cache_control":{"type":"ephemeral"},"text":"合成系统提示","type":"text"}]}`,
		},
	} {
		t.Run(string(tc.protocol), func(t *testing.T) {
			cover := &ToolResult{CallID: "cover", Content: "封面信息"}
			request := Request{Model: "synthetic-model", MaxOutputTokens: 128, Messages: []Message{
				{Role: RoleUser, Content: []ContentBlock{{Type: BlockText, Text: "查看封面"}}},
				{Role: RoleAssistant, Content: []ContentBlock{
					{Type: BlockToolCall, ToolCall: &ToolCall{ID: "cover", Name: "lookup", Arguments: json.RawMessage(`{}`)}},
					{Type: BlockToolCall, ToolCall: &ToolCall{ID: "notes", Name: "lookup", Arguments: json.RawMessage(`{}`)}},
				}},
				{Role: RoleTool, Content: []ContentBlock{{Type: BlockToolResult, ToolResult: cover}}},
				{Role: RoleTool, Content: []ContentBlock{{Type: BlockToolResult, ToolResult: &ToolResult{CallID: "notes", Content: "目录说明"}}}},
			}}
			if tc.protocol == ProtocolMessages {
				request.System = "合成系统提示"
				request.PromptCacheKey = "synthetic-conversation"
			}
			const endpoint = "http://127.0.0.1"
			encoder := adapter{protocol: tc.protocol, endpoint: endpoint}
			checkBody := func(want string) {
				t.Helper()
				var compact bytes.Buffer
				if err := json.Compact(&compact, []byte(want)); err != nil {
					t.Fatal(err)
				}
				got, _, err := encoder.encodeRequest(request)
				if err != nil || !bytes.Equal(got, compact.Bytes()) {
					t.Fatalf("请求体不符\n实际 %s\n期望 %s\n错误 %v", got, compact.Bytes(), err)
				}
			}
			checkBody(tc.plain)
			plainTokens, err := RequestTokens(tc.protocol, endpoint, request)
			if err != nil {
				t.Fatal(err)
			}

			cover.Images = []Image{{MediaType: "image/png", Data: []byte{1, 2, 3}, Label: "cover.png"}}
			for _, data := range [][]byte{cover.Images[0].Data, make([]byte, 64<<10)} {
				cover.Images[0].Data = data
				got, err := RequestTokens(tc.protocol, endpoint, request)
				if err != nil || got != plainTokens+1600 {
					t.Errorf("%d 字节图片的估算增量 = %d，期望 1600，错误 %v", len(data), got-plainTokens, err)
				}
			}
			cover.Images[0].Data = []byte{1, 2, 3}
			checkBody(tc.withImage)
		})
	}
}

func TestCoverViewVisionProbe(t *testing.T) {
	for _, tc := range []struct {
		name, model, answer string
		status              int
		want                VisionSupport
	}{
		{name: "red", model: "synthetic-model", answer: "红色", want: VisionYes},
		{name: "wrong_color", model: "synthetic-model", answer: "blue", want: VisionNo},
		{name: "negated_red", model: "synthetic-model", answer: "不是红色，是蓝色", want: VisionNo},
		{name: "image_rejected", model: "synthetic-model", status: http.StatusBadRequest, want: VisionNo},
		{name: "temporary_failure", model: "synthetic-model", status: http.StatusServiceUnavailable, want: VisionUnknown},
		{name: "model_not_selected", want: VisionUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sawImage atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					io.WriteString(w, `{"data":[{"id":"synthetic-model"}]}`)
					return
				}
				switch r.URL.Path {
				case "/v1/responses":
					http.NotFound(w, r)
					return
				case "/v1/chat/completions":
				default:
					t.Errorf("意外探测路径 %s", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				var request struct {
					Model    string            `json:"model"`
					Messages []json.RawMessage `json:"messages"`
					Tools    []json.RawMessage `json:"tools"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if tc.model == "" {
					t.Error("未选择模型时只应列出模型")
				}
				if len(request.Tools) > 0 {
					io.WriteString(w, openAICalls("whole", 1, "roomusic_probe"))
					return
				}
				if len(request.Messages) != 1 || !bytes.Contains(request.Messages[0], []byte("image_url")) {
					io.WriteString(w, openAIEnd("stop"))
					return
				}
				sawImage.Store(true)
				assertCoverViewProbeImage(t, request.Model, request.Messages[0])
				if tc.status != 0 {
					w.WriteHeader(tc.status)
					io.WriteString(w, `{"error":{"message":"model does not support image inputs"}}`)
					return
				}
				io.WriteString(w, dataFrame(fmt.Sprintf(`{"choices":[{"index":0,"delta":{"content":%q}}]}`, tc.answer))+openAIEnd("stop"))
			}))
			defer server.Close()

			got, err := Probe(t.Context(), server.Client(), server.URL, syntheticKey, tc.model)
			if err != nil || got.Vision != tc.want {
				t.Errorf("看图探测 = %q，期望 %q，错误 %v", got.Vision, tc.want, err)
			}
			if sawImage.Load() != (tc.model != "") {
				t.Errorf("发出图片探测 = %t，模型 = %q", sawImage.Load(), tc.model)
			}
		})
	}
}

func assertCoverViewProbeImage(t *testing.T, model string, raw json.RawMessage) {
	t.Helper()
	var message struct {
		Role    string `json:"role"`
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
		} `json:"content"`
	}
	err := json.Unmarshal(raw, &message)
	if err != nil || model != "synthetic-model" || message.Role != "user" || len(message.Content) != 2 ||
		message.Content[0].Type != "text" || !strings.Contains(message.Content[0].Text, "颜色") || message.Content[1].Type != "image_url" {
		t.Errorf("看图探测的模型或多模态消息不符，模型 %q，错误 %v", model, err)
		return
	}
	payload, ok := strings.CutPrefix(message.Content[1].ImageURL.URL, "data:image/png;base64,")
	if !ok {
		t.Error("看图探测缺少 PNG 数据地址")
		return
	}
	img, err := png.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(payload)))
	if err != nil {
		t.Error(err)
		return
	}
	if bounds := img.Bounds(); bounds.Dx() != 8 || bounds.Dy() != 8 {
		t.Errorf("看图探测图片尺寸 = %v，期望 8×8", bounds)
	}
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			if r != 0xffff || g != 0 || b != 0 || a != 0xffff {
				t.Errorf("看图探测图片像素 (%d, %d) 不是纯红色", x, y)
				return
			}
		}
	}
}
