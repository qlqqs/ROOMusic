package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func parseGlobalSearchQuery(request *http.Request) (string, error) {
	query := request.URL.Query().Get("q")
	if !utf8.ValidString(query) || strings.IndexFunc(query, func(r rune) bool { return unicode.IsControl(r) && !unicode.IsSpace(r) }) >= 0 {
		return "", fmt.Errorf("invalid query encoding or control character")
	}
	query = strings.TrimSpace(query)
	if len(query) > 200 {
		return "", fmt.Errorf("query too long")
	}
	return query, nil
}

func parseSearchLimit(request *http.Request) (int, error) {
	values, present := request.URL.Query()["limit"]
	if !present {
		return 5, nil
	}
	if len(values) == 0 {
		return 0, fmt.Errorf("invalid limit")
	}
	limit, err := strconv.Atoi(values[0])
	if err != nil || limit < 1 || limit > 8 {
		return 0, fmt.Errorf("invalid limit")
	}
	return limit, nil
}

func (handlers *Handlers) search(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, err := handlers.guard.Authenticate(r); err != nil {
		handlers.guard.WriteUnauthenticated(w, r)
		return
	}
	kind := r.URL.Query().Get("type")
	switch kind {
	case "albums", "tracks", "artists":
	default:
		httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_search_type", i18n.T("搜索类型无效。", "The search type is invalid."))
		return
	}
	query, err := parseGlobalSearchQuery(r)
	if err != nil {
		httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_query", i18n.T("搜索条件无效。", "The search criteria are invalid."))
		return
	}
	page, pageSize, err := httpserver.ParsePagination(r, defaultReleasePageSize, maxReleaseRows)
	if err != nil {
		httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_pagination", i18n.T("分页参数无效。", "The pagination parameters are invalid."))
		return
	}
	result, err := handlers.store.Search(r.Context(), catalog.SearchParams{Query: query, Type: kind, Page: page, PageSize: pageSize})
	if err != nil {
		handlers.writeSearchError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, result)
}

func (handlers *Handlers) searchSuggestions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, err := handlers.guard.Authenticate(r); err != nil {
		handlers.guard.WriteUnauthenticated(w, r)
		return
	}
	query, err := parseGlobalSearchQuery(r)
	if err != nil {
		httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_query", i18n.T("搜索条件无效。", "The search criteria are invalid."))
		return
	}
	limit, err := parseSearchLimit(r)
	if err != nil {
		httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_limit", i18n.T("建议数量无效。", "The number of suggestions is invalid."))
		return
	}
	result, err := handlers.store.SearchSuggestions(r.Context(), query, limit)
	if err != nil {
		handlers.writeSearchError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, result)
}

func (handlers *Handlers) catalogStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, err := handlers.guard.Authenticate(r); err != nil {
		handlers.guard.WriteUnauthenticated(w, r)
		return
	}
	state, err := handlers.store.LoadCatalogState(r.Context())
	if err != nil {
		handlers.writeSearchError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, state)
}

func (handlers *Handlers) writeSearchError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, catalog.ErrArtistCatalogPreparing) {
		handlers.writeArtistReadError(w, r, err)
		return
	}
	if errors.Is(err, catalog.ErrUnsupportedSearchType) {
		httpserver.WriteError(w, r, http.StatusBadRequest, "unsupported_search_type", i18n.T("暂不支持搜索艺人。", "Artist search is not currently supported."))
		return
	}
	if !httpserver.ClientCanceled(r) {
		handlers.logger.ErrorContext(r.Context(), "目录搜索读取失败", "error", err)
	}
	httpserver.WriteError(w, r, http.StatusServiceUnavailable, "database_unavailable", i18n.T("暂时无法加载搜索结果。", "Search results are temporarily unavailable."))
}
