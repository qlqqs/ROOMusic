// Package httpapi 提供自动整理的管理员读取、开关与撤销接口。
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/shortcache"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type Matcher interface {
	PluginCandidates(context.Context, string, string, string, string, string) (curation.PluginCandidates, error)
	PreviewConflictExternal(context.Context, curation.ExternalMatchInput, string) (curation.ExternalMatchPreview, error)
	SelectExternal(context.Context, curation.ExternalMatchInput, string, string, operations.Origin, string) (curation.ExternalMatchResult, error)
	SelectMatch(context.Context, string, string, string, curation.MatchChoice) (curation.ReleaseMatchResult, error)
}
type ProgressResponse struct {
	curation.Progress
	Model curation.ModelProgress `json:"model"`
}

type Handlers struct {
	progressCache        shortcache.Cache[ProgressResponse]
	classificationsCache shortcache.Cache[curation.Classifications]
	changed              func()
	readAttachment       curation.AttachmentReader
	redo                 *curation.RedoRunner
	candidates           curation.ExceptionResolver
	matcher              Matcher
	model                curation.ModelScheduler
	program              curation.ProgramStatus
	versions             curation.RuleVersions
	sources              *curation.Sources
	writer               *curation.Writer
	reverter             *curation.Reverter
	guard                *identity.Guard
	logger               *slog.Logger
}

func New(writer *curation.Writer, reverter *curation.Reverter, sources *curation.Sources, program curation.ProgramStatus, model curation.ModelScheduler, matcher Matcher, candidates curation.ExceptionResolver, versions curation.RuleVersions, guard *identity.Guard, logger *slog.Logger) *Handlers {
	return &Handlers{progressCache: shortcache.Cache[ProgressResponse]{TTL: curation.ProgressCacheTTL}, changed: func() {}, candidates: candidates, model: model, matcher: matcher, sources: sources, writer: writer, reverter: reverter, program: program, versions: versions, guard: guard, logger: logger}
}

func (h *Handlers) WithRedoRunner(redo *curation.RedoRunner) *Handlers {
	h.redo = redo
	return h
}

// WithChangeObserver 登记管理员写请求处理完后的通知，供装配层让依赖整理状态的缓存失效。
func (h *Handlers) WithChangeObserver(changed func()) *Handlers {
	h.changed = changed
	return h
}

