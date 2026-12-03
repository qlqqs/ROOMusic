package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestRunSteeringAcceptsAtStepBoundary(t *testing.T) {
	for _, tc := range []struct {
		name string
		tool bool
	}{
		{name: "after_tool", tool: true},
		{name: "after_final_answer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				entered, resume := make(chan struct{}), make(chan struct{})
				pause := func(ctx context.Context) {
					close(entered)
					select {
					case <-resume:
					case <-ctx.Done():
					}
				}
				registry := runtimeRegistry(t)
				registerReadRunTool(t, registry, "steering_lookup", func(ctx context.Context) (json.RawMessage, error) {
					pause(ctx)
					return json.RawMessage(`{"found":true}`), ctx.Err()
				})
				model := &fakeProvider{next: func(ctx context.Context, step int, _ provider.Request) ([]provider.Event, error) {
					switch step {
					case 1:
						if tc.tool {
							return []provider.Event{modelCall("steering_lookup", `{}`), modelDone(provider.FinishToolCalls)}, nil
						}
						pause(ctx)
						return steeringAnswer("初次回答"), nil
					case 2:
						return steeringAnswer("补充回答"), nil
					default:
						return nil, errors.New("意外的模型请求")
					}
				}}
				store := &memoryRunStore{}
				params := runParams(model)
				supervisor, run := startSteeringRun(t, store, registry, params)
				<-entered
				withdrawn := enqueueSteering(t, supervisor, params, QueuedInput{Text: "撤回这句"})
				if err := supervisor.Withdraw(params.Caller.User.ID, params.ConversationID, withdrawn.ID); err != nil {
					t.Fatal(err)
				}
				page := json.RawMessage(`{"page":{"kind":"other","path":"/synthetic-page"}}`)
				queued := enqueueSteering(t, supervisor, params, QueuedInput{Text: "保留这句", Context: page})
				close(resume)
				events := finishSteeringRun(t, run, EndCompleted)
				if err := supervisor.Withdraw(params.Caller.User.ID, params.ConversationID, queued.ID); !errors.Is(err, ErrQueuedAccepted) {
					t.Errorf("撤回已并入消息得到 %v，期望 %v", err, ErrQueuedAccepted)
				}
				if len(model.requests) != 2 {
					t.Fatalf("模型请求数 %d，期望 2", len(model.requests))
				}
				if got := steeringUserTexts(model.requests[0].Messages); !slices.Equal(got, []string{params.Text}) {
					t.Errorf("第一步收到用户消息 %q", got)
				}
				messages := model.requests[1].Messages
				if got := steeringUserTexts(messages); !slices.Equal(got, []string{params.Text, queued.Text}) {
					t.Errorf("第二步收到用户消息 %q", got)
				}
				last := messages[len(messages)-1]
				if last.Role != provider.RoleUser || len(last.Content) != 2 ||
					!strings.Contains(last.Content[1].Text, `<roomusic-source kind="page_context">`) ||
					!strings.Contains(last.Content[1].Text, `"path":"/synthetic-page"`) {
					t.Errorf("第二步未收到插话的页面上下文块：%+v", last)
				}
				if tc.tool {
					assertToolResultOrder(t, messages, []string{"call-steering_lookup"})
				} else if previous := messages[len(messages)-2]; previous.Role != provider.RoleAssistant ||
					len(previous.Content) != 1 || previous.Content[0].Text != "初次回答" {
					t.Errorf("第二步记录缺少初次回答：%+v", previous)
				}
				var userIDs []string
				var acceptedMessage Message
				for _, m := range store.detail.Messages {
					if m.Role != "user" {
						continue
					}
					userIDs = append(userIDs, m.ID)
					if strings.Contains(string(m.Content), queued.Text) {
						acceptedMessage = m
					}
				}
				var savedContext MessageContext
				if err := json.Unmarshal(acceptedMessage.Context, &savedContext); err != nil ||
					savedContext.Page == nil || savedContext.Page.Kind != "other" || savedContext.Page.Path != "/synthetic-page" ||
					!slices.Equal(userIDs, []string{"m1", acceptedMessage.ID}) || acceptedMessage.ID == "" {
					t.Fatalf("历史用户消息 %v，插话上下文 %s，解析错误 %v", userIDs, acceptedMessage.Context, err)
				}
				wantTypes := []EventType{EventInputQueued, EventInputWithdrawn, EventInputQueued, EventInputAccepted, EventDone}
				if got := steeringEventTypes(events); !slices.Equal(got, wantTypes) {
					t.Fatalf("插话与终止事件顺序 %v，期望 %v", got, wantTypes)
				}
				accepted := events[slices.IndexFunc(events, func(e Event) bool { return e.Type == EventInputAccepted })]
				if accepted.Step != 1 || accepted.QueuedID != queued.ID || accepted.MessageID != acceptedMessage.ID {
					t.Errorf("并入事件 %+v，期望第一步并入 %s 对应消息 %s", accepted, queued.ID, acceptedMessage.ID)
				}
			})
		})
	}
}

