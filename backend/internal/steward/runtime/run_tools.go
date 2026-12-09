package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const maxParallelReadCalls = 4

func (s *runState) executeCalls(ctx context.Context, calls []provider.ToolCall, stored []ToolCall, stop EndReason) ([]provider.Message, EndReason, error) {
	messages := make([]provider.Message, 0, len(calls))
	pending := []PlanItem{}
	_, canAsk := s.definitions[askUserName]
	questionStep := canAsk && slices.ContainsFunc(calls, func(c provider.ToolCall) bool { return c.Name == askUserName })
	asked := false
	parallelReads := !s.params.Background && s.params.RemainingItemBudget == nil
	for i := 0; i < len(calls); {
		if ctx.Err() != nil {
			stop = EndCancelled
		}
		if stop == "" && parallelReads && s.isParallelRead(calls[i]) {
			end := i + 1
			for end < len(calls) && s.isParallelRead(calls[end]) {
				end++
			}
			if end-i > 1 {
				var err error
				messages, stop, err = s.executeParallelReads(ctx, calls[i:end], stored[i:end], messages)
				if err != nil {
					return messages, stop, err
				}
				i = end
				continue
			}
		}
		if stop == "" && s.params.RemainingItemBudget != nil {
			end, err := backgroundEnd(s.params.OnToolCalls(ctx, 1))
			if err != nil {
				return messages, stop, err
			}
			stop = end.Reason
		}
		call, record := calls[i], stored[i]
		i++
		var message provider.Message
		var err error
		if stop == "" {
			def := s.definitions[call.Name]
			s.startToolCall(call, def)
			begin := time.Now()
			var output tool.Result
			var invokeErr error
			if ctx.Err() == nil {
				caller := s.params.Caller
				caller.IdempotencyKey = record.IdempotencyKey
				caller.SharedExecution = s.sharedDirect(call.Name)
				if questionStep && (def.Scope == tool.ScopeShared || def.Scope == tool.ScopePersonal && !def.ReadOnly) {
					invokeErr = &tool.Error{Code: tool.CodeInvalidInput, Message: "提问的步骤不能同时写入，请等待用户回答"}
				} else if asked && call.Name == askUserName {
					invokeErr = &tool.Error{Code: tool.CodeInvalidInput, Message: "每轮只能问一个问题"}
				} else if def.Scope == tool.ScopeShared && !caller.SharedExecution {
					var preview tool.Preview
					if s.params.Background && len(pending) >= 20 {
						invokeErr = &tool.Error{Code: "too_many_proposals", Message: "自动整理每步最多提出 20 项修改"}
					} else {
						preview, invokeErr = s.registry.PreviewCall(ctx, caller, call.Name, call.Arguments)
					}
					if invokeErr == nil && s.params.Background && preview.BackgroundDirect {
						caller.SharedExecution = true
					} else if invokeErr == nil {
						pending = append(pending, PlanItem{Label: preview.Label, Sensitive: preview.Sensitive, UserFields: preview.UserFields, Tool: call.Name, CallID: call.ID, ToolCallID: record.ID, Position: record.Position, Input: call.Arguments, Preview: preview, Revertible: def.Revertible, IdempotencyKey: record.IdempotencyKey, Untrusted: record.Untrusted})
						continue
					}
				}
				if invokeErr == nil {
					output, invokeErr = s.invokeWithReconciliation(ctx, caller, call.Name, call.Arguments)
					if def.Scope == tool.ScopeShared && databaseUnavailable(invokeErr) && ctx.Err() == nil {
						// 原键对账后仍不确定，停止模型续跑，不保存确定失败的工具结果。
						return messages, stop, invokeErr
					}
				}
				if invokeErr == nil && call.Name == askUserName {
					asked = true
				}
			}
			duration := time.Since(begin).Milliseconds()
			message, stop, err = s.finishStartedToolCall(ctx, call, record, output, invokeErr, &duration)
		} else {
			// 这些调用未执行，不发送开始/结束事件；补齐历史中的结果，避免悬空调用。
			code := string(stop)
			output := tool.Result{Output: errorOutput(code, "运行已停止，工具未执行")}
			message, err = s.finishToolCall(ctx, call, record, output, code, nil, false)
		}
		if err != nil {
			return messages, stop, err
		}
		messages = append(messages, message)
	}
	if asked && stop == "" {
		return messages, EndAwaitingAnswer, nil
	}
	if len(pending) > 0 {
		if ctx.Err() != nil {
			return messages, EndCancelled, s.cancelPendingCalls(ctx, pending)
		}
		plans, ok := s.store.(PlanStore)
		if !ok {
			return messages, stop, ErrInvalidInput
		}
		plan, err := plans.CreatePlan(ctx, s.params.ConversationOwnerID, s.params.ConversationID, pending, s.params.Background)
		if err != nil {
			if ctx.Err() != nil {
				return messages, EndCancelled, s.cancelPendingCalls(ctx, pending)
			}
			return messages, stop, err
		}
		if s.conversation.Mode == "steward" {
			return s.reviewPlan(ctx, plan)
		}
		s.sink(Event{Type: EventPlan, Step: s.step, Plan: &plan})
		stop = EndAwaitingConfirmation
	}
	return messages, stop, nil
}

