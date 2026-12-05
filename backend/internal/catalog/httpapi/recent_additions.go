package httpapi

import (
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func parseReleaseGroupSort(w http.ResponseWriter, r *http.Request) (catalog.ReleaseGroupSort, bool) {
	values, present := r.URL.Query()["sort"]
	if !present {
		return catalog.ReleaseGroupSortTitle, true
	}
	if len(values) == 1 && (values[0] == string(catalog.ReleaseGroupSortTitle) || values[0] == string(catalog.ReleaseGroupSortAddedAtDesc)) {
		return catalog.ReleaseGroupSort(values[0]), true
	}
	httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_sort", i18n.T("排序参数无效。", "The sort parameter is invalid."))
	return "", false
}

func (handlers *Handlers) recentlyAddedReleaseGroups(w http.ResponseWriter, r *http.Request) {
	if _, err := handlers.guard.Authenticate(r); err != nil {
		handlers.guard.WriteUnauthenticated(w, r)
		return
	}
	// 此入口固定排序和上限，任何查询参数都不是合同的一部分；非法编码也不能被静默忽略。
	if r.URL.RawQuery != "" {
		httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_query", i18n.T("最近新增不接受查询参数。", "The Recently added view doesn't accept query parameters."))
		return
	}
	items, err := catalog.ReadRecentlyAddedReleaseGroups(r.Context(), handlers.database)
	if err != nil {
		httpserver.WriteError(w, r, http.StatusServiceUnavailable, "database_unavailable", i18n.T("无法加载最近新增。", "Couldn't load recently added albums."))
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}
