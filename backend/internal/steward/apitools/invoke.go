package apitools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func (e Endpoint) invoke(ctx context.Context, mux *http.ServeMux, logger *slog.Logger, c tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
	args, err := e.arguments(c, raw)
	if err != nil {
		return nil, err
	}
	path := e.Pattern
	query := url.Values{}
	body := map[string]json.RawMessage{}
	for name, value := range args {
		placeholder := "{" + name + "}"
		if strings.Contains(e.Pattern, placeholder) {
			var part string
			if json.Unmarshal(value, &part) != nil || part == "" || part == "." || part == ".." || strings.ContainsAny(part, "/\\") {
				return nil, &tool.Error{Code: tool.CodeInvalidInput, Message: name + " 不是有效的路径参数"}
			}
			path = strings.ReplaceAll(path, placeholder, url.PathEscape(part))
		} else if e.Method == http.MethodGet || slices.Contains(e.Query, name) {
			var str string
			if json.Unmarshal(value, &str) != nil {
				str = string(value)
			}
			query.Set(name, str)
		} else {
			body[name] = value
		}
	}
	var data []byte
	if len(body) > 0 || e.Method == http.MethodPost || e.Method == http.MethodPut || e.Method == http.MethodPatch {
		data, err = json.Marshal(body)
		if err != nil {
			return nil, err
		}
	}
	if len(data) > 64<<10 {
		return nil, &tool.Error{Code: tool.CodeInvalidInput, Message: "请求体超过 64 KiB"}
	}
	req, err := http.NewRequestWithContext(identity.WithInternalUser(ctx, c.User), e.Method, path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.URL.RawQuery = query.Encode()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", c.RequestID)
	if e.Write {
		req.Header.Set("Idempotency-Key", c.IdempotencyKey)
	}
	if _, pattern := mux.Handler(req); pattern != e.Method+" "+e.Pattern {
		return nil, &tool.Error{Code: tool.CodeNotFound, Message: "接口未注册"}
	}
	out, err := e.call(mux, logger, c, req)
	if err != nil || len(out) <= tool.DefaultMaxOutputBytes {
		return out, err
	}
	if !e.paginated {
		if e.Tool == "api_get_match_results" {
			return nil, &tool.Error{Code: "result_too_large", Message: "该发行的候选简表超过工具上限，请在外部匹配页查看候选编号。"}
		}
		return out, nil
	}
	type pagination struct {
		Page int `json:"page"`
		Size int `json:"page_size"`
	}
	var envelope struct {
		Pagination  pagination `json:"pagination"`
		AddedAlbums struct {
			Pagination pagination `json:"pagination"`
		} `json:"added_albums"`
	}
	if err := json.Unmarshal(out, &envelope); err != nil {
		return nil, err
	}
	page := envelope.Pagination
	if page.Size == 0 {
		page = envelope.AddedAlbums.Pagination
	}
	offset := (page.Page - 1) * page.Size
	for page.Size > 1 && len(out) > tool.DefaultMaxOutputBytes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// 新页必须从原页首项开始；奇数页长减半后可能无法对齐原偏移。
		page.Size /= 2
		for offset%page.Size != 0 {
			page.Size--
		}
		query.Set("page", strconv.Itoa(offset/page.Size+1))
		query.Set("page_size", strconv.Itoa(page.Size))
		retry := req.Clone(req.Context())
		retry.URL.RawQuery = query.Encode()
		out, err = e.call(mux, logger, c, retry)
		if err != nil {
			return nil, err
		}
	}
	if len(out) > tool.DefaultMaxOutputBytes && (e.Tool == "api_list_conflicts" || e.Tool == "api_get_match_candidate") {
		// 曲表页已经缩到单项。保留明确的失败状态，避免把不完整的曲目当作版本证据。
		return nil, &tool.Error{Code: "result_too_large", Message: fmt.Sprintf("第 %d 页的单项证据超过工具上限。可在外部匹配页查看该项。", offset/page.Size+1)}
	}
	return out, nil
}

func (e Endpoint) call(mux *http.ServeMux, logger *slog.Logger, c tool.Caller, req *http.Request) (json.RawMessage, error) {
	recorder := httptest.NewRecorder()
	recorder.Header().Set("X-Request-ID", c.RequestID)
	mux.ServeHTTP(recorder, req)
	if logger != nil {
		logger.InfoContext(req.Context(), "管家调用管理接口", "event", "steward.api.finished", "tool", e.Tool, "route_template", e.Pattern, "request_id", c.RequestID, "status", recorder.Code)
	}
	success := recorder.Code >= 200 && recorder.Code < 300
	if success && (len(bytes.TrimSpace(recorder.Body.Bytes())) == 0 || !e.ModelSafe) {
		return json.RawMessage(`{}`), nil
	}
	var result any
	dec := json.NewDecoder(recorder.Body)
	dec.UseNumber()
	if !json.Valid(recorder.Body.Bytes()) || dec.Decode(&result) != nil {
		return nil, &tool.Error{Code: "api_error", Message: fmt.Sprintf("接口返回 HTTP %d，响应不是 JSON", recorder.Code)}
	}
	for _, path := range e.Redact {
		redactPath(result, strings.Split(path, "."))
	}
	if len(c.UserValues) > 0 {
		result = maskUserValues(result, c.UserValues)
	}
	out, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if !success {
		var response struct {
			Error struct{ Code, Message string }
		}
		if json.Unmarshal(out, &response) == nil && response.Error.Code != "" {
			return nil, &tool.Error{HTTPStatus: recorder.Code, Code: tool.ErrorCode(response.Error.Code), Message: response.Error.Message}
		}
		return nil, &tool.Error{Code: "api_error", Message: fmt.Sprintf("HTTP %d：%s", recorder.Code, out)}
	}
	return out, nil
}

func redactPath(node any, parts []string) {
	// 已存依据可能是来源数组，也可能包在原始依据对象中。双星号只在指定子树内匹配。
	if parts[0] == "**" {
		redactPath(node, parts[1:])
		switch obj := node.(type) {
		case map[string]any:
			for _, child := range obj {
				redactPath(child, parts)
			}
		case []any:
			for _, child := range obj {
				redactPath(child, parts)
			}
		}
		return
	}
	switch obj := node.(type) {
	case map[string]any:
		if val, ok := obj[parts[0]]; ok {
			if len(parts) == 1 {
				obj[parts[0]] = "[redacted]"
			} else {
				redactPath(val, parts[1:])
			}
		}
	case []any:
		key, expected, condition := strings.Cut(parts[0], "=")
		for i, v := range obj {
			if parts[0] != "*" {
				row, ok := v.(map[string]any)
				if !condition || !ok || row[key] != expected {
					continue
				}
			}
			if len(parts) == 1 {
				obj[i] = "[redacted]"
			} else {
				redactPath(v, parts[1:])
			}
		}
	}
}
func maskUserValues(node any, values map[string]string) any {
	switch v := node.(type) {
	case string:
		for _, secret := range values {
			if secret != "" {
				v = strings.ReplaceAll(v, secret, "[redacted]")
			}
		}
		return v
	case map[string]any:
		for k, child := range v {
			v[k] = maskUserValues(child, values)
		}
	case []any:
		for i, child := range v {
			v[i] = maskUserValues(child, values)
		}
	}
	return node
}
