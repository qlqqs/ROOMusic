package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func (h *Handlers) catalogStats(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, err := h.guard.Authenticate(r); err != nil {
		h.guard.WriteUnauthenticated(w, r)
		return
	}
	stats, err := h.store.CatalogStats(r.Context())
	if err != nil {
		if errors.Is(err, catalog.ErrQuery) {
			httpserver.WriteError(w, r, http.StatusServiceUnavailable, "database_unavailable", i18n.T("服务暂时不可用。", "The service is temporarily unavailable."))
			return
		}
		if !httpserver.ClientCanceled(r) {
			h.logger.ErrorContext(r.Context(), "资料库统计读取失败", "error", err)
		}
		httpserver.WriteError(w, r, http.StatusServiceUnavailable, "database_unavailable", i18n.T("暂时无法加载曲库统计。", "Library statistics are temporarily unavailable."))
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, stats)
}

func (h *Handlers) libraryTotals(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, err := h.guard.Authenticate(r); err != nil {
		h.guard.WriteUnauthenticated(w, r)
		return
	}
	result, err := h.totals.Get("", func() (catalog.LibraryTotals, error) {
		// 读取由同时到达的请求共用，发起者离开时不取消。
		return h.store.LibraryTotals(context.WithoutCancel(r.Context()))
	})
	if err != nil {
		httpserver.WriteError(w, r, 503, "database_unavailable", i18n.T("无法加载曲库统计。", "Couldn't load library totals."))
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, result)
}
