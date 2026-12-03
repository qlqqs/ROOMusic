package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestRunParallelReadCallsPreserveOrder(t *testing.T) {
	for _, tc := range []struct {
		count    int
		duration time.Duration
	}{
		{3, 100 * time.Millisecond},
		{5, 200 * time.Millisecond},
	} {
		t.Run(fmt.Sprintf("%d", tc.count), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				registry := tool.NewRegistry()
				var names, wantIDs, wantEvents []string
				for i := range tc.count {
					name := fmt.Sprintf("read_%d", i)
					registerReadRunTool(t, registry, name, func(context.Context) (json.RawMessage, error) {
						time.Sleep(100 * time.Millisecond)
						return json.Marshal(name)
					})
					names = append(names, name)
					wantIDs = append(wantIDs, "call-"+name)
					wantEvents = append(wantEvents, "start:call-"+name)
				}
				for _, id := range wantIDs {
					wantEvents = append(wantEvents, "finish:"+id)
				}
				store := &memoryRunStore{}
				p := parallelReadModel(names...)
				start := time.Now()
				events := runReadToolStep(t, t.Context(), store, registry, runParams(p), EndCompleted)
				if elapsed := time.Since(start); elapsed != tc.duration {
					t.Errorf("%d 次 100ms 读取耗时 %v，期望 %v", tc.count, elapsed, tc.duration)
				}
				assertToolEventOrder(t, events, wantEvents)
				if len(p.requests) != 2 {
					t.Fatalf("模型请求 %d 次，期望 2 次", len(p.requests))
				}
				assertToolResultOrder(t, p.requests[1].Messages, wantIDs)
				var storedMessages []provider.Message
				for _, message := range store.detail.Messages {
					if message.Role == string(provider.RoleTool) {
						var content messageContent
						if err := json.Unmarshal(message.Content, &content); err != nil {
							t.Fatal(err)
						}
						storedMessages = append(storedMessages, content.Message)
					}
				}
				assertToolResultOrder(t, storedMessages, wantIDs)
				for i, message := range storedMessages {
					want, err := json.Marshal(names[i])
					if err != nil {
						t.Fatal(err)
					}
					if result := message.Content[0].ToolResult; result.IsError || result.Content != string(want) {
						t.Errorf("第 %d 条落库结果 %+v，期望 %s", i, result, want)
					}
				}
				replay, err := replayMessages(store.detail.Messages)
				if err != nil {
					t.Fatal(err)
				}
				assertToolResultOrder(t, replay, wantIDs)
			})
		})
	}
}

func TestRunSharedWriteSeparatesReadCalls(t *testing.T) {
	for _, tc := range []struct {
		mode, action string
		end          EndReason
	}{
		{"assistant", "preview", EndAwaitingConfirmation},
		{"operator", "invoke", EndCompleted},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				registry := tool.NewRegistry()
				trace := make(chan string, 8)
				work := func(name string) {
					trace <- "start:" + name
					time.Sleep(time.Millisecond)
					trace <- "finish:" + name
				}
				for _, name := range []string{"read_before", "read_after"} {
					registerReadRunTool(t, registry, name, func(context.Context) (json.RawMessage, error) {
						work(name)
						return json.RawMessage(`{}`), nil
					})
				}
				if err := registry.Register(tool.Definition{
					Name: "write", MinRole: tool.RoleMember, Scope: tool.ScopeShared,
					Input: json.RawMessage(`{"type":"object"}`), Output: json.RawMessage(`{}`),
					Handler: func(_ context.Context, caller tool.Caller, _ json.RawMessage) (json.RawMessage, error) {
						if !caller.SharedExecution {
							t.Error("写入处理器未获得直接执行许可")
						}
						work("invoke")
						return json.RawMessage(`{}`), nil
					},
					Preview: func(context.Context, tool.Caller, json.RawMessage) (tool.Preview, error) {
						work("preview")
						return tool.Preview{Target: "合成发行"}, nil
					},
				}); err != nil {
					t.Fatal(err)
				}
				store := &backgroundRunStore{}
				store.detail.Conversation.Mode = tc.mode
				p := parallelReadModel("read_before", "write", "read_after")
				events := runReadToolStep(t, t.Context(), store, registry, runParams(p), tc.end)
				close(trace)
				var got []string
				for entry := range trace {
					got = append(got, entry)
				}
				want := []string{"start:read_before", "finish:read_before", "start:" + tc.action, "finish:" + tc.action, "start:read_after", "finish:read_after"}
				if !slices.Equal(got, want) {
					t.Errorf("处理器执行次序 %v，期望 %v", got, want)
				}
				wantEvents := []string{"start:call-read_before", "finish:call-read_before", "start:call-write"}
				if tc.mode == "operator" {
					wantEvents = append(wantEvents, "finish:call-write")
					if len(store.detail.Plans) != 0 {
						t.Errorf("直接执行生成了 %d 个方案", len(store.detail.Plans))
					}
				} else if plans := store.detail.Plans; len(plans) != 1 || len(plans[0].Items) != 1 || plans[0].Items[0].CallID != "call-write" {
					t.Errorf("待确认写入方案 %+v", plans)
				}
				assertToolEventOrder(t, events, append(wantEvents, "start:call-read_after", "finish:call-read_after"))
			})
		})
	}
}