func (s *runState) isParallelRead(call provider.ToolCall) bool {
	return call.Name != askUserName && s.definitions[call.Name].Scope == tool.ScopeRead
}

type readCallResult struct {
	output     tool.Result
	err        error
	duration   *int64
	panicValue any
}

func (s *runState) executeParallelReads(ctx context.Context, calls []provider.ToolCall, stored []ToolCall, messages []provider.Message) ([]provider.Message, EndReason, error) {
	results := make([]chan readCallResult, len(calls))
	for i, call := range calls {
		s.startToolCall(call, s.definitions[call.Name])
		results[i] = make(chan readCallResult, 1)
	}

	invokeCtx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer workers.Wait()
	defer cancel()
	slots := make(chan struct{}, maxParallelReadCalls)
	workers.Go(func() {
		for i, call := range calls {
			slots <- struct{}{}
			workers.Go(func() {
				defer func() { <-slots }()
				results[i] <- s.invokeReadCall(invokeCtx, call, stored[i].IdempotencyKey)
			})
		}
	})

	var stop EndReason
	for i, call := range calls {
		result := <-results[i]
		if result.panicValue != nil {
			// 交由 Run 在运行协程中记录异常并释放会话。
			panic(result.panicValue)
		}
		// 并发段中已发出开始事件的调用都要发出结束事件，未执行的调用不记录耗时。
		message, end, err := s.finishStartedToolCall(ctx, call, stored[i], result.output, result.err, result.duration)
		stop = end
		if err != nil {
			return messages, stop, err
		}
		messages = append(messages, message)
	}
	return messages, stop, nil
}

func (s *runState) invokeReadCall(ctx context.Context, call provider.ToolCall, idempotencyKey string) (result readCallResult) {
	if ctx.Err() != nil {
		return result
	}
	begin := time.Now()
	defer func() {
		result.panicValue = recover()
		duration := time.Since(begin).Milliseconds()
		result.duration = &duration
	}()
	caller := s.params.Caller
	caller.IdempotencyKey = idempotencyKey
	caller.SharedExecution = s.sharedDirect(call.Name)
	result.output, result.err = s.invokeWithReconciliation(ctx, caller, call.Name, call.Arguments)
	return result
}

func (s *runState) startToolCall(call provider.ToolCall, def tool.Definition) {
	s.sink(Event{Type: EventToolStarted, Step: s.step,
		ToolStarted: &ToolStarted{CallID: call.ID, Write: def.Scope == tool.ScopeShared, Label: def.Label, Sensitive: def.Sensitive, UserFields: def.UserFields, Name: call.Name, Input: call.Arguments}})
}

func (s *runState) finishStartedToolCall(ctx context.Context, call provider.ToolCall, stored ToolCall, output tool.Result, invokeErr error, duration *int64) (provider.Message, EndReason, error) {
	var code string
	if invokeErr != nil {
		code, output.Output = toolFailure(invokeErr)
	}
	var stop EndReason
	if ctx.Err() != nil {
		stop = EndCancelled
		// 已成功返回的结果仍然保存；尚无结果的调用明确记为取消。
		if output.Output == nil || code != "" {
			code = "cancelled"
			output.Output = errorOutput(code, "工具调用已取消")
		}
	}
	message, err := s.finishToolCall(ctx, call, stored, output, code, duration, true)
	return message, stop, err
}

