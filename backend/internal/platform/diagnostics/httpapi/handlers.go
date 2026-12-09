// Package httpapi 提供管理员诊断导出、已登录页面的诊断记录上传与现场检查结果回传接口。
package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics/clientevents"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/ptp"
)

type ptpSource interface {
	Status() ptp.Status
	PeerStatus(netip.Addr) (ptp.Status, error)
}

func Register(mux *http.ServeMux, guard *identity.Guard, service *diagnostics.Service, events *clientevents.Service, pages *clientevents.Pages, clock ptpSource) {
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

	mux.HandleFunc("POST /api/v1/diagnostics/client-events", uploadClientEvents(guard, events))
	mux.HandleFunc("POST /api/v1/diagnostics/probes/{probe_id}/result", uploadProbeResult(guard, pages))

	mux.HandleFunc("GET /api/v1/admin/diagnostics/ptp", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := guard.RequireAdmin(w, r); !ok {
			return
		}
		query := r.URL.Query()
		if !query.Has("peer") {
			httpserver.WriteJSON(w, http.StatusOK, clock.Status())
			return
		}
		peer, err := netip.ParseAddr(query.Get("peer"))
		var status ptp.Status
		if err == nil {
			status, err = clock.PeerStatus(peer)
		}
		if err != nil {
			httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_peer", i18n.T("需要局域网 IPv4 地址。", "Enter a LAN IPv4 address."))
			return
		}
		httpserver.WriteJSON(w, http.StatusOK, status)
	})
}
