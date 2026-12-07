package apitools

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestGenericAPIGet(t *testing.T) {
	const path = "/api/v1/admin/synthetic"
	const callerID = "synthetic-admin"
	guard := identity.NewGuardWithSameHost(nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
		user, ok := guard.RequireAdmin(w, r)
		if !ok {
			return
		}
		if user.ID != callerID || r.URL.Query().Get("fixed") != "yes" || !slices.Equal(r.URL.Query()["label"], []string{"甲", "乙"}) {
			t.Errorf("GET 身份或查询参数有误，用户 %q，查询 %q", user.ID, r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"name":"合成记录","password":"synthetic-password","items":[{"api_key":"synthetic-key","size":8}]}`)
	})
	mux.HandleFunc("GET "+path+"/file", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusPartialContent)
		fmt.Fprint(w, "synthetic\x00bytes")
	})
	mux.HandleFunc("GET "+path+"/text", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, `{"value":"plain text"}`)
	})
	registry := apiRegistry(t, mux)
	caller := tool.Caller{User: identity.User{ID: callerID, Role: "admin"}, Source: tool.SourceChat}
	for _, tc := range []struct{ name, input, want string }{
		{"JSON", `{"path":"` + path + `?fixed=yes&label=旧值","query":{"label":["甲","乙"]}}`,
			`{"name":"合成记录","password":"[redacted]","items":[{"api_key":"[redacted]","size":8}]}`},
		{"非 JSON", `{"path":"` + path + `/file"}`, `{"status":206,"content_type":"application/octet-stream","length":15}`},
		{"形似 JSON 的纯文本", `{"path":"` + path + `/text"}`, `{"status":200,"content_type":"text/plain; charset=utf-8","length":22}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := registry.Invoke(t.Context(), caller, "api_get", json.RawMessage(tc.input))
			if err != nil {
				t.Fatal(err)
			}
			assertGenericAPIJSON(t, result.Output, tc.want)
			if !result.Untrusted {
				t.Error("接口结果缺少不可信来源标记")
			}
		})
	}
}

func TestGenericAPIRejectsProtectedRoutes(t *testing.T) {
	for _, tc := range []struct{ method, pattern, path, message string }{
		{"GET", "/api/v1/me/subsonic/api-keys/{id}/secret", "/api/v1/me/subsonic/api-keys/fixture/secret", "明文客户端凭据"},
		{"POST", "/api/v1/me/steward/conversations/{id}/plans/{plan_id}/decision", "/api/v1/me/steward/conversations/fixture/plans/plan/decision", "方案取舍"},
		{"POST", "/api/v1/me/steward/tokens", "/api/v1/me/steward/tokens", "明文访问令牌"},
		{"POST", "/api/v1/auth/password", "/api/v1/auth/password", "修改本人密码"},
		{"GET", "/api/v1/admin/curation/source-order", "/api/v1/admin/curation/source-order", "api_list_source_orders"},
		{"PUT", "/api/v1/admin/curation/source-order/{capability}", "/api/v1/admin/curation/source-order/lyrics", "api_set_source_order"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc(tc.method+" "+tc.pattern, func(http.ResponseWriter, *http.Request) {
				t.Error("拒绝的调用进入了路由处理器")
			})
			registry := apiRegistry(t, mux)
			caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
			input := json.RawMessage(fmt.Sprintf(`{"path":%q}`, tc.path))
			name := "api_get"
			if tc.method != http.MethodGet {
				name = "api_request"
				input = json.RawMessage(fmt.Sprintf(`{"method":%q,"path":%q}`, tc.method, tc.path))
				_, err := registry.PreviewCall(t.Context(), caller, name, input)
				assertGenericAPIError(t, err, tool.CodePermissionDenied, tc.message)
				caller.SharedExecution = true
			}
			_, err := registry.Invoke(t.Context(), caller, name, input)
			assertGenericAPIError(t, err, tool.CodePermissionDenied, tc.message)
		})
	}
}

