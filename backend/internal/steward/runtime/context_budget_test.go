package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

func TestInTurnCompactionKeepsQuestionAndGoalOnReload(t *testing.T) {
	for _, protocol := range []provider.Protocol{provider.ProtocolOpenAI, provider.ProtocolResponses, provider.ProtocolMessages} {
		t.Run(string(protocol), func(t *testing.T) {
			var history []Message
			add := func(role provider.Role, blocks ...provider.ContentBlock) {
				t.Helper()
				content, err := json.Marshal(messageContent{Message: provider.Message{Role: role, Content: blocks}})
				if err != nil {
					t.Fatal(err)
				}
				history = append(history, Message{ID: fmt.Sprintf("original-%d", len(history)), Role: string(role), Content: content})
			}
			text := func(v string) provider.ContentBlock { return provider.ContentBlock{Type: provider.BlockText, Text: v} }
			call := func(id, name string, args string) provider.ContentBlock {
				return provider.ContentBlock{Type: provider.BlockToolCall, ToolCall: &provider.ToolCall{ID: id, Name: name, Arguments: json.RawMessage(args)}}
			}
			result := func(id, v string) provider.ContentBlock {
				return provider.ContentBlock{Type: provider.BlockToolResult, ToolResult: &provider.ToolResult{CallID: id, Content: v}}
			}
			add(provider.RoleUser, text("逐张核对本批专辑的发行版本"))
			for i := range 9 {
				a, b := fmt.Sprintf("q-%da", i), fmt.Sprintf("q-%db", i)
				add(provider.RoleAssistant, call(a, "lookup", `{"query":"合成"}`), call(b, "lookup", `{"query":"另一候选"}`))
				add(provider.RoleTool, result(a, strings.Repeat("!", 3400)))
				add(provider.RoleTool, result(b, strings.Repeat("!", 3400)))
			}
			add(provider.RoleAssistant, text("四个版本均有歧义；尚未写入匹配。"))
			add(provider.RoleAssistant, call("ask", askUserName, `{"question":"如何处理？","options":[{"label":"严格区分版本"},{"label":"允许代表版本"}]}`))
			history[len(history)-1].ToolCalls = []ToolCall{{Name: askUserName, Status: "succeeded"}}
			add(provider.RoleTool, result("ask", `{"awaiting_answer":true}`))
			questionResult := len(history) - 1
			add(provider.RoleUser, text("选择严格区分版本"))
			// 用户答复后继续调查新资料，压力最大时可越过选择所在位置，仍须精确重放决定。
			for i := range 9 {
				id := fmt.Sprintf("after-answer-%d", i)
				add(provider.RoleAssistant, call(id, "lookup", `{"query":"尚待核对"}`))
				add(provider.RoleTool, result(id, strings.Repeat("!", 3500)))
			}

			store := &c10SummaryStore{memoryRunStore: memoryRunStore{detail: ConversationDetail{Messages: history}}}
			runner := NewRunner(store, runtimeRegistry(t), slog.New(slog.DiscardHandler))
			projection := runState{Runner: runner, params: RunParams{Protocol: protocol}}
			atChoice, err := projection.replayWithSummary(history, ConversationSummary{Text: "本批四项已核对。", ThroughMessageID: &history[questionResult].ID})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(atChoice)
			if err != nil {
				t.Fatal(err)
			}
			for _, marker := range []string{"逐张核对本批", "四个版本均有歧义", "如何处理？", "允许代表版本", "awaiting_answer", "选择严格区分版本"} {
				if strings.Count(string(raw), marker) != 1 {
					t.Fatalf("分界正好落在用户选择之前，必须重放一次 %s", marker)
				}
			}
			summaryCalls, mainCalls := 0, 0
			p := &fakeProvider{next: func(_ context.Context, _ int, request provider.Request) ([]provider.Event, error) {
				if request.System == SummarySystemPrompt {
					summaryCalls++
					return []provider.Event{{Type: provider.EventText, Text: "本批四项已核对。"}, modelDone(provider.FinishNormal)}, nil
				}
				mainCalls++
				raw, _ := json.Marshal(request.Messages)
				for _, marker := range []string{"逐张核对本批", "四个版本均有歧义", "尚未写入匹配", "允许代表版本", "本批四项已核对", "选择严格区分版本"} {
					if !strings.Contains(string(raw), marker) {
						t.Errorf("重放缺少 %s", marker)
					}
				}
				calls := map[string]bool{}
				for _, msg := range request.Messages {
					for _, b := range msg.Content {
						if b.ToolCall != nil {
							calls[b.ToolCall.ID] = true
						}
						if b.ToolResult != nil && !calls[b.ToolResult.CallID] {
							t.Fatal("出现孤立的工具结果", b.ToolResult.CallID)
						}
					}
				}
				return []provider.Event{{Type: provider.EventText, Text: "四项继续保留待处理。"}, modelDone(provider.FinishNormal)}, nil
			}}
			params := runParams(p)
			params.Protocol = protocol
			params.ModelContextWindow = 24000
			params.Continue = true
			var end RunEnd
			run := func() {
				err := NewRunner(store, runtimeRegistry(t), slog.New(slog.DiscardHandler)).Run(t.Context(), params, func(e Event) {
					if e.End != nil {
						end = *e.End
					}
				})
				if err != nil || end.Reason != EndCompleted {
					t.Fatalf("运行错误 %v，结束 %+v", err, end)
				}
			}
			run()
			if summaryCalls < 1 || store.saved != summaryCalls || mainCalls != 1 {
				t.Fatal(summaryCalls, store.saved, mainCalls)
			}
			before := summaryCalls
			params.Continue = false
			params.Text = "再看这批的结论"
			run()
			if summaryCalls != before || mainCalls != 2 {
				t.Fatal("重新进入对话重复压缩", summaryCalls, mainCalls)
			}
		})
	}
}

func TestContextBudgetRejectsSummaryWithoutSavings(t *testing.T) {
	history := c10History(t, 0)
	history[7].Content = oversizedHistoryText(t, provider.RoleAssistant, "旧说明", 6000)
	through := history[3].ID
	store := &c10SummaryStore{memoryRunStore: memoryRunStore{detail: ConversationDetail{Messages: history, Summary: ConversationSummary{Text: "先前有效摘要", ThroughMessageID: &through}}}}
	attempts := 0
	p := &fakeProvider{next: func(_ context.Context, _ int, request provider.Request) ([]provider.Event, error) {
		if request.System == SummarySystemPrompt {
			attempts++
			return []provider.Event{{Type: provider.EventText, Text: strings.Repeat("字", 12000)}, modelDone(provider.FinishNormal)}, nil
		}
		t.Fatal("超限后仍发出主请求")
		return nil, nil
	}}
	params := runParams(p)
	params.ModelContextWindow = 13000
	var end RunEnd
	err := NewRunner(store, runtimeRegistry(t), slog.New(slog.DiscardHandler)).Run(t.Context(), params, func(e Event) {
		if e.End != nil {
			end = *e.End
		}
	})
	if err != nil || end.Reason != EndContextLimit || !strings.Contains(end.Message, "没有缩小") || attempts != 1 || store.saved != 0 || store.detail.Summary.Text != "先前有效摘要" {
		t.Fatalf("无收益的摘要被采用或误报：%+v, %v, %d, %d", end, err, attempts, store.saved)
	}
}
