package app

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/identity"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func TestFillTrialRepairReplacesArtistGroup(t *testing.T) {
	item := curation.FillItem{ID: "范围", Digest: "摘要", Releases: []curation.FillRelease{{
		ID: "发行", Files: []curation.FillFile{{
			ID: "文件", Tags: map[string][]string{"ALBUMARTIST": {"青", "白"}, "COMMENT": {"首版"}},
		}},
	}}}
	rows := []fillRow{newFillRow(item, 1)}
	field := func(field, value, tag string) curation.FillField {
		return curation.FillField{Target: "r1", Field: field, Value: value, Source: curation.FillCitation{File: "f1", Tag: tag, Quote: value}}
	}
	blue, white, edition := field("album_artist", "青", "ALBUMARTIST"), field("album_artist", "白", "ALBUMARTIST"), field("edition", "首版", "COMMENT")
	bind := func(rows []fillRow, fields ...curation.FillField) {
		bindFillRows(rows, map[string]json.RawMessage{"i1": answerJSON(t, fillTestRow(rows[0].modelInput, fields...))}, false)
		if rows[0].Error != "" {
			t.Fatal(rows[0].Error)
		}
	}
	bind(rows, white, blue, edition)
	plans, feedback := fillRepairs(&rows[0])
	if len(plans) != 1 || len(plans[0].indices) != 2 ||
		!strings.Contains(feedback, white.Value) || !strings.Contains(feedback, blue.Value) || strings.Contains(feedback, edition.Value) {
		t.Fatalf("修复范围应为整组署名：%+v，反馈 %q", plans, feedback)
	}

	revised := []fillRow{newFillRow(item, 1)}
	bind(revised, blue, white)
	checks := curation.CheckFillAnswers(item, mergeFillRepairs(rows[0], revised[0], plans))
	if len(checks) != 3 || checks[0].Value != "青" || checks[1].Value != "白" || checks[2].Value != "首版" {
		t.Fatalf("应整组替换署名并保留已通过的版本说明，实际 %+v", checks)
	}
	for _, check := range checks {
		if !check.Accepted || check.Unverified {
			t.Errorf("修复后应通过核对：%+v", check)
		}
	}
}