func TestGenericAPIRejectsCredentialsInRequestBody(t *testing.T) {
	const path = "/api/v1/admin/synthetic"
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+path, func(http.ResponseWriter, *http.Request) {
		t.Error("含凭据的请求进入了路由处理器")
	})
	registry := apiRegistry(t, mux)
	caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
	for _, tc := range []struct{ name, body string }{
		{"顶层值", `{"password":"synthetic"}`},
		{"嵌套对象", `{"settings":{"clientSecret":"synthetic"}}`},
		{"嵌套数组", `{"settings":[[{"access_token":"synthetic"}]]}`},
		{"凭据容器", `{"authorization":["synthetic"]}`},
		{"重复键", `{"api_key":"synthetic","api_key":""}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := json.RawMessage(fmt.Sprintf(`{"method":"POST","path":%q,"body":%s}`, path, tc.body))
			_, err := registry.PreviewCall(t.Context(), caller, "api_request", input)
			assertGenericAPIError(t, err, tool.CodeInvalidInput, "凭据")
			confirmed := caller
			confirmed.SharedExecution = true
			_, err = registry.Invoke(t.Context(), confirmed, "api_request", input)
			assertGenericAPIError(t, err, tool.CodeInvalidInput, "凭据")
		})
	}
}

func TestListAPIRoutesFiltersAndPaginates(t *testing.T) {
	registry := apiRegistry(t, http.NewServeMux())
	caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
	for _, tc := range []struct {
		name, input, method, pattern, toolName string
		page, total                            int
	}{
		{"第一页", `{"query":"CURATION SOURCE-ORDER","page":1,"page_size":1}`, "GET", "/api/v1/admin/curation/source-order", "api_list_source_orders", 1, 2},
		{"第二页", `{"query":"CURATION SOURCE-ORDER","page":2,"page_size":1}`, "PUT", "/api/v1/admin/curation/source-order/{capability}", "api_set_source_order", 2, 2},
		{"页码超出", `{"query":"CURATION SOURCE-ORDER","page":3,"page_size":1}`, "", "", "", 3, 2},
		{"按方法过滤", `{"query":"CURATION SOURCE-ORDER","method":"put","page_size":1}`, "PUT", "/api/v1/admin/curation/source-order/{capability}", "api_set_source_order", 1, 1},
		{"所有词均须匹配", `{"query":"CURATION SOURCE-ORDER synthetic-absent","page_size":1}`, "", "", "", 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := registry.Invoke(t.Context(), caller, "list_api_routes", json.RawMessage(tc.input))
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Items    []Route
				Page     int
				PageSize int `json:"page_size"`
				Total    int
			}
			if err := json.Unmarshal(result.Output, &got); err != nil {
				t.Fatal(err)
			}
			if got.Page != tc.page || got.PageSize != 1 || got.Total != tc.total {
				t.Errorf("分页结果为 %s", result.Output)
			}
			if tc.pattern == "" {
				if got.Items == nil || len(got.Items) != 0 {
					t.Errorf("期望空数组，得到 %s", result.Output)
				}
				return
			}
			if len(got.Items) != 1 || got.Items[0].Method != tc.method || got.Items[0].Pattern != tc.pattern ||
				got.Items[0].Tool != tc.toolName || got.Items[0].Handler == "" {
				t.Errorf("路由条目不符，得到 %s", result.Output)
			}
		})
	}
}

func assertGenericAPIJSON(t *testing.T, got json.RawMessage, want string) {
	t.Helper()
	var actual, expected any
	if err := json.Unmarshal(got, &actual); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Errorf("响应为 %s，期望 %s", got, want)
	}
}

func assertGenericAPIError(t *testing.T, err error, code tool.ErrorCode, message string) {
	t.Helper()
	var failure *tool.Error
	if !errors.As(err, &failure) || failure.Code != code || !strings.Contains(failure.Message, message) {
		t.Errorf("错误为 %v，期望 %s 且消息包含 %q", err, code, message)
	}
}
