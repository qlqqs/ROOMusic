package httpapi

import (
	"database/sql"
	"log/slog"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/inbox"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func Register(mux *http.ServeMux, guard *identity.Guard, db *sql.DB, rule int16, logger *slog.Logger) {
	reader := inbox.Reader{DB: db, Rule: rule}
	mux.HandleFunc("GET /api/v1/admin/inbox", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := guard.RequireAdmin(w, r); !ok {
			return
		}
		page, size, err := httpserver.ParsePagination(r, 50, 100)
		if err != nil {
			httpserver.WriteError(w, r, 400, "invalid_pagination", i18n.T("分页参数无效。", "The pagination parameters are invalid."))
			return
		}
		query := r.URL.Query()
		view := query.Get("view")
		if !query.Has("view") {
			view = "open"
		}
		category := query.Get("category")
		if len(query["view"]) > 1 || len(query["category"]) > 1 || !inbox.ValidFilter(view, category) {
			httpserver.WriteError(w, r, 400, "invalid_filter", i18n.T("待处理筛选条件无效。", "The filter for pending items is invalid."))
			return
		}
		result, err := reader.List(r.Context(), view, category, page, size)
		if err != nil {
			if !httpserver.ClientCanceled(r) {
				logger.ErrorContext(r.Context(), "无法加载待处理列表", "error", err)
			}
			httpserver.WriteError(w, r, 503, "database_unavailable", i18n.T("无法加载待处理列表。", "Couldn't load the list of pending items."))
			return
		}
		httpserver.WriteJSON(w, http.StatusOK, result)
	})
}