func TestFillTrialCorrectionPromptCache(t *testing.T) {
	item, first, second := fillCacheRepairFixture(t)
	for _, tc := range []struct {
		name                  string
		protocol              provider.Protocol
		tool                  bool
		firstUsage, nextUsage string
		cached, written       int64
	}{
		{
			name: "responses", protocol: provider.ProtocolResponses,
			firstUsage: `{"input_tokens":17,"output_tokens":5,"input_tokens_details":{"cached_tokens":11}}`,
			nextUsage:  `{"input_tokens":23,"output_tokens":5,"input_tokens_details":{"cached_tokens":7}}`,
			cached:     18,
		},
		{
			name: "chat_tool", protocol: provider.ProtocolOpenAI, tool: true,
			firstUsage: `{"prompt_tokens":17,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":11}}`,
			nextUsage:  `{"prompt_tokens":23,"completion_tokens":5}`,
			cached:     11,
		},
		{
			name: "messages_mixed_usage", protocol: provider.ProtocolMessages,
			firstUsage: `{"input_tokens":6,"cache_read_input_tokens":8,"cache_creation_input_tokens":3}`,
			nextUsage:  `{"input_tokens":23}`,
			cached:     8, written: 3,
		},
		{
			name: "messages_both_report_usage", protocol: provider.ProtocolMessages,
			firstUsage: `{"input_tokens":6,"cache_read_input_tokens":8,"cache_creation_input_tokens":3}`,
			nextUsage:  `{"input_tokens":17,"cache_read_input_tokens":2,"cache_creation_input_tokens":4}`,
			cached:     10, written: 7,
		},
		{
			name: "messages_tool", protocol: provider.ProtocolMessages, tool: true,
			firstUsage: `{"input_tokens":17}`,
			nextUsage:  `{"input_tokens":23}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api, captured := newFillCacheEndpoint(t, tc.protocol, tc.tool,
				fillCacheFrames(t, tc.protocol, tc.tool, first, tc.firstUsage),
				fillCacheFrames(t, tc.protocol, tc.tool, second, tc.nextUsage),
			)
			reply, err := (backgroundLauncher{api: api}).CorrectionText(t.Context(), fillCacheActor, "", 30_000, 0, nil, []curation.FillItem{item})
			if err != nil || reply.Code != "" || reply.Failure != nil || len(reply.Rows) != 1 || reply.Rows[0].Error != "" {
				t.Fatalf("修正结果 %+v，错误 %v", reply, err)
			}
			if reply.Calls != 2 || reply.Input != 40 || reply.Output != 10 || reply.Cached != tc.cached || reply.CacheWrite != tc.written {
				t.Errorf("两轮用量为 %d 次、输入 %d、输出 %d、缓存读 %d、缓存写 %d，期望 2 次、输入 40、输出 10、缓存读 %d、缓存写 %d",
					reply.Calls, reply.Input, reply.Output, reply.Cached, reply.CacheWrite, tc.cached, tc.written)
			}
			requests := captured()
			if len(requests) != 2 {
				t.Fatalf("发出 %d 个请求，期望两轮", len(requests))
			}
			for i, req := range requests {
				var want json.RawMessage
				if tc.protocol != provider.ProtocolMessages {
					want = json.RawMessage(`"curation-correction-v2"`)
				}
				if string(req.CacheKey) != string(want) {
					t.Errorf("第 %d 轮 prompt_cache_key = %s，期望 %s", i+1, req.CacheKey, want)
				}
			}
			firstSystem, _ := requests[0].prompts(t, tc.protocol, false)
			nextSystem, feedback := requests[1].prompts(t, tc.protocol, false)
			if firstSystem != nextSystem {
				t.Error("后续请求的系统提示或文本格式说明与首轮不同")
			}
			if !strings.HasPrefix(feedback, "首轮已结束") {
				t.Errorf("后续请求的末条用户消息缺少开头说明：%q", feedback)
			}
			switch {
			case tc.tool && tc.protocol == provider.ProtocolMessages:
				messages := requests[1].Messages
				if len(messages) != 3 || messages[1].Role != "assistant" || messages[2].Role != "user" {
					t.Fatal("Messages 补答请求缺少首轮工具答复及核对结果")
				}
				call := decodeFillCacheWire[[]fillCacheWireBlock](t, messages[1].Content)
				result := decodeFillCacheWire[[]fillCacheWireBlock](t, messages[2].Content)
				if len(call) != 1 || call[0].Type != "tool_use" || len(result) != 2 || result[0].Type != "tool_result" {
					t.Error("Messages 补答请求未保留工具调用和结果块")
				}
			case tc.tool:
				messages := requests[1].Messages
				if len(messages) != 5 || messages[2].Role != "assistant" || messages[3].Role != "tool" {
					t.Error("后续请求缺少首轮工具答复及核对结果")
				}
			default:
				if !strings.Contains(firstSystem, "每项原样抄 digest") {
					t.Error("首轮系统提示缺少文本格式说明")
				}
				if !strings.Contains(feedback, "返回 JSON") || !strings.Contains(feedback, "每项保留 digest") {
					t.Errorf("文本入口的末条用户消息缺少后续 JSON 格式说明：%q", feedback)
				}
			}
			if checks := reply.Rows[0].Checks; len(checks) != 1 || !checks[0].Accepted || !checks[0].Repaired {
				t.Errorf("未获得通过核对的修复结果：%+v", checks)
			}
		})
	}
}

func TestFillTrialCorrectionDoesNotCountUnsentFollowup(t *testing.T) {
	item, first, _ := fillCacheRepairFixture(t)
	const day = 30_000
	api, captured := newFillCacheEndpoint(t, provider.ProtocolOpenAI, false,
		fillCacheFrames(t, provider.ProtocolOpenAI, false, first, `{"prompt_tokens":29989,"completion_tokens":5}`),
	)
	reply, err := (backgroundLauncher{api: api}).CorrectionText(t.Context(), fillCacheActor, "", day, 0, fixedDay(day), []curation.FillItem{item})
	if err != nil || reply.Code != "" || reply.Failure != nil {
		t.Fatalf("修正结果 %+v，错误 %v", reply, err)
	}
	// 扣掉首轮用量后还有六个 token，后续请求会进入预算检查并在发送前返回。
	if got := len(captured()); got != 1 || reply.Calls != 1 || reply.Input != 29989 || reply.Output != 5 || reply.Cached != 0 || reply.CacheWrite != 0 {
		t.Fatalf("上游收到 %d 个请求，修正用量 %+v", got, reply)
	}
	if len(reply.Rows) != 1 || len(reply.Rows[0].Checks) != 1 || reply.Rows[0].Checks[0].Accepted {
		t.Fatalf("首轮应保留未修复的出处错误：%+v", reply.Rows)
	}
}

func TestCorrectionTextClassifiesUpstreamContextRejection(t *testing.T) {
	const rejection = `{"type":"response.failed","response":{"error":{"code":"context_length_exceeded","message":"Input too long"}}}`
	api, captured := newFillCacheEndpoint(t, provider.ProtocolResponses, false, "event: response.failed\ndata: "+rejection+"\n\n")
	item, _, _ := fillCacheRepairFixture(t)
	reply, err := (backgroundLauncher{api: api}).CorrectionText(t.Context(), fillCacheActor, "", 30_000, 0, nil, []curation.FillItem{item})
	if err != nil || reply.Code != "request_budget" || reply.Failure != nil || reply.Calls != 1 || len(captured()) != 1 {
		t.Fatalf("期望一次请求并将上游超长拒收归为 request_budget，实际 %+v，错误 %v", reply, err)
	}
}

func TestFillTrialTextPromptCache(t *testing.T) {
	for _, protocol := range []provider.Protocol{provider.ProtocolResponses, provider.ProtocolOpenAI, provider.ProtocolMessages} {
		t.Run(string(protocol), func(t *testing.T) {
			api, captured := newFillCacheEndpoint(t, protocol, false, fillCacheFrames(t, protocol, false, "合成报告", `{}`))
			answer, _, err := api.FillTrialText(t.Context(), fillCacheActor, "", "合成提示", "合成输入", 30_000, 0)
			if err != nil || answer != "合成报告" {
				t.Fatalf("试填报告 %q，错误 %v", answer, err)
			}
			requests := captured()
			if len(requests) != 1 {
				t.Fatalf("发出 %d 个试填请求，期望 1", len(requests))
			}
			if key := requests[0].CacheKey; key != nil {
				t.Errorf("试填报告的请求体出现 prompt_cache_key = %s", key)
			}
			system, input := requests[0].prompts(t, protocol, true)
			if system != "合成提示" || input != "合成输入" {
				t.Errorf("试填请求的系统提示 %q，用户输入 %q", system, input)
			}
		})
	}
}

func TestFillTrialMessagesOutputLimit(t *testing.T) {
	request := stewardapi.FillTrialRequest{
		System: "合成提示", Budget: 30_000,
		Messages: []provider.Message{fillTextMessage(provider.RoleUser, "合成输入")},
	}
	size, err := provider.RequestTokens(provider.ProtocolOpenAI, "http://127.0.0.1", provider.Request{
		Model: "synthetic-model", System: request.System, Messages: request.Messages,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                 string
		maxOutput, remaining int64
		want                 int
	}{
		{"不限", 0, -1, 0},
		{"仅单次上限", 4096, -1, 4096},
		{"仅日额度", 0, size + 512, 512},
		{"单次上限更小", 4096, size + 5000, 4096},
		{"日余量更小", 4096, size + 512, 512},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api, captured := newFillCacheEndpoint(t, provider.ProtocolOpenAI, false,
				fillCacheFrames(t, provider.ProtocolOpenAI, false, "合成报告", `{}`))
			input := request
			input.MaxOutput = tc.maxOutput
			if tc.remaining >= 0 {
				input.DailyOutput = fixedDay(tc.remaining)
			}
			reply, err := api.FillTrialMessages(t.Context(), fillCacheActor, "", input)
			if err != nil || !reply.Sent || reply.Answer != "合成报告" {
				t.Fatalf("试填结果 %+v，错误 %v", reply, err)
			}
			wire := captured()
			if len(wire) != 1 {
				t.Fatalf("期望一次模型请求，实际 %d 次", len(wire))
			}
			var output *int
			for _, limit := range []*int{wire[0].MaxTokens, wire[0].MaxCompletionTokens} {
				if limit != nil {
					output = limit
				}
			}
			if tc.want == 0 {
				if output != nil {
					t.Errorf("不限时请求应省略输出上限，实际 %d", *output)
				}
			} else if output == nil {
				t.Errorf("请求缺少输出上限，期望 %d", tc.want)
			} else if *output != tc.want {
				t.Errorf("请求输出上限 %d，期望 %d", *output, tc.want)
			}
		})
	}
}

func fillCacheRepairFixture(t *testing.T) (curation.FillItem, string, string) {
	t.Helper()
	item := curation.FillItem{ID: "合成范围", Digest: "合成摘要", Releases: []curation.FillRelease{{
		ID: "合成发行", Files: []curation.FillFile{{ID: "合成文件", Tags: map[string][]string{"COMMENT": {"首版"}}}},
	}}}
	m := newFillRow(item, 1).modelInput
	field := curation.FillField{Target: "r1", Field: "edition", Value: "首版", Source: curation.FillCitation{File: "f99", Tag: "COMMENT", Quote: "首版"}}
	first := fillTestReply(t, m, field)
	field.Source.File = "f1"
	album := fillTestRow(m, field)["r1"].(fillTestObject)
	second := fillTestObject{"items": fillTestObject{m.ID: fillTestObject{"digest": m.Digest, "r1": fillTestObject{"edition": album["edition"]}}}}
	return item, string(first), string(answerJSON(t, second))
}

func fillCacheFrames(t *testing.T, protocol provider.Protocol, tool bool, answer, usage string) string {
	t.Helper()
	body := answerJSON(t, answer)
	frame := func(payload string) string { return "data: " + payload + "\n\n" }
	switch protocol {
	case provider.ProtocolResponses:
		return frame(fmt.Sprintf(`{"type":"response.output_text.delta","delta":%s}`, body)) +
			frame(fmt.Sprintf(`{"type":"response.completed","response":{"status":"completed","usage":%s}}`, usage))
	case provider.ProtocolMessages:
		block := fmt.Sprintf(`{"type":"text","text":%s}`, body)
		stop := "end_turn"
		if tool {
			block = fmt.Sprintf(`{"type":"tool_use","id":"synthetic-call","name":"submit_corrections","input":%s}`, answer)
			stop = "tool_use"
		}
		return frame(fmt.Sprintf(`{"type":"message_start","message":{"usage":%s}}`, usage)) +
			frame(fmt.Sprintf(`{"type":"content_block_start","index":0,"content_block":%s}`, block)) +
			frame(`{"type":"content_block_stop","index":0}`) +
			frame(fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q},"usage":{"output_tokens":5}}`, stop)) +
			frame(`{"type":"message_stop"}`)
	default:
		delta, finish := fmt.Sprintf(`{"content":%s}`, body), "stop"
		if tool {
			delta = fmt.Sprintf(`{"tool_calls":[{"index":0,"id":"synthetic-call","type":"function","function":{"name":"submit_corrections","arguments":%s}}]}`, body)
			finish = "tool_calls"
		}
		return frame(fmt.Sprintf(`{"choices":[{"index":0,"delta":%s,"finish_reason":%q}]}`, delta, finish)) +
			frame(fmt.Sprintf(`{"choices":[],"usage":%s}`, usage)) + frame("[DONE]")
	}
}

