package httpapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// ArtistGovernanceHandlers 由 app 单独装配收藏解析端口，不给扫描或普通读取增加写能力。
type ArtistGovernanceHandlers struct {
	base     *Handlers
	commands *governance.ArtistGovernance
}

// NewArtistGovernance 返回艺人治理 handler；候选列表经 WithGovernance 传入的 Store 读取，没有传入时自建。
func NewArtistGovernance(database *sql.DB, guard *identity.Guard, logger *slog.Logger, resolution governance.ArtistResolutionRefresher, options ...Option) *ArtistGovernanceHandlers {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	base := &Handlers{database: database, guard: guard, governance: governance.NewStore(database), logger: logger}
	for _, option := range options {
		option(base)
	}
	return &ArtistGovernanceHandlers{base: base, commands: governance.NewArtistGovernance(resolution)}
}
func (h *ArtistGovernanceHandlers) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/artists/{id}/merge", h.merge)
	mux.HandleFunc("POST /api/v1/artists/{id}/split-preview", h.splitPreview)
	mux.HandleFunc("POST /api/v1/artists/{id}/split", h.split)
	mux.HandleFunc("PATCH /api/v1/artists/{id}/name", h.rename)
	mux.HandleFunc("POST /api/v1/artists/{id}/aliases", h.alias)
	mux.HandleFunc("DELETE /api/v1/artists/{id}/aliases/{alias_id}", h.alias)
	mux.HandleFunc("POST /api/v1/artists/{id}/candidate-ignore", h.ignore)
	mux.HandleFunc("GET /api/v1/artist-candidates", h.candidates)
}
func (h *ArtistGovernanceHandlers) authorize(w http.ResponseWriter, r *http.Request, write bool) (actorID, id, key string, ok bool) {
	if !h.base.guard.RequireSameOrigin(w, r) {
		return
	}
	actor, allowed := h.base.guard.RequireAdmin(w, r)
	if !allowed {
		return
	}
	actorID = actor.ID
	id = r.PathValue("id")
	if !uuid.Valid(id) {
		httpserver.WriteError(w, r, 400, "invalid_id", i18n.T("艺人标识无效。", "The artist ID is invalid."))
		return
	}
	id = strings.ToLower(id)
	if write {
		key, allowed = operations.NormalizeKey(r.Header.Get("Idempotency-Key"))
		if !allowed {
			httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("请求缺少 Idempotency-Key（UUID）。", "The request is missing an Idempotency-Key (UUID)."))
			return
		}
	}
	ok = true
	return
}
func decodeArtistCommand(w http.ResponseWriter, r *http.Request, destination any) bool {
	raw, ok := httpserver.DecodeCommand(w, r, destination)
	if !ok {
		return false
	}
	// auto 是明确清除意图，不接受带 null 的 name 伪装成没有字段。
	if rename, ok := destination.(*governance.ArtistRenameRequest); ok && rename.Mode == "auto" {
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(raw, &fields)
		if _, exists := fields["name"]; exists {
			httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("恢复自动名称时，请勿填写名称。", "Leave the name field empty when restoring the automatic name."))
			return false
		}
	}
	return true
}
func (h *ArtistGovernanceHandlers) run(w http.ResponseWriter, r *http.Request, actor, key, kind, fingerprint string, execute operations.Executor) {
	spec := operations.Spec{ActorID: actor, Key: key, Type: kind, Fingerprint: fingerprint, RequestID: r.Header.Get("X-Request-ID")}
	if kind == operations.TypeArtistCandidateIgnore {
		spec.Origin = operations.EntryOrigin(r.Context())
	}
	result, err := operations.Run(r.Context(), h.base.database, spec, execute)
	if err != nil {
		h.base.writeOperationError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, result.Response)
}
func (h *ArtistGovernanceHandlers) merge(w http.ResponseWriter, r *http.Request) {
	actor, id, key, ok := h.authorize(w, r, true)
	if !ok {
		return
	}
	var command governance.ArtistMergeRequest
	if !decodeArtistCommand(w, r, &command) {
		return
	}
	command.ArtistID = id
	if err := command.Normalize(); err != nil {
		h.base.writeOperationError(w, r, err)
		return
	}
	h.run(w, r, actor, key, operations.TypeArtistMerge, command.Fingerprint(), h.commands.MergeExecutor(command))
}
func (h *ArtistGovernanceHandlers) split(w http.ResponseWriter, r *http.Request) {
	actor, id, key, ok := h.authorize(w, r, true)
	if !ok {
		return
	}
	var command governance.ArtistSplitRequest
	if !decodeArtistCommand(w, r, &command) {
		return
	}
	command.ArtistID = id
	if err := command.Normalize(); err != nil {
		h.base.writeOperationError(w, r, err)
		return
	}
	h.run(w, r, actor, key, operations.TypeArtistSplit, command.Fingerprint(), h.commands.SplitExecutor(command))
}
func (h *ArtistGovernanceHandlers) rename(w http.ResponseWriter, r *http.Request) {
	actor, id, key, ok := h.authorize(w, r, true)
	if !ok {
		return
	}
	var command governance.ArtistRenameRequest
	if !decodeArtistCommand(w, r, &command) {
		return
	}
	command.ArtistID = id
	if err := command.Normalize(); err != nil {
		h.base.writeOperationError(w, r, err)
		return
	}
	h.run(w, r, actor, key, operations.TypeArtistRename, command.Fingerprint(), h.commands.RenameExecutor(command))
}
func (h *ArtistGovernanceHandlers) alias(w http.ResponseWriter, r *http.Request) {
	actor, id, key, ok := h.authorize(w, r, true)
	if !ok {
		return
	}
	command := governance.ArtistAliasRequest{ArtistID: id, AliasID: r.PathValue("alias_id")}
	if r.Method == http.MethodDelete {
		var body struct {
			ExpectedRevision int64 `json:"expected_revision"`
		}
		if !decodeArtistCommand(w, r, &body) {
			return
		}
		command.ExpectedRevision = body.ExpectedRevision
	} else if !decodeArtistCommand(w, r, &command) {
		return
	}
	if err := command.Normalize(); err != nil {
		h.base.writeOperationError(w, r, err)
		return
	}
	h.run(w, r, actor, key, command.Kind(), command.Fingerprint(), h.commands.AliasExecutor(command))
}
func (h *ArtistGovernanceHandlers) ignore(w http.ResponseWriter, r *http.Request) {
	actor, id, key, ok := h.authorize(w, r, true)
	if !ok {
		return
	}
	var command governance.ArtistCandidateIgnoreRequest
	if !decodeArtistCommand(w, r, &command) {
		return
	}
	command.ArtistID = id
	if err := command.Normalize(); err != nil {
		h.base.writeOperationError(w, r, err)
		return
	}
	h.run(w, r, actor, key, operations.TypeArtistCandidateIgnore, command.Fingerprint(), h.commands.CandidateIgnoreExecutor(command))
}
func (h *ArtistGovernanceHandlers) splitPreview(w http.ResponseWriter, r *http.Request) {
	_, id, _, ok := h.authorize(w, r, false)
	if !ok {
		return
	}
	var scope governance.ArtistSplitScope
	if !decodeArtistCommand(w, r, &scope) {
		return
	}
	if err := scope.Normalize(); err != nil {
		h.base.writeOperationError(w, r, err)
		return
	}
	preview, err := governance.PreviewArtistSplit(r.Context(), h.base.database, id, scope)
	if err != nil {
		h.readError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, 200, preview)
}
func (h *ArtistGovernanceHandlers) candidates(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.base.guard.RequireAdmin(w, r); !ok {
		return
	}
	ignored, err := catalogReadEnum(r, "ignored", "false", "true", "false")
	if err != nil {
		httpserver.WriteError(w, r, 400, "invalid_filter", i18n.T("候选筛选条件无效。", "The candidate filter is invalid."))
		return
	}
	kind, err := catalogReadEnum(r, "kind", "name", "name", "same_external", "identity")
	if err != nil || (ignored == "true" && kind != "name") {
		httpserver.WriteError(w, r, 400, "invalid_filter", i18n.T("候选筛选条件无效。", "The candidate filter is invalid."))
		return
	}
	page, size, err := httpserver.ParsePagination(r, 50, 100)
	if err != nil {
		httpserver.WriteError(w, r, 400, "invalid_pagination", i18n.T("分页参数无效。", "The pagination parameters are invalid."))
		return
	}
	result, err := h.base.governance.ReadArtistCandidateQueue(r.Context(), kind, ignored == "true", page, size)
	if err != nil {
		h.readError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, 200, result)
}
func (h *ArtistGovernanceHandlers) readError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, governance.ErrArtistPreviewPreparing) {
		w.Header().Set("Retry-After", "3")
		httpserver.WriteError(w, r, 503, "artist_catalog_preparing", i18n.T("艺人资料正在整理。", "Artist information is being updated."))
		return
	}
	var failure *operations.Failure
	if errors.As(err, &failure) {
		h.base.writeOperationError(w, r, err)
		return
	}
	if !httpserver.ClientCanceled(r) {
		h.base.logger.Error("read artist governance", "request_id", r.Header.Get("X-Request-ID"), "error", err)
	}
	httpserver.WriteError(w, r, 503, "database_unavailable", i18n.T("服务暂时不可用。", "The service is temporarily unavailable."))
}
