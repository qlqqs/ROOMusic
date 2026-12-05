// Package httpapi 提供管理员的新版本检查设置与状态。
package httpapi

import (
	"errors"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/updatecheck"
)

func Register(mux *http.ServeMux, guard *identity.Guard, s *updatecheck.Service) {
	const base = "/api/v1/admin/update-check"
	admin := func(fn http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" && r.Method != "HEAD" && !guard.RequireSameOrigin(w, r) {
				return
			}
			if _, ok := guard.RequireAdmin(w, r); ok {
				fn(w, r)
			}
		}
	}
	unavailable := func(w http.ResponseWriter, r *http.Request) {
		httpserver.WriteError(w, r, 503, "update_check_unavailable", i18n.T("暂时无法读取或保存新版本检查设置。", "Update check settings are temporarily unavailable."))
	}
	status := func(w http.ResponseWriter, r *http.Request) {
		v, err := s.Status(r.Context())
		if err != nil {
			unavailable(w, r)
			return
		}
		httpserver.WriteJSON(w, 200, v)
	}
	mux.HandleFunc("GET "+base, admin(status))
	mux.HandleFunc("PUT "+base, admin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Enabled *bool `json:"enabled"`
		}
		if !httpserver.DecodeJSON(w, r, &in) {
			return
		}
		if in.Enabled == nil {
			httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("请指定是否检查新版本。", "Specify whether to check for updates."))
			return
		}
		err := s.SetEnabled(r.Context(), *in.Enabled)
		if errors.Is(err, updatecheck.ErrForcedOff) {
			httpserver.WriteError(w, r, 409, "update_check_forced_off", i18n.T("部署配置已关闭新版本检查。", "Update checks are disabled in the deployment settings."))
			return
		}
		if err != nil {
			unavailable(w, r)
			return
		}
		status(w, r)
	}))
}
