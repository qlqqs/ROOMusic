package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

var ErrFillToolReply = errors.New("模型返回了意外的试填工具调用")
var ErrFillOutputLimit = errors.New("试填模型达到输出上限")

type FillTrialRequest struct {
	System, TextFormat, CacheKey string
	Messages                     []provider.Message
	Tool                         *provider.ToolDefinition
	ToolSchema                   func() json.RawMessage
	Budget, RemainingDay         int64
	SkipMessagesSystemCache      bool
}

type FillTrialReply struct {
	Answer string
	Call   *provider.ToolCall
	Usage  provider.Usage
	Sent   bool
}

// FillTrialText 保留试填报告的单轮纯文本入口。
func (h *Handlers) FillTrialText(ctx context.Context, actor, override, system, input string, budget int64, remainingDay ...int64) (string, provider.Usage, error) {
	day := int64(-1)
	if len(remainingDay) != 0 {
		day = remainingDay[0]
	}
	reply, err := h.FillTrialMessages(ctx, actor, override, FillTrialRequest{
		System: system, Budget: budget, RemainingDay: day,
		Messages: []provider.Message{{Role: provider.RoleUser, Content: []provider.ContentBlock{{Type: provider.BlockText, Text: input}}}},
	})
	return reply.Answer, reply.Usage, err
}

// 探测能力只属于保存的协议和模型，管理员的手动能力覆盖也适用于整理模型。
func supportsFillTool(raw, selected runtime.UserSettings) bool {
	configured, support, _ := effectiveSettings(raw)
	if support != provider.ToolSupportSupported {
		return false
	}
	if configured.Model == selected.Model && configured.Protocol == selected.Protocol {
		return true
	}
	var manual manualOverrides
	return json.Unmarshal(raw.Overrides, &manual) == nil && manual.ToolSupport != nil
}

func (h *Handlers) FillTrialMessages(ctx context.Context, actor, override string, input FillTrialRequest) (FillTrialReply, error) {
	var reply FillTrialReply
	user, raw, err := h.curationSettings(ctx, actor)
	if err != nil {
		return reply, err
	}
	settings, key, err := backgroundModelConfig(raw, actor, h.secrets, override, true, false)
	if err != nil {
		return reply, err
	}
	p, closeClient, err := h.openModel(ctx, user, settings, key)
	if err != nil {
		return reply, backgroundOutboundFailure(err)
	}
	defer closeClient()
	protocol := provider.Protocol(settings.Protocol)
	req := provider.Request{Model: settings.Model, System: input.System, ReasoningEffort: reasoningEffort(settings, settings.Model), Messages: input.Messages}
	req.SkipMessagesSystemCache = input.SkipMessagesSystemCache
	if input.CacheKey != "" && protocol != provider.ProtocolMessages {
		req.PromptCacheKey = input.CacheKey
	}
	if input.Tool != nil && supportsFillTool(raw, settings) {
		tool := *input.Tool
		if input.ToolSchema != nil {
			tool.InputSchema = input.ToolSchema()
			if tool.InputSchema == nil {
				return reply, &ModelUnavailable{Reason: "request_budget"}
			}
		}
		req.Tools = []provider.ToolDefinition{tool}
		req.ForceTool = input.Tool.Name
		req.System += "\n调用 " + req.ForceTool + " 提交，字段含义见参数说明。"
	} else {
		req.System += input.TextFormat
	}
	size, err := provider.RequestTokens(protocol, settings.Endpoint, req)
	if err != nil {
		return reply, err
	}
	if size > input.Budget {
		return reply, &ModelUnavailable{Reason: "request_budget"}
	}
	if input.RemainingDay >= 0 {
		if input.RemainingDay <= size {
			return reply, &ModelUnavailable{Reason: "daily_limit"}
		}
		req.MaxOutputTokens = int(input.RemainingDay - size)
	}
	reply.Sent = true
	stream, err := p.Stream(provider.WithStrictSchemaLogger(provider.SingleAttempt(ctx), h.logger), req)
	if err != nil {
		return reply, err
	}
	defer stream.Close()
	return readFillTrial(stream, req.ForceTool, key)
}

func readFillTrial(stream provider.Stream, forceTool, key string) (FillTrialReply, error) {
	reply := FillTrialReply{Sent: true}
	var answer strings.Builder
	var unexpectedTool bool
	for {
		ev, err := stream.Next()
		if err != nil || ev.Type == provider.EventDone {
			reply.Answer = answer.String()
			if unexpectedTool {
				reply.Call = nil
			}
			if reply.Call != nil {
				reply.Answer = string(reply.Call.Arguments)
			}
			if key != "" && strings.Contains(reply.Answer, key) {
				reply.Answer, reply.Call = "", nil
			}
			if ev.Finish != nil && ev.Finish.Reason == provider.FinishOutputLimit {
				return reply, ErrFillOutputLimit
			}
			if err == nil && unexpectedTool {
				return reply, ErrFillToolReply
			}
			return reply, err
		}
		switch ev.Type {
		case provider.EventText:
			answer.WriteString(ev.Text)
		case provider.EventUsage:
			if ev.Usage != nil {
				reply.Usage = *ev.Usage
			}
		case provider.EventToolCall:
			if forceTool == "" || ev.ToolCall == nil || ev.ToolCall.Name != forceTool || reply.Call != nil ||
				(key != "" && strings.Contains(ev.ToolCall.ID, key)) {
				unexpectedTool = true
				continue
			}
			reply.Call = ev.ToolCall
		case provider.EventSearch:
			unexpectedTool = true
		}
	}
}
