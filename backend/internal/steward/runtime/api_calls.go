package runtime

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

type apiEnvelope struct {
	Tool  string          `json:"tool"`
	Input json.RawMessage `json:"input"`
}

// 执行和存储使用真实工具名；原始协议块只在参数需要脱敏时丢弃。
func (s *runState) resolveAPICalls(step *modelStep) {
	changed := false
	discardOpaque := false
	for i := range step.calls {
		call := &step.calls[i]
		if call.Name == "call_api" {
			changed = true
			var envelope apiEnvelope
			dec := json.NewDecoder(bytes.NewReader(call.Arguments))
			dec.DisallowUnknownFields()
			if !json.Valid(call.Arguments) || dec.Decode(&envelope) != nil || !s.definitions[envelope.Tool].Deferred || len(envelope.Input) == 0 || envelope.Input[0] != '{' {
				discardOpaque = true
				call.Arguments = json.RawMessage(`{"tool":"","input":{}}`)
				continue
			}
			call.Name, call.Arguments = envelope.Tool, envelope.Input
		}
		fields := s.definitions[call.Name].UserFields
		if len(fields) == 0 {
			continue
		}
		var args map[string]json.RawMessage
		if json.Unmarshal(call.Arguments, &args) != nil || args == nil {
			call.Name = "call_api"
			call.Arguments = json.RawMessage(`{"tool":"","input":{}}`)
			discardOpaque = true
			changed = true
			continue
		}
		for name, value := range args {
			for _, field := range fields {
				if !strings.EqualFold(name, field.Name) {
					continue
				}
				// 模型 schema 不含用户字段；保留字段名报告错误，但从不保存其原值。
				changed = true
				if string(value) == `""` || string(value) == "null" {
					delete(args, name)
				} else {
					discardOpaque = true
					args[name] = json.RawMessage(`"需要本人填写"`)
				}
			}
		}
		call.Arguments, _ = json.Marshal(args)
	}
	if !changed {
		return
	}
	if discardOpaque {
		step.content.ProviderBlocks = nil
		step.content.Content = slices.DeleteFunc(step.content.Content, func(b provider.ContentBlock) bool { return b.Type == provider.BlockOpaque })
	}
	i := 0
	for j := range step.content.Content {
		if step.content.Content[j].Type == provider.BlockToolCall && i < len(step.calls) {
			step.content.Content[j].ToolCall = &step.calls[i]
			i++
		}
	}
}

// 包装发给模型的调用副本，保留调用标识和业务记录中的真实工具名。
func (s *runState) modelAPIMessage(message provider.Message) provider.Message {
	if message.Role != provider.RoleAssistant {
		return message
	}
	var wrapped map[string]*provider.ToolCall
	for i, block := range message.Content {
		call := block.ToolCall
		if block.Type != provider.BlockToolCall || s.DeferredToolInfo(call.Name, s.params.Locale) == nil {
			continue
		}
		if wrapped == nil {
			wrapped = make(map[string]*provider.ToolCall)
			message.Content = slices.Clone(message.Content)
		}
		args, _ := json.Marshal(apiEnvelope{Tool: call.Name, Input: call.Arguments})
		projected := &provider.ToolCall{ID: call.ID, Name: "call_api", Arguments: args}
		message.Content[i].ToolCall = projected
		wrapped[call.ID] = projected
	}
	if len(wrapped) == 0 {
		return message
	}

	// 直接调用以及旧版保存的协议块可能带真实工具名。仅在这种情况下
	// 逐块组装请求，沿用原块的顺序与思考签名，调用块由适配器重新编码。
	replay := make([]provider.ContentBlock, len(message.ProviderBlocks))
	useReplay := false
	for i, raw := range message.ProviderBlocks {
		replay[i] = provider.ContentBlock{Type: provider.BlockOpaque, Opaque: &message.ProviderBlocks[i]}
		var head struct {
			Type, ID, Name string
			CallID         string `json:"call_id"`
		}
		if json.Unmarshal(raw.Data, &head) != nil {
			continue
		}
		var id string
		switch head.Type {
		case "tool_use":
			id = head.ID
		case "function_call":
			id = head.CallID
		default:
			continue
		}
		if call := wrapped[id]; call != nil {
			replay[i] = provider.ContentBlock{Type: provider.BlockToolCall, ToolCall: call}
			useReplay = useReplay || head.Name != "call_api"
		}
	}
	if useReplay {
		message.ProviderBlocks = nil
		message.Content = replay
	}
	return message
}

// Messages 的思考续轮需要上一条助手工具消息的签名块。脱敏后沿用普通
// 工具历史，在这次用户回合结束前关闭自适应思考。
func (p RunParams) historyEffort(messages []provider.Message) string {
	effort := p.modelEffort(p.Model)
	if effort == "" || p.Protocol != provider.ProtocolMessages {
		return effort
	}
	for i := len(messages) - 1; i >= 0; i-- {
		message := messages[i]
		if message.Role == provider.RoleUser {
			break
		}
		if message.Role != provider.RoleAssistant || len(message.ProviderBlocks) != 0 {
			continue
		}
		hasAPI, hasOpaque := false, false
		for _, block := range message.Content {
			switch block.Type {
			case provider.BlockOpaque:
				hasOpaque = true
			case provider.BlockToolCall:
				hasAPI = hasAPI || block.ToolCall.Name == "call_api"
			}
		}
		if hasAPI && !hasOpaque {
			return ""
		}
	}
	return effort
}

func completeValues(fields []tool.UserField, values map[string]string) bool {
	for _, field := range fields {
		if !field.Optional && values[field.Name] == "" {
			return false
		}
	}
	return true
}

func validateUserValues(items []PlanItem, accepted map[string]bool, values map[string]map[string]string) error {
	for id := range values {
		if !accepted[id] {
			return ErrInvalidInput
		}
	}
	for _, item := range items {
		if !accepted[item.ID] {
			continue
		}
		if !completeValues(item.UserFields, values[item.ID]) {
			return ErrInvalidInput
		}
		for name := range values[item.ID] {
			if !slices.ContainsFunc(item.UserFields, func(f tool.UserField) bool { return f.Name == name }) {
				return ErrInvalidInput
			}
		}
	}
	return nil
}
