package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/playback"
)

func (h *Handlers) analysisSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodPut && !h.guard.RequireSameOrigin(w, r) {
		return
	}
	if _, ok := h.guard.RequireAdmin(w, r); !ok {
		return
	}
	if r.Method != http.MethodPut {
		httpserver.WriteJSON(w, http.StatusOK, h.settings.Settings())
		return
	}
	var fields map[string]json.RawMessage
	if _, ok := httpserver.DecodeCommand(w, r, &fields); !ok {
		return
	}
	var patch playback.AnalysisSettingsUpdate
	for key, raw := range fields {
		var target any
		switch key {
		case "sonic_enabled":
			target = &patch.SonicEnabled
		case "sonic_paused":
			target = &patch.SonicPaused
		case "workers":
			target = &patch.Workers
		case "loudness_mode":
			target = &patch.LoudnessMode
		}
		if target == nil || string(raw) == "null" || json.Unmarshal(raw, target) != nil {
			httpserver.WriteError(w, r, 400, "invalid_json", i18n.T("请求格式无效。", "The request format is invalid."))
			return
		}
	}
	settings, err := h.settings.Update(r.Context(), patch)
	switch {
	case err == nil:
		httpserver.WriteJSON(w, http.StatusOK, settings)
	case errors.Is(err, playback.ErrAnalysisSettingsInput):
		httpserver.WriteError(w, r, 400, "invalid_input", i18n.T(
			"请指定至少一项音频分析设置。响度分析挡位须为 library、playback 或 off，同时分析首数须为 1 到 16 的整数。",
			"Specify at least one audio analysis setting. Loudness mode must be library, playback, or off. The number of simultaneous tracks must be an integer from 1 to 16."))
	case errors.Is(err, playback.ErrSonicDisabled):
		httpserver.WriteError(w, r, 409, "sonic_disabled", i18n.T("请先开启声音分析。", "Enable sonic analysis first."))
	case errors.Is(err, playback.ErrSonicUnsupported):
		httpserver.WriteError(w, r, 409, "sonic_unavailable", i18n.T("当前无法开启声音分析。", "Sonic analysis cannot be enabled at this time."))
	case errors.Is(err, playback.ErrLoudnessUnavailable):
		httpserver.WriteError(w, r, 409, "loudness_unavailable", i18n.T("响度分析不可用，无法调整响度分析挡位或同时分析首数。", "Loudness analysis is unavailable. The loudness mode and number of simultaneous tracks cannot be changed."))
	default:
		httpserver.WriteError(w, r, 503, "database_unavailable", i18n.T("暂时无法保存音频分析设置。", "Audio analysis settings could not be saved at this time."))
	}
}
