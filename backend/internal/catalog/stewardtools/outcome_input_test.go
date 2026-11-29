package stewardtools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	governancetools "github.com/qlqq/roomusic/backend/internal/catalog/governance/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestStewardToolOutcomeInputRejectsModelValues(t *testing.T) {
	const id = "a0000000-0000-4000-8000-000000000001"
	definitions := append(governancetools.StewardTools(nil, nil), apitools.Definitions(nil, nil, nil, nil)...)
	caller := tool.Caller{User: identity.User{ID: id, Role: "admin"}, Source: tool.SourceChat}
	for _, tc := range []struct {
		name, kind string
		input      map[string]any
	}{
		{
			name: "review_release_issue", kind: "keep",
			input: map[string]any{"release_id": id, "expected_revision": 1, "action": "review", "issue": "uncertain:title", "basis_token": "synthetic"},
		},
		{
			name: "correct_release", kind: "adopt",
			input: map[string]any{"release_id": id, "expected_revision": 1, "changes": map[string]any{"title": map[string]string{"mode": "set", "value": "合成标题"}}},
		},
		{
			name: "api_adopt_musicbrainz_name", kind: "adopt",
			input: map[string]any{"id": id, "target_id": id, "field": "title", "basis_operation_id": id, "expected_revision": 1},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := tool.NewRegistry()
			previewCalls := 0
			for _, definition := range definitions {
				if definition.Name == tc.name {
					definition.Preview = func(context.Context, tool.Caller, json.RawMessage) (tool.Preview, error) {
						previewCalls++
						return tool.Preview{}, nil
					}
					if err := registry.Register(definition); err != nil {
						t.Fatal(err)
					}
				}
			}
			preview := func(t *testing.T) error {
				t.Helper()
				raw, err := json.Marshal(tc.input)
				if err != nil {
					t.Fatal(err)
				}
				_, err = registry.PreviewCall(t.Context(), caller, tc.name, raw)
				return err
			}
			if err := preview(t); err != nil || previewCalls != 1 {
				t.Fatalf("合法业务参数应通过输入校验，预览调用 %d 次，错误 %v", previewCalls, err)
			}
			assertRejected := func(t *testing.T, outcome map[string]string) {
				t.Helper()
				tc.input["outcome"] = outcome
				before := previewCalls
				var invalid *tool.Error
				if err := preview(t); !errors.As(err, &invalid) || invalid.Code != tool.CodeInvalidInput || previewCalls != before {
					t.Fatalf("改法 %v 应在调用预览前被拒绝，错误 %v，预览调用由 %d 次变为 %d 次", outcome, err, before, previewCalls)
				}
			}
			if tc.name != "api_adopt_musicbrainz_name" {
				tc.input["outcome"] = map[string]string{"kind": tc.kind}
				if err := preview(t); err != nil {
					t.Fatalf("改法选择 %q 应通过输入校验：%v", tc.kind, err)
				}
				tc.input["outcome"] = map[string]string{"kind": "step", "step": strings.Repeat("核", 80)}
				if err := preview(t); err != nil {
					t.Fatalf("80 字步骤应通过输入校验：%v", err)
				}
			}
			for _, field := range []string{"field", "current", "next", "other"} {
				t.Run(field, func(t *testing.T) {
					assertRejected(t, map[string]string{"kind": tc.kind, field: "模型提供的假值"})
				})
			}
			t.Run("step_over_80", func(t *testing.T) {
				assertRejected(t, map[string]string{"kind": "step", "step": strings.Repeat("核", 81)})
			})
		})
	}
}
