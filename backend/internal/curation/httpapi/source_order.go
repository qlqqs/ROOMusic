package httpapi

import (
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func (h *Handlers) listSourceOrders(w http.ResponseWriter, r *http.Request, _ identity.User) {
	items, err := h.sources.ListOrders(r.Context())
	h.respond(w, r, map[string]any{"items": items}, err)
}

func (h *Handlers) setSourceOrder(w http.ResponseWriter, r *http.Request, _ identity.User) {
	var body struct {
		Version *int64   `json:"version"`
		Sources []string `json:"sources"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Version == nil || *body.Version < 0 || body.Sources == nil {
		h.respond(w, r, nil, operations.Invalid("invalid_input", i18n.T("请提供当前设置版本和完整的来源列表。", "Provide the current settings version and the complete list of sources.")))
		return
	}
	item, err := h.sources.SetOrder(r.Context(), r.PathValue("capability"), *body.Version, body.Sources)
	h.respond(w, r, item, err)
}