func (s *runState) finishToolCall(ctx context.Context, call provider.ToolCall, stored ToolCall, output tool.Result, code string, duration *int64, announced bool) (provider.Message, error) {
	status := "succeeded"
	var errorCode *string
	if code != "" {
		status = "failed"
		errorCode = &code
	}
	// 可信度只取后端登记的合同；错误说明由运行时生成。
	output.Untrusted = stored.Untrusted
	content := messageContent{Message: provider.Message{Role: provider.RoleTool,
		Content: []provider.ContentBlock{{Type: provider.BlockToolResult,
			ToolResult: &provider.ToolResult{CallID: call.ID, Content: string(output.Output), IsError: code != ""}}}},
		Source: &toolSource{Name: call.Name, Untrusted: output.Untrusted, Truncated: output.Truncated}}
	s.stageImages(content, output.Attachments)
	input, err := messageInput(content, provider.Usage{}, nil)
	if err != nil {
		return provider.Message{}, err
	}
	result := ToolCallResult{Output: output.Output, Truncated: output.Truncated, Status: status,
		ErrorCode: errorCode, DurationMS: duration}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalizeTimeout)
	_, err = s.store.FinishToolCallMessage(cleanup, s.params.ConversationOwnerID, s.params.ConversationID, stored.ID, result, input)
	cancel()
	if err != nil {
		return provider.Message{}, err
	}
	if announced {
		// 模型可以请求任意名称；日志只保留已登记且当前用户可见的名称。
		name := "<unavailable>"
		def, known := s.definitions[call.Name]
		if known {
			name = call.Name
		}
		attrs := []any{"event", "steward.tool.finished", "message", "管家工具结束",
			"tool", name, "status", status, "error_code", code}
		if duration != nil {
			attrs = append(attrs, "duration_ms", *duration)
		}
		s.logger.InfoContext(context.WithoutCancel(ctx), "管家工具结束", attrs...)
		s.sink(Event{Type: EventToolFinished, Step: s.step, ToolFinished: &ToolFinished{CallID: call.ID, Label: def.Label, Sensitive: def.Sensitive, UserFields: def.UserFields,
			Status: status, Output: output.Output, Truncated: output.Truncated, Untrusted: output.Untrusted, ErrorCode: code}})
	}
	return modelMessage(content), nil
}

func (s *runState) cancelPendingCalls(ctx context.Context, items []PlanItem) error {
	for _, item := range items {
		code := "cancelled"
		output := errorOutput(code, "工具调用已取消")
		input, err := planResultMessage(item, tool.Result{Output: output}, code)
		if err != nil {
			return err
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalizeTimeout)
		_, err = s.store.FinishToolCallMessage(cleanup, s.params.ConversationOwnerID, s.params.ConversationID, item.ToolCallID,
			ToolCallResult{Output: output, Status: "failed", ErrorCode: &code}, input)
		cancel()
		if err != nil {
			return err
		}
		s.sink(Event{Type: EventToolFinished, Step: s.step, ToolFinished: &ToolFinished{CallID: item.CallID, Label: s.definitions[item.Tool].Label, Sensitive: item.Sensitive, UserFields: item.UserFields, Status: "failed", Output: output, Untrusted: item.Untrusted, ErrorCode: code}})
	}
	return nil
}

func databaseUnavailable(err error) bool {
	var failure *tool.Error
	return errors.As(err, &failure) && failure.HTTPStatus == 0 && failure.Code == "database_unavailable"
}

// 提交结果不确定时只用原幂等键再调用一次；operations.Run 会优先返回已提交记录。
func (s *runState) invokeWithReconciliation(ctx context.Context, caller tool.Caller, name string, input json.RawMessage) (tool.Result, error) {
	output, err := s.registry.Invoke(ctx, caller, name, input)
	if definition, ok := s.definitions[name]; ok && definition.Scope == tool.ScopeShared && databaseUnavailable(err) && ctx.Err() == nil {
		return s.registry.Invoke(ctx, caller, name, input)
	}
	return output, err
}

func toolFailure(err error) (string, json.RawMessage) {
	code, message := "tool_execution_failed", "工具执行失败"
	var failure *tool.Error
	if errors.As(err, &failure) {
		if failure.HTTPStatus != 0 {
			return string(failure.Code), errorOutput(string(failure.Code), failure.Message)
		}
		// 输入校验与业务类型化错误保留工具提供的说明；鉴权等入口错误使用固定说明。
		switch failure.Code {
		case tool.CodeTargetNotFound:
			code, message = string(failure.Code), failure.TargetNotFoundMessage()
		case tool.CodeNotFound:
			code, message = string(failure.Code), "工具不存在"
		case tool.CodePermissionDenied:
			code, message = string(failure.Code), "无权调用此工具"
		case tool.CodeUnsupportedScope:
			code, message = string(failure.Code), "此入口不支持该工具的影响范围"
		case tool.CodeInvalidInput:
			code, message = string(failure.Code), failure.Message
		default:
			code, message = string(failure.Code), failure.Message
		}
	}
	return code, errorOutput(code, message)
}

func errorOutput(code, message string) json.RawMessage {
	output, _ := json.Marshal(struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}{Code: code, Message: message}) // 字符串结构编码不会失败。
	return output
}