type fillCacheWireMessage struct {
	Role    string
	Content json.RawMessage
}

type fillCacheWireRequest struct {
	MaxTokens           *int            `json:"max_tokens"`
	MaxCompletionTokens *int            `json:"max_completion_tokens"`
	CacheKey            json.RawMessage `json:"prompt_cache_key"`
	Instructions        string
	System              json.RawMessage
	Messages            []fillCacheWireMessage
	Input               []fillCacheWireMessage
}

type fillCacheWireBlock struct {
	Type         string
	Text         string
	CacheControl json.RawMessage `json:"cache_control"`
}

func (r fillCacheWireRequest) prompts(t *testing.T, protocol provider.Protocol, cacheSystem bool) (string, string) {
	t.Helper()
	messages := r.Messages
	system := r.Instructions
	switch protocol {
	case provider.ProtocolOpenAI:
		if len(messages) == 0 || messages[0].Role != "system" {
			t.Fatal("Chat 请求缺少首条系统消息")
		}
		system = decodeFillCacheWire[string](t, messages[0].Content)
	case provider.ProtocolResponses:
		messages = r.Input
	case provider.ProtocolMessages:
		if !cacheSystem {
			system = decodeFillCacheWire[string](t, r.System)
			break
		}
		blocks := decodeFillCacheWire[[]fillCacheWireBlock](t, r.System)
		if len(blocks) == 0 {
			t.Fatal("Messages 请求缺少系统提示块")
		}
		last := blocks[len(blocks)-1]
		control := decodeFillCacheWire[map[string]string](t, last.CacheControl)
		if control["type"] != "ephemeral" {
			t.Errorf("Messages 系统提示末块缓存标记 %v，期望 ephemeral", control)
		}
		system = last.Text
	}
	if system == "" || len(messages) == 0 || messages[len(messages)-1].Role != "user" {
		t.Fatal("请求缺少系统提示或末条用户消息")
	}
	last := messages[len(messages)-1].Content
	if protocol != provider.ProtocolMessages {
		return system, decodeFillCacheWire[string](t, last)
	}
	blocks := decodeFillCacheWire[[]fillCacheWireBlock](t, last)
	if len(blocks) == 0 {
		t.Fatal("Messages 末条用户消息缺少内容块")
	}
	for _, block := range blocks {
		if block.CacheControl != nil {
			t.Errorf("Messages 末条用户消息带 cache_control：%s", block.CacheControl)
		}
	}
	return system, blocks[len(blocks)-1].Text
}

