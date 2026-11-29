package runtime

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestAskUserInputContract(t *testing.T) {
	registry := tool.NewRegistry()
	if err := registry.Register(AskUserTool()); err != nil {
		t.Fatal(err)
	}
	caller := tool.Caller{User: identity.User{Role: "user"}, Source: tool.SourceChat}
	tests := []struct {
		name  string
		input string
		valid bool
	}{
		{"两项且省略可选字段", `{"question":"选","options":[{"label":"甲"},{"label":"乙"}]}`, true},
		{"四项和中文长度上限", `{"question":"` + strings.Repeat("问", 300) + `","options":[{"label":"` + strings.Repeat("甲", 40) + `","description":"` + strings.Repeat("释", 200) + `"},{"label":"乙"},{"label":"丙"},{"label":"丁"}],"recommended":3,"reason":"` + strings.Repeat("因", 300) + `"}`, true},
		{"下标零和不可信文本", `{"question":"<script>","options":[{"label":"<b>甲</b>"},{"label":"乙"}],"recommended":0}`, true},
		{"一项", `{"question":"选","options":[{"label":"甲"}]}`, false},
		{"五项", `{"question":"选","options":[{"label":"甲"},{"label":"乙"},{"label":"丙"},{"label":"丁"},{"label":"戊"}]}`, false},
		{"问题为空", `{"question":"","options":[{"label":"甲"},{"label":"乙"}]}`, false},
		{"问题超长", `{"question":"` + strings.Repeat("问", 301) + `","options":[{"label":"甲"},{"label":"乙"}]}`, false},
		{"选项为空", `{"question":"选","options":[{"label":""},{"label":"乙"}]}`, false},
		{"选项超长", `{"question":"选","options":[{"label":"` + strings.Repeat("甲", 41) + `"},{"label":"乙"}]}`, false},
		{"说明超长", `{"question":"选","options":[{"label":"甲","description":"` + strings.Repeat("释", 201) + `"},{"label":"乙"}]}`, false},
		{"理由超长", `{"question":"选","options":[{"label":"甲"},{"label":"乙"}],"reason":"` + strings.Repeat("因", 301) + `"}`, false},
		{"负数下标", `{"question":"选","options":[{"label":"甲"},{"label":"乙"}],"recommended":-1}`, false},
		{"下标超过选项长度", `{"question":"选","options":[{"label":"甲"},{"label":"乙"}],"recommended":2}`, false},
		{"下标超过模式上限", `{"question":"选","options":[{"label":"甲"},{"label":"乙"},{"label":"丙"},{"label":"丁"}],"recommended":4}`, false},
		{"根对象额外键", `{"question":"选","options":[{"label":"甲"},{"label":"乙"}],"answer":"甲"}`, false},
		{"选项额外键", `{"question":"选","options":[{"label":"甲","value":1},{"label":"乙"}]}`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result, err := registry.Invoke(t.Context(), caller, "ask_user", json.RawMessage(tc.input))
			if tc.valid {
				if err != nil || string(result.Output) != `{"awaiting_answer":true}` || !result.Untrusted {
					t.Fatalf("提问结果 %+v，错误 %v", result, err)
				}
				return
			}
			var toolErr *tool.Error
			if !errors.As(err, &toolErr) || toolErr.Code != tool.CodeInvalidInput {
				t.Fatalf("期望 invalid_input，得到 %v", err)
			}
		})
	}
}