func TestRunParallelReadCancellationPreservesCompletedResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		registry := tool.NewRegistry()
		waitForCancellation := func(ctx context.Context) (json.RawMessage, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		registerReadRunTool(t, registry, "waiting", waitForCancellation)
		registerReadRunTool(t, registry, "completed", func(context.Context) (json.RawMessage, error) {
			time.Sleep(10 * time.Millisecond)
			return json.RawMessage(`{"completed":true}`), nil
		})
		registerReadRunTool(t, registry, "cancel", func(ctx context.Context) (json.RawMessage, error) {
			time.Sleep(20 * time.Millisecond)
			cancel()
			return nil, ctx.Err()
		})
		for _, name := range []string{"in_flight", "next"} {
			registerReadRunTool(t, registry, name, waitForCancellation)
		}
		registerReadRunTool(t, registry, "queued", func(ctx context.Context) (json.RawMessage, error) {
			t.Error("取消前没有空闲许可，排队的调用不应进入处理器")
			return waitForCancellation(ctx)
		})
		store := &memoryRunStore{}
		p := parallelReadModel("waiting", "completed", "cancel", "in_flight", "next", "queued")
		events := runReadToolStep(t, ctx, store, registry, runParams(p), EndCancelled)
		if len(p.requests) != 1 {
			t.Errorf("取消后模型请求次数 %d，期望仅初始请求", len(p.requests))
		}
		wantCodes := []string{"cancelled", "", "cancelled", "cancelled", "cancelled", "cancelled"}
		calls := store.detail.Messages[1].ToolCalls
		if len(calls) != len(wantCodes) {
			t.Fatalf("落库调用 %d 个，期望 %d 个", len(calls), len(wantCodes))
		}
		for i, code := range wantCodes {
			call := calls[i]
			if code == "" {
				if call.Status != "succeeded" || call.ErrorCode != nil || string(call.Output) != `{"completed":true}` {
					t.Errorf("已返回的结果没有保存：%+v", call)
				}
			} else if call.Status != "failed" || call.ErrorCode == nil || *call.ErrorCode != code {
				t.Errorf("调用 %s 结果 %+v，期望 %s", call.Name, call, code)
			}
			if code == "cancelled" && call.Name != "queued" && call.DurationMS == nil {
				t.Errorf("执行中取消的调用 %s 缺少落库耗时", call.Name)
			}
		}
		var queuedEvents []EventType
		for _, event := range events {
			if started := event.ToolStarted; started != nil && started.CallID == "call-queued" {
				queuedEvents = append(queuedEvents, event.Type)
			}
			if finished := event.ToolFinished; finished != nil && finished.CallID == "call-queued" {
				queuedEvents = append(queuedEvents, event.Type)
				if finished.Status != "failed" || finished.ErrorCode != "cancelled" {
					t.Errorf("排队调用的结束事件 %+v，期望 failed/cancelled", finished)
				}
			}
		}
		if want := []EventType{EventToolStarted, EventToolFinished}; !slices.Equal(queuedEvents, want) {
			t.Errorf("排队调用的事件 %v，期望 %v", queuedEvents, want)
		}
		if duration := calls[len(calls)-1].DurationMS; duration != nil {
			t.Errorf("排队调用的落库耗时 %dms，期望为空", *duration)
		}
	})
}

