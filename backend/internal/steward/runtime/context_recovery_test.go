package runtime

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

func TestUpstreamRejectionWithoutEarlierSteps(t *testing.T) {
	requests := 0
	model := c7ProviderFunc(func(context.Context, provider.Request) (provider.Stream, error) {
		requests++
		return nil, &provider.Error{Class: "content_too_long", Kind: provider.ErrorOther}
	})
	var logs bytes.Buffer
	var end RunEnd
	params := runParams(model)
	params.ModelContextWindow = 32768
	err := NewRunner(&c10SummaryStore{}, runtimeRegistry(t), slog.New(slog.NewJSONHandler(&logs, nil))).Run(t.Context(), params, func(e Event) {
		if e.End != nil {
			end = *e.End
		}
	})
	if err != nil || requests != 1 || end.Reason != EndContextLimit || !strings.Contains(end.Message, "模型端点拒收") || !strings.Contains(logs.String(), `"trigger":"upstream_rejection"`) {
		t.Fatalf("端点拒收且没有历史可收短，得到 %d 次请求、结束原因 %+v、错误 %v", requests, end, err)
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
		rejectAgain bool
		wantReason  EndReason
		wantMain    int
	}{
		{"缩短后成功", nil, false, EndCompleted, 2},
		{"第二次也超限", nil, true, EndContextLimit, 2},
		{"已展示文字", []provider.Event{{Type: provider.EventText, Text: "部分回答"}}, false, EndProviderError, 1},
		{"已生成调用", []provider.Event{modelCall("lookup", `{"query":"合成"}`)}, false, EndProviderError, 1},
		{"已进行搜索", []provider.Event{{Type: provider.EventSearch, Search: &provider.Search{SearchID: "s", Status: "completed"}}}, false, EndProviderError, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			history := c10History(t, 0)
			history[3].Content = oversizedHistoryText(t, provider.RoleAssistant, "较早的逐曲核对结果", 30000)
			store := &c10SummaryStore{memoryRunStore: memoryRunStore{detail: ConversationDetail{Messages: history}}}
			var sizes []int64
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
				if len(sizes) == 1 || tc.rejectAgain {
					return &c7ReviewStream{events: append(slices.Clone(tc.partial), modelUsage(7, 0)), nextErr: &provider.Error{Class: "content_too_long", Kind: provider.ErrorOther}}, nil
				}
				return &fakeStream{events: []provider.Event{{Type: provider.EventText, Text: "按严格版本处理。"}, modelUsage(5, 2), modelDone(provider.FinishNormal)}}, nil
			})
			params := runParams(p)
			params.Protocol = provider.ProtocolResponses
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
			if len(sizes) == 2 && sizes[1] >= sizes[0] || len(sizes) == 1 && summaryCalls != 0 || tc.rejectAgain && !strings.Contains(end.Message, "缩短") {
				t.Errorf("重试输入=%v，摘要次数=%d，结果=%+v", sizes, summaryCalls, end)
			}
		})
	}
}
