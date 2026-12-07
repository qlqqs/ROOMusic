package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	diagnostictools "github.com/qlqq/roomusic/backend/internal/platform/diagnostics/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
	"github.com/qlqq/roomusic/backend/internal/steward/reports"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestDiagnosisToolUsesReadScope(t *testing.T) {
	definitions := apitools.Definitions(http.NewServeMux(), nil, nil, nil)
	definitions = append(definitions, (&reports.Service{}).Tools()...)
	definitions = append(definitions, diagnostictools.StewardTools(&diagnostics.Service{DataDirectory: t.TempDir()})...)
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"list_api_routes", true},
		{"api_get", true},
		{"list_files", true},
		{"read_file", true},
		{"search_files", true},
		{"file_issue_report", true},
		{"call_api", false},
		{"api_request", false},
		{"api_set_source_order", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := slices.IndexFunc(definitions, func(d tool.Definition) bool { return d.Name == tc.name })
			if i < 0 {
				t.Fatal("工具未登记")
			}
			if got := diagnosisTool(definitions[i]); got != tc.want {
				t.Errorf("后台调查是否包含 %s = %t，期望 %t", tc.name, got, tc.want)
			}
		})
	}
	for _, d := range definitions {
		if d.Scope == tool.ScopeShared && diagnosisTool(d) {
			t.Errorf("后台调查包含共享写入工具 %s", d.Name)
		}
	}
	for _, tc := range []struct {
		scope tool.Scope
		want  bool
	}{
		{tool.ScopeRead, true},
		{tool.ScopePersonal, false},
		{tool.ScopeShared, false},
	} {
		definition := tool.Definition{Name: "synthetic_tool", Scope: tc.scope}
		if got := diagnosisTool(definition); got != tc.want {
			t.Errorf("合成工具 %s 范围的纳入结果为 %t，期望 %t", tc.scope, got, tc.want)
		}
	}
}

func TestStewardAccessToolsRequireAdmin(t *testing.T) {
	registry := tool.NewRegistry()
	definitions := apitools.Definitions(http.NewServeMux(), nil, nil, nil)
	definitions = append(definitions, diagnostictools.StewardTools(&diagnostics.Service{DataDirectory: t.TempDir()})...)
	for _, name := range []string{"list_api_routes", "api_get", "api_request", "list_files", "read_file", "search_files"} {
		i := slices.IndexFunc(definitions, func(d tool.Definition) bool { return d.Name == name })
		if i < 0 {
			t.Fatalf("工具 %q 未登记", name)
		}
		definition := definitions[i]
		if definition.MinRole != tool.RoleAdmin {
			t.Errorf("%s 的最小角色为 %q，期望 admin", name, definition.MinRole)
		}
		if err := registry.Register(definition); err != nil {
			t.Fatal(err)
		}
	}
	member := tool.Caller{User: identity.User{Role: "user"}, Source: tool.SourceChat}
	admin := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
	if visible := registry.ListContext(t.Context(), member); len(visible) != 0 {
		t.Errorf("成员可以看到工具 %+v", visible)
	}
	visible := registry.ListContext(t.Context(), admin)
	if len(visible) != 6 {
		t.Fatalf("管理员看到 %d 个工具，期望 6 个", len(visible))
	}
	for _, d := range visible {
		_, err := registry.Invoke(t.Context(), member, d.Name, json.RawMessage(`{}`))
		var failure *tool.Error
		if !errors.As(err, &failure) || failure.Code != tool.CodePermissionDenied {
			t.Errorf("成员调用 %s 得到 %v，期望 permission_denied", d.Name, err)
		}
	}
}