func TestRunSteeringReturnsPendingOnEnd(t *testing.T) {
	for _, tc := range []struct {
		name  string
		end   EndReason
		reply []provider.Event
	}{
		{name: "stop", end: EndCancelled},
		{name: "provider_error", end: EndProviderError},
		{name: "awaiting_confirmation", end: EndAwaitingConfirmation, reply: []provider.Event{
			modelCall("steering_change", `{}`), modelDone(provider.FinishToolCalls),
		}},
		{name: "awaiting_answer", end: EndAwaitingAnswer, reply: []provider.Event{
			modelCall(askUserName, `{"question":"采用哪个版本？","options":[{"label":"甲版"},{"label":"乙版"}]}`), modelDone(provider.FinishToolCalls),
		}},
		{name: "step_limit", end: EndStepLimit, reply: []provider.Event{
			modelCall("lookup", `{"query":"合成曲目"}`), modelDone(provider.FinishToolCalls),
		}},
		{name: "token_limit", end: EndTokenLimit, reply: []provider.Event{
			modelUsage(maxRunTokens-1, 1), modelDone(provider.FinishNormal),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				registry := runtimeRegistry(t)
				if err := registry.Register(AskUserTool()); err != nil {
					t.Fatal(err)
				}
				if err := registry.Register(tool.Definition{
					Name: "steering_change", MinRole: tool.RoleAdmin, Scope: tool.ScopeShared, Revertible: true,
					Input: json.RawMessage(`{"type":"object","additionalProperties":false}`), Output: json.RawMessage(`{"type":"object"}`),
					Preview: func(context.Context, tool.Caller, json.RawMessage) (tool.Preview, error) {
						return tool.Preview{Target: "合成发行"}, nil
					},
					Handler: func(context.Context, tool.Caller, json.RawMessage) (json.RawMessage, error) {
						t.Error("等待确认的写工具被执行")
						return json.RawMessage(`{}`), nil
					},
				}); err != nil {
					t.Fatal(err)
				}
				entered, resume := make(chan struct{}), make(chan struct{})
				model := &fakeProvider{next: func(ctx context.Context, step int, _ provider.Request) ([]provider.Event, error) {
					if step != 1 {
						return nil, errors.New("意外的模型请求")
					}
					close(entered)
					select {
					case <-resume:
						if tc.end == EndProviderError {
							return nil, errors.New("synthetic provider failure")
						}
						return tc.reply, nil
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}}
				store := &promptCachePlanStore{}
				params := runParams(model)
				params.Caller.User.Role = "admin"
				params.StepLimit = 1
				supervisor, run := startSteeringRun(t, store, registry, params)
				<-entered
				first := enqueueSteering(t, supervisor, params, QueuedInput{Text: "第一条未送达"})
				second := enqueueSteering(t, supervisor, params, QueuedInput{Text: "第二条未送达"})
				if tc.end == EndCancelled {
					if !supervisor.Cancel(params.ConversationID) {
						t.Fatal("无法停止进行中的运行")
					}
				} else {
					close(resume)
				}
				events := finishSteeringRun(t, run, tc.end)
				wantTypes := []EventType{EventInputQueued, EventInputQueued, EventInputReturned, EventDone}
				if got := steeringEventTypes(events); !slices.Equal(got, wantTypes) {
					t.Fatalf("插话与终止事件顺序 %v，期望 %v", got, wantTypes)
				}
				returned := events[slices.IndexFunc(events, func(e Event) bool { return e.Type == EventInputReturned })]
				if !slices.Equal(returned.QueuedIDs, []string{first.ID, second.ID}) {
					t.Errorf("退回顺序 %v，期望 %v", returned.QueuedIDs, []string{first.ID, second.ID})
				}
				if len(model.requests) != 1 {
					t.Errorf("模型请求数 %d，期望 1", len(model.requests))
				}
				for _, m := range store.detail.Messages {
					if m.Role == "user" && !strings.Contains(string(m.Content), params.Text) {
						t.Errorf("未送达插话进入历史：%s", m.Content)
					}
				}
				if _, err := supervisor.Enqueue(params.Caller.User.ID, params.ConversationID, QueuedInput{Text: "已经结束"}); !errors.Is(err, ErrNotRunning) {
					t.Errorf("运行结束后入队错误 %v，期望 %v", err, ErrNotRunning)
				}
			})
		})
	}
}