func (h *Handlers) Register(mux *http.ServeMux) {
	h.registerCorrectionSummary(mux)
	h.registerArtistMedia(mux)
	mux.HandleFunc("PUT /api/v1/releases/{id}/description", h.admin(h.releaseDescription))
	mux.HandleFunc("POST /api/v1/releases/{id}/description/reject", h.admin(h.releaseDescription))
	h.registerReleaseArtwork(mux)
	const base = "/api/v1/admin/curation"
	if h.redo != nil {
		mux.HandleFunc("GET "+base+"/redo/preview", h.admin(h.redoPreview))
		mux.HandleFunc("POST "+base+"/redo-runs", h.admin(h.startRedo))
		mux.HandleFunc("POST "+base+"/redo-runs/{id}/cancel", h.admin(h.cancelRedo))
	}
	// 整理艺人复用原有候选决策地址，核对例外所属艺人和工具。
	mux.HandleFunc("POST "+base+"/exceptions/{id}/accept", h.admin(h.decideArtistCandidate))
	mux.HandleFunc("POST "+base+"/exceptions/{id}/decline", h.admin(h.decideArtistCandidate))
	mux.HandleFunc("GET "+base+"/corrections", h.admin(func(w http.ResponseWriter, r *http.Request, _ identity.User) {
		page, size, ok := pagination(w, r)
		if !ok {
			return
		}
		rows, err := h.writer.FilteredCorrections(r.Context(), r.URL.Query().Get("release_id"), page, size, r.URL.Query()["state"]...)
		h.respond(w, r, rows, err)
	}))
	mux.HandleFunc("POST "+base+"/corrections/revert", h.admin(func(w http.ResponseWriter, r *http.Request, actor identity.User) {
		var body struct {
			Cursor  string `json:"cursor"`
			Scope   string `json:"scope"`
			Release string `json:"release_id"`
		}
		if !decode(w, r, &body) {
			return
		}
		if !(body.Scope == apicontract.CorrectionRevertAll && body.Release == "" || (body.Scope == apicontract.CorrectionRevertRelease || body.Scope == "") && uuid.Valid(body.Release)) {
			h.respond(w, r, nil, operations.Invalid("invalid_input", i18n.T("请选择全部发行或指定一项发行。", "Select all releases or specify a single release.")))
			return
		}
		result, err := h.reverter.RevertCorrections(r.Context(), actor.ID, r.Header.Get("Idempotency-Key"), body.Release, body.Cursor, r.Header.Get("X-Request-ID"))
		h.respond(w, r, result, err)
	}))
	mux.HandleFunc("POST "+base+"/corrections/retry", h.admin(h.retryCorrection("")))
	mux.HandleFunc("POST "+base+"/corrections/redo", h.admin(h.retryCorrection(apicontract.CorrectionRetryAll)))
	mux.HandleFunc("POST "+base+"/releases/{id}/correction", h.admin(h.retryCorrection("")))
	mux.HandleFunc("GET "+base+"/releases/{id}/plugin-candidates", h.admin(func(w http.ResponseWriter, r *http.Request, actor identity.User) {
		q := r.URL.Query()
		rows, err := h.matcher.PluginCandidates(r.Context(), r.PathValue("id"), q.Get("source"), q.Get("title"), q.Get("artist"), actor.ID)
		h.respond(w, r, rows, err)
	}))
	mux.HandleFunc("GET "+base+"/relaxed-matches/counts", h.admin(func(w http.ResponseWriter, r *http.Request, _ identity.User) {
		counts, err := h.writer.RelaxedMatchCounts(r.Context())
		h.respond(w, r, counts, err)
	}))
	mux.HandleFunc("GET "+base+"/relaxed-matches", h.admin(func(w http.ResponseWriter, r *http.Request, _ identity.User) {
		page, size, ok := pagination(w, r)
		if !ok {
			return
		}
		scope := r.URL.Query().Get("scope")
		if scope == "" {
			scope = apicontract.RelaxedMatchAll
		}
		rows, err := h.writer.ReleaseRelaxedMatches(r.Context(), r.URL.Query().Get("release_id"), scope, page, size)
		h.respond(w, r, rows, err)
	}))
	mux.HandleFunc("POST "+base+"/relaxed-matches/revert", h.admin(func(w http.ResponseWriter, r *http.Request, actor identity.User) {
		var body struct {
			Scope  string `json:"scope"`
			Cursor string `json:"cursor"`
		}
		if !decode(w, r, &body) {
			return
		}
		result, err := h.reverter.RevertRelaxedMatches(r.Context(), actor.ID, r.Header.Get("Idempotency-Key"), body.Scope, body.Cursor, r.Header.Get("X-Request-ID"))
		h.respond(w, r, result, err)
	}))
	mux.HandleFunc("GET "+base+"/conflicts", h.admin(h.matchList(false)))
	mux.HandleFunc("GET "+base+"/unmatched", h.admin(h.matchList(true)))
	mux.HandleFunc("POST "+base+"/releases/{id}/external-match/preview", h.admin(h.externalMatch(true)))
	mux.HandleFunc("POST "+base+"/releases/{id}/external-match", h.admin(h.externalMatch(false)))
	mux.HandleFunc("POST "+base+"/verifications/{pending_item_id}/decision", h.admin(func(w http.ResponseWriter, r *http.Request, actor identity.User) {
		var in curation.VerificationDecision
		if !decode(w, r, &in) {
			return
		}
		result, err := h.writer.DecideVerification(r.Context(), r.PathValue("pending_item_id"), actor.ID, r.Header.Get("Idempotency-Key"), in, r.Header.Get("X-Request-ID"))
		h.respond(w, r, result, err)
	}))
	mux.HandleFunc("POST "+base+"/releases/{id}/match-dismissal", h.admin(func(w http.ResponseWriter, r *http.Request, actor identity.User) {
		var in curation.MatchDismissal
		if !decode(w, r, &in) {
			return
		}
		result, err := h.writer.DismissMatchConflict(r.Context(), r.PathValue("id"), actor.ID, r.Header.Get("Idempotency-Key"), in, r.Header.Get("X-Request-ID"))
		h.respond(w, r, result, err)
	}))
	mux.HandleFunc("POST "+base+"/releases/{id}/match-selection", h.admin(func(w http.ResponseWriter, r *http.Request, actor identity.User) {
		var in curation.MatchChoice
		if !decode(w, r, &in) {
			return
		}
		result, err := h.matcher.SelectMatch(r.Context(), r.PathValue("id"), actor.ID, r.Header.Get("Idempotency-Key"), in)
		h.respond(w, r, result, err)
	}))
	mux.HandleFunc("POST "+base+"/releases/{id}/adopt-name", h.admin(func(w http.ResponseWriter, r *http.Request, actor identity.User) {
		var in curation.AdoptName
		if !decode(w, r, &in) {
			return
		}
		result, err := h.writer.AdoptName(r.Context(), r.PathValue("id"), actor.ID, r.Header.Get("Idempotency-Key"), in)
		h.respond(w, r, result, err)
	}))
	mux.HandleFunc("POST "+base+"/releases/{id}/adopt-names", h.admin(func(w http.ResponseWriter, r *http.Request, actor identity.User) {
		var in struct {
			Items []curation.AdoptName `json:"items"`
		}
		if !decode(w, r, &in) {
			return
		}
		result, err := h.writer.AdoptNames(r.Context(), r.PathValue("id"), actor.ID, r.Header.Get("Idempotency-Key"), r.Header.Get("X-Request-ID"), in.Items)
		h.respond(w, r, result, err)
	}))
	mux.HandleFunc("GET "+base+"/sources", h.admin(h.listSources))
	mux.HandleFunc("GET "+base+"/source-order", h.admin(h.listSourceOrders))
	mux.HandleFunc("PUT "+base+"/source-order/{capability}", h.admin(h.setSourceOrder))
	mux.HandleFunc("PUT "+base+"/sources/{id}", h.admin(h.setSource))
	mux.HandleFunc("PUT "+base+"/sources/{id}/keys/{name}", h.admin(h.setSourceKey))
	mux.HandleFunc("DELETE "+base+"/sources/{id}/keys/{name}", h.admin(h.clearSourceKey))
	mux.HandleFunc("GET "+base+"/classifications", h.admin(h.classifications))
	mux.HandleFunc("GET "+base+"/releases/{id}/match-results", h.admin(h.releaseMatchResults))
	mux.HandleFunc("GET "+base+"/releases/{id}/match-candidates/{external_id}", h.admin(h.matchCandidateEvidence))
	mux.HandleFunc("POST "+base+"/releases/{id}/recheck", h.admin(h.recheckUnlisted))
	mux.HandleFunc("POST "+base+"/musicbrainz/fields/backfill", h.admin(h.retryCuration("musicbrainz_fields")))
	mux.HandleFunc("POST "+base+"/requery", h.admin(h.requery))
	mux.HandleFunc("POST "+base+"/judgements/redo", h.admin(h.redoJudgements))
	mux.HandleFunc("POST "+base+"/recheck", h.admin(h.retryCuration("releases")))
	mux.HandleFunc("GET "+base+"/shelved", h.admin(func(w http.ResponseWriter, r *http.Request, _ identity.User) {
		page, size, ok := pagination(w, r)
		if !ok {
			return
		}
		result, err := h.writer.ShelvedItems(r.Context(), page, size)
		h.respond(w, r, result, err)
	}))
	mux.HandleFunc("POST "+base+"/shelved/retry", h.admin(h.retryCuration("shelved")))
	mux.HandleFunc("POST "+base+"/shelved/{id}/retry", h.admin(h.retryCuration("")))
	mux.HandleFunc("GET "+base+"/progress", h.admin(h.progress))
	mux.HandleFunc("POST "+base+"/model/retry", h.admin(func(w http.ResponseWriter, r *http.Request, _ identity.User) {
		p, err := h.model.RetryModel(r.Context())
		h.respond(w, r, p, err)
	}))
	mux.HandleFunc("GET "+base+"/settings", h.admin(h.settings))
	mux.HandleFunc("PUT "+base+"/settings", h.admin(h.setSettings))
	mux.HandleFunc("GET "+base+"/batches", h.admin(h.batches))
	mux.HandleFunc("GET "+base+"/batches/{id}", h.admin(h.batch))
	mux.HandleFunc("POST "+base+"/reverts", h.admin(h.revert))
	mux.HandleFunc("GET "+base+"/suppressions", h.admin(h.suppressions))
	mux.HandleFunc("DELETE "+base+"/suppressions/{id}", h.admin(h.clearSuppression))
}