func TestRunBackgroundReadCallsStaySerialAndChargeBudget(t *testing.T) {
	for _, tc := range []struct {
		name    string
		perItem bool
		charges []int
	}{
		{"按步骤", false, []int{3, 0}},
		{"逐调用", true, []int{1, 1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				registry := tool.NewRegistry()
				names := []string{"first", "second", "third"}
				var wantEvents []string
				for _, name := range names {
					registerReadRunTool(t, registry, name, func(context.Context) (json.RawMessage, error) {
						time.Sleep(10 * time.Millisecond)
						return json.RawMessage(`{}`), nil
					})
					wantEvents = append(wantEvents, "start:call-"+name, "finish:call-"+name)
				}
				store := &memoryRunStore{}
				store.detail.Conversation.Mode = "steward"
				p := parallelReadModel(names...)
				params := runParams(p)
				params.Background = true
				params.Protocol, params.Endpoint = provider.ProtocolOpenAI, "http://127.0.0.1"
				remaining := 4
				var charges []int
				params.OnToolCalls = func(_ context.Context, n int) error {
					charges = append(charges, n)
					remaining -= n
					return nil
				}
				if tc.perItem {
					params.RemainingItemBudget = func() (int, int64) { return remaining, 100_000 }
				}
				start := time.Now()
				events := runReadToolStep(t, t.Context(), store, registry, params, EndCompleted)
				assertToolEventOrder(t, events, wantEvents)
				if elapsed := time.Since(start); elapsed != 30*time.Millisecond {
					t.Errorf("三次后台读取耗时 %v，期望串行耗时 30ms", elapsed)
				}
				if !slices.Equal(charges, tc.charges) || remaining != 1 {
					t.Errorf("扣额次数 %v，剩余 %d，期望 %v，剩余 1", charges, remaining, tc.charges)
				}
			})
		})
	}
}

func registerReadRunTool(t *testing.T, registry *tool.Registry, name string, handler func(context.Context) (json.RawMessage, error)) {
	t.Helper()
	if err := registry.Register(tool.Definition{
		Name: name, MinRole: tool.RoleMember, Scope: tool.ScopeRead,
		Input: json.RawMessage(`{"type":"object"}`), Output: json.RawMessage(`{}`),
		Handler: func(ctx context.Context, _ tool.Caller, _ json.RawMessage) (json.RawMessage, error) {
			return handler(ctx)
		},
	}); err != nil {
		t.Fatal(err)
	}
}

func parallelReadModel(names ...string) *fakeProvider {
	return &fakeProvider{next: func(_ context.Context, step int, _ provider.Request) ([]provider.Event, error) {
		if step != 1 {
			return []provider.Event{modelUsage(10, 2), modelDone(provider.FinishNormal)}, nil
		}
		events := make([]provider.Event, 0, len(names)+2)
		for _, name := range names {
			events = append(events, modelCall(name, `{}`))
		}
		return append(events, modelUsage(10, 2), modelDone(provider.FinishToolCalls)), nil
	}}
}

func runReadToolStep(t *testing.T, ctx context.Context, store RunStore, registry *tool.Registry, params RunParams, wantEnd EndReason) []Event {
	t.Helper()
	var events []Event
	var end EndReason
	err := NewRunner(store, registry, slog.New(slog.DiscardHandler)).Run(ctx, params, func(event Event) {
		events = append(events, event)
		if event.End != nil {
			end = event.End.Reason
		}
	})
	if err != nil || end != wantEnd {
		t.Fatalf("运行结束原因为 %s，错误 %v，期望 %s", end, err, wantEnd)
	}
	return events
}

func assertToolEventOrder(t *testing.T, events []Event, want []string) {
	t.Helper()
	var got []string
	for _, event := range events {
		if event.ToolStarted != nil {
			got = append(got, "start:"+event.ToolStarted.CallID)
		}
		if event.ToolFinished != nil {
			got = append(got, "finish:"+event.ToolFinished.CallID)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("工具事件顺序 %v，期望 %v", got, want)
	}
}

func assertToolResultOrder(t *testing.T, messages []provider.Message, want []string) {
	t.Helper()
	var got []string
	for _, message := range messages {
		for _, block := range message.Content {
			if block.ToolResult != nil {
				got = append(got, block.ToolResult.CallID)
			}
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("工具结果顺序 %v，期望 %v", got, want)
	}
}