type steeringFailingStore struct {
	memoryRunStore
	saving, fail chan struct{}
}

func (s *steeringFailingStore) AppendMessage(ctx context.Context, user, conversation string, input MessageInput) (Message, error) {
	if input.Role == "user" && strings.Contains(string(input.Content), "落库失败") {
		close(s.saving)
		select {
		case <-s.fail:
			return Message{}, syntheticStoreError
		case <-ctx.Done():
			return Message{}, ctx.Err()
		}
	}
	return s.memoryRunStore.AppendMessage(ctx, user, conversation, input)
}

func TestRunSteeringReturnsUnstoredInputsOnAppendFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered, resume := make(chan struct{}), make(chan struct{})
		model := &fakeProvider{next: func(ctx context.Context, _ int, _ provider.Request) ([]provider.Event, error) {
			close(entered)
			select {
			case <-resume:
				return steeringAnswer("合成回答"), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}}
		store := &steeringFailingStore{saving: make(chan struct{}), fail: make(chan struct{})}
		params := runParams(model)
		supervisor, run := startSteeringRun(t, store, runtimeRegistry(t), params)
		<-entered
		saved := enqueueSteering(t, supervisor, params, QueuedInput{Text: "先落库"})
		failed := enqueueSteering(t, supervisor, params, QueuedInput{Text: "落库失败"})
		close(resume)
		<-store.saving
		if err := supervisor.Withdraw(params.Caller.User.ID, params.ConversationID, failed.ID); !errors.Is(err, ErrQueuedAccepted) {
			t.Errorf("撤回已取走但未落库的插话得到 %v，期望 %v", err, ErrQueuedAccepted)
		}
		pending := enqueueSteering(t, supervisor, params, QueuedInput{Text: "最后入队"})
		close(store.fail)
		if _, err := run.Wait(t.Context()); !errors.Is(err, syntheticStoreError) {
			t.Fatalf("运行结束错误 %v，期望 %v", err, syntheticStoreError)
		}
		sub := run.Subscribe(0)
		if sub == nil {
			t.Fatal("已结束的运行没有事件")
		}
		defer sub.Close()
		wantTypes := []EventType{EventInputQueued, EventInputQueued, EventInputAccepted, EventInputQueued, EventInputReturned, EventDone}
		if got := steeringEventTypes(sub.Replay); !slices.Equal(got, wantTypes) {
			t.Fatalf("插话与终止事件顺序 %v，期望 %v", got, wantTypes)
		}
		accepted := sub.Replay[slices.IndexFunc(sub.Replay, func(e Event) bool { return e.Type == EventInputAccepted })]
		returned := sub.Replay[len(sub.Replay)-2]
		if accepted.QueuedID != saved.ID || !slices.Equal(returned.QueuedIDs, []string{failed.ID, pending.ID}) {
			t.Errorf("并入 %q，退回 %v，期望并入 %q 后退回 %v", accepted.QueuedID, returned.QueuedIDs, saved.ID, []string{failed.ID, pending.ID})
		}
		if len(model.requests) != 1 {
			t.Errorf("落库失败后仍有模型请求，合计 %d 次", len(model.requests))
		}
	})
}

