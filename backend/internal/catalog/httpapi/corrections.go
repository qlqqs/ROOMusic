package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// releaseIDFromPath 校验路由里的发行 ID 并规范成小写，使指纹和记录不受大小写影响；无效时写出 400 并返回 false。
func releaseIDFromPath(responseWriter http.ResponseWriter, request *http.Request) (string, bool) {
	return correctionIDFromPath(responseWriter, request, i18n.T("发行标识无效。", "The release ID is invalid."))
}

func trackIDFromPath(responseWriter http.ResponseWriter, request *http.Request) (string, bool) {
	return correctionIDFromPath(responseWriter, request, i18n.T("曲目标识无效。", "The track ID is invalid."))
}

func correctionIDFromPath(responseWriter http.ResponseWriter, request *http.Request, invalidMessage i18n.Text) (string, bool) {
	id := request.PathValue("id")
	if !uuid.Valid(id) {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_id", invalidMessage)
		return "", false
	}
	return strings.ToLower(id), true
}

// writeOperationError 把 operations.Run 或执行器的错误写成统一的错误信封；500 与 503 在这里记录日志，响应不含内部细节。
func (handlers *Handlers) writeOperationError(responseWriter http.ResponseWriter, request *http.Request, err error) {
	status, code, message := operations.Problem(err)
	if status >= http.StatusInternalServerError && !httpserver.ClientCanceled(request) {
		handlers.logger.Error("governed operation failed", "request_id", request.Header.Get("X-Request-ID"), "status", status, "error", err)
	}
	httpserver.WriteError(responseWriter, request, status, code, message)
}

// releaseCorrections 返回发行的修正状态（管理员）：当前人工修改版本号与可修正字段的扫描值、修正、有效值与不确定标记。
// 检查顺序是 401、403、400（非 UUID）、404（不存在或没有可见曲目）、200。
func (handlers *Handlers) releaseCorrections(responseWriter http.ResponseWriter, request *http.Request) {
	if _, ok := handlers.guard.RequireAdmin(responseWriter, request); !ok {
		return
	}
	releaseID, ok := releaseIDFromPath(responseWriter, request)
	if !ok {
		return
	}
	state, err := handlers.governance.LoadCorrectionState(request.Context(), releaseID)
	writeCorrectionState(responseWriter, request, state, err)
}

func (handlers *Handlers) trackCorrections(responseWriter http.ResponseWriter, request *http.Request) {
	if _, ok := handlers.guard.RequireAdmin(responseWriter, request); !ok {
		return
	}
	id, ok := trackIDFromPath(responseWriter, request)
	if !ok {
		return
	}
	state, err := handlers.governance.LoadTrackCorrectionState(request.Context(), id)
	writeCorrectionState(responseWriter, request, state, err)
}

func writeCorrectionState(responseWriter http.ResponseWriter, request *http.Request, state any, err error) {
	switch {
	case errors.Is(err, catalog.ErrTrackNotFound):
		httpserver.WriteError(responseWriter, request, http.StatusNotFound, "not_found", i18n.T("曲目不存在。", "Track not found."))
	case errors.Is(err, catalog.ErrReleaseNotFound):
		httpserver.WriteError(responseWriter, request, http.StatusNotFound, "not_found", i18n.T("发行不存在。", "Release not found."))
	case errors.Is(err, catalog.ErrQuery):
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_unavailable", i18n.T("服务暂时不可用。", "The service is temporarily unavailable."))
	case err != nil:
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_error", i18n.T("无法加载修正状态。", "Couldn't load the correction status."))
	default:
		httpserver.WriteJSON(responseWriter, http.StatusOK, state)
	}
}

// correctRelease 修正发行的字段（管理员、同源、Idempotency-Key）。请求体是预期版本号与每个字段的修改
// （set、null 或 clear）；检查顺序是同源 403、401/403、400（ID、幂等键、请求体）、之后由 operations.Run 在
// 同一个事务里完成幂等、版本核对、写修正、写操作记录。成功返回新的修正状态加 operation_id，同键同义重放返回同一份响应。
func (handlers *Handlers) correctRelease(responseWriter http.ResponseWriter, request *http.Request) {
	handlers.patchCorrection(responseWriter, request, false)
}

func (handlers *Handlers) correctTrack(responseWriter http.ResponseWriter, request *http.Request) {
	handlers.patchCorrection(responseWriter, request, true)
}

func (handlers *Handlers) patchCorrection(responseWriter http.ResponseWriter, request *http.Request, track bool) {
	if !handlers.guard.RequireSameOrigin(responseWriter, request) {
		return
	}
	actor, ok := handlers.guard.RequireAdmin(responseWriter, request)
	if !ok {
		return
	}
	parseID := releaseIDFromPath
	parseChanges := governance.ParseCorrectionChanges
	if track {
		parseID = trackIDFromPath
		parseChanges = governance.ParseTrackCorrectionChanges
	}
	id, ok := parseID(responseWriter, request)
	if !ok {
		return
	}
	key, ok := operations.NormalizeKey(request.Header.Get("Idempotency-Key"))
	if !ok {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_input", i18n.T("请求缺少 Idempotency-Key（UUID）。", "The request is missing an Idempotency-Key (UUID)."))
		return
	}
	var body struct {
		ExpectedRevision int64                                     `json:"expected_revision"`
		Changes          map[string]governance.RawCorrectionChange `json:"changes"`
	}
	if !httpserver.DecodeJSON(responseWriter, request, &body) {
		return
	}
	if body.ExpectedRevision < 1 {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_input", i18n.T("版本号无效。", "The revision number is invalid."))
		return
	}
	changes, err := parseChanges(body.Changes)
	if err != nil {
		handlers.writeOperationError(responseWriter, request, err)
		return
	}
	spec := operations.Spec{ActorID: actor.ID, Key: key, RequestID: request.Header.Get("X-Request-ID")}
	var execute operations.Executor
	if track {
		correction := governance.TrackCorrectionRequest{TrackID: id, BindArtwork: handlers.artwork.BindManualRef, ExpectedRevision: body.ExpectedRevision, Changes: changes}
		spec.Type, spec.Fingerprint = governance.TypeTrackCorrection, correction.Fingerprint()
		execute = governance.TrackCorrectionExecutor(correction)
	} else {
		correction := governance.CorrectionRequest{ReleaseID: id, BindArtwork: handlers.artwork.BindManualRef, ExpectedRevision: body.ExpectedRevision, Changes: changes}
		spec.Type, spec.Fingerprint = operations.TypeReleaseCorrection, correction.Fingerprint()
		execute = governance.CorrectionExecutor(correction)
	}
	result, err := operations.Run(request.Context(), handlers.database, spec, execute)
	if err != nil {
		handlers.writeOperationError(responseWriter, request, err)
		return
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, result.Response)
}
