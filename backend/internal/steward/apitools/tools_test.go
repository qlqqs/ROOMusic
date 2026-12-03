package apitools

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
	identitytools "github.com/qlqq/roomusic/backend/internal/identity/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func apiRegistry(t *testing.T, mux *http.ServeMux) *tool.Registry {
	t.Helper()
	return apiRegistryWithLogger(t, mux, nil)
}

func apiRegistryWithLogger(t *testing.T, mux *http.ServeMux, logger *slog.Logger) *tool.Registry {
	t.Helper()
	registry := tool.NewRegistry()
	for _, definition := range Definitions(mux, logger, nil, nil) {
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
		{"查看各能力的外部来源先后", "api_list_source_orders", "自动整理设置"},
		{"Last.fm", "api_get_lastfm_key", "听歌同步"},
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

func TestStewardAPISourceOrderRoutes(t *testing.T) {
	const path = "/api/v1/admin/curation/source-order"
	const item = `{"capability":"lyrics","version":2,"sources":[{"id":"plugin:lyrics-demo","name":"示例歌词源","locked":false},{"id":"lrclib","name":"LRCLIB","locked":false}]}`
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"items":[`+item+`]}`)
	})
	mux.HandleFunc("PUT "+path+"/{capability}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Version int
			Sources []string
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.PathValue("capability") != "lyrics" ||
			body.Version != 1 || !reflect.DeepEqual(body.Sources, []string{"plugin:lyrics-demo", "lrclib"}) {
			t.Errorf("设置来源先后的路径参数或正文有误：%s %+v，错误 %v", r.URL.Path, body, err)
		}
		fmt.Fprint(w, item)
	})
	registry := apiRegistry(t, mux)
	caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
	requireOutput := func(got json.RawMessage, expected string, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var actual, want any
		if err := json.Unmarshal(got, &actual); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(expected), &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(actual, want) {
			t.Fatalf("管家响应 %s，期望 %s", got, expected)
		}
	}
	read, err := registry.Invoke(t.Context(), caller, "api_list_source_orders", json.RawMessage(`{}`))
	requireOutput(read.Output, `{"items":[`+item+`]}`, err)
	caller.SharedExecution = true
	write, err := registry.Invoke(t.Context(), caller, "api_set_source_order", json.RawMessage(`{"capability":"lyrics","version":1,"sources":["plugin:lyrics-demo","lrclib"]}`))
	requireOutput(write.Output, item, err)
}

func TestStewardAPIDeclaredRedaction(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/admin/curation/corrections", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"items":[{"token":"workflow-token","key":"ordinary-key","fields":[{"field":"lyrics","value":"synthetic-lyrics"},{"field":"title","value":"retained-title","directory_key":"synthetic-directory","sources":["synthetic-source"],"review_basis":[{"source":{"directory_id":"synthetic-directory","quote":"判断依据"}}]}]}]}`)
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
	if !ok || !reflect.DeepEqual(title["review_basis"], []any{map[string]any{"source": map[string]any{"directory_id": "[redacted]", "quote": "判断依据"}}}) || title["value"] != "retained-title" || title["directory_key"] != "[redacted]" || !reflect.DeepEqual(title["sources"], []any{"synthetic-source"}) {
		t.Fatalf("字段打码结果 %s", result.Output)
	}
}