func decodeFillCacheWire[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var decoded T
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("无法读取请求字段 %s：%v", raw, err)
	}
	return decoded
}

func newFillCacheEndpoint(t *testing.T, protocol provider.Protocol, tool bool, frames ...string) (*stewardapi.Handlers, func() []fillCacheWireRequest) {
	t.Helper()
	responses := make([]fillUpstreamResponse, len(frames))
	for i, frame := range frames {
		responses[i] = fillUpstreamResponse{body: frame}
	}
	return newFillScriptEndpoint(t, protocol, tool, responses...)
}

// fillUpstreamResponse 是合成上游的一次回应；status 为零时按事件流返回 body。
type fillUpstreamResponse struct {
	status     int
	retryAfter string
	body       string
}

func newFillScriptEndpoint(t *testing.T, protocol provider.Protocol, tool bool, responses ...fillUpstreamResponse) (*stewardapi.Handlers, func() []fillCacheWireRequest) {
	t.Helper()
	var mu sync.Mutex
	var requests []fillCacheWireRequest
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req fillCacheWireRequest
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil {
			http.Error(w, "invalid model request", http.StatusBadRequest)
			return
		}
		mu.Lock()
		i := len(requests)
		requests = append(requests, req)
		mu.Unlock()
		if i >= len(responses) {
			http.Error(w, "unexpected model request", http.StatusBadRequest)
			return
		}
		response := responses[i]
		if response.retryAfter != "" {
			w.Header().Set("Retry-After", response.retryAfter)
		}
		if response.status != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(response.status)
			_, _ = io.WriteString(w, response.body)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, response.body)
	}))
	t.Cleanup(upstream.Close)
	overrides := `{"tool_support":"unsupported"}`
	if tool {
		overrides = `{"tool_support":"supported"}`
	}
	db := sql.OpenDB(fillCacheSettings{upstream.URL, string(protocol), overrides})
	t.Cleanup(func() { _ = db.Close() })
	api := stewardapi.New(identity.NewGuardWithSameHost(db), runtime.NewStore(db), nil, nil, slog.New(slog.DiscardHandler))
	return api, func() []fillCacheWireRequest {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(requests)
	}
}

