package httpserver

import (
	"encoding/json"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// APIError 是 REST 错误信封：稳定的机器可读 code、可展示的 message 与关联日志的 request_id。
type APIError struct {
	Error     APIErrorDetail `json:"error"`
	RequestID string         `json:"request_id"`
}

// APIErrorDetail 是 APIError 的错误详情。
type APIErrorDetail struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Details map[string]string `json:"details,omitempty"`
}

// WriteError 写出统一错误信封；request_id 取自中间件已回写的 X-Request-ID 响应头。
func WriteError(responseWriter http.ResponseWriter, request *http.Request, status int, code string, message i18n.Text) {
	WriteErrorDetails(responseWriter, request, status, code, message, nil)
}

// WriteErrorDetails 写出含业务字段定位信息的统一错误信封。
func WriteErrorDetails(responseWriter http.ResponseWriter, request *http.Request, status int, code string, message i18n.Text, details map[string]string) {
	requestID := responseWriter.Header().Get("X-Request-ID")
	WriteJSON(responseWriter, status, APIError{Error: APIErrorDetail{Code: code, Message: message.In(i18n.FromContext(request.Context())), Details: details}, RequestID: requestID})
}

// DecodeJSON 以 1 MiB 上限解码请求体；失败时写出 400 invalid_json 并返回 false。
func DecodeJSON(responseWriter http.ResponseWriter, request *http.Request, destination any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(responseWriter, request.Body, 1<<20)).Decode(destination); err != nil {
		WriteError(responseWriter, request, 400, "invalid_json", i18n.T("请求格式无效。", "The request format is invalid."))
		return false
	}
	return true
}

// WriteJSON 以 application/json 写出状态码和值。API 的 JSON 随会话与数据变化，含错误信封在内一律
// Cache-Control: no-store，浏览器与中间缓存都不保留；需要验证式缓存的资源（封面）不经过这里。
func WriteJSON(responseWriter http.ResponseWriter, statusCode int, value any) {
	responseWriter.Header().Set("Content-Type", "application/json")
	responseWriter.Header().Set("Cache-Control", "no-store")
	responseWriter.WriteHeader(statusCode)
	if err := json.NewEncoder(responseWriter).Encode(value); err != nil {
		return
	}
}
