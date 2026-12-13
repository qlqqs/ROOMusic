package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestBackgroundInputBudgetAndOutputAllowance(t *testing.T) {
	for _, tc := range []struct {
		name                                     string
		budgetDelta, dayAllowance, itemAllowance int64
		replyLimit                               int64
		wantEnd                                  EndReason
		wantOutput                               int
	}{
		{"输入等于单次上限", 0, 0, 0, 0, EndCompleted, 0},
		{"输入超过单次上限一", -1, 0, 0, 0, EndProviderError, 0},
		{"只有单次回复上限", 0, 0, 0, 4096, EndCompleted, 4096},
		{"单次回复上限最小", 0, 3500, 4300, 1024, EndCompleted, 1024},
		{"日额度扣除输入", 0, 3500, 0, 0, EndCompleted, 3500},
		{"日额度放不下输入", 0, -1, 0, 4096, EndCurationStopped, 0},
		{"本项额度最小", 0, 3500, 2100, 4096, EndCompleted, 2100},
		{"日额度最小", 0, 3500, 4300, 4096, EndCompleted, 3500},
		{"本项额度刚好用完", 0, 3500, -1, 4096, EndItemLimit, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &memoryRunStore{detail: ConversationDetail{Conversation: Conversation{Mode: "steward"}}}
			p := &fakeProvider{next: func(_ context.Context, _ int, r provider.Request) ([]provider.Event, error) {
				if r.MaxOutputTokens != tc.wantOutput || r.ReasoningEffort != "high" {
					t.Errorf("模型请求输出上限=%d、强度=%s，期望 %d/high", r.MaxOutputTokens, r.ReasoningEffort, tc.wantOutput)
				}
				return []provider.Event{modelUsage(10, 2), modelDone(provider.FinishNormal)}, nil
			}}
			params := runParams(p)
			params.Protocol, params.Endpoint = provider.ProtocolOpenAI, "http://127.0.0.1"
			params.Background, params.ReasoningEffort = true, "high"
			runner := NewRunner(store, runtimeRegistry(t), slog.New(slog.DiscardHandler))
			estimate, err := runner.EstimateBackground(t.Context(), params)
			if err != nil || estimate <= 1 {
				t.Fatalf("输入估算=%d，错误=%v", estimate, err)
			}
			params.RequestBudget = estimate + tc.budgetDelta
			params.RequestOutputLimit = tc.replyLimit
			if tc.dayAllowance != 0 {
				params.DailyOutputBudget = func(input int64) int64 {
					if input != estimate {
						t.Errorf("日额度扣除输入 %d，期望 %d", input, estimate)
					}
					return tc.dayAllowance
				}
			}
			if tc.itemAllowance != 0 {
				params.RemainingItemBudget = func() (int, int64) {
					if tc.itemAllowance < 0 {
						return 1, estimate
					}
					return 1, estimate + tc.itemAllowance
				}
				params.OnToolCalls = func(context.Context, int) error { return nil }
			}
			var end RunEnd
			err = runner.Run(t.Context(), params, func(e Event) {
				if e.End != nil {
					end = *e.End
				}
			})
			wantCalls := 0
			if tc.wantEnd == EndCompleted {
				wantCalls = 1
			}
			if err != nil || end.Reason != tc.wantEnd || len(p.requests) != wantCalls {
				t.Fatalf("结束原因=%+v，请求数=%d，错误=%v，期望 %s/%d", end, len(p.requests), err, tc.wantEnd, wantCalls)
			}
			if tc.budgetDelta < 0 && (end.ProviderFailure == nil || end.ProviderFailure.Class != "content_too_long") {
				t.Errorf("后台单次超限分类=%+v", end.ProviderFailure)
			}
			assertReleased(t, store, p)
		})
	}
}

func TestRunCumulativeTokenBoundary(t *testing.T) {
	for _, tc := range []struct {
		name       string
		lastOutput int64
		wantSteps  int
		wantEnd    EndReason
	}{
		{"累计差一", 1, 3, EndCompleted},
		{"累计正好", 2, 2, EndTokenLimit},
		{"累计超过一", 3, 2, EndTokenLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakeProvider{next: func(_ context.Context, step int, _ provider.Request) ([]provider.Event, error) {
				if step == 3 {
					return []provider.Event{modelDone(provider.FinishNormal)}, nil
				}
				output := int64(1)
				if step == 2 {
					output = tc.lastOutput
				}
				return []provider.Event{modelUsage(999998+int64(step-1), output), modelCall("lookup", `{"query":"合成"}`), modelDone(provider.FinishToolCalls)}, nil
			}}
			var end EndReason
			var calls int
			store := &memoryRunStore{}
			err := NewRunner(store, runtimeRegistry(t), slog.New(slog.DiscardHandler)).Run(t.Context(), runParams(p), func(e Event) {
				if e.Type == EventToolStarted {
					calls++
				}
				if e.End != nil {
					end = e.End.Reason
				}
			})
			if err != nil || end != tc.wantEnd || len(p.requests) != tc.wantSteps || calls != tc.wantSteps-1 {
				t.Fatalf("结束=%s，模型步骤=%d，工具调用=%d，错误=%v", end, len(p.requests), calls, err)
			}
		})
	}
}

