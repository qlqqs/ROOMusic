// Package httpapi 提供管理员诊断导出和已登录用户的页面报错接口。
package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

var (
	errorName   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_$]{0,63}$`)
	clientRoute = regexp.MustCompile(`^/[A-Za-z0-9_$./-]{0,199}$`)
)

func Register(mux *http.ServeMux, guard *identity.Guard, service *diagnostics.Service, logger *slog.Logger) {
	mux.HandleFunc("GET /api/v1/admin/diagnostics", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := guard.RequireAdmin(w, r); !ok {
			return
		}
		status, err := service.SystemStatus(r.Context())
		if err != nil {
			httpserver.WriteError(w, r, http.StatusServiceUnavailable, "diagnostics_unavailable", i18n.T("暂时无法加载诊断信息。", "Diagnostics are temporarily unavailable."))
			return
		}
		disks, err := service.DiskUsage(r.Context())
		if err != nil {
			disks = []diagnostics.DiskUsage{}
			status.Errors = append(status.Errors, "disk_unavailable")
		}
		features, err := service.Features(r.Context())
		var codes diagnostics.FeatureErrors
		if errors.As(err, &codes) {
			status.Errors = append(status.Errors, codes...)
		} else if err != nil {
			status.Errors = append(status.Errors, "features_unavailable")
		}
		httpserver.WriteJSON(w, http.StatusOK, map[string]any{
			"generated_at": time.Now().UTC(), "status": status, "disks": disks,
			"features":     features,
			"problem_logs": service.Logs.Recent(diagnostics.LogFilter{MinLevel: slog.LevelWarn, Limit: 100}),
			"logs":         service.Logs.Recent(diagnostics.LogFilter{Limit: 100}),
		})
	})

	mux.HandleFunc("GET /api/v1/admin/diagnostics/release-groups/{id}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := guard.RequireAdmin(w, r); !ok {
			return
		}
		report, err := service.ReleaseGroupReport(r.Context(), r.PathValue("id"))
		switch {
		case errors.Is(err, diagnostics.ErrInvalid):
			httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_id", i18n.T("专辑标识无效。", "The album ID is invalid."))
		case errors.Is(err, diagnostics.ErrNotFound):
			httpserver.WriteError(w, r, http.StatusNotFound, "not_found", i18n.T("专辑不存在。", "Album not found."))
		case err != nil:
			httpserver.WriteError(w, r, http.StatusServiceUnavailable, "diagnostics_unavailable", i18n.T("暂时无法读取专辑整理信息。", "The album curation report is temporarily unavailable."))
		default:
			httpserver.WriteJSON(w, http.StatusOK, report)
		}
	})

	limiter := reportLimiter{reports: make(map[string][]time.Time)}
	mux.HandleFunc("POST /api/v1/diagnostics/client-errors", func(w http.ResponseWriter, r *http.Request) {
		if !guard.RequireSameOrigin(w, r) {
			return
		}
		user, err := guard.Authenticate(r)
		if err != nil {
			guard.WriteUnauthenticated(w, r)
			return
		}
		var fields map[string]any
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		if _, ok := httpserver.DecodeCommand(w, r, &fields); !ok {
			return
		}
		for key := range fields {
			switch key {
			case "kind", "name", "message", "route":
			default:
				httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_json", i18n.T("请求格式无效。", "The request format is invalid."))
				return
			}
		}
		kind, _ := fields["kind"].(string)
		name, _ := fields["name"].(string)
		route, _ := fields["route"].(string)
		message, hasMessage := fields["message"].(string)
		if (kind != "error" && kind != "unhandledrejection" && kind != "render") ||
			!errorName.MatchString(name) || !hasMessage || utf8.RuneCountInString(message) > 500 ||
			!clientRoute.MatchString(route) {
			httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_client_error", i18n.T("页面报错信息无效。", "The page error report is invalid."))
			return
		}
		if !limiter.allow(user.ID) {
			httpserver.WriteError(w, r, http.StatusTooManyRequests, "client_errors_throttled", i18n.T("页面报错上报过于频繁。请稍后重试。", "Too many page error reports. Try again later."))
			return
		}
		logger.WarnContext(r.Context(), "client error reported", "event", "client.error.reported", "module", "frontend",
			"kind", kind, "error_kind", name, "actor_id", user.ID, "request_id", r.Header.Get("X-Request-ID"),
			"client_route", route, "message", message)
		w.WriteHeader(http.StatusNoContent)
	})
}
