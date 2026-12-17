package httpapi

import (
	"errors"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func parseLibraryTrackFilter(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	query, err := parseGlobalSearchQuery(r)
	if err != nil {
		httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_query", i18n.T("搜索条件无效。", "The search criteria are invalid."))
		return "", "", false
	}
	sort, err := catalogReadEnum(r, "sort", catalog.LibraryTrackSortTitle,
		catalog.LibraryTrackSortTitle, catalog.LibraryTrackSortAddedAtDesc, catalog.LibraryTrackSortArtist)
	if err != nil {
		httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_sort", i18n.T("排序参数无效。", "The sort parameter is invalid."))
		return "", "", false
	}
	return query, sort, true
}

func (h *Handlers) listLibraryTracks(w http.ResponseWriter, r *http.Request) {
	if !h.authenticateCatalogRead(w, r) {
		return
	}
	page, size, ok := catalogReadPagination(w, r)
	if !ok {
		return
	}
	query, sort, ok := parseLibraryTrackFilter(w, r)
	if !ok {
		return
	}
	result, err := h.store.ListLibraryTracks(r.Context(), catalog.LibraryTrackParams{Query: query, Sort: sort, Page: page, PageSize: size})
	if err != nil {
		writeLibraryTrackError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{
		"items":      result.Items,
		"pagination": map[string]any{"page": page, "page_size": size, "total": result.Total},
	})
}

func (h *Handlers) libraryQueue(w http.ResponseWriter, r *http.Request) {
	if !h.authenticateCatalogRead(w, r) {
		return
	}
	query, sort, ok := parseLibraryTrackFilter(w, r)
	if !ok {
		return
	}
	order, seed, err := parseTrackQueue(r, "list")
	if err != nil {
		writeTrackQueueParamError(w, r, order)
		return
	}
	result, err := h.store.LoadLibraryQueue(r.Context(), catalog.LibraryQueueParams{Query: query, Sort: sort, Order: order, Seed: seed})
	if err != nil {
		writeLibraryTrackError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, result)
}

func writeLibraryTrackError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, catalog.ErrQuery) {
		httpserver.WriteError(w, r, http.StatusServiceUnavailable, "database_unavailable", i18n.T("服务暂时不可用。", "The service is temporarily unavailable."))
		return
	}
	httpserver.WriteError(w, r, http.StatusServiceUnavailable, "database_error", i18n.T("无法加载歌曲。", "Couldn't load songs."))
}
