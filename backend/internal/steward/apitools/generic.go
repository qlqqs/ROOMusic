package apitools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

type genericAPI struct {
	mux    *http.ServeMux
	logger *slog.Logger
}

func genericDefinitions(mux *http.ServeMux, logger *slog.Logger) []tool.Definition {
	api := genericAPI{mux: mux, logger: logger}
	return []tool.Definition{
		{Name: "list_api_routes", ExcludeFromMCP: true, Label: "查找接口路由", LabelEn: "Find API routes", MinRole: tool.RoleAdmin, Scope: tool.ScopeRead, ReadOnly: true, Untrusted: true,
			Description: "按 query 中的关键词及 method 查找主路由，按页返回。有 tool 的路由通过 find_api 查找并由 call_api 调用。handler 可用于查找处理函数；exclusion 说明禁止调用的原因。",
			Input:       json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{"query":{"type":"string"},"method":{"type":"string"},"page":{"type":"integer","minimum":1},"page_size":{"type":"integer","minimum":1,"maximum":%d}},"additionalProperties":false}`, maxRoutePageSize)),
			Output:      json.RawMessage(`{"type":"object"}`), Handler: listRoutes},
		{Name: "api_get", ExcludeFromMCP: true, Label: "读取接口", LabelEn: "Read an API endpoint", MinRole: tool.RoleAdmin, Scope: tool.ScopeRead, ReadOnly: true, Untrusted: true,
			Description: "以当前账号读取没有目录工具的实例接口。path 可含查询串；query 对象可另给查询参数，数组表示重复参数。JSON 返回屏蔽凭据后的内容，其他格式只返回元数据。",
			Input:       json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","minLength":1},"query":{"type":"object"}},"required":["path"],"additionalProperties":false}`),
			Output:      json.RawMessage(`{}`), Handler: api.handler("api_get")},
		{Name: "api_request", ExcludeFromMCP: true, Label: "提交接口请求", LabelEn: "Submit an API request", MinRole: tool.RoleAdmin, Scope: tool.ScopeShared, Sensitive: true, Untrusted: true,
			Description: "经用户确认后以确认者身份执行写入。path 为实例内路径，可含查询串；body 可传 JSON，凭据须由用户在目录工具的确认卡片填写。此操作不可撤销。",
			Input:       json.RawMessage(`{"type":"object","properties":{"method":{"type":"string","enum":["POST","PUT","PATCH","DELETE"]},"path":{"type":"string","minLength":1},"body":{}},"required":["method","path"],"additionalProperties":false}`),
			Output:      json.RawMessage(`{"type":"object"}`), Preview: api.preview, Handler: api.handler("api_request")},
	}
}

type routeInput struct {
	Method string
	Path   string
	Query  map[string]json.RawMessage
	Body   json.RawMessage
}

// preview 和执行各自匹配主路由，确认的路径与实际执行的路径使用同一种解析。
func (api genericAPI) resolve(ctx context.Context, c tool.Caller, raw json.RawMessage, read bool) (*http.Request, string, error) {
	var in routeInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, "", err
	}
	if read {
		in.Method = http.MethodGet
	}
	if !strings.HasPrefix(in.Path, "/") || strings.HasPrefix(in.Path, "//") || strings.Contains(in.Path, "#") {
		return nil, "", &tool.Error{Code: tool.CodeInvalidInput, Message: "path 必须是实例内的绝对路径"}
	}
	target, err := url.ParseRequestURI(in.Path)
	if err != nil {
		return nil, "", &tool.Error{Code: tool.CodeInvalidInput, Message: "path 不是有效的接口路径"}
	}
	if err := mergeQuery(target, in.Query); err != nil {
		return nil, "", err
	}
	req, err := internalRequest(ctx, c, in.Method, target.RequestURI(), in.Body, !read)
	if err != nil {
		return nil, "", err
	}
	_, pattern := api.mux.Handler(req)
	if err := ClassifyRoute(req.Method, req.URL.Path, pattern).genericError(); err != nil {
		return nil, "", err
	}
	if !read && len(in.Body) != 0 {
		decoder := json.NewDecoder(bytes.NewReader(in.Body))
		decoder.UseNumber()
		if err := checkCredentialValue(decoder, false); err != nil {
			return nil, "", err
		}
	}
	return req, pattern, nil
}

// 逐个读取对象成员：重复键的早期值也会出现在请求原文和方案预览中。
func checkCredentialValue(decoder *json.Decoder, credential bool) error {
	value, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, container := value.(json.Delim)
	nonempty := value != nil && value != ""
	if container {
		nonempty = decoder.More()
	}
	if credential && nonempty {
		return &tool.Error{Code: tool.CodeInvalidInput, Message: "凭据只能由用户在确认卡片里填写。需要传入凭据时，请为该路由登记带 user_fields 的目录工具"}
	}
	if !container {
		return nil
	}
	for decoder.More() {
		credentialField := false
		if delimiter == '{' {
			key, err := decoder.Token()
			if err != nil {
				return err
			}
			credentialField = diagnostics.CredentialKey(key.(string))
		}
		if err := checkCredentialValue(decoder, credentialField); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}

func mergeQuery(target *url.URL, query map[string]json.RawMessage) error {
	if len(query) == 0 {
		return nil
	}
	values, err := url.ParseQuery(target.RawQuery)
	if err != nil {
		return &tool.Error{Code: tool.CodeInvalidInput, Message: "查询串无效"}
	}
	for name, value := range query {
		values.Del(name)
		parts := []json.RawMessage{value}
		if value[0] == '[' {
			if err := json.Unmarshal(value, &parts); err != nil {
				return err
			}
		}
		for _, part := range parts {
			var text string
			switch part[0] {
			case '"':
				if err := json.Unmarshal(part, &text); err != nil {
					return err
				}
			case '{', '[':
				return &tool.Error{Code: tool.CodeInvalidInput, Message: "查询参数必须是标量或标量数组"}
			default:
				text = string(part)
			}
			values.Add(name, text)
		}
	}
	target.RawQuery = values.Encode()
	return nil
}

func (api genericAPI) handler(name string) tool.Handler {
	return func(ctx context.Context, c tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
		req, pattern, err := api.resolve(ctx, c, raw, name == "api_get")
		if err != nil {
			return nil, err
		}
		return api.invoke(c, req, name, pattern)
	}
}

func (api genericAPI) preview(ctx context.Context, c tool.Caller, raw json.RawMessage) (tool.Preview, error) {
	req, _, err := api.resolve(ctx, c, raw, false)
	if err != nil {
		return tool.Preview{}, err
	}
	locale := i18n.FromContext(ctx)
	target := req.Method + " " + req.URL.RequestURI()
	p := tool.Preview{Label: i18n.T("提交接口请求", "Submit an API request").In(locale), Target: target, Summary: target, Icon: "edit", Sensitive: true, Changes: []tool.Change{}}
	if req.ContentLength > 0 {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return tool.Preview{}, err
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, body, "", "  "); err != nil {
			return tool.Preview{}, err
		}
		addParam(&p, i18n.T("请求体", "Request body").In(locale), pretty.String())
	}
	return p, nil
}
