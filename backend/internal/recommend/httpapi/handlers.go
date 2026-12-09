package httpapi

import (
	"errors"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/recommend"
	"github.com/qlqq/roomusic/backend/internal/similar"
)

type handler struct {
	guard   *identity.Guard
	service *recommend.Service
}

func Register(mux *http.ServeMux, guard *identity.Guard, service *recommend.Service) {
	h := handler{guard, service}
	mux.HandleFunc("GET /api/v1/me/daily-mix", h.mix)
	mux.HandleFunc("POST /api/v1/me/daily-mix/refresh", h.mix)
	mux.HandleFunc("GET /api/v1/admin/recommendations/settings", h.settings)
	mux.HandleFunc("PUT /api/v1/admin/recommendations/settings", h.settings)
}

func (h handler) mix(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && !h.guard.RequireSameOrigin(w, r) {
		return
	}
	user, err := h.guard.Authenticate(r)
	if err != nil {
		h.guard.WriteUnauthenticated(w, r)
		return
	}
	mix, err := h.service.DailyMix(r.Context(), user.ID, r.Method == http.MethodPost)
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{"daily_mix": mix})
}
func (h handler) settings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut && !h.guard.RequireSameOrigin(w, r) {
		return
	}
	if _, ok := h.guard.RequireAdmin(w, r); !ok {
		return
	}
	var settings recommend.Settings
	var err error
	if r.Method == http.MethodPut {
		var input struct {
			Enabled *bool `json:"daily_mix_enabled"`
		}
		if _, ok := httpserver.DecodeCommand(w, r, &input); !ok {
			return
		}
		if input.Enabled == nil {
			httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("请指定是否开启每日推荐。", "Specify whether to enable Daily Mix."))
			return
		}
		settings, err = h.service.SetEnabled(r.Context(), *input.Enabled)
	} else {
		settings, err = h.service.Settings(r.Context())
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, settings)
}
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, recommend.ErrDisabled):
		httpserver.WriteError(w, r, 409, "daily_mix_disabled", i18n.T("每日推荐已关闭。", "Daily Mix is disabled."))
	case errors.Is(err, similar.ErrUnavailable):
		httpserver.WriteError(w, r, 409, "sonic_unavailable", i18n.T("声音分析不可用，无法开启每日推荐。", "Sonic analysis is unavailable. Daily Mix cannot be enabled."))
	default:
		httpserver.WriteError(w, r, 503, "database_unavailable", i18n.T("每日推荐暂时不可用。", "Daily Mix is temporarily unavailable."))
	}
}
