package runtime

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

func lastRole(history []Message, role string) int {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == role {
			return i
		}
	}
	return -1
}

func containsQuestion(message Message) bool {
	return slices.ContainsFunc(message.ToolCalls, func(c ToolCall) bool { return c.Name == askUserName && c.Status == "succeeded" })
}

func hasSpokenText(stored Message) bool {
	var content messageContent
	if json.Unmarshal(stored.Content, &content) != nil {
		return false
	}
	return slices.ContainsFunc(content.Content, func(b provider.ContentBlock) bool { return b.Type == provider.BlockText && b.Text != "" })
}

// 查找用户刚回答的提问及承载逐项结论的最近一条助手说明。
func answeredQuestion(history []Message, user int) (question, explanation int) {
	if user <= 0 {
		return -1, -1
	}
	question = lastRole(history[:user], "assistant")
	if question < 0 || !containsQuestion(history[question]) {
		return -1, -1
	}
	for i := question; i >= 0 && history[i].Role != "user"; i-- {
		if history[i].Role == "assistant" && hasSpokenText(history[i]) {
			return question, i
		}
	}
	return question, question
}

// 返回单回合摘要之后仍需作为原始消息重放的依据。
func retainedInvestigationMessages(history []Message) ([]Message, error) {
	user := lastRole(history, "user")
	if user < 0 {
		return nil, nil
	}
	var retained []Message
	if question, explanation := answeredQuestion(history, user); question >= 0 {
		if goal := lastRole(history[:question], "user"); goal >= 0 {
			retained = append(retained, history[goal])
		}
		if explanation < question {
			var step messageContent
			if err := json.Unmarshal(history[explanation].Content, &step); err != nil {
				return nil, err
			}
			var words []provider.ContentBlock
			for _, b := range step.Content {
				if b.Type == provider.BlockText {
					words = append(words, b)
				}
			}
			raw, err := json.Marshal(provider.Message{Role: provider.RoleAssistant, Content: words})
			if err != nil {
				return nil, err
			}
			retained = append(retained, Message{Role: "assistant", Content: raw})
		}
		retained = append(retained, history[question:user]...)
	}
	return append(retained, history[user]), nil
}

// 保留最近的助手步骤、它的全部工具结果，以及用户正回答的问题与选项。
func summaryKeepFrom(history []Message) int {
	end := lastRole(history, "assistant")
	if end < 0 {
		return 0
	}
	user := lastRole(history, "user")
	if end < user {
		if _, explanation := answeredQuestion(history, user); explanation >= 0 {
			end = explanation
		}
	}
	for i, message := range history[:end] {
		for _, call := range message.ToolCalls {
			if call.Status == "running" || call.Status == "awaiting_confirmation" {
				return i
			}
		}
	}
	return end
}

// 助手的一次调用和同批结果共同属于一个步骤。用户原话在轮内切分后单独重放。
func summaryCut(history []Message, i int) bool {
	return i > 0 && i < len(history) && history[i].Role != "tool" && history[i-1].Role != "user"
}

