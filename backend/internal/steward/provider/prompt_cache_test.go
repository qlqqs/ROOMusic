package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func markedMessagesSystem(prompt string) []any {
	return []any{map[string]any{"type": "text", "text": prompt, "cache_control": map[string]any{"type": "ephemeral"}}}
}

func cacheTokenCount(n int64) *int64 { return &n }

func TestPromptCacheUsageParsing(t *testing.T) {
	for _, tt := range []struct {
		name          string
		protocol      Protocol
		frames        string
		input, output int64
		cache, write  *int64
		reasoning     *int64
	}{
		{"responses", ProtocolResponses, dataFrame(`{"type":"response.completed","response":{"usage":{"input_tokens":17,"output_tokens":5,"input_tokens_details":{"cached_tokens":12},"output_tokens_details":{"reasoning_tokens":0}}}}`), 17, 5, cacheTokenCount(12), nil, cacheTokenCount(0)},
		{"responses_incomplete", ProtocolResponses, dataFrame(`{"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":17,"output_tokens":5,"input_tokens_details":{"cached_tokens":12},"output_tokens_details":{"reasoning_tokens":3}}}}`), 17, 5, cacheTokenCount(12), nil, cacheTokenCount(3)},
		{"responses_missing", ProtocolResponses, dataFrame(`{"type":"response.completed","response":{"usage":{"input_tokens":17,"output_tokens":5,"input_tokens_details":{}}}}`), 17, 5, nil, nil, nil},
		{"chat", ProtocolOpenAI, dataFrame(`{"choices":[],"usage":{"prompt_tokens":17,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":0},"completion_tokens_details":{"reasoning_tokens":3}}}`) + openAIEnd("stop"), 17, 5, cacheTokenCount(0), nil, cacheTokenCount(3)},
		{"chat_missing", ProtocolOpenAI, dataFrame(`{"choices":[],"usage":{"prompt_tokens":17,"completion_tokens":5,"completion_tokens_details":{}}}`) + openAIEnd("stop"), 17, 5, nil, nil, nil},
		{"messages", ProtocolMessages, textResponse(ProtocolMessages, true), 7, 3, cacheTokenCount(2), cacheTokenCount(1), nil},
		{"messages_missing", ProtocolMessages, namedFrame("message_start", `{"type":"message_start","message":{"usage":{"input_tokens":4}}}`) +
			namedFrame("message_delta", `{"type":"message_delta","delta":{},"usage":{"output_tokens":3}}`) + messagesEnd("end_turn"), 4, 3, nil, nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want := &Usage{InputTokens: &tt.input, OutputTokens: &tt.output, CachedInputTokens: tt.cache, CacheWriteTokens: tt.write, ReasoningTokens: tt.reasoning}
			assertPromptCacheStreamUsage(t, tt.protocol, tt.frames, want)
		})
	}
}

