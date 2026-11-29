package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
)

func TestRegistryOutcomeValidation(t *testing.T) {
	r := NewRegistry()
	d := testDefinition("synthetic_write")
	d.Scope = ScopeShared
	d.Input = json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"basis":{"type":"object","properties":{"source":{"type":"string"},"note":{"type":"string"}}}}}`)
	d.Preview = func(context.Context, Caller, json.RawMessage) (Preview, error) {
		return Preview{}, nil
	}
	registerTest(t, r, d)
	caller := Caller{User: identity.User{Role: "admin"}, SharedExecution: true}
	listed := r.List(caller)
	if len(listed) != 1 {
		t.Fatalf("可用工具数 = %d，预期 1", len(listed))
	}

	check := func(t *testing.T, outcome string, valid bool) {
		t.Helper()
		input := json.RawMessage(`{}`)
		if outcome != "" {
			input = json.RawMessage(`{"outcome":` + outcome + `}`)
		}
		if err := ValidateInput(listed[0].Input, input); (err == nil) != valid {
			t.Errorf("公布的输入 Schema 校验结果为 %v，预期通过 = %v", err, valid)
		}
		_, previewErr := r.PreviewCall(t.Context(), caller, d.Name, input)
		_, invokeErr := r.Invoke(t.Context(), caller, d.Name, input)
		for _, entry := range []struct {
			name string
			err  error
		}{{"预览", previewErr}, {"执行", invokeErr}} {
			if valid {
				if entry.err != nil {
					t.Errorf("%s合法改法失败：%v", entry.name, entry.err)
				}
				continue
			}
			var failure *Error
			if !errors.As(entry.err, &failure) || failure.Code != CodeInvalidInput {
				t.Errorf("%s应返回 validation_failed，得到 %v", entry.name, entry.err)
			}
		}
	}

	for _, tc := range []struct {
		name, outcome string
		valid         bool
	}{
		{"omitted", "", true},
		{"keep", `{"kind":"keep","field":"艺人","current":"纸屿","other":"紙嶼","source":"MusicBrainz"}`, true},
		{"adopt", `{"kind":"adopt","field":"标题","current":"","next":"外部标题","source":"MusicBrainz"}`, true},
		{"set", `{"kind":"set","field":"备注","current":"旧值","next":""}`, true},
		{"step", `{"kind":"step","field":"封面","step":"上传封面","then":"重新核对"}`, true},
		{"keep_missing_current", `{"kind":"keep","other":"对照"}`, false},
		{"adopt_missing_current", `{"kind":"adopt","next":"外部值"}`, false},
		{"adopt_missing_next", `{"kind":"adopt","current":"原值"}`, false},
		{"set_missing_current", `{"kind":"set","next":"新值"}`, false},
		{"set_missing_next", `{"kind":"set","current":"原值"}`, false},
		{"step_missing_step", `{"kind":"step","then":"重新核对"}`, false},
		{"step_empty", `{"kind":"step","step":""}`, false},
		{"missing_kind", `{"current":"原值"}`, false},
		{"unknown_kind", `{"kind":"unknown","current":"原值"}`, false},
		{"keep_disallows_next", `{"kind":"keep","current":"原值","next":"新值"}`, false},
		{"adopt_disallows_other", `{"kind":"adopt","current":"原值","next":"外部值","other":"其他值"}`, false},
		{"set_disallows_source", `{"kind":"set","current":"原值","next":"新值","source":"MusicBrainz"}`, false},
		{"step_disallows_current", `{"kind":"step","step":"上传封面","current":"原值"}`, false},
		{"unknown_field", `{"kind":"keep","current":"原值","extra":"文字"}`, false},
		{"explicit_null", `null`, false},
		{"null_current", `{"kind":"keep","current":null}`, false},
		{"null_optional", `{"kind":"keep","current":"","field":null}`, false},
		{"wrong_field_type", `{"kind":"set","current":"原值","next":23}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) { check(t, tc.outcome, tc.valid) })
	}

	for _, tc := range []struct {
		field, outcome string
		max            int
	}{
		{"field", `{"kind":"keep","current":"原值","field":%q}`, 20},
		{"current", `{"kind":"keep","current":%q}`, 300},
		{"next", `{"kind":"adopt","current":"原值","next":%q}`, 300},
		{"other", `{"kind":"keep","current":"原值","other":%q}`, 300},
		{"source", `{"kind":"adopt","current":"原值","next":"外部值","source":%q}`, 40},
		{"step", `{"kind":"step","step":%q}`, 80},
		{"then", `{"kind":"step","step":"上传封面","then":%q}`, 80},
	} {
		t.Run(tc.field+"_length", func(t *testing.T) {
			t.Run("at_limit", func(t *testing.T) {
				check(t, fmt.Sprintf(tc.outcome, strings.Repeat("界", tc.max)), true)
			})
			t.Run("over_limit", func(t *testing.T) {
				check(t, fmt.Sprintf(tc.outcome, strings.Repeat("界", tc.max+1)), false)
			})
		})
	}
}