func (h *Handlers) decideArtistCandidate(w http.ResponseWriter, r *http.Request, actor identity.User) {
	id := r.PathValue("id")
	err := h.writer.CheckArtistCandidate(r.Context(), id)
	if err != nil {
		h.respond(w, r, nil, err)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/accept") {
		e, err := h.candidates.Accept(r.Context(), id, actor.ID, r.Header.Get("X-Request-ID"))
		h.respond(w, r, map[string]any{"exception": e, "operation_ids": e.OperationIDs}, err)
		return
	}
	e, err := h.candidates.Decline(r.Context(), id, actor.ID)
	h.respond(w, r, map[string]any{"exception": e}, err)
}

func (h *Handlers) admin(handle func(http.ResponseWriter, *http.Request, identity.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !h.guard.RequireSameOrigin(w, r) {
			return
		}
		actor, ok := h.guard.RequireAdmin(w, r)
		if ok {
			handle(w, r, actor)
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				h.progressCache.Invalidate()
				h.changed()
			}
		}
	}
}

func (h *Handlers) respond(w http.ResponseWriter, r *http.Request, result any, err error) {
	if err == nil {
		if result == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		httpserver.WriteJSON(w, http.StatusOK, result)
		return
	}
	var active *curation.RedoRunning
	if errors.As(err, &active) {
		_, _, message := operations.Problem(active)
		httpserver.WriteJSON(w, http.StatusConflict, map[string]any{"error": map[string]any{"code": "redo_running", "message": message.In(i18n.FromContext(r.Context())), "details": apicontract.RedoRunResult{Run: active.Run}}, "request_id": w.Header().Get("X-Request-ID")})
		return
	}
	status, code, message := operations.Problem(err)
	var failure *operations.Failure
	if !errors.As(err, &failure) && !errors.Is(err, operations.ErrOperationFailed) {
		status, code, message = http.StatusServiceUnavailable, "database_unavailable", i18n.T("服务暂时不可用。", "The service is temporarily unavailable.")
	}
	if curation.IsSourceUnavailable(err) {
		status, code, message = http.StatusServiceUnavailable, "source_unavailable", i18n.T("外部来源暂不可用。", "The external source is temporarily unavailable.")
	}
	if status >= 500 && !httpserver.ClientCanceled(r) {
		h.logger.ErrorContext(r.Context(), "自动整理请求失败", "request_id", r.Header.Get("X-Request-ID"), "error", err)
	}
	if failure != nil && len(failure.Details) > 0 {
		httpserver.WriteErrorDetails(w, r, status, code, message, failure.Details)
		return
	}
	httpserver.WriteError(w, r, status, code, message)
}