func TestOpenAIPromptCacheUsageFieldPriority(t *testing.T) {
	for _, tt := range []struct {
		name, fields string
		cache, write *int64
	}{
		{
			"input_details_precede_prompt_details_and_top_level",
			`"input_tokens_details":{"cached_tokens":12,"cache_write_tokens":4,"cache_creation_tokens":8},` +
				`"prompt_tokens_details":{"cached_tokens":10,"cache_write_tokens":6},"cache_read_input_tokens":9,"cache_write_tokens":7`,
			cacheTokenCount(12), cacheTokenCount(4),
		},
		{
			"prompt_details_write_precedes_input_details_creation",
			`"input_tokens_details":{"cache_creation_tokens":8},` +
				`"prompt_tokens_details":{"cached_tokens":10,"cache_write_tokens":6,"cache_creation_tokens":5},` +
				`"cache_read_input_tokens":9,"cache_write_tokens":7`,
			cacheTokenCount(10), cacheTokenCount(6),
		},
		{
			"input_details_creation_precedes_prompt_details_creation_and_top_level",
			`"input_tokens_details":{"cache_creation_tokens":8},"prompt_tokens_details":{"cache_creation_tokens":5},` +
				`"cache_read_input_tokens":9,"cache_write_tokens":7`,
			cacheTokenCount(9), cacheTokenCount(8),
		},
		{
			"prompt_details_creation_precedes_top_level",
			`"prompt_tokens_details":{"cache_creation_tokens":5},"cache_write_tokens":7`,
			nil, cacheTokenCount(5),
		},
		{
			"first_top_level_fields_win",
			`"cache_read_input_tokens":8,"cache_read_tokens":9,"cached_tokens":10,` +
				`"cache_write_tokens":2,"cache_creation_input_tokens":3,"cache_write_input_tokens":4,"cache_creation_tokens":5`,
			cacheTokenCount(8), cacheTokenCount(2),
		},
		{
			"top_level_skips_zero",
			`"cache_read_input_tokens":0,"cache_read_tokens":9,"cached_tokens":10,` +
				`"cache_write_tokens":0,"cache_creation_input_tokens":3,"cache_write_input_tokens":4,"cache_creation_tokens":5`,
			cacheTokenCount(9), cacheTokenCount(3),
		},
		{
			"top_level_skips_null_and_negative",
			`"cache_read_input_tokens":-1,"cache_read_tokens":null,"cached_tokens":10,` +
				`"cache_write_tokens":null,"cache_creation_input_tokens":-1,"cache_write_input_tokens":4,"cache_creation_tokens":5`,
			cacheTokenCount(10), cacheTokenCount(4),
		},
		{
			"last_top_level_write_field",
			`"cache_write_tokens":-1,"cache_creation_input_tokens":0,"cache_write_input_tokens":null,"cache_creation_tokens":5`,
			nil, cacheTokenCount(5),
		},
		{"missing_fields", `"input_tokens_details":{},"prompt_tokens_details":{}`, nil, nil},
		{"top_level_zero", `"cache_read_tokens":0,"cache_creation_tokens":0`, cacheTokenCount(0), cacheTokenCount(0)},
		{"top_level_null", `"cached_tokens":null,"cache_write_input_tokens":null`, cacheTokenCount(0), cacheTokenCount(0)},
		{"top_level_negative", `"cache_read_input_tokens":-3,"cache_creation_input_tokens":-2`, cacheTokenCount(0), cacheTokenCount(0)},
		{
			"details_zero_precedes_positive_fallback",
			`"input_tokens_details":{"cached_tokens":0,"cache_write_tokens":0},` +
				`"prompt_tokens_details":{"cached_tokens":10,"cache_write_tokens":6},"cached_tokens":9,"cache_write_tokens":7`,
			cacheTokenCount(0), cacheTokenCount(0),
		},
		{
			"details_null_precedes_positive_fallback",
			`"input_tokens_details":{"cache_creation_tokens":8},"prompt_tokens_details":{"cached_tokens":null,"cache_write_tokens":null},` +
				`"cache_read_tokens":9,"cache_creation_input_tokens":7`,
			cacheTokenCount(0), cacheTokenCount(0),
		},
		{
			"details_negative_precedes_positive_fallback",
			`"input_tokens_details":{"cached_tokens":-3,"cache_creation_tokens":-2},` +
				`"prompt_tokens_details":{"cached_tokens":10,"cache_creation_tokens":6},"cache_read_input_tokens":9,"cache_write_tokens":7`,
			cacheTokenCount(0), cacheTokenCount(0),
		},
	} {
		want := &Usage{InputTokens: cacheTokenCount(17), OutputTokens: cacheTokenCount(5), CachedInputTokens: tt.cache, CacheWriteTokens: tt.write}
		t.Run("responses/"+tt.name, func(t *testing.T) {
			frames := dataFrame(`{"type":"response.completed","response":{"usage":{"input_tokens":17,"output_tokens":5,` + tt.fields + `}}}`)
			assertPromptCacheStreamUsage(t, ProtocolResponses, frames, want)
		})
		t.Run("chat/"+tt.name, func(t *testing.T) {
			frames := dataFrame(`{"choices":[],"usage":{"prompt_tokens":17,"completion_tokens":5,`+tt.fields+`}}`) + openAIEnd("stop")
			assertPromptCacheStreamUsage(t, ProtocolOpenAI, frames, want)
		})
	}
}

func assertPromptCacheStreamUsage(t *testing.T, protocol Protocol, frames string, want *Usage) {
	t.Helper()
	p := wireModel(t, protocol, func(w http.ResponseWriter, _ map[string]any) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, frames)
	})
	events, err := collectStream(t, p, testRequest())
	if err != nil {
		t.Fatal(err)
	}
	var got *Usage
	for _, event := range events {
		if event.Type == EventUsage {
			got = event.Usage
		}
	}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		t.Fatalf("用量 = %s，期望 %s", gotJSON, wantJSON)
	}
}