// 从末尾保留尽量多的近期步骤，按同一协议的实际回放估算选取最早够用的分界。
func (s *runState) conversationCut(request provider.Request, history []Message, target int64) (int, error) {
	start := summaryStart(history, s.summary.ThroughMessageID)
	end := summaryKeepFrom(history)
	var cuts []int
	for i := start + 1; i <= end; i++ {
		if summaryCut(history, i) {
			cuts = append(cuts, i)
		}
	}
	if len(cuts) == 0 {
		return 0, nil
	}
	lo, hi := 0, len(cuts)-1
	for lo < hi {
		mid := lo + (hi-lo)/2
		marker := ConversationSummary{Text: "…", ThroughMessageID: &history[cuts[mid]-1].ID}
		_, size, err := s.projectConversation(request, history, marker)
		if err != nil {
			return 0, err
		}
		if size <= target {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return cuts[lo], nil
}

func (s *runState) projectConversation(request provider.Request, history []Message, summary ConversationSummary) (provider.Request, int64, error) {
	messages, err := s.replayWithSummary(history, summary)
	if err != nil {
		return request, 0, err
	}
	request.Messages = messages
	request.ReasoningEffort = s.params.historyEffort(messages)
	size, err := provider.RequestTokens(s.params.Protocol, s.params.Endpoint, s.withPendingImages(request))
	return request, size, err
}

func (s *runState) fitConversation(ctx context.Context, request provider.Request) (provider.Request, RunEnd, error) {
	return s.fitConversationBudget(ctx, request, false)
}

func (s *runState) fitConversationAfterOverflow(ctx context.Context, request provider.Request) (provider.Request, RunEnd, error) {
	return s.fitConversationBudget(ctx, request, true)
}

func requiredContext(input int64) int64 {
	return (input + min(int64(8192), input/7) + 1023) / 1024 * 1024
}

func (s *runState) baseInputTokens(request provider.Request) (int64, error) {
	messages := request.Messages
	request.Messages = nil
	for index, message := range slices.Backward(messages) {
		if message.Role == provider.RoleUser {
			request.Messages = messages[index : index+1]
			break
		}
	}
	request.ReasoningEffort = s.params.historyEffort(request.Messages)
	return provider.RequestTokens(s.params.Protocol, s.params.Endpoint, request)
}

func (s *runState) contextTooSmallAfterRejection(request provider.Request) (RunEnd, error) {
	base, err := s.baseInputTokens(request)
	if err != nil {
		return RunEnd{}, err
	}
	message := i18n.Tf("模型服务因输入超长拒收了请求。管家至少需要约 %d token 的上下文。请调大模型服务的上下文长度，或换用上下文更大的模型。",
		"The model service rejected the request because the input is too long. The steward needs a context of at least about %d tokens. Increase the context length in your model service or switch to a model with a larger context window.", requiredContext(base))
	return RunEnd{Reason: EndContextTooSmall, Message: message.In(s.params.Locale)}, nil
}

func (s *runState) fitConversationBudget(ctx context.Context, request provider.Request, rejected bool) (provider.Request, RunEnd, error) {
	original, err := provider.RequestTokens(s.params.Protocol, s.params.Endpoint, s.withPendingImages(request))
	if err != nil {
		return request, RunEnd{}, err
	}
	limit := s.params.conversationInputBudget()
	soft := limit * summaryInputThreshold / contextInputLimit
	if !rejected && original <= soft {
		return s.params.fitConversationOutput(request, original), RunEnd{}, nil
	}
	detail, err := s.store.GetConversation(ctx, s.params.ConversationOwnerID, s.params.ConversationID)
	if err != nil {
		return request, RunEnd{}, err
	}
	start := summaryStart(detail.Messages, s.summary.ThroughMessageID)
	tail, folded := foldReadResults(detail.Messages[start:])
	history := detail.Messages
	if folded > 0 {
		history = append(slices.Clone(detail.Messages[:start]), tail...)
	}
	outcome := "no_range"
	size := original
	if folded > 0 {
		rebuilt, smaller, err := s.projectConversation(request, history, s.summary)
		if err != nil {
			return request, RunEnd{}, err
		}
		if smaller < size {
			request, size = rebuilt, smaller
			outcome = "folded"
		}
	}
	target := soft * 3 / 4
	trigger := "estimated_input"
	if rejected {
		trigger = "upstream_rejection"
		target = min(target, original*3/4)
	}
	store, ok := s.store.(SummaryStore)
	for ok && s.canSummarize(ctx) && (size > soft || rejected && size >= original) {
		end, err := s.conversationCut(request, history, target)
		if err != nil {
			return request, RunEnd{}, err
		}
		if end <= start {
			break
		}
		candidate, err := s.generateSummary(ctx, history[start:end])
		if err != nil {
			break
		}
		rebuilt, after, err := s.projectConversation(request, history, candidate)
		if err != nil {
			return request, RunEnd{}, err
		}
		if after >= size {
			s.summaryFailure = "no_gain"
			break
		}
		if !s.saveSummary(ctx, store, candidate) {
			break
		}
		outcome = "compacted"
		request, size = rebuilt, after
		start = summaryStart(history, candidate.ThroughMessageID)
	}
	if ctx.Err() != nil {
		return request, RunEnd{Reason: EndCancelled}, nil
	}
	if s.summaryFailure != "" {
		outcome = s.summaryFailure
	}
	s.logger.InfoContext(ctx, "管家核对上下文预算", "event", "steward.history.context_budget", "trigger", trigger,
		"input_tokens_before", original, "input_tokens_after", size, "input_limit", limit, "folded_results", folded, "outcome", outcome)
	if size > limit || rejected && size >= original {
		if rejected && s.params.ModelContextWindow == 0 {
			end, err := s.contextTooSmallAfterRejection(request)
			return request, end, err
		}
		if window := s.params.ModelContextWindow; window > 0 && outcome == "no_range" && size > limit {
			base, err := s.baseInputTokens(request)
			if err != nil {
				return request, RunEnd{}, err
			}
			if base > limit {
				message := i18n.Tf("模型上下文长度为 %d token，管家至少需要约 %d token。请调大模型服务的上下文长度，或换用上下文更大的模型。",
					"The model's context length is %d tokens. The steward needs at least about %d tokens. Increase the context length in your model service or switch to a model with a larger context window.", window, requiredContext(base))
				return request, RunEnd{Reason: EndContextTooSmall, Message: message.In(s.params.Locale)}, nil
			}
		}
		message := "当前请求超过管家的输入预算。"
		if rejected {
			message = "模型端点拒收了本次输入。"
		}
		switch outcome {
		case "summary_timeout":
			message += "整理早先对话时模型响应超时。"
		case "storage_failed":
			message += "保存本次历史摘要时出错。"
		case "model_failed":
			message += "模型未能生成有效的历史摘要。"
		case "invalid_history":
			message += "早先的记录未能整理为可用的摘要请求。"
		case "no_gain":
			message += "生成的摘要没有缩小请求。"
		case "compacted", "folded":
			message += "已精简早先资料，仍需保留当前问题和最近一步。"
		default:
			message += "当前问题和最近一步需要保留，暂时没有可再精简的历史。"
		}
		return request, RunEnd{Reason: EndContextLimit, Message: message}, nil
	}
	return s.params.fitConversationOutput(request, size), RunEnd{}, nil
}
