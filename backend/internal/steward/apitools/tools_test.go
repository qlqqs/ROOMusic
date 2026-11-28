package apitools

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
	identitytools "github.com/qlqq/roomusic/backend/internal/identity/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func apiRegistry(t *testing.T, mux *http.ServeMux) *tool.Registry {
	t.Helper()
	registry := tool.NewRegistry()
	for _, definition := range Definitions(mux, nil) {
		if err := registry.Register(definition); err != nil {
			t.Fatal(err)
		}
	}
	return registry
}

func TestStewardAPIFindByKeyword(t *testing.T) {
	registry := apiRegistry(t, http.NewServeMux())
	caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
	for _, tc := range []struct{ query, name, page string }{
		{"冲突", "api_list_conflicts", "外部匹配"},
		{"认领", "api_list_release_claims", "待认领"},
		{"重复艺人", "api_list_artist_candidates", "重复艺人"},
		{"放宽匹配", "api_list_relaxed_matches", "外部匹配"},
		{"模型修正", "api_list_corrections", "外部匹配"},
		{"自动整理设置", "api_get_curation_settings", "自动整理设置"},
		{"数据源密钥", "api_set_source_key", "自动整理设置"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			input, err := json.Marshal(map[string]string{"query": tc.query})
			if err != nil {
				t.Fatal(err)
			}
			result, err := registry.Invoke(t.Context(), caller, "find_api", input)
			if err != nil {
				t.Fatal(err)
			}
			var output struct {
				Items []Endpoint `json:"items"`
			}
			if err := json.Unmarshal(result.Output, &output); err != nil {
				t.Fatal(err)
			}
			if len(output.Items) > 20 {
				t.Errorf("搜索结果超过 20 项，得到 %d 项", len(output.Items))
			}
			for _, item := range output.Items {
				if item.Tool != tc.name {
					continue
				}
				if item.Summary == "" || item.Page != tc.page || !json.Valid(item.Input) {
					t.Fatalf("搜索条目不完整 %+v", item)
				}
				if tc.name == "api_set_source_key" {
					if !item.Write || !item.Sensitive || item.Revertible || len(item.UserFields) != 1 || item.UserFields[0].Name != "key" || !item.UserFields[0].Secret {
						t.Errorf("搜索条目缺少敏感写入属性 %+v", item)
					}
				} else if item.Write || item.Sensitive || item.Revertible {
					t.Errorf("只读搜索条目属性不符 %+v", item)
				}
				return
			}
			t.Fatalf("关键词未找到 %s，结果 %s", tc.name, result.Output)
		})
	}
}

func TestStewardAPIDeclaredRedaction(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/admin/curation/corrections", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"items":[{"token":"workflow-token","key":"ordinary-key","fields":[{"field":"lyrics","value":"synthetic-lyrics"},{"field":"title","value":"retained-title","directory_key":"synthetic-directory","sources":["synthetic-source"]}]}]}`)
	})
	result, err := apiRegistry(t, mux).Invoke(t.Context(), tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}, "api_list_corrections", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var output struct {
		Items []struct {
			Token  string `json:"token"`
			Key    string `json:"key"`
			Fields []any  `json:"fields"`
		} `json:"items"`
	}
	if err := json.Unmarshal(result.Output, &output); err != nil {
		t.Fatal(err)
	}
	if len(output.Items) != 1 {
		t.Fatalf("结果 %s", result.Output)
	}
	item := output.Items[0]
	if item.Token != "workflow-token" || item.Key != "ordinary-key" || len(item.Fields) != 2 || item.Fields[0] != "[redacted]" {
		t.Fatalf("打码结果 %s", result.Output)
	}
	title, ok := item.Fields[1].(map[string]any)
	if !ok || title["value"] != "retained-title" || title["directory_key"] != "[redacted]" || title["sources"] != "[redacted]" {
		t.Fatalf("字段打码结果 %s", result.Output)
	}
}

func TestStewardAPIRegistryRejectsExcludedAndMemberCalls(t *testing.T) {
	mux := http.NewServeMux()
	reached := false
	for _, pattern := range []string{"GET /api/v1/admin/curation/settings", "GET /api/v1/tracks/{id}/audio", "POST /api/v1/admin/plugins/preview"} {
		mux.HandleFunc(pattern, func(http.ResponseWriter, *http.Request) { reached = true })
	}
	registry := apiRegistry(t, mux)
	for _, tc := range []struct {
		name, role string
		want       tool.ErrorCode
	}{
		{"find_api", "user", tool.CodePermissionDenied},
		{"call_api", "user", tool.CodePermissionDenied},
		{"api_get_curation_settings", "user", tool.CodePermissionDenied},
		{"api_get_track_audio", "admin", tool.CodeNotFound},
		{"api_preview_plugin", "admin", tool.CodeNotFound},
	} {
		t.Run(tc.role+"/"+tc.name, func(t *testing.T) {
			_, err := registry.Invoke(t.Context(), tool.Caller{User: identity.User{Role: tc.role}, Source: tool.SourceChat}, tc.name, json.RawMessage(`{}`))
			var failure *tool.Error
			if !errors.As(err, &failure) || failure.Code != tc.want {
				t.Errorf("错误 %v，预期 %s", err, tc.want)
			}
		})
	}
	if reached {
		t.Error("被拒绝的调用进入了 HTTP 路由")
	}
}

func TestStewardAPIMemberSelfOperationMatchesDedicatedTool(t *testing.T) {
	mux := http.NewServeMux()
	for _, pattern := range []string{"PATCH /api/v1/users/{id}", "POST /api/v1/users/{id}/sessions/revoke"} {
		mux.HandleFunc(pattern, func(http.ResponseWriter, *http.Request) {
			t.Error("对自己的成员操作进入 HTTP 路由")
		})
	}
	registry := apiRegistry(t, mux)
	for _, definition := range identitytools.StewardTools(nil, nil) {
		if err := registry.Register(definition); err != nil {
			t.Fatal(err)
		}
	}
	const id = "10000000-0000-4000-8000-000000000001"
	caller := tool.Caller{User: identity.User{ID: id, Role: "admin"}, Source: tool.SourceChat, SharedExecution: true}
	requireDenial := func(err error) string {
		t.Helper()
		var failure *tool.Error
		if !errors.As(err, &failure) || failure.Code != "self_target_not_allowed" || !strings.Contains(failure.Message, "自己") {
			t.Fatalf("对自己操作返回 %v", err)
		}
		return failure.Message
	}
	for _, tc := range []struct{ api, dedicated, extra string }{
		{"api_update_user", "set_member_disabled", `,"disabled":true`},
		{"api_revoke_user_sessions", "revoke_member_sessions", ""},
	} {
		t.Run(tc.api, func(t *testing.T) {
			genericInput := json.RawMessage(`{"id":"` + id + `"` + tc.extra + `}`)
			dedicatedInput := json.RawMessage(`{"member_id":"` + id + `"` + tc.extra + `}`)
			_, direct := registry.Invoke(t.Context(), caller, tc.dedicated, dedicatedInput)
			_, fromAPI := registry.Invoke(t.Context(), caller, tc.api, genericInput)
			_, preview := registry.PreviewCall(t.Context(), caller, tc.api, genericInput)
			if want, got, gotPreview := requireDenial(direct), requireDenial(fromAPI), requireDenial(preview); want != got || want != gotPreview {
				t.Error("接口的预览或执行说明与专用工具不同")
			}
		})
	}
}