// executePlanItems 执行批准项并收尾拒绝项；每项沿用自己的幂等键，拒绝前先只读对账。
func (s *runState) executePlanItems(ctx context.Context, plans PlanStore, items []PlanItem) error {
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		output := tool.Result{}
		code := ""
		started := time.Now()
		label := item.Label
		if info := s.DeferredToolInfo(item.Tool, s.params.Locale); info != nil {
			label = info.Label
		}
		s.sink(Event{Type: EventToolStarted, ToolStarted: &ToolStarted{CallID: item.CallID, Write: item.Decision == "accepted", Name: item.Tool, Label: label, Sensitive: item.Sensitive, UserFields: item.UserFields, Input: item.Input}})
		executionInput := s.planRevisions.before(item).executionInput(item)
		if item.Decision == "accepted" {
			caller := s.params.Caller
			caller.SharedExecution = true
			caller.PlanID = item.PlanID
			caller.ReviewID, caller.ReviewDecision = item.ReviewID, item.ReviewDecision
			caller.IdempotencyKey = item.IdempotencyKey
			var err error
			if decision := s.params.Decision; decision != nil && decision.PlanID == item.PlanID {
				caller.UserValues = decision.UserValues[item.ID]
				delete(decision.UserValues, item.ID)
			}
			if (len(item.UserFields) > 0 && (s.params.Decision == nil || s.params.Decision.PlanID != item.PlanID)) || !completeValues(item.UserFields, caller.UserValues) {
				err = &tool.Error{Code: "user_values_expired", Message: "填写的值已失效，请重新发起"}
			} else {
				output, err = s.registry.Invoke(ctx, caller, item.Tool, executionInput)
				// 升级前可能已按原参数提交，只差方案项收尾。同键异义说明记录已存在；
				// 再按原参数核对指纹，只有完全相同的旧请求才能重放。
				var failure *tool.Error
				if errors.As(err, &failure) && failure.Code == "idempotency_conflict" && !bytes.Equal(executionInput, item.Input) {
					executionInput = item.Input
					output, err = s.registry.Invoke(ctx, caller, item.Tool, executionInput)
				}
			}
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				code, output.Output = toolFailure(err)
				if databaseUnavailable(err) {
					// 提交结果不确定时保留未完成项，下次继续用原键向 operations 对账。
					return err
				}
			}
		} else {
			reader, ok := s.store.(OperationResultReader)
			if !ok {
				return ErrInvalidInput
			}
			recorded, err := reader.LookupOperationResult(ctx, s.params.Caller.User.ID, item.IdempotencyKey)
			if err != nil {
				return err
			}
			if recorded.Output != nil {
				output = recorded.planResult(item)
				item.Decision, item.OperationID = "accepted", &recorded.ID
			} else if item.Decision == "escalated" {
				code = "escalated_to_human"
				output.Output, _ = json.Marshal(map[string]any{"code": code, "exception_id": item.ExceptionID, "reasons": item.ReviewReasons})
			} else if item.Decision == "rejected_by_review" {
				code = "rejected_by_review"
				result := map[string]any{"code": code, "reasons": item.ReviewReasons, "review_id": item.ReviewID}
				if item.ExceptionID != "" {
					result["exception_id"] = item.ExceptionID
				}
				output.Output, _ = json.Marshal(result)
			} else {
				code = "declined_by_user"
				output.Output = errorOutput(code, "用户未选择这项修改")
			}
		}
		status := "succeeded"
		var errorCode *string
		if code != "" {
			status = "failed"
			errorCode = &code
		}
		input, err := planResultMessage(item, output, code)
		if err != nil {
			return err
		}
		duration := time.Since(started).Milliseconds()
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalizeTimeout)
		err = plans.FinishPlanItem(cleanup, s.params.ConversationOwnerID, s.params.ConversationID, item, ToolCallResult{Output: output.Output, Truncated: output.Truncated, Status: status, ErrorCode: errorCode, DurationMS: &duration}, input)
		cancel()
		if err != nil {
			return err
		}
		if code == "" {
			if err := s.recordPlanRevisions(ctx, item, executionInput, output.Output); err != nil {
				return err
			}
		}
		s.logger.InfoContext(context.WithoutCancel(ctx), "管家工具结束", "event", "steward.tool.finished", "message", "管家工具结束", "tool", item.Tool, "status", status, "error_code", code, "duration_ms", duration)
		s.sink(Event{Type: EventToolFinished, ToolFinished: &ToolFinished{CallID: item.CallID, Label: label, Sensitive: item.Sensitive, UserFields: item.UserFields, Status: status, Output: output.Output, Truncated: output.Truncated, Untrusted: item.Untrusted, ErrorCode: code}})
	}
	return nil
}
