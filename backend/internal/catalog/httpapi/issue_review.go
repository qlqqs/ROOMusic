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
)

// reviewReleaseIssue 核对或取消核对发行的一类问题（管理员、同源、Idempotency-Key）：review 把它标记为已核对（带页面读到的依据令牌），
// unreview 取消核对。请求体含预期版本号；检查顺序是同源 403、401/403、400（ID、幂等键、请求体）、之后由 operations.Run 在同一个事务里
// 完成幂等、版本核对、比较依据、写核对行、写操作记录。成功返回问题现在是否有核对、新的版本号与 operation_id；同键同义重放返回同一份响应。
func (handlers *Handlers) reviewReleaseIssue(responseWriter http.ResponseWriter, request *http.Request) {
	if !handlers.guard.RequireSameOrigin(responseWriter, request) {
		return
	}
	actor, ok := handlers.guard.RequireAdmin(responseWriter, request)
	if !ok {
		return
	}
	releaseID, ok := releaseIDFromPath(responseWriter, request)
	if !ok {
		return
	}
	key, ok := operations.NormalizeKey(request.Header.Get("Idempotency-Key"))
	if !ok {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_input", i18n.T("请求缺少 Idempotency-Key（UUID）。", "The request is missing an Idempotency-Key (UUID)."))
		return
	}
	var body struct {
		ExpectedRevision int64   `json:"expected_revision"`
		Issue            string  `json:"issue"`
		Action           string  `json:"action"`
		Basis            *string `json:"basis"`
		Reason           string  `json:"reason"`
	}
	if !httpserver.DecodeJSON(responseWriter, request, &body) {
		return
	}
	var message i18n.Text
	switch {
	case body.ExpectedRevision < 1:
		message = i18n.T("版本号无效。", "The revision number is invalid.")
	case !governance.ReviewableIssue(body.Issue):
		message = i18n.T("此类问题无法标记为已核对。", "This type of issue can't be marked as reviewed.")
	case body.Action == governance.IssueReview && (body.Basis == nil || *body.Basis == ""):
		message = i18n.T("请先提供核对依据。", "Provide evidence before marking the issue as reviewed.")
	case body.Action == governance.IssueUnreview && body.Basis != nil:
		message = i18n.T("取消核对时，请勿提交依据。", "Do not include evidence when unmarking an issue as reviewed.")
	case body.Action != governance.IssueReview && body.Action != governance.IssueUnreview:
		message = i18n.T("核对动作无效。", "The review action is invalid.")
	}
	if message != (i18n.Text{}) {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_input", message)
		return
	}
	change := governance.IssueReviewRequest{ReleaseID: releaseID, ExpectedRevision: body.ExpectedRevision, Issue: body.Issue, Action: body.Action, Reason: strings.TrimSpace(body.Reason)}
	if body.Basis != nil {
		change.Basis = *body.Basis
	}
	result, err := operations.Run(request.Context(), handlers.database, operations.Spec{
		ActorID: actor.ID, Type: operations.TypeReleaseIssueReview, Key: key, Origin: operations.EntryOrigin(request.Context()),
		Fingerprint: change.Fingerprint(), RequestID: request.Header.Get("X-Request-ID"),
	}, governance.IssueReviewExecutor(change))
	if err != nil {
		handlers.writeOperationError(responseWriter, request, err)
		return
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, result.Response)
}

// listReleaseIssues 返回有问题的可见版本的一页（管理员）：status 是 open（默认）或 reviewed，category 是 fields、grouping、
// missing_tracks（不给是全部）；另给筛选项上的数字。检查顺序是 401、403、400（分页 invalid_pagination、筛选 invalid_filter）、200。
func (handlers *Handlers) listReleaseIssues(responseWriter http.ResponseWriter, request *http.Request) {
	if _, ok := handlers.guard.RequireAdmin(responseWriter, request); !ok {
		return
	}
	page, pageSize, err := httpserver.ParsePagination(request, defaultReleasePageSize, maxReleaseRows)
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_pagination", i18n.T("分页参数无效。", "The pagination parameters are invalid."))
		return
	}
	query := request.URL.Query()
	status, validStatus := governance.ParseIssueListStatus(query["status"])
	category, validCategory := governance.ParseIssueListCategory(query["category"])
	if !validStatus || !validCategory {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_filter", i18n.T("问题筛选条件无效。", "The issue filter is invalid."))
		return
	}
	result, err := handlers.governance.ListIssues(request.Context(), governance.IssueListParams{Status: status, Category: category, Page: page, PageSize: pageSize})
	if errors.Is(err, catalog.ErrQuery) {
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_unavailable", i18n.T("服务暂时不可用。", "The service is temporarily unavailable."))
		return
	}
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_error", i18n.T("无法加载问题列表。", "Couldn't load the issue list."))
		return
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, map[string]any{
		"items":      result.Items,
		"summary":    result.Summary,
		"pagination": map[string]any{"page": page, "page_size": pageSize, "total": result.Total},
	})
}

// releaseIssues 返回一个可见版本的全部问题（管理员）：拿不准的字段、归组冲突与缺失曲目，可以核对的问题带依据令牌与核对状态，
// 核对人的用户名在这里批量补上。检查顺序是 401、403、400（非 UUID）、404（不存在或不可见）、200。
func (handlers *Handlers) releaseIssues(responseWriter http.ResponseWriter, request *http.Request) {
	if _, ok := handlers.guard.RequireAdmin(responseWriter, request); !ok {
		return
	}
	releaseID, ok := releaseIDFromPath(responseWriter, request)
	if !ok {
		return
	}
	issues, err := handlers.governance.LoadReleaseIssues(request.Context(), releaseID)
	if err == nil {
		var names map[string]string
		if names, err = handlers.guard.Usernames(request.Context(), issues.ReviewerIDs()); err == nil {
			issues.SetReviewerNames(names)
		}
	}
	switch {
	case errors.Is(err, catalog.ErrReleaseNotFound):
		httpserver.WriteError(responseWriter, request, http.StatusNotFound, "not_found", i18n.T("发行不存在。", "Release not found."))
	case errors.Is(err, catalog.ErrQuery):
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_unavailable", i18n.T("服务暂时不可用。", "The service is temporarily unavailable."))
	case err != nil:
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_error", i18n.T("无法加载此发行的问题。", "Couldn't load issues for this release."))
	default:
		httpserver.WriteJSON(responseWriter, http.StatusOK, issues)
	}
}
