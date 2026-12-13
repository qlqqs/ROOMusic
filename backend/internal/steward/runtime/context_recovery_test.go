package runtime

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

func TestUpstreamRejectionWithoutEarlierSteps(t *testing.T) {
	var required int64
	for _, tc := range []struct {
		name        string
		window      int64
		locale      i18n.Locale
		wantReason  EndReason
		wantMessage string
	}{
		{"已知窗口", 32768, i18n.ZhCN, EndContextLimit, "模型端点拒收了本次输入。当前问题和最近一步需要保留，暂时没有可再精简的历史。"},
		{"未知窗口中文", 0, i18n.ZhCN, EndContextTooSmall, "模型服务因输入超长拒收了请求。管家至少需要约 %d token 的上下文。请调大模型服务的上下文长度，或换用上下文更大的模型。"},
		{"未知窗口英文", 0, i18n.En, EndContextTooSmall, "The model service rejected the request because the input is too long. The steward needs a context of at least about %d tokens. Increase the context length in your model service or switch to a model with a larger context window."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &fakeProvider{next: func(context.Context, int, provider.Request) ([]provider.Event, error) {
				return nil, &provider.Error{Class: "content_too_long", Kind: provider.ErrorOther}
			}}
			var logs bytes.Buffer
			var end RunEnd
			params := runParams(model)
			params.Protocol, params.Locale, params.ModelContextWindow = provider.ProtocolResponses, tc.locale, tc.window
			params.Text = strings.Repeat("合成", 2000)
			err := NewRunner(&c10SummaryStore{}, runtimeRegistry(t), slog.New(slog.NewJSONHandler(&logs, nil))).Run(t.Context(), params, func(e Event) {
				if e.End != nil {
					end = *e.End
				}
			})
			if err != nil || len(model.requests) != 1 || end.Reason != tc.wantReason || !strings.Contains(logs.String(), `"trigger":"upstream_rejection"`) {
				t.Fatalf("端点拒收且没有历史可收短，得到 %d 次请求、结束原因 %+v、错误 %v", len(model.requests), end, err)
			}
			wantMessage := tc.wantMessage
			if tc.window == 0 {
				request := model.requests[0]
				if len(request.Messages) != 1 || request.Messages[0].Role != provider.RoleUser {
					t.Fatalf("首轮请求应只有一条用户消息，实际有 %d 条消息", len(request.Messages))
				}
				base, err := provider.RequestTokens(params.Protocol, params.Endpoint, request)
				if err != nil {
					t.Fatal(err)
				}
				wantContext := requiredContext(base)
				if required == 0 {
					required = wantContext
				}
				if wantContext != required {
					t.Errorf("同一首轮问题的所需上下文为 %d，期望中英文均为 %d", wantContext, required)
				}
				wantMessage = fmt.Sprintf(wantMessage, wantContext)
			}
			if end.Message != wantMessage {
				t.Errorf("结束说明=%q，期望 %q", end.Message, wantMessage)
			}
		})
	}
}

func TestUpstreamRejectionWhenSummaryDoesNotShrink(t *testing.T) {
	store := &c10SummaryStore{memoryRunStore: memoryRunStore{detail: ConversationDetail{Messages: c10History(t, 0)}}}
	model := &fakeProvider{next: func(_ context.Context, _ int, request provider.Request) ([]provider.Event, error) {
		if request.System == SummarySystemPrompt {
			return []provider.Event{{Type: provider.EventText, Text: strings.Repeat("合成摘要", 2000)}, modelDone(provider.FinishNormal)}, nil
		}
		return nil, &provider.Error{Class: "content_too_long", Kind: provider.ErrorOther}
	}}
	params := runParams(model)
	params.Protocol, params.ModelContextWindow = provider.ProtocolResponses, 32768
	var end RunEnd
	err := NewRunner(store, runtimeRegistry(t), slog.New(slog.DiscardHandler)).Run(t.Context(), params, func(e Event) {
		if e.End != nil {
			end = *e.End
		}
	})
	if err != nil || len(model.requests) != 2 || model.requests[0].System == SummarySystemPrompt || model.requests[1].System != SummarySystemPrompt || store.saved != 0 {
		t.Fatalf("期望端点先拒收主请求，再调用一次摘要，实际请求数=%d，保存摘要次数=%d，错误=%v", len(model.requests), store.saved, err)
	}
	const want = "模型端点拒收了本次输入。生成的摘要没有缩小请求。"
	if end.Reason != EndContextLimit || end.Message != want {
		t.Errorf("结束=%+v，期望 %s 和说明 %q", end, EndContextLimit, want)
	}
}

func TestConversationInputAndOutputFitReportedWindow(t *testing.T) {
	p := RunParams{Protocol: provider.ProtocolMessages}
	for _, tc := range []struct{ window, inputBudget int64 }{
		{0, 272000}, {32768, 28672}, {131072, 122880}, {1000000, 272000},
	} {
		p.ModelContextWindow = tc.window
		if got := p.conversationInputBudget(); got != tc.inputBudget {
			t.Errorf("窗口 %d 的输入预算=%d，期望 %d", tc.window, got, tc.inputBudget)
		}
	}
	p.ModelContextWindow = 32768
	for _, tc := range []struct {
		protocol    provider.Protocol
		limit, want int
	}{
		{provider.ProtocolMessages, 0, 4096}, {provider.ProtocolMessages, 32, 32},
		{provider.ProtocolOpenAI, 0, 0}, {provider.ProtocolResponses, 0, 0},
	} {
		p.Protocol = tc.protocol
		req := p.fitConversationOutput(provider.Request{MaxOutputTokens: tc.limit}, 28672)
		if req.MaxOutputTokens != tc.want {
			t.Errorf("协议 %s 请求输出额度 %d，期望 %d", tc.protocol, req.MaxOutputTokens, tc.want)
		}
	}
}