const fillCacheActor = "10000000-0000-4000-8000-000000000001"

// 只返回试填所需的合成账号和模型配置。
type fillCacheSettings struct{ endpoint, protocol, overrides string }

func (s fillCacheSettings) Connect(context.Context) (driver.Conn, error) { return s, nil }
func (s fillCacheSettings) Driver() driver.Driver                        { return s }
func (s fillCacheSettings) Open(string) (driver.Conn, error)             { return s, nil }
func (s fillCacheSettings) Close() error                                 { return nil }
func (s fillCacheSettings) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (s fillCacheSettings) Begin() (driver.Tx, error)                    { return nil, driver.ErrSkip }

func (s fillCacheSettings) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if len(args) != 1 || args[0].Value != fillCacheActor {
		return nil, fmt.Errorf("意外的试填查询参数：%v", args)
	}
	var values []driver.Value
	switch {
	case strings.Contains(query, "FROM users"):
		values = []driver.Value{fillCacheActor, "synthetic-admin", "admin", nil}
	case strings.Contains(query, "FROM steward_user_settings"):
		values = []driver.Value{fillCacheActor, s.endpoint, nil, "", s.protocol, "synthetic-model",
			"", nil, nil, []byte(s.overrides), time.Unix(0, 0), "", "none", "", "", nil, "", "assistant"}
	default:
		return nil, fmt.Errorf("意外的试填查询：%s", query)
	}
	return &fillCacheSettingsRow{values: values}, nil
}

type fillCacheSettingsRow struct{ values []driver.Value }

func (r *fillCacheSettingsRow) Columns() []string { return make([]string, len(r.values)) }
func (r *fillCacheSettingsRow) Close() error      { return nil }
func (r *fillCacheSettingsRow) Next(dest []driver.Value) error {
	if r.values == nil {
		return io.EOF
	}
	copy(dest, r.values)
	r.values = nil
	return nil
}

// fixedDay 模拟调度器的日额度占用：参数是本次输入加此前用量，返回剩余的回复上限。
func fixedDay(remaining int64) func(int64) int64 {
	return func(n int64) int64 {
		if remaining <= n {
			return -1
		}
		return remaining - n
	}
}
