package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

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
	Budget, MaxOutput            int64
	// DailyOutput 在每次出站前按本次输入加本次调用此前的用量预留日余量，返回回复上限；
	// 零表示没有日上限，负数表示余量不足。nil 表示不计日额度。
	DailyOutput             func(int64) int64
	SkipMessagesSystemCache bool
}

type FillTrialReply struct {
	Answer string
	Call   *provider.ToolCall
	Usage  provider.Usage
	Sent   bool
}

// FillTrialText 保留试填报告的单轮纯文本入口。
func (h *Handlers) FillTrialText(ctx context.Context, actor, override, system, input string, budget, maxOutput int64) (string, provider.Usage, error) {
	reply, err := h.FillTrialMessages(ctx, actor, override, FillTrialRequest{
		System: system, Budget: budget, MaxOutput: maxOutput,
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
	// 与管家会话的后台主调用共用 BackgroundRetry：只重试临时错误，最多五次、十秒内发起，遵守 Retry-After。
	started := time.Now()
	for attempt := 1; ; attempt++ {
		send := req
		quota := int64(0)
		if input.DailyOutput != nil {
			output := input.DailyOutput(size + usageTokens(reply.Usage))
			if output < 0 {
				return reply, &ModelUnavailable{Reason: "daily_limit"}
			}
			send.LimitOutputTokens(output)
			if output > 0 && (input.MaxOutput <= 0 || output < input.MaxOutput) {
				quota = output
			}
		}
		send.LimitOutputTokens(input.MaxOutput)
		answer, err := h.streamFillTrial(ctx, p, send, key)
		if errors.Is(err, ErrFillOutputLimit) && quotaTruncated(answer.Usage, quota, input.MaxOutput) {
			// 回复写满了日余量压低的上限，截断算额度不足，不算回复上限。
			err = &ModelUnavailable{Reason: "daily_limit"}
		}
		answer.Usage = addUsage(reply.Usage, answer.Usage)
		reply = answer
		delay, retry := provider.BackgroundRetry(err, attempt, started)
		if !retry {
			return reply, err
		}
		select {
		case <-ctx.Done():
			return reply, err
		case <-time.After(delay):
		}
	}
}

func (h *Handlers) streamFillTrial(ctx context.Context, p provider.Provider, req provider.Request, key string) (FillTrialReply, error) {
	stream, err := p.Stream(provider.WithStrictSchemaLogger(provider.SingleAttempt(ctx), h.logger), req)
	if err != nil {
		return FillTrialReply{Sent: true}, err
	}
	defer stream.Close()
	return readFillTrial(stream, req.ForceTool, key)
}

// quotaTruncated 判断截断是否由日余量压低的上限 quota 造成：回复写满了 quota。
// 上游没报回复用量时，只有配置了更大的回复上限才归为额度不足；没配置时上游自身的上限也可能截断。
func quotaTruncated(u provider.Usage, quota, maxOutput int64) bool {
	if quota == 0 {
		return false
	}
	if u.OutputTokens == nil {
		return maxOutput > 0
	}
	return *u.OutputTokens >= quota
}

func usageTokens(u provider.Usage) int64 {
	var n int64
	if u.InputTokens != nil {
		n += *u.InputTokens
	}
	if u.OutputTokens != nil {
		n += *u.OutputTokens
	}
	return n
}

// addUsage 合计同一步各次尝试的用量；各项都未报告时保持 nil。
func addUsage(a, b provider.Usage) provider.Usage {
	sum := func(x, y *int64) *int64 {
		if x == nil {
			return y
		}
		if y == nil {
			return x
		}
		n := *x + *y
		return &n
	}
	return provider.Usage{InputTokens: sum(a.InputTokens, b.InputTokens), OutputTokens: sum(a.OutputTokens, b.OutputTokens),
		CachedInputTokens: sum(a.CachedInputTokens, b.CachedInputTokens), CacheWriteTokens: sum(a.CacheWriteTokens, b.CacheWriteTokens),
		ReasoningTokens: sum(a.ReasoningTokens, b.ReasoningTokens)}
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