func TestConversationRetriesOnlyShrunkenUnstartedInput(t *testing.T) {
	for _, tc := range []struct {
		name        string
		partial     []provider.Event
		window      int64
		rejectAgain bool
		wantReason  EndReason
		wantMain    int
	}{
		{"缩短后成功", nil, 0, false, EndCompleted, 2},
		{"第二次也超限", nil, 0, true, EndContextTooSmall, 2},
		{"已知窗口第二次也超限", nil, 131072, true, EndContextLimit, 2},
		{"已展示文字", []provider.Event{{Type: provider.EventText, Text: "部分回答"}}, 0, false, EndProviderError, 1},
		{"已生成调用", []provider.Event{modelCall("lookup", `{"query":"合成"}`)}, 0, false, EndProviderError, 1},
		{"已进行搜索", []provider.Event{{Type: provider.EventSearch, Search: &provider.Search{SearchID: "s", Status: "completed"}}}, 0, false, EndProviderError, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			history := c10History(t, 0)
			history[3].Content = oversizedHistoryText(t, provider.RoleAssistant, "较早的逐曲核对结果", 30000)
			history[len(history)-1].Content = oversizedHistoryText(t, provider.RoleAssistant, "最近的逐曲核对结果", 2000)
			store := &c10SummaryStore{memoryRunStore: memoryRunStore{detail: ConversationDetail{Messages: history}}}
			var sizes []int64
			var latestRequest provider.Request
			var summaryCalls, tools int
			p := c7ProviderFunc(func(_ context.Context, r provider.Request) (provider.Stream, error) {
				if r.System == SummarySystemPrompt {
					summaryCalls++
					return &fakeStream{events: []provider.Event{{Type: provider.EventText, Text: "候选已核对，等待用户决定。"}, modelDone(provider.FinishNormal)}}, nil
				}
				size, err := provider.RequestTokens(provider.ProtocolResponses, "", r)
				if err != nil {
					t.Fatal(err)
				}
				sizes = append(sizes, size)
				latestRequest = r
				if len(sizes) == 1 || tc.rejectAgain {
					return &c7ReviewStream{events: append(slices.Clone(tc.partial), modelUsage(7, 0)), nextErr: &provider.Error{Class: "content_too_long", Kind: provider.ErrorOther}}, nil
				}
				return &fakeStream{events: []provider.Event{{Type: provider.EventText, Text: "按严格版本处理。"}, modelUsage(5, 2), modelDone(provider.FinishNormal)}}, nil
			})
			params := runParams(p)
			params.Protocol, params.ModelContextWindow = provider.ProtocolResponses, tc.window
			params.Text = strings.Repeat("合成", 3500)
			var billed []int64
			params.Usage = func(_ context.Context, kind UsageKind, u provider.Usage) {
				if kind == UsageMain && u.InputTokens != nil {
					billed = append(billed, *u.InputTokens)
				}
			}
			var end RunEnd
			err := NewRunner(store, runtimeRegistry(t), slog.New(slog.DiscardHandler)).Run(t.Context(), params, func(e Event) {
				if e.End != nil {
					end = *e.End
				}
				if e.Type == EventToolStarted {
					tools++
				}
			})
			if err != nil || end.Reason != tc.wantReason || len(sizes) != tc.wantMain || tools != 0 {
				t.Fatalf("结束=%+v，错误=%v，主调用大小=%v，工具执行=%d", end, err, sizes, tools)
			}
			wantBilled := []int64{7}
			if tc.wantMain == 2 {
				if tc.rejectAgain {
					wantBilled = append(wantBilled, 7)
				} else {
					wantBilled = append(wantBilled, 5)
				}
			}
			if !slices.Equal(billed, wantBilled) {
				t.Errorf("逐次实际上报输入用量=%v，期望 %v", billed, wantBilled)
			}
			if len(sizes) == 2 && (sizes[1] >= sizes[0] || summaryCalls != 1) || len(sizes) == 1 && summaryCalls != 0 {
				t.Errorf("重试输入=%v，摘要次数=%d，结果=%+v", sizes, summaryCalls, end)
			}
			switch end.Reason {
			case EndContextTooSmall:
				messages := latestRequest.Messages
				if len(messages) < 2 || messages[len(messages)-1].Role != provider.RoleUser {
					t.Fatalf("缩短后的请求应含历史并以当前用户消息结尾，实际有 %d 条消息", len(messages))
				}
				latestRequest.Messages = messages[len(messages)-1:]
				base, err := provider.RequestTokens(params.Protocol, params.Endpoint, latestRequest)
				if err != nil {
					t.Fatal(err)
				}
				wantContext := requiredContext(base)
				if wantContext == requiredContext(sizes[1]) {
					t.Fatal("测试输入需要区分只含当前问题与仍含历史的窗口估算")
				}
				if want := fmt.Sprintf("管家至少需要约 %d token 的上下文。", wantContext); !strings.Contains(end.Message, want) {
					t.Errorf("结束说明=%q，应包含 %q", end.Message, want)
				}
			case EndContextLimit:
				const want = "模型仍然拒绝了缩短后的输入，已保留本次对话。"
				if end.Message != want {
					t.Errorf("结束说明=%q，期望 %q", end.Message, want)
				}
			}
		})
	}
}
