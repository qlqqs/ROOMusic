package runtime

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func Test中文运行保留原系统提示词(t *testing.T) {
	if got := replyLanguageRule(i18n.ZhCN); got != "" {
		t.Errorf("中文主请求的附加语言规则 = %q，期望为空", got)
	}
	if got := reviewSystemPrompt(i18n.ZhCN); got != ReviewSystemPrompt {
		t.Errorf("中文审查提示词与原文不同：%q", got)
	}
	if got := summarySystemPrompt(i18n.ZhCN); got != SummarySystemPrompt {
		t.Errorf("中文摘要提示词与原文不同：%q", got)
	}
}

func Test英文运行替换审查和摘要的语言要求(t *testing.T) {
	if got := replyLanguageRule(i18n.En); got != englishReplyRule || got == "" {
		t.Errorf("英文主请求的附加语言规则 = %q", got)
	}
	for _, tc := range []struct {
		name, prompt, zh, en string
	}{
		{"审查", reviewSystemPrompt(i18n.En), reviewReasonZh, reviewReasonEn},
		{"摘要", summarySystemPrompt(i18n.En), summaryZh, summaryEn},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if strings.Contains(tc.prompt, tc.zh) || !strings.Contains(tc.prompt, tc.en) {
				t.Errorf("提示词应包含 %q 且去掉 %q：%q", tc.en, tc.zh, tc.prompt)
			}
		})
	}
}

func Test模型请求按运行语言发送主对话审查和摘要提示词(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		locale                 i18n.Locale
		reply, review, summary string
	}{
		{"中文", i18n.ZhCN, "", ReviewSystemPrompt, SummarySystemPrompt},
		{"英文", i18n.En, englishReplyRule, reviewSystemPrompt(i18n.En), summarySystemPrompt(i18n.En)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &backgroundRunStore{}
			store.detail.Conversation.Mode = "steward"
			store.detail.Messages = c10History(t, summaryInputThreshold+1)
			model := &fakeProvider{next: func(_ context.Context, n int, _ provider.Request) ([]provider.Event, error) {
				switch n {
				case 1:
					return []provider.Event{{Type: provider.EventText, Text: "合成摘要"}, modelDone(provider.FinishNormal)}, nil
				case 2:
					return backgroundCalls(1), nil
				case 3:
					return []provider.Event{
						modelCall("submit_review", `{"items":[{"item_id":"item-1","decision":"rejected","risk":"low","reasons":["合成审查理由"]}]}`),
						modelDone(provider.FinishToolCalls),
					}, nil
				case 4:
					return []provider.Event{{Type: provider.EventText, Text: "完成"}, modelDone(provider.FinishNormal)}, nil
				default:
					t.Fatalf("收到额外模型请求 %d", n)
					return nil, nil
				}
			}}
			params := runParams(model)
			params.Locale, params.Background, params.Caller.User.Role = tc.locale, true, "admin"
			params.SystemSuffix = "\n合成后台提示"
			params.Escalate = func(context.Context, PlanItem, Review, ReviewItem) (string, error) {
				return "synthetic-exception", nil
			}
			runner := NewRunner(store, backgroundSharedRegistry(t), slog.New(slog.DiscardHandler)).WithReviewEvidence(func(context.Context, tool.Caller, PlanItem) (ReviewEvidenceFacts, error) {
				return ReviewEvidenceFacts{Targets: json.RawMessage(`[]`)}, nil
			})
			var end RunEnd
			err := runner.Run(t.Context(), params, func(event Event) {
				if event.End != nil {
					end = *event.End
				}
			})
			if err != nil || end.Reason != EndCompleted || len(model.requests) != 4 {
				t.Fatalf("运行终态 = %+v，请求数 = %d，错误 = %v", end, len(model.requests), err)
			}
			if got := model.requests[0].System; got != tc.summary {
				t.Errorf("摘要请求的系统提示词 = %q", got)
			}
			for _, index := range []int{1, 3} {
				want := systemPromptWithName(params.DisplayName) + tc.reply + params.SystemSuffix
				if got := model.requests[index].System; got != want {
					t.Errorf("第 %d 次主请求的系统提示词 = %q，期望 %q", index+1, got, want)
				}
			}
			review := model.requests[2]
			if review.ForceTool != "submit_review" || !strings.HasPrefix(review.System, tc.review+"\n") {
				t.Errorf("审查请求的强制工具 = %q，系统提示词 = %q", review.ForceTool, review.System)
			}
		})
	}
}