func TestMessagesPromptCacheMarkers(t *testing.T) {
	opaque := func(raw string) ContentBlock {
		return ContentBlock{Type: BlockOpaque, Opaque: &OpaqueBlock{Protocol: ProtocolMessages, Data: json.RawMessage(raw)}}
	}
	thinking := opaque(`{"type":"thinking","thinking":"opaque","signature":"synthetic"}`)
	redacted := opaque(`{"type":"redacted_thinking","data":"opaque"}`)
	upstreamText := opaque(`{"type":"text","text":"upstream block"}`)
	text := ContentBlock{Type: BlockText, Text: "local reply"}
	for _, tt := range []struct {
		name        string
		key         string
		content     []ContentBlock
		markedIndex int
	}{
		{"with_key", "synthetic-conversation", []ContentBlock{thinking, text, text, redacted, upstreamText}, 2},
		{"without_key", "", []ContentBlock{thinking, text, redacted}, -1},
		{"no_eligible_block_in_last_message", "synthetic-conversation", []ContentBlock{thinking, redacted}, -1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := testRequest()
			req.PromptCacheKey = tt.key
			req.Messages = append(req.Messages, Message{Role: RoleAssistant, Content: tt.content})
			raw, err := EncodeRequest(ProtocolMessages, "http://127.0.0.1", req)
			if err != nil {
				t.Fatal(err)
			}
			var body struct {
				System   []any `json:"system"`
				Messages []struct {
					Content []map[string]any `json:"content"`
				} `json:"messages"`
			}
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(body.System, markedMessagesSystem(req.System)) || len(body.Messages) != 2 || len(body.Messages[1].Content) != len(tt.content) {
				t.Fatalf("Messages 缓存请求结构错误：%s", raw)
			}
			wantCount := 1
			for i, block := range body.Messages[1].Content {
				value, marked := block["cache_control"]
				if i == tt.markedIndex {
					wantCount++
					if !reflect.DeepEqual(value, map[string]any{"type": "ephemeral"}) {
						t.Errorf("末个可标记内容块的 cache_control = %v", value)
					}
				} else if marked {
					t.Errorf("内容块 %d 意外带缓存标记：%v", i, block)
				}
			}
			if got := bytes.Count(raw, []byte(`"cache_control":`)); got != wantCount {
				t.Errorf("缓存标记数 = %d，期望 %d；请求 %s", got, wantCount, raw)
			}
		})
	}
}

func TestMessagesPromptCacheHistoryMarkers(t *testing.T) {
	local := ContentBlock{Type: BlockText, Text: "合成文本"}
	upstream := ContentBlock{Type: BlockOpaque, Opaque: &OpaqueBlock{
		Protocol: ProtocolMessages, Data: json.RawMessage(`{"type":"text","text":"合成回传"}`),
	}}
	user := Message{Role: RoleUser, Content: []ContentBlock{local}}
	assistant := Message{Role: RoleAssistant, Content: []ContentBlock{local}}
	mixed := Message{Role: RoleUser, Content: []ContentBlock{local, local, upstream}}
	opaque := Message{Role: RoleUser, Content: []ContentBlock{upstream}}
	call := Message{Role: RoleAssistant, Content: []ContentBlock{{Type: BlockToolCall, ToolCall: &ToolCall{ID: "call-1", Name: "lookup"}}}}
	result := Message{Role: RoleTool, Content: []ContentBlock{{Type: BlockToolResult, ToolResult: &ToolResult{CallID: "call-1", Content: "合成结果"}}}}
	type position struct{ message, block int }
	for _, tt := range []struct {
		name         string
		messages     []Message
		wireMessages int
		once         bool
		markers      []position
	}{
		{name: "merged_to_three", messages: []Message{mixed, call, result, user}, wireMessages: 3, markers: []position{{2, 1}}},
		{name: "four_messages", messages: []Message{mixed, assistant, user, assistant}, wireMessages: 4, markers: []position{{0, 1}, {3, 0}}},
		{name: "last_message_is_user", messages: []Message{user, assistant, mixed, assistant, user}, wireMessages: 5, markers: []position{{2, 1}, {4, 0}}},
		{name: "penultimate_user_is_opaque", messages: []Message{user, assistant, opaque, assistant, user, assistant}, wireMessages: 6, markers: []position{{5, 0}}},
		{name: "without_key", messages: []Message{user, assistant, mixed, assistant, user}, wireMessages: 5, once: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := testRequest()
			req.Messages = tt.messages
			if !tt.once {
				req.PromptCacheKey = "synthetic-conversation"
			}
			raw, err := EncodeRequest(ProtocolMessages, "http://127.0.0.1", req)
			if err != nil {
				t.Fatal(err)
			}
			var body struct {
				System   []any `json:"system"`
				Messages []struct {
					Content []map[string]any `json:"content"`
				} `json:"messages"`
			}
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(body.System, markedMessagesSystem(req.System)) || len(body.Messages) != tt.wireMessages {
				t.Fatalf("Messages 缓存请求结构错误：%s", raw)
			}
			var markers []position
			for i, message := range body.Messages {
				for j, block := range message.Content {
					if control, ok := block["cache_control"]; ok {
						markers = append(markers, position{i, j})
						if !reflect.DeepEqual(control, map[string]any{"type": "ephemeral"}) {
							t.Errorf("消息 %d 内容块 %d 的 cache_control = %v", i, j, control)
						}
					}
				}
			}
			if !reflect.DeepEqual(markers, tt.markers) {
				t.Errorf("消息断点位置 = %v，期望 %v；请求 %s", markers, tt.markers, raw)
			}
			if got := bytes.Count(raw, []byte(`"cache_control":`)); got != len(tt.markers)+1 || got > 3 {
				t.Errorf("缓存标记数 = %d，期望 %d 且不超过 3", got, len(tt.markers)+1)
			}
		})
	}
}

