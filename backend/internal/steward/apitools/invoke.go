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

const maxRequestBodyBytes = 64 << 10

func (e Endpoint) catalogRequest(ctx context.Context, c tool.Caller, raw json.RawMessage) (*http.Request, error) {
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
	if encoded := query.Encode(); encoded != "" {
		path += "?" + encoded
	}
	return internalRequest(ctx, c, e.Method, path, data, e.Write)
}

func (e Endpoint) invoke(ctx context.Context, mux *http.ServeMux, logger *slog.Logger, c tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
	req, err := e.catalogRequest(ctx, c, raw)
	if err != nil {
		return nil, err
	}
	if _, pattern := mux.Handler(req); pattern != e.Method+" "+e.Pattern {
		return nil, &tool.Error{Code: tool.CodeNotFound, Message: "接口未注册"}
	}
	out, err := e.callCatalog(mux, logger, c, req)
	if err != nil || len(out) <= tool.DefaultMaxOutputBytes {
		return out, err
	}
	if !e.paginated {
		if e.Tool == "api_get_match_results" {
			return nil, &tool.Error{Code: "result_too_large", Message: "该发行的候选简表超过工具上限，请在待处理页查看候选编号。"}
		}
		return out, nil
	}
	return e.fitPage(mux, logger, c, req, out)
}

// fitPage 缩短超过上限的一页。页长仍逐次减半，但先按首次结果里各项的字节数跳过放不下的页长，一般只重新读取一次。
func (e Endpoint) fitPage(mux *http.ServeMux, logger *slog.Logger, c tool.Caller, req *http.Request, out json.RawMessage) (json.RawMessage, error) {
	type list struct {
		Items      []json.RawMessage `json:"items"`
		Pagination struct {
			Page int `json:"page"`
			Size int `json:"page_size"`
		} `json:"pagination"`
	}
	var envelope struct {
		list
		AddedAlbums list `json:"added_albums"`
	}
	if err := json.Unmarshal(out, &envelope); err != nil {
		return nil, err
	}
	first := envelope.list
	if first.Pagination.Size == 0 {
		first = envelope.AddedAlbums
	}
	size, offset := first.Pagination.Size, (first.Pagination.Page-1)*first.Pagination.Size
	// 新页必须从原页首项开始；奇数页长减半后可能无法对齐原偏移。
	shrink := func() {
		size /= 2
		for offset%size != 0 {
			size--
		}
	}
	firstBytes := len(out)
	estimate := func() int {
		total := firstBytes
		for _, item := range first.Items[min(size, len(first.Items)):] {
			total -= len(item) + 1
		}
		return total
	}
	query := req.URL.Query()
	var err error
	for size > 1 && len(out) > tool.DefaultMaxOutputBytes {
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		shrink()
		for size > 1 && estimate() > tool.DefaultMaxOutputBytes {
			shrink()
		}
		query.Set("page", strconv.Itoa(offset/size+1))
		query.Set("page_size", strconv.Itoa(size))
		retry := req.Clone(req.Context())
		retry.URL.RawQuery = query.Encode()
		out, err = e.callCatalog(mux, logger, c, retry)
		if err != nil {
			return nil, err
		}
	}
	if len(out) > tool.DefaultMaxOutputBytes && (e.Tool == "api_list_conflicts" || e.Tool == "api_get_match_candidate") {
		// 曲表页已经缩到单项。保留明确的失败状态，避免把不完整的曲目当作版本证据。
		return nil, &tool.Error{Code: "result_too_large", Message: fmt.Sprintf("第 %d 页的单项证据超过工具上限。请在待处理页查看。", offset/size+1)}
	}
	return out, nil
}

func internalRequest(ctx context.Context, c tool.Caller, method, path string, body []byte, write bool) (*http.Request, error) {
	if len(body) > maxRequestBodyBytes {
		return nil, &tool.Error{Code: tool.CodeInvalidInput, Message: "请求体超过 64 KiB"}
	}
	req, err := http.NewRequestWithContext(identity.WithInternalUser(ctx, c.User), method, path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", c.RequestID)
	if write {
		req.Header.Set("Idempotency-Key", c.IdempotencyKey)
	}
	return req, nil
}

func call(mux *http.ServeMux, logger *slog.Logger, c tool.Caller, req *http.Request, name, pattern string, metadataForNonJSON bool) *apiResponse {
	recorder := httptest.NewRecorder()
	response := &apiResponse{recorder: recorder, ResponseWriter: recorder}
	var writer http.ResponseWriter = recorder
	if metadataForNonJSON {
		writer = response
	}
	writer.Header().Set("X-Request-ID", c.RequestID)
	mux.ServeHTTP(writer, req)
	if logger != nil {
		logger.InfoContext(req.Context(), "管家调用管理接口", "event", "steward.api.finished", "tool", name, "route_template", pattern, "request_id", c.RequestID, "status", recorder.Code)
	}
	return response
}

func (e Endpoint) callCatalog(mux *http.ServeMux, logger *slog.Logger, c tool.Caller, req *http.Request) (json.RawMessage, error) {
	recorder := call(mux, logger, c, req, e.Tool, e.Pattern, false).recorder
	success := recorder.Code >= 200 && recorder.Code < 300
	if success && (len(bytes.TrimSpace(recorder.Body.Bytes())) == 0 || !e.ModelSafe) {
		return json.RawMessage(`{}`), nil
	}
	if success && e.Tool == "api_get_external_cover" {
		var img struct {
			Width  int    `json:"width"`
			Height int    `json:"height"`
			MIME   string `json:"mime"`
			Data   []byte `json:"preview"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &img); err != nil {
			return nil, err
		}
		attached := c.Attach(tool.Attachment{MIME: img.MIME, Data: img.Data, Label: "外部正封面"})
		var note *string
		if !attached {
			v := "当前模型不能看图，无法选择封面"
			note = &v
		}
		return json.Marshal(map[string]any{"width": img.Width, "height": img.Height, "mime": img.MIME, "attached": attached, "note": note})
	}
	var result any
	dec := json.NewDecoder(recorder.Body)
	dec.UseNumber()
	if !json.Valid(recorder.Body.Bytes()) || dec.Decode(&result) != nil {
		return nil, &tool.Error{Code: "api_error", Message: fmt.Sprintf("接口返回 HTTP %d，响应不是 JSON", recorder.Code)}
	}
	tool.RedactPaths(result, e.Redact...)
	if len(c.UserValues) > 0 {
		result = maskUserValues(result, c.UserValues)
	}
	out, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if !success {
		return nil, responseError(recorder.Code, out)
	}
	return out, nil
}

func responseError(status int, out json.RawMessage) error {
	var response struct {
		Error struct{ Code, Message string }
	}
	if json.Unmarshal(out, &response) == nil && response.Error.Code != "" {
		return &tool.Error{HTTPStatus: status, Code: tool.ErrorCode(response.Error.Code), Message: response.Error.Message}
	}
	return &tool.Error{HTTPStatus: status, Code: "api_error", Message: fmt.Sprintf("HTTP %d：%s", status, out)}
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
