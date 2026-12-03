package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func TestPostgreSQLStewardHTTPPromptCacheUsage(t *testing.T) {
	for _, tt := range []struct {
		protocol, frames       string
		input, cached, written string
		reasoning              string
	}{
		{
			protocol: "openai",
			frames: wireEvent("", `{"choices":[{"index":0,"delta":{"content":"合成回复"},"finish_reason":"stop"}]}`) +
				wireEvent("", `{"choices":[],"usage":{"prompt_tokens":17,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":0},"completion_tokens_details":{"reasoning_tokens":3}}}`) +
				wireEvent("", "[DONE]"),
			input: "17", cached: "0", reasoning: "3",
		},
		{
			protocol: "messages",
			frames: wireEvent("message_start", `{"type":"message_start","message":{"usage":{"input_tokens":7,"cache_read_input_tokens":8,"cache_creation_input_tokens":2}}}`) +
				wireEvent("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"合成回复"}}`) +
				wireEvent("content_block_stop", `{"type":"content_block_stop","index":0}`) +
				wireEvent("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`) +
				wireEvent("message_stop", `{"type":"message_stop"}`),
			input: "17", cached: "8", written: "2",
		},
	} {
		t.Run(tt.protocol, func(t *testing.T) {
			f := newAPIFixture(t)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tt.frames)
			}))
			defer upstream.Close()
			f.configure(t, "admin", upstream.URL, tt.protocol)
			id := f.conversation(t, "admin")
			path := "me/steward/conversations/" + id
			stream := f.request("admin", "POST", path+"/messages", map[string]string{"text": "合成问题"})
			assertDone(t, stream, runtime.EndCompleted)
			wantUsage := map[string]string{"input_tokens": tt.input, "output_tokens": "5", "cached_input_tokens": tt.cached,
				"cache_write_tokens": tt.written, "reasoning_tokens": tt.reasoning}
			usageEvents := 0
			for _, frame := range strings.Split(stream.Body.String(), "\n\n") {
				if !strings.Contains(frame, "\nevent: usage\n") {
					continue
				}
				usageEvents++
				_, raw, ok := strings.Cut(frame, "\ndata: ")
				var event struct {
					Type  string                     `json:"type"`
					Usage map[string]json.RawMessage `json:"usage"`
				}
				if !ok || json.Unmarshal([]byte(raw), &event) != nil || event.Type != "usage" {
					t.Fatalf("无效的 SSE 用量帧：%s", frame)
				}
				for field, want := range wantUsage {
					if got := string(event.Usage[field]); got != want {
						t.Errorf("SSE %s = %q，期望 %q（空串表示省略）", field, got, want)
					}
				}
			}
			if usageEvents != 1 {
				t.Fatalf("SSE 用量事件数 = %d，期望 1：%s", usageEvents, stream.Body)
			}

			read := f.request("admin", "GET", path, nil)
			apiStatus(t, read, 200, "")
			var detail struct {
				Messages []map[string]json.RawMessage `json:"messages"`
			}
			if err := json.Unmarshal(read.Body.Bytes(), &detail); err != nil || len(detail.Messages) != 2 {
				t.Fatalf("会话详情消息数 = %d，解码错误 %v：%s", len(detail.Messages), err, read.Body)
			}
			if string(detail.Messages[0]["role"]) != `"user"` || string(detail.Messages[1]["role"]) != `"assistant"` {
				t.Fatalf("会话角色顺序错误：%s", read.Body)
			}
			for field, want := range wantUsage {
				if got := string(detail.Messages[0][field]); got != "null" {
					t.Errorf("用户消息 %s = %q，期望 null", field, got)
				}
				if want == "" {
					want = "null"
				}
				if got := string(detail.Messages[1][field]); got != want {
					t.Errorf("助手消息 %s = %q，期望 %q", field, got, want)
				}
			}
			stored, err := f.store.GetConversation(t.Context(), f.users["admin"], id)
			if err != nil || len(stored.Messages) != 2 {
				t.Fatalf("读取落库消息失败：%+v %v", stored, err)
			}
			last := stored.Messages[1]
			for field, count := range map[string]*int64{
				"cached_input_tokens": last.CachedInputTokens, "cache_write_tokens": last.CacheWriteTokens, "reasoning_tokens": last.ReasoningTokens,
			} {
				var want *int64
				if err := json.Unmarshal(detail.Messages[1][field], &want); err != nil || !reflect.DeepEqual(count, want) {
					t.Errorf("存储和 HTTP 的 %s 不一致：%v", field, err)
				}
			}
		})
	}
}