func TestOpenAIPromptCacheKeyWire(t *testing.T) {
	for _, protocol := range []Protocol{ProtocolResponses, ProtocolOpenAI} {
		t.Run(string(protocol), func(t *testing.T) {
			for _, key := range []string{"synthetic-conversation", ""} {
				req := testRequest()
				req.PromptCacheKey = key
				raw, err := EncodeRequest(protocol, "http://127.0.0.1", req)
				if err != nil {
					t.Fatal(err)
				}
				var body map[string]any
				if err := json.Unmarshal(raw, &body); err != nil {
					t.Fatal(err)
				}
				if got, present := body["prompt_cache_key"]; present != (key != "") || present && got != key {
					t.Errorf("缓存键 %q 编码为 %v（存在 %t）", key, got, present)
				}
			}
		})
	}
}

func TestPromptCacheRejectionNegotiation(t *testing.T) {
	for _, tt := range []struct {
		protocol                Protocol
		cache, effort           string
		cacheError, effortError string
	}{
		{ProtocolResponses, "prompt_cache_key", "reasoning", `{"error":{"param":"prompt_cache_key","message":"invalid parameter"}}`, "reasoning.effort"},
		{ProtocolOpenAI, "prompt_cache_key", "reasoning_effort", `{"error":{"message":"unknown parameter prompt_cache_key"}}`, "reasoning_effort"},
		{ProtocolMessages, "cache_control", "output_config", `{"error":{"param":"messages[0].content[0].cache_control","message":"invalid parameter"}}`, "output_config.effort"},
	} {
		t.Run(string(tt.protocol), func(t *testing.T) {
			type features struct{ cache, strict, effort bool }
			want := []features{
				{true, true, true}, {false, true, true}, {false, false, true},
				{false, false, false}, {false, false, false},
			}
			var calls atomic.Int32
			p := wireModel(t, tt.protocol, func(w http.ResponseWriter, body map[string]any) {
				n := int(calls.Add(1)) - 1
				if n >= len(want) {
					t.Errorf("意外的上游重试：%v", body)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				_, cache := body[tt.cache]
				if tt.protocol == ProtocolMessages {
					_, cache = body["system"].([]any)
					raw, _ := json.Marshal(body)
					wantMarkers := 0
					if want[n].cache {
						wantMarkers = 2
					}
					if got := bytes.Count(raw, []byte(`"cache_control":`)); got != wantMarkers {
						t.Errorf("第 %d 次请求缓存标记数 = %d，期望 %d", n+1, got, wantMarkers)
					}
				}
				tools, _ := body["tools"].([]any)
				if len(tools) != 1 {
					t.Errorf("工具结构错误：%v", body["tools"])
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				definition, _ := tools[0].(map[string]any)
				if tt.protocol == ProtocolOpenAI {
					definition, _ = definition["function"].(map[string]any)
				}
				strict, hasStrict := definition["strict"]
				if hasStrict && strict != true {
					t.Errorf("第 %d 次请求的 strict = %v，禁用后应省略", n+1, strict)
				}
				_, effort := body[tt.effort]
				if got := (features{cache, hasStrict, effort}); got != want[n] {
					t.Errorf("第 %d 次请求的缓存、严格模式、思考强度 = %+v，期望 %+v", n+1, got, want[n])
				}
				switch n {
				case 0:
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, tt.cacheError)
				case 1:
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, `{"error":{"message":"strict tool schema rejected"}}`)
				case 2:
					w.WriteHeader(http.StatusBadRequest)
					_, _ = fmt.Fprintf(w, `{"error":{"message":"unsupported parameter %s"}}`, tt.effortError)
				default:
					replyModelSuccess(w, tt.protocol)
				}
			})
			var logs bytes.Buffer
			ctx := WithStrictSchemaLogger(t.Context(), slog.New(slog.NewJSONHandler(&logs, nil)))
			req := testRequest()
			req.PromptCacheKey, req.Tools[0].Strict, req.ReasoningEffort = "synthetic-conversation", true, "high"
			for range 2 {
				if _, err := collectStreamContext(t, ctx, p, req); err != nil {
					t.Fatal(err)
				}
			}
			if calls.Load() != int32(len(want)) {
				t.Errorf("上游调用次数 = %d，期望 %d", calls.Load(), len(want))
			}
			assertCacheCapabilityLog(t, logs.String(), tt.protocol, tt.cache, false)
		})
	}
}