func TestStewardAPISetLastFMKeyKeepsCredentialsPrivate(t *testing.T) {
	const name = "api_set_lastfm_key"
	values := map[string]string{"api_key": "synthetic-lastfm-key-A123", "shared_secret": "synthetic-lastfm-secret-B456"}
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /api/v1/admin/scrobbling/lastfm-key", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !maps.Equal(body, values) {
			t.Error("已确认的两个凭据未完整传给 HTTP 处理器")
		}
		fmt.Fprint(w, `{"source":"custom","api_key_last_four":"A123","shared_secret_last_four":"B456"}`)
	})
	var logs bytes.Buffer
	registry := apiRegistryWithLogger(t, mux, slog.New(slog.NewJSONHandler(&logs, nil)))
	caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
	for field, value := range values {
		input := json.RawMessage(fmt.Sprintf(`{%q:%q}`, field, value))
		_, err := registry.PreviewCall(t.Context(), caller, name, input)
		var failure *tool.Error
		if !errors.As(err, &failure) || failure.Code != tool.CodeInvalidInput || !strings.Contains(failure.Message, field) {
			t.Errorf("模型输入中的 %s 应在生成预览前被拒绝", field)
		}
	}
	caller.SharedExecution = true
	caller.UserValues = values
	result, err := registry.Invoke(t.Context(), caller, name, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var output map[string]string
	want := map[string]string{"source": "custom", "api_key_last_four": "[redacted]", "shared_secret_last_four": "[redacted]"}
	if err := json.Unmarshal(result.Output, &output); err != nil || !maps.Equal(output, want) {
		t.Error("设置工具结果未保留来源或未脱敏两个凭据的后四位")
	}
	var event struct{ Event, Tool string }
	if err := json.Unmarshal(logs.Bytes(), &event); err != nil || event.Event != "steward.api.finished" || event.Tool != name {
		t.Fatal("未捕获到设置工具的调用日志")
	}
	for field, value := range values {
		if strings.Contains(logs.String(), value) || strings.Contains(logs.String(), value[len(value)-4:]) {
			t.Errorf("调用日志包含 %s 的值或后四位", field)
		}
	}
}

func TestStewardArtistAliasTools(t *testing.T) {
	const artistID = "10000000-0000-4000-8000-000000000001"
	const aliasID = "10000000-0000-4000-8000-000000000002"
	const idempotencyKey = "10000000-0000-4000-8000-000000000003"
	for _, tc := range []struct {
		name, route, alias, input string
		body                      map[string]any
	}{
		{"api_add_artist_alias", "POST /api/v1/artists/{id}/aliases", "", `{"id":"` + artistID + `","expected_revision":1,"name":"合成别名"}`, map[string]any{"expected_revision": float64(1), "name": "合成别名"}},
		{"api_remove_artist_alias", "DELETE /api/v1/artists/{id}/aliases/{alias_id}", aliasID, `{"id":"` + artistID + `","alias_id":"` + aliasID + `","expected_revision":2}`, map[string]any{"expected_revision": float64(2)}},
		{"api_rename_artist", "PATCH /api/v1/artists/{id}/name", "", `{"id":"` + artistID + `","expected_revision":3,"mode":"set","name":"合成别名"}`, map[string]any{"expected_revision": float64(3), "mode": "set", "name": "合成别名"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			called := false
			mux.HandleFunc(tc.route, func(w http.ResponseWriter, r *http.Request) {
				called = true
				if r.PathValue("id") != artistID || r.PathValue("alias_id") != tc.alias || r.Header.Get("Idempotency-Key") != idempotencyKey {
					t.Errorf("接口路径参数或幂等键错误：%s", r.URL.Path)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !reflect.DeepEqual(body, tc.body) {
					t.Errorf("接口正文 = %+v，期望 %+v，错误 %v", body, tc.body, err)
				}
				fmt.Fprint(w, `{"ok":true}`)
			})
			registry := apiRegistry(t, mux)
			caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat, IdempotencyKey: idempotencyKey}
			query := json.RawMessage(fmt.Sprintf(`{"query":%q}`, tc.name))
			listed, err := registry.Invoke(t.Context(), caller, "find_api", query)
			if err != nil {
				t.Fatal(err)
			}
			var result struct{ Items []Endpoint }
			if err := json.Unmarshal(listed.Output, &result); err != nil || len(result.Items) != 1 || result.Items[0].Tool != tc.name || !result.Items[0].Write || !result.Items[0].Revertible {
				t.Fatalf("管家工具应登记为可撤销写操作：%s，错误 %v", listed.Output, err)
			}
			caller.SharedExecution = true
			if _, err := registry.Invoke(t.Context(), caller, tc.name, json.RawMessage(tc.input)); err != nil || !called {
				t.Fatalf("已确认的管家工具应调用对应接口，错误 %v", err)
			}
		})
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
