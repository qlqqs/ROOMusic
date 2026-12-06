package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func (h *Handlers) WithAttachmentReader(read curation.AttachmentReader) *Handlers {
	h.readAttachment = read
	return h
}

func (h *Handlers) registerReleaseArtwork(mux *http.ServeMux) {
	const base = "/api/v1/releases/{id}"
	mux.HandleFunc("GET "+base+"/attachments", h.admin(h.listReleaseAttachments))
	mux.HandleFunc("GET "+base+"/external-cover", h.admin(h.externalCover))
	mux.HandleFunc("PUT "+base+"/artwork", h.admin(h.changeReleaseArtwork))
	mux.HandleFunc("PUT "+base+"/artwork/upload", h.admin(h.changeReleaseArtwork))
	mux.HandleFunc("DELETE "+base+"/artwork", h.admin(h.changeReleaseArtwork))
}

func artworkReleaseID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := strings.ToLower(r.PathValue("id"))
	if !uuid.Valid(id) {
		httpserver.WriteError(w, r, 400, "invalid_id", i18n.T("发行标识无效。", "The release ID is invalid."))
		return "", false
	}
	return id, true
}

func (h *Handlers) listReleaseAttachments(w http.ResponseWriter, r *http.Request, _ identity.User) {
	id, ok := artworkReleaseID(w, r)
	if !ok {
		return
	}
	out, err := h.writer.ReleaseAttachments(r.Context(), id)
	h.respond(w, r, out, err)
}

func (h *Handlers) externalCover(w http.ResponseWriter, r *http.Request, actor identity.User) {
	id, ok := artworkReleaseID(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	if len(q) != 3 || len(q["provider"]) != 1 || len(q["kind"]) != 1 || len(q["external_id"]) != 1 {
		httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("请提供来源、类型和外部编号。", "Provide the source, kind, and external ID."))
		return
	}
	s := curation.ReleaseArtworkSource{Source: "external", Provider: q.Get("provider"), Kind: q.Get("kind"), ExternalID: q.Get("external_id")}
	out, err := h.writer.PreviewExternalCover(curation.WithManualSourceActor(r.Context(), actor.ID), id, h.sources, s)
	h.respond(w, r, out, err)
}

func (h *Handlers) changeReleaseArtwork(w http.ResponseWriter, r *http.Request, actor identity.User) {
	id, ok := artworkReleaseID(w, r)
	if !ok {
		return
	}
	key, ok := operations.NormalizeKey(r.Header.Get("Idempotency-Key"))
	if !ok {
		httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("请求缺少 Idempotency-Key（UUID）。", "The request is missing an Idempotency-Key (UUID)."))
		return
	}
	var in struct {
		curation.ReleaseArtworkSource
		ExpectedRevision int64 `json:"expected_revision"`
	}
	var data []byte
	switch {
	case r.Method == http.MethodDelete:
		var body struct {
			ExpectedRevision int64 `json:"expected_revision"`
		}
		if _, ok := httpserver.DecodeCommand(w, r, &body); !ok {
			return
		}
		in.Source = "clear"
		in.ExpectedRevision = body.ExpectedRevision
	case strings.HasSuffix(r.URL.Path, "/upload"):
		var err error
		data, in.ExpectedRevision, err = readImageUpload(w, r)
		if err != nil {
			var large *http.MaxBytesError
			if errors.As(err, &large) {
				httpserver.WriteError(w, r, 413, "invalid_input", i18n.T("图片超过 16 MiB。", "The image exceeds 16 MiB."))
			} else {
				httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("请提供版本号和图片文件。", "Provide the revision and an image file."))
			}
			return
		}
		in.Source = "upload"
	default:
		if _, ok := httpserver.DecodeCommand(w, r, &in); !ok {
			return
		}
		if in.Source != "attachment" && in.Source != "external" {
			httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("请选择附图或外部来源。", "Select an attachment or external source."))
			return
		}
	}
	ctx := curation.WithManualSourceActor(r.Context(), actor.ID)
	result, err := h.writer.ChangeReleaseArtwork(ctx, id, in.ExpectedRevision, in.ReleaseArtworkSource, data, h.readAttachment, h.sources, operations.Spec{ActorID: actor.ID, Key: key, RequestID: r.Header.Get("X-Request-ID"), Origin: operations.EntryOrigin(ctx)})
	h.respond(w, r, result.Response, err)
}