func TestRunSteeringResetsStepLimitAndKeepsTokenLimit(t *testing.T) {
	const stepLimit = 2
	for _, tc := range []struct {
		name         string
		inputPerStep int64
		end          EndReason
		wantSteps    int
		wantLimit    int
	}{
		{name: "step_budget", inputPerStep: 10, end: EndStepLimit, wantSteps: 3, wantLimit: stepLimit},
		{name: "token_budget", inputPerStep: maxRunTokens/2 - 1, end: EndTokenLimit, wantSteps: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				entered, resume := make(chan struct{}), make(chan struct{})
				model := &fakeProvider{next: func(ctx context.Context, step int, _ provider.Request) ([]provider.Event, error) {
					if step == 1 {
						close(entered)
						select {
						case <-resume:
						case <-ctx.Done():
							return nil, ctx.Err()
						}
					}
					if step > tc.wantSteps {
						return nil, errors.New("超出预期模型预算")
					}
					return []provider.Event{modelUsage(tc.inputPerStep, 1), modelCall("lookup", `{"query":"合成曲目"}`), modelDone(provider.FinishToolCalls)}, nil
				}}
				params := runParams(model)
				params.StepLimit = stepLimit
				supervisor, run := startSteeringRun(t, &memoryRunStore{}, runtimeRegistry(t), params)
				<-entered
				queued := enqueueSteering(t, supervisor, params, QueuedInput{Text: "换一首曲目"})
				close(resume)
				events := finishSteeringRun(t, run, tc.end)
				done := events[len(events)-1]
				if done.Type != EventDone || done.End == nil || done.End.StepLimit != tc.wantLimit {
					t.Fatalf("最后事件 %s，结束结果 %+v，期望步数上限为 %d", done.Type, done.End, tc.wantLimit)
				}
				if len(model.requests) != tc.wantSteps {
					t.Fatalf("模型请求数 %d，期望 %d", len(model.requests), tc.wantSteps)
				}
				if got := steeringUserTexts(model.requests[1].Messages); !slices.Equal(got, []string{params.Text, queued.Text}) {
					t.Errorf("第二步收到用户消息 %q", got)
				}
				var steps []int
				for _, event := range events {
					if event.Type == EventUsage {
						steps = append(steps, event.Step)
					}
				}
				if len(steps) != tc.wantSteps {
					t.Fatalf("用量事件步号 %v，期望 %d 步", steps, tc.wantSteps)
				}
				for i, step := range steps {
					if step != i+1 {
						t.Errorf("用量事件步号 %v 未连续递增", steps)
					}
				}
			})
		})
	}
}

func steeringAnswer(text string) []provider.Event {
	return []provider.Event{{Type: provider.EventText, Text: text}, modelDone(provider.FinishNormal)}
}

func startSteeringRun(t *testing.T, store RunStore, registry *tool.Registry, params RunParams) (*Supervisor, *Run) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	supervisor := NewSupervisor(t.Context(), NewRunner(store, registry, logger), logger)
	t.Cleanup(func() {
		if err := supervisor.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	run, err := supervisor.Start(t.Context(), params)
	if err != nil {
		t.Fatal(err)
	}
	return supervisor, run
}

func enqueueSteering(t *testing.T, supervisor *Supervisor, params RunParams, input QueuedInput) QueuedInput {
	t.Helper()
	queued, err := supervisor.Enqueue(params.Caller.User.ID, params.ConversationID, input)
	if err != nil {
		t.Fatal(err)
	}
	return queued
}

func finishSteeringRun(t *testing.T, run *Run, reason EndReason) []Event {
	t.Helper()
	end, err := run.Wait(t.Context())
	if err != nil || end.Reason != reason {
		t.Fatalf("运行结束为 %+v，错误 %v，期望 %q", end, err, reason)
	}
	sub := run.Subscribe(0)
	if sub == nil {
		t.Fatal("已结束的运行没有事件")
	}
	defer sub.Close()
	return sub.Replay
}

func steeringUserTexts(messages []provider.Message) []string {
	var texts []string
	for _, m := range messages {
		if m.Role == provider.RoleUser && len(m.Content) != 0 {
			texts = append(texts, m.Content[0].Text)
		}
	}
	return texts
}

func steeringEventTypes(events []Event) []EventType {
	var types []EventType
	for _, e := range events {
		switch e.Type {
		case EventInputQueued, EventInputWithdrawn, EventInputAccepted, EventInputReturned, EventDone:
			types = append(types, e.Type)
		}
	}
	return types
}
