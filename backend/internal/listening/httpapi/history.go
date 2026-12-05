package httpapi

import (
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func (handlers *Handlers) tracks(w http.ResponseWriter, r *http.Request) {
	user, err := handlers.guard.Authenticate(r)
	if err != nil {
		handlers.guard.WriteUnauthenticated(w, r)
		return
	}
	page, size, err := httpserver.ParsePagination(r, 50, 100)
	if err != nil {
		httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_pagination", i18n.T("分页参数无效。", "The pagination parameters are invalid."))
		return
	}
	result, err := handlers.service.Tracks(r.Context(), user.ID, page, size)
	if err != nil {
		httpserver.WriteError(w, r, http.StatusServiceUnavailable, "database_unavailable", i18n.T("无法加载播放历史。", "Couldn't load play history."))
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, result)
}

func (handlers *Handlers) queue(w http.ResponseWriter, r *http.Request) {
	user, err := handlers.guard.Authenticate(r)
	if err != nil {
		handlers.guard.WriteUnauthenticated(w, r)
		return
	}
	result, err := handlers.service.Queue(r.Context(), user.ID)
	if err != nil {
		httpserver.WriteError(w, r, http.StatusServiceUnavailable, "database_unavailable", i18n.T("无法加载播放历史。", "Couldn't load play history."))
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, result)
}

func (handlers *Handlers) deleteTrack(w http.ResponseWriter, r *http.Request) {
	if !handlers.guard.RequireSameOrigin(w, r) {
		return
	}
	user, err := handlers.guard.Authenticate(r)
	if err != nil {
		handlers.guard.WriteUnauthenticated(w, r)
		return
	}
	id := r.PathValue("track_id")
	if !uuid.Valid(id) {
		httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_id", i18n.T("曲目 ID 无效。", "The track ID is invalid."))
		return
	}
	deleted, err := handlers.service.DeleteTrack(r.Context(), user.ID, id)
	if err != nil {
		httpserver.WriteError(w, r, http.StatusServiceUnavailable, "database_unavailable", i18n.T("无法移除播放历史。", "Couldn't remove the play history entry."))
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]int64{"deleted": deleted})
}
