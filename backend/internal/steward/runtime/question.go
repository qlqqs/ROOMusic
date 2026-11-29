package runtime

import (
	"context"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const askUserName = "ask_user"

func AskUserTool() tool.Definition {
	return tool.Definition{
		Name: askUserName, MinRole: tool.RoleMember, Scope: tool.ScopePersonal, ReadOnly: true, Untrusted: true,
		Description: "向用户展示一个问题和 2 至 4 个选项。recommended 是从 0 开始的选项下标，reason 是推荐理由。本步不调用写工具，提问后等待下一条用户消息。",
		Input: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["question","options"],"properties":{
			"question":{"type":"string","minLength":1,"maxLength":300},
			"options":{"type":"array","minItems":2,"maxItems":4,"items":{"type":"object","additionalProperties":false,"required":["label"],"properties":{
				"label":{"type":"string","minLength":1,"maxLength":40},"description":{"type":"string","maxLength":200}}}},
			"recommended":{"type":"integer","minimum":0,"maximum":3},"reason":{"type":"string","maxLength":300}}}`),
		Output:    json.RawMessage(`{"type":"object","required":["awaiting_answer"],"properties":{"awaiting_answer":{"type":"boolean"}}}`),
		Available: func(_ context.Context, c tool.Caller) bool { return c.Source == tool.SourceChat },
		Handler: func(_ context.Context, _ tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
			var in struct {
				Options     []json.RawMessage `json:"options"`
				Recommended *float64          `json:"recommended"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			if in.Recommended != nil && int(*in.Recommended) >= len(in.Options) {
				return nil, &tool.Error{Code: tool.CodeInvalidInput, Message: "推荐项下标必须指向本次提问的一个选项"}
			}
			return json.RawMessage(`{"awaiting_answer":true}`), nil
		},
	}
}

// 只有后续的用户消息能回答提问；工具结果本身不满足继续运行的条件。
func awaitingAnswer(messages []Message) bool {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == string(provider.RoleUser) {
			break
		}
		for _, call := range messages[i].ToolCalls {
			if call.Name == askUserName && call.Status == "succeeded" {
				return true
			}
		}
	}
	return false
}
