package runtime

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
)

func TestSupervisorSteeringReplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		take, finish := make(chan struct{}), make(chan struct{})
		accepted := make(chan struct{})
		supervisor := NewSupervisor(t.Context(), c10Executor(func(ctx context.Context, p RunParams, sink EventSink) error {
			sink(Event{Type: EventText, Text: "合成开头"})
			p.Started()
			select {
			case <-take:
			case <-ctx.Done():
				return ctx.Err()
			}
			for _, in := range p.TakeQueued() {
				sink(Event{Type: EventInputAccepted, Step: 1, QueuedID: in.ID, MessageID: "synthetic-message"})
			}
			close(accepted)
			select {
			case <-finish:
			case <-ctx.Done():
				return ctx.Err()
			}
			sink(Event{Type: EventDone, End: &RunEnd{Reason: EndCompleted}})
			return nil
		}))
		defer supervisor.Shutdown(context.Background())
		params := runParams(nil)
		run, err := supervisor.Start(t.Context(), params)
		if err != nil {
			t.Fatal(err)
		}
		first := run.Subscribe(0)
		defer first.Close()
		if len(first.Replay) != 1 || first.Replay[0].Type != EventText {
			t.Fatalf("首个订阅的历史：%+v", first.Replay)
		}
		withdrawn := enqueueSteering(t, supervisor, params, QueuedInput{Text: "撤回"})
		if err := supervisor.Withdraw(params.Caller.User.ID, params.ConversationID, withdrawn.ID); err != nil {
			t.Fatal(err)
		}
		kept := enqueueSteering(t, supervisor, params, QueuedInput{Text: "并入"})
		close(take)
		<-accepted
		pending := enqueueSteering(t, supervisor, params, QueuedInput{Text: "退回"})
		close(finish)
		var live []Event
		for event := range first.Events {
			live = append(live, event)
		}
		cursor := first.Replay[0].Seq
		second := supervisor.Subscribe(params.ConversationID, cursor)
		if second == nil {
			t.Fatal("第二个订阅没有可重放事件")
		}
		defer second.Close()
		if !reflect.DeepEqual(second.Replay, live) {
			t.Fatalf("重放 %+v 与实时事件 %+v 不同", second.Replay, live)
		}
		want := []EventType{
			EventInputQueued, EventInputWithdrawn, EventInputQueued, EventInputAccepted,
			EventInputQueued, EventInputReturned, EventDone,
		}
		if got := steeringEventTypes(second.Replay); !slices.Equal(got, want) {
			t.Fatalf("重放事件 %v，期望 %v", got, want)
		}
		for _, e := range second.Replay {
			if e.Seq <= cursor {
				t.Fatalf("重放序号 %d 未超过上一序号 %d", e.Seq, cursor)
			}
			cursor = e.Seq
		}
		if live[0].Queued == nil || live[0].Queued.ID != withdrawn.ID || live[1].QueuedID != withdrawn.ID ||
			live[2].Queued == nil || live[2].Queued.ID != kept.ID || live[3].QueuedID != kept.ID ||
			live[3].MessageID != "synthetic-message" || live[4].Queued == nil || live[4].Queued.ID != pending.ID ||
			!slices.Equal(live[5].QueuedIDs, []string{pending.ID}) {
			t.Errorf("重放的插话载荷错误：%+v", live)
		}
		if _, open := <-second.Events; open {
			t.Error("重放已结束的运行后仍收到实时事件")
		}
	})
}

func TestSupervisorSteeringWithdrawRacesWithTake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for range 32 {
			start := make(chan struct{})
			taken := make(chan []QueuedInput, 1)
			finish := make(chan struct{})
			supervisor := NewSupervisor(t.Context(), c10Executor(func(ctx context.Context, p RunParams, sink EventSink) error {
				p.Started()
				select {
				case <-start:
				case <-ctx.Done():
					return ctx.Err()
				}
				taken <- p.TakeQueued()
				select {
				case <-finish:
				case <-ctx.Done():
					return ctx.Err()
				}
				sink(Event{Type: EventDone, End: &RunEnd{Reason: EndCompleted}})
				return nil
			}))
			params := runParams(nil)
			run, err := supervisor.Start(t.Context(), params)
			if err != nil {
				t.Fatal(err)
			}
			queued := enqueueSteering(t, supervisor, params, QueuedInput{Text: "并发撤回"})
			withdrawn := make(chan error, 1)
			go func() {
				<-start
				withdrawn <- supervisor.Withdraw(params.Caller.User.ID, params.ConversationID, queued.ID)
			}()
			close(start)
			inputs, err := <-taken, <-withdrawn
			close(finish)
			finishSteeringRun(t, run, EndCompleted)
			switch {
			case err == nil && len(inputs) == 0:
			case errors.Is(err, ErrQueuedAccepted) && len(inputs) == 1 && inputs[0].ID == queued.ID:
			default:
				t.Fatalf("撤回结果 %v，取走 %+v，期望只有一方成功", err, inputs)
			}
		}
	})
}

func TestSupervisorSteeringEnqueueRacesWithFinish(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for range 32 {
			start := make(chan struct{})
			supervisor := NewSupervisor(t.Context(), c10Executor(func(ctx context.Context, p RunParams, sink EventSink) error {
				p.Started()
				select {
				case <-start:
				case <-ctx.Done():
					return ctx.Err()
				}
				for _, in := range p.TakeQueued() {
					sink(Event{Type: EventInputAccepted, Step: 1, QueuedID: in.ID, MessageID: "synthetic-message"})
				}
				sink(Event{Type: EventDone, End: &RunEnd{Reason: EndCompleted}})
				return nil
			}))
			params := runParams(nil)
			run, err := supervisor.Start(t.Context(), params)
			if err != nil {
				t.Fatal(err)
			}
			type enqueueResult struct {
				input QueuedInput
				err   error
			}
			enqueued := make(chan enqueueResult, 1)
			go func() {
				<-start
				input, err := supervisor.Enqueue(params.Caller.User.ID, params.ConversationID, QueuedInput{Text: "并发入队"})
				enqueued <- enqueueResult{input, err}
			}()
			close(start)
			result := <-enqueued
			events := finishSteeringRun(t, run, EndCompleted)
			if errors.Is(result.err, ErrNotRunning) {
				if got := steeringEventTypes(events); !slices.Equal(got, []EventType{EventDone}) {
					t.Fatalf("入队被拒后仍出现插话事件：%v", got)
				}
				continue
			}
			if result.err != nil {
				t.Fatal(result.err)
			}
			if len(events) != 3 || events[0].Type != EventInputQueued || events[0].Queued == nil ||
				events[0].Queued.ID != result.input.ID || events[2].Type != EventDone {
				t.Fatalf("入队成功，但事件缺失或顺序错误：%+v", events)
			}
			outcome := events[1]
			switch {
			case outcome.Type == EventInputAccepted && outcome.QueuedID == result.input.ID:
			case outcome.Type == EventInputReturned && slices.Equal(outcome.QueuedIDs, []string{result.input.ID}):
			default:
				t.Fatalf("入队成功，但插话 %q 未并入或退回：%+v", result.input.ID, events)
			}
		}
	})
}