func TestRunFirstTurnContextTooSmall(t *testing.T) {
	for _, tc := range []struct {
		locale i18n.Locale
		want   string
	}{
		{i18n.ZhCN, "模型上下文长度为 32768 token，管家至少需要约 %d token。请调大模型服务的上下文长度，或换用上下文更大的模型。"},
		{i18n.En, "The model's context length is 32768 tokens. The steward needs at least about %d tokens. Increase the context length in your model service or switch to a model with a larger context window."},
	} {
		t.Run(string(tc.locale), func(t *testing.T) {
			registry := runtimeRegistry(t)
			if err := registry.Register(tool.Definition{
				Name: "large_schema", Description: strings.Repeat("合成说明", 8000),
				MinRole: tool.RoleMember, Scope: tool.ScopeRead, Input: json.RawMessage(`{"type":"object"}`), Output: json.RawMessage(`{}`),
				Handler: func(context.Context, tool.Caller, json.RawMessage) (json.RawMessage, error) {
					return json.RawMessage(`{}`), nil
				},
			}); err != nil {
				t.Fatal(err)
			}
			model := &fakeProvider{next: func(context.Context, int, provider.Request) ([]provider.Event, error) {
				return []provider.Event{modelDone(provider.FinishNormal)}, nil
			}}
			params := runParams(model)
			params.Protocol, params.Locale = provider.ProtocolOpenAI, tc.locale
			params.Text, params.Caller.Mode = "合成问题", "assistant"
			unlimited := &memoryRunStore{}
			if err := NewRunner(unlimited, registry, slog.New(slog.DiscardHandler)).Run(t.Context(), params, func(Event) {}); err != nil || len(model.requests) != 1 {
				t.Fatalf("基准运行请求数 %d，错误 %v", len(model.requests), err)
			}
			base, err := provider.RequestTokens(params.Protocol, params.Endpoint, model.requests[0])
			if err != nil || base <= 28672 {
				t.Fatalf("基准首步输入 %d，错误 %v", base, err)
			}
			want := (base + base/7 + 1023) / 1024 * 1024

			params.ModelContextWindow = 32768
			model.requests = nil
			store := &memoryRunStore{}
			var end RunEnd
			err = NewRunner(store, registry, slog.New(slog.DiscardHandler)).Run(t.Context(), params, func(e Event) {
				if e.End != nil {
					end = *e.End
				}
			})
			if err != nil || len(model.requests) != 0 || store.appends != 1 ||
				end.Reason != EndContextTooSmall || end.Message != fmt.Sprintf(tc.want, want) {
				t.Fatalf("结束=%+v，请求=%d，消息=%d，错误=%v，期望所需窗口=%d", end, len(model.requests), store.appends, err, want)
			}
			assertReleased(t, store, model)
		})
	}
}

func TestRunContextInputBoundary(t *testing.T) {
	registry := runtimeRegistry(t)
	const limit = 272000
	baseline := &fakeProvider{next: func(context.Context, int, provider.Request) ([]provider.Event, error) {
		return []provider.Event{modelDone(provider.FinishNormal)}, nil
	}}
	measure := runParams(baseline)
	measure.Protocol = provider.ProtocolOpenAI
	measure.Text = "!"
	if err := NewRunner(&memoryRunStore{}, registry, slog.New(slog.DiscardHandler)).Run(t.Context(), measure, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if len(baseline.requests) != 1 {
		t.Fatal("缺少基准请求")
	}
	base, err := provider.RequestTokens(measure.Protocol, measure.Endpoint, baseline.requests[0])
	if err != nil || base >= limit {
		t.Fatalf("基准输入估算=%d，错误=%v", base, err)
	}
	for _, tc := range []struct {
		name  string
		extra int
		end   EndReason
	}{
		{"恰好等于上限", 0, EndCompleted},
		{"超过一个输入 token", 1, EndContextLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakeProvider{next: func(_ context.Context, _ int, request provider.Request) ([]provider.Event, error) {
				size, err := provider.RequestTokens(measure.Protocol, measure.Endpoint, request)
				if size != limit || err != nil {
					t.Errorf("发出的输入=%d，错误=%v", size, err)
				}
				return []provider.Event{modelDone(provider.FinishNormal)}, nil
			}}
			params := measure
			params.Provider = p
			params.Text += strings.Repeat("字", limit-int(base)+tc.extra)
			var end RunEnd
			store := &memoryRunStore{}
			err := NewRunner(store, registry, slog.New(slog.DiscardHandler)).Run(t.Context(), params, func(e Event) {
				if e.End != nil {
					end = *e.End
				}
			})
			if err != nil || end.Reason != tc.end || len(p.requests) != 1-tc.extra {
				t.Fatalf("结束=%+v，请求=%d，错误=%v", end, len(p.requests), err)
			}
			assertReleased(t, store, p)
		})
	}
}

