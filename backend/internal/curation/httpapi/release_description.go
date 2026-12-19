package httpapi

import (
	"net/http"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func (h *Handlers) releaseDescription(w http.ResponseWriter, r *http.Request, user identity.User) {
	id := strings.ToLower(r.PathValue("id"))
	if !uuid.Valid(id) {
		httpserver.WriteError(w, r, 400, "invalid_id", i18n.T("发行标识无效。", "The release ID is invalid."))
		return
	}
	key, ok := operations.NormalizeKey(r.Header.Get("Idempotency-Key"))
	if !ok {
		httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("请求缺少 Idempotency-Key（UUID）。", "The request is missing an Idempotency-Key header with a UUID."))
		return
	}
	cmd := curation.ReleaseEditRequest{ReleaseID: id, ActorID: user.ID, Key: key, RequestID: r.Header.Get("X-Request-ID")}
	var revision struct {
		Lang             string `json:"lang"`
		ExpectedRevision int64  `json:"expected_revision"`
	}
	var body struct {
		Text             string `json:"text"`
		Lang             string `json:"lang"`
		ExpectedRevision int64  `json:"expected_revision"`
	}
	if r.Method == http.MethodPut {
		if _, ok := httpserver.DecodeCommand(w, r, &body); !ok {
			return
		}
		cmd.ExpectedRevision = body.ExpectedRevision
	} else {
		if _, ok := httpserver.DecodeCommand(w, r, &revision); !ok {
			return
		}
		cmd.ExpectedRevision = revision.ExpectedRevision
	}
	var result operations.Result
	var err error
	if r.Method == http.MethodPut {
		result, err = h.writer.PutReleaseDescription(r.Context(), cmd, body.Text, body.Lang)
	} else {
		result, err = h.writer.RejectReleaseDescription(r.Context(), cmd, revision.Lang)
	}
	h.respond(w, r, result.Response, err)
}
