package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

type c10QueryFailureStore struct{ *Store }

func (s c10QueryFailureStore) GetConversation(context.Context, string, string) (ConversationDetail, error) {
	return ConversationDetail{}, syntheticStoreError
}

func TestPostgreSQLStewardC10F9PreflightUnread(t *testing.T) {
	db, store, user, _ := runtimeDatabase(t)
	ctx := context.Background()
	for _, unread := range []bool{false, true} {
		for _, kind := range []string{"nothing", "query", "expired_review", "expired_decision"} {
			t.Run(kind+map[bool]string{false: "_read", true: "_unread"}[unread], func(t *testing.T) {
				c, err := store.CreateConversation(ctx, user, "前置拒绝合成", "model")
				mustStore(t, err)
				p := runParams(nil)
				p.Caller.User.ID = user
				p.ConversationID = c.ID
				p.Continue = true
				var rs RunStore = store
				want := ErrNothingToContinue
				if kind == "query" {
					rs = c10QueryFailureStore{store}
					want = syntheticStoreError
				}
				if kind == "expired_review" || kind == "expired_decision" {
					_, err = db.Exec(`UPDATE steward_conversations SET mode='steward' WHERE id=$1`, c.ID)
					mustStore(t, err)
					raw := json.RawMessage(`{"role":"assistant","content":[{"type":"tool_call","tool_call":{"id":"synthetic","name":"correct_release","arguments":{}}}]}`)
					m, err := store.AppendMessage(ctx, user, c.ID, MessageInput{Role: "assistant", Content: raw, ToolCalls: []ToolCallInput{{Name: "correct_release", Input: json.RawMessage(`{}`)}}})
					mustStore(t, err)
					plan, err := store.CreatePlan(ctx, user, c.ID, []PlanItem{{Tool: "correct_release", CallID: "synthetic", ToolCallID: m.ToolCalls[0].ID, Input: json.RawMessage(`{}`)}})
					mustStore(t, err)
					_, err = db.Exec(`UPDATE steward_plans SET expires_at=NOW()-INTERVAL '1 second' WHERE id=$1`, plan.ID)
					mustStore(t, err)
					want = ErrPlanExpired
					if kind == "expired_review" {
						p.ReviewPlanID = plan.ID
					} else {
						p.Decision = &PlanDecision{PlanID: plan.ID, Digest: plan.Digest}
					}
				}
				if unread {
					_, err = db.Exec(`UPDATE steward_conversations SET last_run_finished_at='2026-01-02Z',last_read_at='2026-01-01Z' WHERE id=$1`, c.ID)
				} else {
					_, err = db.Exec(`UPDATE steward_conversations SET last_run_finished_at='2026-01-01Z',last_read_at='2026-01-02Z' WHERE id=$1`, c.ID)
				}
				mustStore(t, err)
				before, err := store.GetConversation(ctx, user, c.ID)
				mustStore(t, err)
				supervisor := NewSupervisor(ctx, NewRunner(rs, runtimeRegistry(t), slog.Default()))
				defer supervisor.Shutdown(ctx)
				if _, err := supervisor.Start(ctx, p); !errors.Is(err, want) {
					t.Fatalf("错误=%v，期望=%v", err, want)
				}
				after, err := store.GetConversation(ctx, user, c.ID)
				mustStore(t, err)
				if after.Conversation.Unread != unread || after.Conversation.LastRunFinishedAt == nil || !after.Conversation.LastRunFinishedAt.Equal(*before.Conversation.LastRunFinishedAt) || after.Conversation.Status == "running" {
					t.Fatalf("前置拒绝改变未读：%+v", after.Conversation)
				}
				if sub := supervisor.Subscribe(c.ID, 0); sub != nil {
					sub.Close()
					t.Fatal("前置拒绝保留日志")
				}
			})
		}
	}
}