func TestRunContextCompactsWithUnknownUsage(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		earlySize, recentSize int
		window                int64
		end                   EndReason
		mainCalls             int
	}{
		{"未知窗口压缩后可继续", 100000, 40000, 0, EndCompleted, 1},
		{"32k 窗口压缩后可继续", 12000, 4000, 32768, EndCompleted, 1},
		{"保留的最近回合仍超限", 100000, 137000, 0, EndContextLimit, 0},
		{"32k 窗口保留回合仍超限", 8000, 15000, 32768, EndContextLimit, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			history := c10History(t, 0)
			history[len(history)-1].InputTokens = nil
			history[0].Content = oversizedHistoryText(t, provider.RoleUser, "早先合成内容", tc.earlySize)
			history[len(history)-1].Content = oversizedHistoryText(t, provider.RoleAssistant, "最近合成内容", tc.recentSize)
			store := &c10SummaryStore{memoryRunStore: memoryRunStore{detail: ConversationDetail{Messages: history}}}
			var summaryCalls, mainCalls int
			p := &fakeProvider{next: func(_ context.Context, _ int, request provider.Request) ([]provider.Event, error) {
				if request.ReasoningEffort != "low" || request.MaxOutputTokens != 0 {
					t.Errorf("模型请求强度=%s、输出上限=%d", request.ReasoningEffort, request.MaxOutputTokens)
				}
				if request.System == SummarySystemPrompt {
					summaryCalls++
					return []provider.Event{{Type: provider.EventText, Text: "合成摘要"}, modelDone(provider.FinishNormal)}, nil
				}
				mainCalls++
				raw, err := json.Marshal(request.Messages)
				if err != nil || strings.Contains(string(raw), "早先合成内容") || !strings.Contains(string(raw), "合成摘要") || !strings.Contains(string(raw), "最近合成内容") {
					t.Error("主请求应回放摘要和最近的完整回合")
				}
				return []provider.Event{modelDone(provider.FinishNormal)}, nil
			}}
			params := runParams(p)
			params.Protocol = provider.ProtocolOpenAI
			params.ReasoningEffort = "low"
			params.ModelContextWindow = tc.window
			var end RunEnd
			err := NewRunner(store, runtimeRegistry(t), slog.New(slog.DiscardHandler)).Run(t.Context(), params, func(e Event) {
				if e.End != nil {
					end = *e.End
				}
			})
			if err != nil || end.Reason != tc.end || summaryCalls != 1 || store.saved != 1 || mainCalls != tc.mainCalls {
				t.Fatalf("结束=%+v，摘要调用=%d，落库=%d，主请求=%d，错误=%v", end, summaryCalls, store.saved, mainCalls, err)
			}
			assertReleased(t, &store.memoryRunStore, p)
		})
	}
}

func oversizedHistoryText(t *testing.T, role provider.Role, label string, size int) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(textMessage(role, label+strings.Repeat("合成", size)))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestRunContextLimitAfterToolResultGrowsInput(t *testing.T) {
	registry := tool.NewRegistry()
	if err := registry.Register(tool.Definition{
		Name: "large_lookup", Description: "合成查询", MinRole: tool.RoleMember, Scope: tool.ScopeRead,
		Input: json.RawMessage(`{"type":"object"}`), Output: json.RawMessage(`{"type":"object"}`),
		Handler: func(context.Context, tool.Caller, json.RawMessage) (json.RawMessage, error) {
			return json.Marshal(map[string]string{"value": strings.Repeat("!", 60000)})
		},
	}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	p := &fakeProvider{next: func(_ context.Context, _ int, request provider.Request) ([]provider.Event, error) {
		calls++
		return []provider.Event{modelCall("large_lookup", `{}`), modelDone(provider.FinishToolCalls)}, nil
	}}
	params := runParams(p)
	params.Protocol, params.Text = provider.ProtocolOpenAI, strings.Repeat("字", 250000)
	store := &memoryRunStore{}
	var end RunEnd
	err := NewRunner(store, registry, slog.New(slog.DiscardHandler)).Run(t.Context(), params, func(e Event) {
		if e.End != nil {
			end = *e.End
		}
	})
	if err != nil || end.Reason != EndContextLimit || calls != 1 || len(store.detail.Messages) != 3 || store.detail.Messages[2].Role != "tool" {
		t.Fatalf("工具结果超限后结束=%+v，主请求=%d，落库消息=%d，错误=%v", end, calls, len(store.detail.Messages), err)
	}
	assertReleased(t, store, p)
}
