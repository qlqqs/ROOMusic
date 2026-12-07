package apitools

import (
	"bytes"
	"encoding/json"
	"mime"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

// 二进制下载只需统计字节数。事件流没有有限正文，通用读取不订阅后续事件。
type apiResponse struct {
	http.ResponseWriter
	classified bool
	recorder   *httptest.ResponseRecorder
	length     int64
	streamed   bool
}

func (r *apiResponse) Write(data []byte) (int, error) {
	if !r.classified {
		contentType := r.Header().Get("Content-Type")
		if contentType != "" {
			mediaType, _, _ := mime.ParseMediaType(contentType)
			if mediaType != "application/json" && !strings.HasSuffix(mediaType, "+json") {
				r.recorder.Body = nil
			}
		} else if len(data) > 0 {
			sniffed := http.DetectContentType(data)
			if !strings.HasPrefix(sniffed, "text/plain") {
				r.recorder.Body = nil
			}
		}
		r.classified = true
	}
	r.length += int64(len(data))
	return r.recorder.Write(data)
}

func (r *apiResponse) FlushError() error {
	r.streamed = true
	return http.ErrNotSupported
}

func (api genericAPI) invoke(c tool.Caller, req *http.Request, name, pattern string) (json.RawMessage, error) {
	response := call(api.mux, api.logger, c, req, name, pattern, true)
	recorder := response.recorder
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	success := recorder.Code >= 200 && recorder.Code < 300
	if recorder.Body != nil && json.Valid(recorder.Body.Bytes()) {
		var body any
		decoder := json.NewDecoder(bytes.NewReader(recorder.Body.Bytes()))
		decoder.UseNumber()
		if err := decoder.Decode(&body); err != nil {
			return nil, err
		}
		redactCredentials(body)
		out, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		if !success {
			return nil, responseError(recorder.Code, tool.BoundResult(out, true).Output)
		}
		if req.Method == http.MethodGet {
			return out, nil
		}
		return json.Marshal(struct {
			Status int             `json:"status"`
			Body   json.RawMessage `json:"body"`
		}{Status: recorder.Code, Body: out})
	}
	var length any = response.length
	if response.streamed {
		length = nil
		if size, err := strconv.ParseInt(recorder.Header().Get("Content-Length"), 10, 64); err == nil && size >= 0 {
			length = size
		}
	}
	metadata, err := json.Marshal(map[string]any{"status": recorder.Code, "content_type": recorder.Header().Get("Content-Type"), "length": length})
	if !success {
		return nil, responseError(recorder.Code, metadata)
	}
	return metadata, err
}

func redactCredentials(node any) {
	switch v := node.(type) {
	case []any:
		for _, child := range v {
			redactCredentials(child)
		}
	case map[string]any:
		for key, child := range v {
			if _, ok := child.(string); ok && diagnostics.CredentialKey(key) {
				v[key] = "[redacted]"
			} else {
				redactCredentials(child)
			}
		}
	}
}
