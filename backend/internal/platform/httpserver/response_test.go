package httpserver

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func Test错误文字随请求语言变化(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := Middleware(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, r, http.StatusNotFound, "not_found", i18n.T("不存在。", "Not found."))
	}))
	for _, test := range []struct {
		name    string
		locale  string
		message string
	}{
		{"英文", "en", "Not found."},
		{"默认中文", "", "不存在。"},
		{"未知语言回退中文", "fr", "不存在。"},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/api/v1/anything", nil)
			if test.locale != "" {
				request.Header.Set("X-ROOMusic-Locale", test.locale)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusNotFound {
				t.Fatalf("HTTP 状态码 = %d，期望 %d", response.Code, http.StatusNotFound)
			}
			var failure APIError
			if err := json.Unmarshal(response.Body.Bytes(), &failure); err != nil {
				t.Fatalf("解析错误响应失败：%v", err)
			}
			if failure.Error.Code != "not_found" || failure.Error.Message != test.message {
				t.Fatalf("错误响应 = %+v，期望 not_found 和 %q", failure.Error, test.message)
			}
		})
	}
}

func TestWriteJSONNeverAllowsCaching(t *testing.T) {
	success := httptest.NewRecorder()
	WriteJSON(success, http.StatusOK, map[string]string{"status": "ok"})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/anything", nil)
	failure := httptest.NewRecorder()
	WriteError(failure, request, http.StatusNotFound, "not_found", i18n.T("不存在", "Not found"))

	for name, response := range map[string]*httptest.ResponseRecorder{"success": success, "error envelope": failure} {
		if got := response.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%s: Cache-Control = %q, want no-store", name, got)
		}
		if got := response.Header().Get("Content-Type"); got != "application/json" {
			t.Fatalf("%s: Content-Type = %q", name, got)
		}
	}
}

func TestHealthEndpointsAreNotCacheable(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"healthz":       HealthHandler,
		"readyz ready":  ReadyHandler(func() bool { return true }),
		"readyz absent": ReadyHandler(func() bool { return false }),
	} {
		response := httptest.NewRecorder()
		handler(response, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		if got := response.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%s: Cache-Control = %q, want no-store", name, got)
		}
	}
}
