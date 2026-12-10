package httpapi

import (
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func (handlers *Handlers) analysisProgress(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, err := handlers.guard.Authenticate(r); err != nil {
		handlers.guard.WriteUnauthenticated(w, r)
		return
	}
	result, err := handlers.progress.LoadProgress(r.Context())
	if err != nil {
		if !httpserver.ClientCanceled(r) {
			handlers.logger.ErrorContext(r.Context(), "音频分析进度读取失败", "error", err)
		}
		httpserver.WriteError(w, r, http.StatusServiceUnavailable, "database_unavailable", i18n.T("暂时无法加载音频分析进度。", "Audio analysis progress is temporarily unavailable."))
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, result)
}
