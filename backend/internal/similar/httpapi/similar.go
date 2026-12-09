// Package httpapi 提供声音相似曲目的 REST 查询。
package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/similar"
)

type handler struct {
	guard   *identity.Guard
	store   *catalog.Store
	service *similar.Service
}

func Register(mux *http.ServeMux, guard *identity.Guard, store *catalog.Store, service *similar.Service) {
	h := handler{guard, store, service}
	mux.HandleFunc("GET /api/v1/similar", h.similarTracks)
}

func (h *handler) similarTracks(w http.ResponseWriter, r *http.Request) {
	if _, err := h.guard.Authenticate(r); err != nil {
		h.guard.WriteUnauthenticated(w, r)
		return
	}
	q := r.URL.Query()
	kind, id := q.Get("type"), strings.ToLower(q.Get("id"))
	count := 50
	if q.Has("count") {
		count, _ = strconv.Atoi(q.Get("count"))
	}
	if len(q["type"]) != 1 || len(q["id"]) != 1 || len(q["count"]) > 1 || (kind != "album" && kind != "artist" && kind != "track") || !uuid.Valid(id) || count < 1 || count > 100 {
		httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("相似曲目的查询参数无效。", "The similar tracks query is invalid."))
		return
	}
	ids, err := h.service.Query(r.Context(), similar.Start{Kind: kind, ID: id}, count)
	if err != nil {
		writeQueryError(w, r, err)
		return
	}
	summaries, err := h.store.LoadTrackSummaries(r.Context(), ids)
	if err != nil {
		writeQueryError(w, r, err)
		return
	}
	tracks := make([]catalog.TrackSummary, 0, len(ids))
	for _, id := range ids {
		if t, ok := summaries[id]; ok && t.Present {
			tracks = append(tracks, t)
		}
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{"tracks": tracks})
}

func writeQueryError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, similar.ErrPending):
		httpserver.WriteError(w, r, 409, "sonic_pending", i18n.T("起点曲目正在等待声音分析。", "The starting tracks are awaiting sonic analysis."))
	case errors.Is(err, similar.ErrUnavailable):
		httpserver.WriteError(w, r, 503, "sonic_unavailable", i18n.T("声音分析不可用。", "Sonic analysis is unavailable."))
	case errors.Is(err, similar.ErrNotFound):
		httpserver.WriteError(w, r, 404, "not_found", i18n.T("找不到相似曲目的起点。", "The starting item was not found."))
	default:
		httpserver.WriteError(w, r, 503, "database_unavailable", i18n.T("无法加载相似曲目。", "Couldn't load similar tracks."))
	}
}