func TestPromptCacheUnrelatedBadRequest(t *testing.T) {
	for _, protocol := range []Protocol{ProtocolResponses, ProtocolOpenAI, ProtocolMessages} {
		t.Run(string(protocol), func(t *testing.T) {
			var calls atomic.Int32
			p := wireModel(t, protocol, func(w http.ResponseWriter, _ map[string]any) {
				calls.Add(1)
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":{"param":"messages","message":"invalid synthetic input"}}`)
			})
			req := testRequest()
			req.PromptCacheKey = "synthetic-conversation"
			_, err := collectStream(t, p, req)
			var rejection *Error
			if !errors.As(err, &rejection) || rejection.StatusCode != http.StatusBadRequest || calls.Load() != 1 {
				t.Errorf("无关的 400 应原样返回，实际错误 %v，请求 %d 次", err, calls.Load())
			}
		})
	}
}

func TestPromptCacheSupportedCapabilityLoggedOnce(t *testing.T) {
	for _, protocol := range []Protocol{ProtocolResponses, ProtocolOpenAI, ProtocolMessages} {
		t.Run(string(protocol), func(t *testing.T) {
			p := wireModel(t, protocol, func(w http.ResponseWriter, body map[string]any) {
				raw, _ := json.Marshal(body)
				field := "prompt_cache_key"
				if protocol == ProtocolMessages {
					field = "cache_control"
				}
				if !bytes.Contains(raw, []byte(`"`+field+`":`)) {
					t.Errorf("后续请求缺少 %s：%s", field, raw)
				}
				replyModelSuccess(w, protocol)
			})
			var logs bytes.Buffer
			ctx := WithStrictSchemaLogger(t.Context(), slog.New(slog.NewJSONHandler(&logs, nil)))
			req := testRequest()
			req.PromptCacheKey = "synthetic-conversation"
			for range 2 {
				if _, err := collectStreamContext(t, ctx, p, req); err != nil {
					t.Fatal(err)
				}
			}
			field := "prompt_cache_key"
			if protocol == ProtocolMessages {
				field = "cache_control"
			}
			assertCacheCapabilityLog(t, logs.String(), protocol, field, true)
		})
	}
}

func assertCacheCapabilityLog(t *testing.T, logs string, protocol Protocol, field string, supported bool) {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(logs))
	count := 0
	for {
		var record map[string]any
		err := decoder.Decode(&record)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if record["event"] != "steward.model.cache_capability" {
			continue
		}
		count++
		if record["host"] != "127.0.0.1" || record["protocol"] != string(protocol) || record["field"] != field || record["supported"] != supported {
			t.Errorf("缓存能力日志字段错误：%v", record)
		}
	}
	if count != 1 {
		t.Errorf("缓存能力日志数 = %d，期望 1；日志 %s", count, logs)
	}
}
