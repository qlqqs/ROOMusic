package httpapi

import (
	"net/http"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func (h *Handlers) registerDescriptionModel(mux *http.ServeMux) {
	for _, target := range []string{"release", "artist"} {
		for _, method := range []string{"GET", "POST"} {
			mux.HandleFunc(method+" /api/v1/"+target+"s/{id}/description-model", h.descriptionModel(target))
		}
	}
	for _, method := range []string{"GET", "POST", "DELETE"} {
		mux.HandleFunc(method+" /api/v1/admin/curation/description-model", h.descriptionModel(""))
	}
}

func (h *Handlers) descriptionModel(target string) http.HandlerFunc {
	return h.admin(func(w http.ResponseWriter, r *http.Request, u identity.User) {
		ctx := r.Context()
		id := strings.ToLower(r.PathValue("id"))
		if target != "" && !uuid.Valid(id) {
			httpserver.WriteError(w, r, 400, "invalid_id", i18n.T("介绍目标标识无效。", "The description target ID is invalid."))
			return
		}
		configured, reason, err := h.sources.ArtistWebConfiguration(ctx, u.ID)
		if err == nil {
			switch r.Method {
			case "POST":
				if reason != "" {
					err = operations.Conflict(reason, i18n.T("请检查管家模型和网页搜索设置。", "Check the Steward model and web search settings."))
				} else {
					err = h.writer.StartDescriptionModel(ctx, u.ID, target, id)
				}
			case "DELETE":
				err = h.writer.StopDescriptionModel(ctx)
			}
		}
		if err != nil {
			h.respond(w, r, nil, err)
			return
		}
		if r.Method != "GET" && h.model != nil {
			h.model.Wake()
		}
		var result any
		if target == "" {
			q, e := h.model.DescriptionModelQueue(ctx, configured)
			q.CanStart = q.CanStart && reason == ""
			result, err = q, e
		} else {
			s, e := h.writer.DescriptionModel(ctx, target, id)
			s.Configured = configured
			s.CanStart = s.CanStart && configured && reason == ""
			result, err = s, e
		}
		if err == nil && r.Method == "POST" {
			httpserver.WriteJSON(w, http.StatusAccepted, result)
			return
		}
		h.respond(w, r, result, err)
	})
}