func TestPostgreSQLStewardC10F9Completion(t *testing.T) {
	_, store, user, _ := runtimeDatabase(t)
	ctx := context.Background()
	for _, kind := range []string{"release", "complete", "cancel", "model_error", "storage_error", "awaiting_confirmation"} {
		t.Run(kind, func(t *testing.T) {
			c, err := store.CreateConversation(ctx, user, "结束时间合成", "model")
			mustStore(t, err)
			mustStore(t, store.MarkConversationRead(ctx, user, c.ID))
			if kind == "release" {
				mustStore(t, store.AcquireConversation(ctx, user, c.ID))
				mustStore(t, store.ReleaseConversation(ctx, user, c.ID))
			} else {
				runCtx, cancel := context.WithCancel(ctx)
				defer cancel()
				model := &fakeProvider{next: func(context.Context, int, provider.Request) ([]provider.Event, error) {
					switch kind {
					case "cancel":
						cancel()
						return nil, context.Canceled
					case "model_error":
						return nil, errors.New("合成模型失败")
					}
					return []provider.Event{modelDone(provider.FinishNormal)}, nil
				}}
				p := runParams(model)
				p.Caller.User.ID = user
				p.ConversationID = c.ID
				var rs RunStore = store
				if kind == "storage_error" {
					rs = c10AppendFailureStore{store}
				}
				if kind == "awaiting_confirmation" {
					raw := json.RawMessage(`{"role":"assistant","content":[{"type":"tool_call","tool_call":{"id":"synthetic","name":"correct_release","arguments":{}}}]}`)
					m, err := store.AppendMessage(ctx, user, c.ID, MessageInput{Role: "assistant", Content: raw, ToolCalls: []ToolCallInput{{Name: "correct_release", Input: json.RawMessage(`{}`)}}})
					mustStore(t, err)
					_, err = store.CreatePlan(ctx, user, c.ID, []PlanItem{{Tool: "correct_release", CallID: "synthetic", ToolCallID: m.ToolCalls[0].ID, Input: json.RawMessage(`{}`)}})
					mustStore(t, err)
					p.Continue = true
				}
				err = NewRunner(rs, runtimeRegistry(t), slog.Default()).Run(runCtx, p, func(Event) {})
				if kind == "storage_error" {
					if !errors.Is(err, syntheticStoreError) {
						t.Fatal(err)
					}
				} else {
					mustStore(t, err)
				}
			}
			d, err := store.GetConversation(ctx, user, c.ID)
			mustStore(t, err)
			want := kind != "release"
			if d.Conversation.Unread != want || (d.Conversation.LastRunFinishedAt != nil) != want || d.Conversation.Status == "running" {
				t.Fatalf("结束时间错误：%+v", d.Conversation)
			}
		})
	}
}

type c10AppendFailureStore struct{ *Store }

func (s c10AppendFailureStore) AppendMessage(ctx context.Context, user, id string, input MessageInput) (Message, error) {
	if input.Role == "assistant" {
		return Message{}, syntheticStoreError
	}
	return s.Store.AppendMessage(ctx, user, id, input)
}

func TestPostgreSQLStewardC10F11SummaryAfterMainFailure(t *testing.T) {
	_, store, user, _ := runtimeDatabase(t)
	ctx := context.Background()
	c, err := store.CreateConversation(ctx, user, "摘要重试合成", "model")
	mustStore(t, err)
	history := c10History(t, 0)
	history[7].Content = oversizedHistoryText(t, provider.RoleAssistant, "历史批次一", 103000)
	for _, m := range history {
		_, err := store.AppendMessage(ctx, user, c.ID, MessageInput{Role: m.Role, Content: m.Content, InputTokens: m.InputTokens})
		mustStore(t, err)
	}
	summaryCalls := 0
	model := &fakeProvider{next: func(_ context.Context, _ int, r provider.Request) ([]provider.Event, error) {
		if r.System == SummarySystemPrompt {
			summaryCalls++
			return []provider.Event{{Type: provider.EventText, Text: "合成摘要"}, modelDone(provider.FinishNormal)}, nil
		}
		return nil, errors.New("合成主请求失败")
	}}
	run := func(continuation bool) {
		t.Helper()
		p := runParams(model)
		p.Caller.User.ID = user
		p.ConversationID = c.ID
		p.Continue = continuation
		mustStore(t, NewRunner(store, runtimeRegistry(t), slog.Default()).Run(ctx, p, func(Event) {}))
	}
	run(false)
	d, err := store.GetConversation(ctx, user, c.ID)
	mustStore(t, err)
	if summaryCalls != 1 || d.Summary.UpdatedAt == nil {
		t.Fatal("首次摘要未保存")
	}
	for _, m := range d.Messages {
		if m.Role == "assistant" && !m.CreatedAt.Before(*d.Summary.UpdatedAt) {
			t.Fatal("旧主消息时间不早于摘要")
		}
	}
	run(false)
	run(true)
	if summaryCalls != 1 {
		t.Fatal("无新用量仍重复摘要", summaryCalls)
	}
	// 小请求即使上次 usage 很高，也不会因前一次主请求失败而反复摘要。
	n := int64(210000)
	appendAssistant := func(text string, size int) {
		_, err := store.AppendMessage(ctx, user, c.ID, MessageInput{Role: "assistant", Content: oversizedHistoryText(t, provider.RoleAssistant, text, size), InputTokens: &n})
		mustStore(t, err)
	}
	appendAssistant("本次较短", 10)
	run(false)
	if summaryCalls != 1 {
		t.Fatalf("再次调用摘要 %d 次", summaryCalls)
	}
	appendAssistant("历史批次二", 103000)
	appendAssistant("最新决定", 0)
	run(false)
	if summaryCalls != 2 {
		t.Fatalf("新调查超出预算后摘要次数 %d", summaryCalls)
	}

}