func decode(w http.ResponseWriter, r *http.Request, body any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if decoder.Decode(body) != nil || decoder.Decode(new(any)) != io.EOF {
		httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_json", i18n.T("请求格式无效。", "The request format is invalid."))
		return false
	}
	return true
}

func (h *Handlers) recheckUnlisted(w http.ResponseWriter, r *http.Request, _ identity.User) {
	if err := h.writer.RecheckUnlisted(r.Context(), r.PathValue("id")); err != nil {
		h.respond(w, r, nil, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (h *Handlers) requery(w http.ResponseWriter, r *http.Request, actor identity.User) {
	var body struct {
		Scope string `json:"scope"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Scope != apicontract.RequeryAll {
		h.respond(w, r, nil, operations.Invalid("invalid_input", i18n.T("请选择重新查询全部发行。", "Select the option to look up all releases again.")))
		return
	}
	count, err := h.writer.RequeryAll(r.Context(), actor.ID, r.Header.Get("Idempotency-Key"))
	h.respond(w, r, map[string]int{"count": count}, err)
}

func (h *Handlers) retryCorrection(scope string) func(http.ResponseWriter, *http.Request, identity.User) {
	return func(w http.ResponseWriter, r *http.Request, actor identity.User) {
		target := scope
		if id := r.PathValue("id"); id != "" {
			if !uuid.Valid(id) {
				h.respond(w, r, nil, operations.Invalid("invalid_id", i18n.T("发行编号无效。", "The release ID is invalid.")))
				return
			}
			target = id
		}
		count, err := h.writer.RetryCorrections(r.Context(), actor.ID, r.Header.Get("Idempotency-Key"), target)
		if err == nil {
			h.model.Wake()
		}
		h.respond(w, r, map[string]int{"count": count}, err)
	}
}

func (h *Handlers) redoJudgements(w http.ResponseWriter, r *http.Request, actor identity.User) {
	var body struct {
		Mode string `json:"mode"`
	}
	if !decode(w, r, &body) {
		return
	}
	result, err := h.writer.RedoJudgements(r.Context(), actor.ID, r.Header.Get("Idempotency-Key"), body.Mode)
	if err == nil && result.Count > 0 {
		h.model.Wake()
	}
	h.respond(w, r, result, err)
}

func (h *Handlers) retryCuration(scope string) func(http.ResponseWriter, *http.Request, identity.User) {
	return func(w http.ResponseWriter, r *http.Request, actor identity.User) {
		target := scope
		if scope == "" {
			target = r.PathValue("id")
			if !uuid.Valid(target) {
				h.respond(w, r, nil, operations.Invalid("invalid_input", i18n.T("待定项编号无效。", "The pending item ID is invalid.")))
				return
			}
		}
		count, err := h.writer.RetryCuration(r.Context(), actor.ID, r.Header.Get("Idempotency-Key"), target)
		h.respond(w, r, map[string]int{"count": count}, err)
	}
}

func (h *Handlers) classifications(w http.ResponseWriter, r *http.Request, _ identity.User) {
	rev, err := h.writer.ClassificationRevision(r.Context())
	if err != nil {
		h.respond(w, r, nil, err)
		return
	}
	result, err := h.classificationsCache.Get(strconv.FormatInt(rev, 10), func() (curation.Classifications, error) {
		// 读取由同时到达的请求共用，发起者离开时不取消。
		return h.writer.Classifications(context.WithoutCancel(r.Context()), h.versions)
	})
	h.respond(w, r, result, err)
}

func (h *Handlers) progress(w http.ResponseWriter, r *http.Request, _ identity.User) {
	key, err := h.writer.ProgressCacheKey(r.Context(), h.program, h.sources)
	if err != nil {
		h.respond(w, r, nil, err)
		return
	}
	result, err := h.progressCache.Get(key, func() (ProgressResponse, error) {
		// 读取由同时到达的请求共用，发起者离开时不取消。
		return h.ReadProgress(context.WithoutCancel(r.Context()))
	})
	h.respond(w, r, result, err)
}

// ReadProgress 读取当前调度与队列快照，供进度接口和整理验收共用。
func (h *Handlers) ReadProgress(ctx context.Context) (ProgressResponse, error) {
	model, err := h.model.ModelStatus(ctx)
	if err != nil {
		return ProgressResponse{}, err
	}
	p, err := h.writer.ProgressWithWaiting(ctx, h.versions.ExternalMatchRule, h.program, model.Items.WaitingModel)
	return ProgressResponse{p, model}, err
}

func (h *Handlers) settings(w http.ResponseWriter, r *http.Request, _ identity.User) {
	s, err := h.writer.Settings(r.Context())
	h.respond(w, r, s, err)
}

func (h *Handlers) setSettings(w http.ResponseWriter, r *http.Request, actor identity.User) {
	var body struct {
		Enabled            *bool           `json:"enabled"`
		Paused             *bool           `json:"paused"`
		ModelConcurrency   json.RawMessage `json:"model_concurrency"`
		CorrectionEnabled  *bool           `json:"correction_enabled"`
		CorrectionPaused   *bool           `json:"correction_paused"`
		JudgementEnabled   *bool           `json:"judgement_enabled"`
		JudgementPaused    *bool           `json:"judgement_paused"`
		DescriptionEnabled *bool           `json:"description_enabled"`
		DescriptionPaused  *bool           `json:"description_paused"`
		Model              json.RawMessage `json:"model"`
		DailyTokenLimit    json.RawMessage `json:"daily_token_limit"`
		MaxRequestTokens   json.RawMessage `json:"max_request_tokens"`
		MaxOutputTokens    json.RawMessage `json:"max_output_tokens"`
	}
	if !decode(w, r, &body) {
		return
	}
	patch := curation.ModelSettingsPatch{
		CorrectionEnabled: body.CorrectionEnabled, CorrectionPaused: body.CorrectionPaused,
		JudgementEnabled: body.JudgementEnabled, JudgementPaused: body.JudgementPaused,
		DescriptionEnabled: body.DescriptionEnabled, DescriptionPaused: body.DescriptionPaused,
	}
	if body.ModelConcurrency != nil && (json.Unmarshal(body.ModelConcurrency, &patch.ModelConcurrency) != nil || patch.ModelConcurrency == nil) {
		h.respond(w, r, nil, operations.Invalid("invalid_input", i18n.T("模型并发数必须是 1 到 16 的整数。", "The number of concurrent model requests must be an integer from 1 to 16.")))
		return
	}
	if body.Model != nil && (json.Unmarshal(body.Model, &patch.Model) != nil || patch.Model == nil || strings.IndexByte(*patch.Model, 0) >= 0) {
		h.respond(w, r, nil, operations.Invalid("invalid_input", i18n.T("模型名称无效。", "The model name is invalid.")))
		return
	}
	patch.SetDailyTokenLimit = body.DailyTokenLimit != nil
	if patch.SetDailyTokenLimit && json.Unmarshal(body.DailyTokenLimit, &patch.DailyTokenLimit) != nil {
		h.respond(w, r, nil, operations.Invalid("invalid_input", i18n.T("每日用量上限无效。", "The daily usage limit is invalid.")))
		return
	}
	if body.MaxRequestTokens != nil && (json.Unmarshal(body.MaxRequestTokens, &patch.MaxRequestTokens) != nil || patch.MaxRequestTokens == nil) {
		h.respond(w, r, nil, operations.Invalid("invalid_input", i18n.T("单次发送上限须为正整数。", "The per-request limit must be a positive integer.")))
		return
	}
	patch.SetMaxOutputTokens = body.MaxOutputTokens != nil
	if patch.SetMaxOutputTokens && json.Unmarshal(body.MaxOutputTokens, &patch.MaxOutputTokens) != nil {
		h.respond(w, r, nil, operations.Invalid("invalid_input", i18n.T("单次最多回复须为 1 到 1,000,000,000,000 的整数。", "The max reply per request must be a whole number from 1 to 1,000,000,000,000.")))
		return
	}
	s, err := h.writer.UpdateModelSettings(r.Context(), actor.ID, body.Enabled, body.Paused, patch)
	if err == nil {
		h.model.Wake()
	}
	h.respond(w, r, s, err)
}

func decodeEnabled(w http.ResponseWriter, r *http.Request, message i18n.Text) (bool, bool) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !decode(w, r, &body) {
		return false, false
	}
	if body.Enabled == nil {
		httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_input", message)
		return false, false
	}
	return *body.Enabled, true
}

func (h *Handlers) listSources(w http.ResponseWriter, r *http.Request, _ identity.User) {
	items, err := h.sources.List(r.Context())
	h.respond(w, r, map[string]any{"items": items}, err)
}

func (h *Handlers) setSource(w http.ResponseWriter, r *http.Request, actor identity.User) {
	enabled, ok := decodeEnabled(w, r, i18n.T("请指定是否启用此外部来源。", "Specify whether to enable this external source."))
	if !ok {
		return
	}
	item, err := h.sources.SetEnabled(r.Context(), r.PathValue("id"), actor.ID, enabled)
	h.respond(w, r, item, err)
}

func (h *Handlers) setSourceKey(w http.ResponseWriter, r *http.Request, actor identity.User) {
	var body struct {
		Key string `json:"key"`
	}
	if !decode(w, r, &body) {
		return
	}
	item, err := h.sources.SetKey(r.Context(), r.PathValue("id"), r.PathValue("name"), actor.ID, body.Key)
	h.respondSourceKey(w, r, item, err)
}

func (h *Handlers) clearSourceKey(w http.ResponseWriter, r *http.Request, actor identity.User) {
	item, err := h.sources.ClearKey(r.Context(), r.PathValue("id"), r.PathValue("name"), actor.ID)
	h.respondSourceKey(w, r, item, err)
}

func (h *Handlers) respondSourceKey(w http.ResponseWriter, r *http.Request, item curation.SourceSettings, err error) {
	if err == nil {
		h.logger.InfoContext(r.Context(), "外部源密钥设置已更新", "event", "curation.source.key_changed", "module", "curation", "source", item.ID, "key_name", r.PathValue("name"), "configured", r.Method == http.MethodPut)
	}
	h.respond(w, r, item, err)
}

func pagination(w http.ResponseWriter, r *http.Request) (int, int, bool) {
	page, size, err := httpserver.ParsePagination(r, 50, 100)
	if err != nil {
		httpserver.WriteError(w, r, 400, "invalid_pagination", i18n.T("分页参数无效。", "The pagination parameters are invalid."))
		return 0, 0, false
	}
	return page, size, true
}

func pageResponse(items any, page, size int, total int64) any {
	return map[string]any{"items": items, "pagination": map[string]any{"page": page, "page_size": size, "total": total}}
}

func (h *Handlers) batches(w http.ResponseWriter, r *http.Request, _ identity.User) {
	page, size, ok := pagination(w, r)
	if !ok {
		return
	}
	items, total, err := h.writer.Batches(r.Context(), page, size)
	h.respond(w, r, pageResponse(items, page, size, total), err)
}

func (h *Handlers) batch(w http.ResponseWriter, r *http.Request, _ identity.User) {
	b, err := h.writer.Batch(r.Context(), r.PathValue("id"))
	h.respond(w, r, b, err)
}

func (h *Handlers) revert(w http.ResponseWriter, r *http.Request, actor identity.User) {
	key, ok := operations.NormalizeKey(r.Header.Get("Idempotency-Key"))
	if !ok {
		httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("请求缺少 Idempotency-Key（UUID）。", "The request is missing an Idempotency-Key header with a UUID."))
		return
	}
	var body struct {
		Scope  curation.Scope `json:"scope"`
		Cursor string         `json:"cursor"`
	}
	if !decode(w, r, &body) {
		return
	}
	result, err := h.reverter.RevertScope(r.Context(), actor.ID, body.Scope, body.Cursor, key, r.Header.Get("X-Request-ID"))
	h.respond(w, r, result, err)
}

func (h *Handlers) suppressions(w http.ResponseWriter, r *http.Request, _ identity.User) {
	page, size, ok := pagination(w, r)
	if !ok {
		return
	}
	items, total, err := h.writer.Suppressions(r.Context(), r.URL.Query().Get("release_id"), page, size)
	h.respond(w, r, pageResponse(items, page, size, total), err)
}

func (h *Handlers) clearSuppression(w http.ResponseWriter, r *http.Request, _ identity.User) {
	h.respond(w, r, nil, h.writer.ClearSuppression(r.Context(), r.PathValue("id")))
}

func (h *Handlers) releaseMatchResults(w http.ResponseWriter, r *http.Request, _ identity.User) {
	details, err := h.sources.ReleaseMatchDetails(r.Context(), r.PathValue("id"))
	h.respond(w, r, details, err)
}

func (h *Handlers) matchCandidateEvidence(w http.ResponseWriter, r *http.Request, _ identity.User) {
	page, size, err := httpserver.ParsePagination(r, 20, 100)
	if err != nil {
		h.respond(w, r, nil, operations.Invalid("invalid_input", i18n.T("曲目分页参数无效。", "The track pagination parameters are invalid.")))
		return
	}
	q := r.URL.Query()
	disc := 0
	if q.Has("disc") {
		disc, err = strconv.Atoi(q.Get("disc"))
		if err != nil || disc < 1 {
			h.respond(w, r, nil, operations.Invalid("invalid_input", i18n.T("碟号必须为正整数。", "The disc number must be a positive integer.")))
			return
		}
	}
	choice := curation.MatchChoice{Source: q.Get("source"), SnapshotID: q.Get("snapshot_id"), ExternalID: r.PathValue("external_id")}
	result, err := h.writer.MatchCandidateEvidence(r.Context(), r.PathValue("id"), choice, disc, page, size)
	h.respond(w, r, result, err)
}

func (h *Handlers) matchList(unmatched bool) func(http.ResponseWriter, *http.Request, identity.User) {
	return func(w http.ResponseWriter, r *http.Request, _ identity.User) {
		page, size, err := httpserver.ParsePagination(r, 20, 100)
		if err != nil {
			h.respond(w, r, nil, operations.Invalid("invalid_input", i18n.T("分页参数无效。", "The pagination parameters are invalid.")))
			return
		}
		query := r.URL.Query()
		var result json.RawMessage
		if unmatched {
			result, err = h.writer.UnmatchedReleases(r.Context(), h.versions.ExternalMatchRule, page, size, query["state"])
		} else {
			result, err = h.writer.MatchConflictsByState(r.Context(), page, size, query["category"], query["state"])
		}
		h.respond(w, r, result, err)
	}
}

var releaseNumber = regexp.MustCompile(`(?i)[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}`)

func (h *Handlers) externalMatch(preview bool) func(http.ResponseWriter, *http.Request, identity.User) {
	return func(w http.ResponseWriter, r *http.Request, actor identity.User) {
		var body struct {
			Entity     string `json:"entity"`
			Source     string `json:"source"`
			ExternalID string `json:"external_id"`
		}
		if !decode(w, r, &body) {
			return
		}
		if body.Entity != "release" || (body.Source != "musicbrainz" && !strings.HasPrefix(body.Source, "plugin:")) {
			h.respond(w, r, nil, operations.Invalid("invalid_input", i18n.T("请选择发行和识别来源。", "Select a release and a matching source.")))
			return
		}
		in := curation.ExternalMatchInput{ReleaseID: r.PathValue("id"), Entity: body.Entity, Source: body.Source, ExternalID: body.ExternalID}
		if in.Source == "musicbrainz" {
			value := strings.ToLower(in.ExternalID)
			in.MBID = releaseNumber.FindString(value)
			if strings.Contains(value, "release-group") || strings.Contains(value, "recording") || !uuid.Valid(in.MBID) {
				h.respond(w, r, nil, operations.Invalid("invalid_input", i18n.T("请输入 MusicBrainz 发行编号或发行页地址。", "Enter a MusicBrainz release ID or release page URL.")))
				return
			}
			in.ExternalID = ""
		}
		if preview {
			result, err := h.matcher.PreviewConflictExternal(r.Context(), in, actor.ID)
			h.respond(w, r, result, err)
			return
		}
		result, err := h.matcher.SelectExternal(r.Context(), in, actor.ID, r.Header.Get("Idempotency-Key"), operations.Origin{Source: "web", ConfirmedBy: actor.ID}, r.Header.Get("X-Request-ID"))
		h.respond(w, r, result, err)
	}
}

func (h *Handlers) redoPreview(w http.ResponseWriter, r *http.Request, _ identity.User) {
	p, err := h.redo.Preview(r.Context())
	h.respond(w, r, p, err)
}

func (h *Handlers) startRedo(w http.ResponseWriter, r *http.Request, actor identity.User) {
	var body struct {
		Mode string `json:"mode"`
	}
	if !decode(w, r, &body) {
		return
	}
	run, err := h.redo.Start(r.Context(), actor.ID, r.Header.Get("Idempotency-Key"), body.Mode)
	if err != nil {
		h.respond(w, r, nil, err)
		return
	}
	httpserver.WriteJSON(w, http.StatusAccepted, apicontract.RedoRunResult{Run: run})
}

func (h *Handlers) cancelRedo(w http.ResponseWriter, r *http.Request, actor identity.User) {
	run, err := h.redo.Cancel(r.Context(), actor.ID, r.Header.Get("Idempotency-Key"), r.PathValue("id"))
	h.respond(w, r, apicontract.RedoRunResult{Run: run}, err)
}

func (h *Handlers) registerCorrectionSummary(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/admin/curation/corrections/summary", h.admin(func(w http.ResponseWriter, r *http.Request, _ identity.User) {
		summary, err := h.writer.CorrectionSummary(r.Context())
		h.respond(w, r, summary, err)
	}))
}
