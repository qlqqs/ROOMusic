package httpapi

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/subsonic/auth"
)

func (h *Handlers) apiKeys(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && !h.guard.RequireSameOrigin(w, r) {
		return
	}
	user, err := h.guard.Authenticate(r)
	if err != nil {
		h.guard.WriteUnauthenticated(w, r)
		return
	}
	if r.Method != http.MethodPost {
		keys, err := h.service.APIKeys(r.Context(), user.ID)
		if err != nil {
			unavailable(w, r)
			return
		}
		httpserver.WriteJSON(w, 200, struct {
			Items []auth.APIKey `json:"items"`
		}{keys})
		return
	}
	var input struct {
		Name string `json:"name"`
	}
	if _, ok := httpserver.DecodeCommand(w, r, &input); !ok {
		return
	}
	key, err := h.service.CreateAPIKey(r.Context(), user.ID, input.Name)
	switch {
	case errors.Is(err, auth.ErrKeyName):
		httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("名称须为 1 至 64 个字符。", "The name must be 1 to 64 characters."))
	case err != nil:
		unavailable(w, r)
	default:
		httpserver.WriteJSON(w, 201, key)
	}
}

func (h *Handlers) apiKey(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete && !h.guard.RequireSameOrigin(w, r) {
		return
	}
	user, err := h.guard.Authenticate(r)
	if err != nil {
		h.guard.WriteUnauthenticated(w, r)
		return
	}
	id := r.PathValue("id")
	var value string
	switch {
	case !uuid.Valid(id):
		err = sql.ErrNoRows
	case r.Method == http.MethodDelete:
		err = h.service.RevokeAPIKey(r.Context(), user.ID, id)
	default:
		value, err = h.service.RevealAPIKey(r.Context(), user.ID, id)
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		httpserver.WriteError(w, r, 404, "not_found", i18n.T("密钥不存在。", "API key not found."))
	case err != nil:
		unavailable(w, r)
	case r.Method == http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
	default:
		httpserver.WriteJSON(w, 200, struct {
			Secret string `json:"secret"`
		}{value})
	}
}
