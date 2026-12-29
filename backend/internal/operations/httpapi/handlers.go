// Package httpapi 是受治理操作的 REST 传输层：操作记录列表与撤销。handler 只做参数解析、鉴权和响应映射；
// 记录与共同写入流程在 operations，每种操作类型的撤销与展示由 app 注册的 operations.Kind 提供，所以这里不导入任何业务包。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// 操作记录列表的页大小：默认 50、上限 100。
const (
	defaultOperationPageSize = 50
	maxOperationPageSize     = 100
)

// Handlers 汇集操作记录相关的 HTTP handler。
type Handlers struct {
	database *sql.DB
	records  *operations.Reader
	guard    *identity.Guard
	kinds    map[string]operations.Kind
	logger   *slog.Logger
}

// New 返回操作记录 handler；records 读取记录列表；kinds 是各操作类型的撤销与展示能力（每个类型一个）。logger 记录写入失败的细节，可以为 nil。
func New(database *sql.DB, records *operations.Reader, guard *identity.Guard, logger *slog.Logger, kinds ...operations.Kind) *Handlers {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	registered := make(map[string]operations.Kind, len(kinds))
	for _, kind := range kinds {
		registered[kind.Type()] = kind
	}
	return &Handlers{database: database, records: records, guard: guard, kinds: registered, logger: logger}
}

// Register 在 mux 上注册操作记录路由。
func (handlers *Handlers) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/operations", handlers.listOperations)
	mux.HandleFunc("GET /api/v1/operations/groups", handlers.listOperationGroups)
	mux.HandleFunc("POST /api/v1/operations/{id}/revert", handlers.revertOperation)
}

type actorItem struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

// operationItem 是列表里的一条记录：谁、何时、哪个目标（当前的状态）、改了什么、撤销关系，以及现在能不能撤销。
// 目标是发行的记录给 release、album 为 null；目标是专辑的记录反过来。不含请求体、前后状态原文、路径与密钥。
type operationItem struct {
	BatchID    *string                 `json:"batch_id,omitempty"`
	Origin     json.RawMessage         `json:"origin"`
	ID         string                  `json:"id"`
	Type       string                  `json:"type"`
	CreatedAt  time.Time               `json:"created_at"`
	Actor      actorItem               `json:"actor"`
	Release    *operations.ReleaseInfo `json:"release"`
	Album      *operations.AlbumInfo   `json:"album"`
	Artist     *operations.ArtistInfo  `json:"artist"`
	Changes    any                     `json:"changes"`
	Reverts    *string                 `json:"reverts"`
	RevertedBy *string                 `json:"reverted_by"`
	Revertible bool                    `json:"revertible"`
}

func optionalID(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

var providerPattern = regexp.MustCompile(`^[a-z0-9._:-]{1,64}$`)

// listOperations 按时间倒序分页返回操作记录（管理员），可按发行筛选（release_id）、按专辑筛选（group_id）；
// 两个都给时取并集，即这个版本的记录加上这张专辑的记录；按版本筛选还包含以它为来源的认领记录。检查顺序是 401、403、400（分页、release_id、group_id）、200。
func (handlers *Handlers) listOperations(responseWriter http.ResponseWriter, request *http.Request) {
	if _, ok := handlers.guard.RequireAdmin(responseWriter, request); !ok {
		return
	}
	page, pageSize, err := httpserver.ParsePagination(request, defaultOperationPageSize, maxOperationPageSize)
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_pagination", i18n.T("分页参数无效。", "The pagination parameters are invalid."))
		return
	}
	query := request.URL.Query()
	params := operations.ListParams{Page: page, PageSize: pageSize, Source: query.Get("source"), Provider: query.Get("provider"), BatchID: query.Get("batch_id")}
	if params.Source != "" && params.Source != apicontract.OperationSourceCuration {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_input", i18n.T("操作来源无效。", "The operation source is invalid."))
		return
	}
	if params.Provider != "" && !providerPattern.MatchString(params.Provider) {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_input", i18n.T("整理来源标识无效。", "The curation source ID is invalid."))
		return
	}
	if params.BatchID != "" && !uuid.Valid(params.BatchID) {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_id", i18n.T("批次标识无效。", "The batch ID is invalid."))
		return
	}
	if !parseAlbumTargets(responseWriter, request, &params) {
		return
	}

	if artistID := request.URL.Query().Get("artist_id"); artistID != "" {
		if !uuid.Valid(artistID) {
			httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_id", i18n.T("艺人标识无效。", "The artist ID is invalid."))
			return
		}
		params.Targets = append(params.Targets, operations.Target{Type: operations.TargetArtist, ID: strings.ToLower(artistID)})
	}

	listed, err := handlers.records.List(request.Context(), params)
	if err != nil {
		handlers.writeListError(responseWriter, request, err)
		return
	}
	descriptions, err := handlers.describeOperations(request.Context(), listed.Items)
	if err != nil {
		handlers.writeListError(responseWriter, request, err)
		return
	}
	actorIDs := make([]string, 0, len(listed.Items))
	for _, record := range listed.Items {
		actorIDs = append(actorIDs, record.ActorID)
	}
	names, err := handlers.guard.Usernames(request.Context(), actorIDs)
	if err != nil {
		handlers.writeListError(responseWriter, request, err)
		return
	}

	items := make([]operationItem, 0, len(listed.Items))
	for _, record := range listed.Items {
		items = append(items, describeOperation(record, descriptions[record.ID], names[record.ActorID]))
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, map[string]any{
		"items":      items,
		"pagination": map[string]any{"page": page, "page_size": pageSize, "total": listed.Total},
	})
}

func describeOperation(record operations.Record, description operations.Description, username string) operationItem {
	return operationItem{
		ID: record.ID, Type: record.Type, CreatedAt: record.CreatedAt, Origin: record.Origin, BatchID: record.BatchID,
		Actor:   actorItem{ID: record.ActorID, Username: username},
		Release: description.Release, Album: description.Album, Artist: description.Artist, Changes: description.Changes,
		Reverts: optionalID(record.RevertsID), RevertedBy: optionalID(record.RevertedByID),
		Revertible: canRevert(record, description),
	}
}

func parseAlbumTargets(w http.ResponseWriter, r *http.Request, params *operations.ListParams) bool {
	query := r.URL.Query()
	if releaseID := query.Get("release_id"); releaseID != "" {
		if !uuid.Valid(releaseID) {
			httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_id", i18n.T("发行标识无效。", "The release ID is invalid."))
			return false
		}
		releaseID = strings.ToLower(releaseID)
		params.Targets = append(params.Targets, operations.Target{Type: operations.TargetRelease, ID: releaseID})
		params.Sources = append(params.Sources, releaseID)
	}
	if groupID := query.Get("group_id"); groupID != "" {
		if !uuid.Valid(groupID) {
			httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_id", i18n.T("专辑标识无效。", "The album ID is invalid."))
			return false
		}
		params.Targets = append(params.Targets, operations.Target{Type: operations.TargetReleaseGroup, ID: strings.ToLower(groupID)})
	}
	return true
}

func (handlers *Handlers) describeOperations(ctx context.Context, items []operations.Record) (map[string]operations.Description, error) {
	// 每种类型一次批量查询。撤销记录的状态与它所撤销的操作同类型。
	byType := map[string][]operations.Record{}
	for _, record := range items {
		byType[record.ChangeType()] = append(byType[record.ChangeType()], record)
	}
	descriptions := map[string]operations.Description{}
	for changeType, records := range byType {
		kind, registered := handlers.kinds[changeType]
		if !registered {
			continue
		}
		described, err := kind.Describe(ctx, handlers.database, records)
		if err != nil {
			return nil, err
		}
		for id, description := range described {
			descriptions[id] = description
		}
	}
	return descriptions, nil
}

func canRevert(record operations.Record, description operations.Description) bool {
	return description.Revertible && record.Type != operations.TypeRevert && record.RevertedByID == ""
}

func (handlers *Handlers) writeListError(responseWriter http.ResponseWriter, request *http.Request, err error) {
	if !httpserver.ClientCanceled(request) {
		handlers.logger.Error("list operations", "request_id", request.Header.Get("X-Request-ID"), "error", err)
	}
	status, code, message := http.StatusServiceUnavailable, "database_error", i18n.T("无法加载操作记录。", "Couldn't load the operation history.")
	if errors.Is(err, operations.ErrQuery) {
		code, message = "database_unavailable", i18n.T("服务暂时不可用。", "The service is temporarily unavailable.")
	}
	httpserver.WriteError(responseWriter, request, status, code, message)
}

// revertOperation 撤销一条操作（管理员、同源、Idempotency-Key，没有请求体）。撤销是一次新的操作：按记录的类型找到注册的 Kind，
// 在 operations.Run 的事务里恢复之前的状态并写一条 revert 记录。检查顺序是同源 403、401/403、400（ID、幂等键）、
// 404（记录不存在）、之后由事务内的检查给出 409 not_revertible、already_reverted、revert_conflict 或 404（目标不可见）。
func (handlers *Handlers) revertOperation(responseWriter http.ResponseWriter, request *http.Request) {
	if !handlers.guard.RequireSameOrigin(responseWriter, request) {
		return
	}
	actor, ok := handlers.guard.RequireAdmin(responseWriter, request)
	if !ok {
		return
	}
	operationID := request.PathValue("id")
	if !uuid.Valid(operationID) {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_id", i18n.T("操作记录标识无效。", "The operation ID is invalid."))
		return
	}
	operationID = strings.ToLower(operationID)
	key, ok := operations.NormalizeKey(request.Header.Get("Idempotency-Key"))
	if !ok {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_input", i18n.T("请求缺少 Idempotency-Key（UUID）。", "The request is missing an Idempotency-Key (UUID)."))
		return
	}
	// 事务外先读一次记录，只用来按类型找到 Kind；是否已被撤销等判断都在事务内重新做（锁住原记录之后）。
	original, err := operations.Load(request.Context(), handlers.database, operationID)
	if err != nil {
		if errors.Is(err, operations.ErrNotFound) {
			httpserver.WriteError(responseWriter, request, http.StatusNotFound, "not_found", i18n.T("操作记录不存在。", "Operation not found."))
			return
		}
		handlers.writeListError(responseWriter, request, err)
		return
	}
	kind, registered := handlers.kinds[original.Type]
	if !registered {
		message := i18n.T("此类操作不支持撤销。", "This type of operation can't be undone.")
		if original.Type == operations.TypeRevert {
			message = i18n.T("撤销操作无法再撤销。如需恢复，请重新修改。", "You can't undo an undo. To restore the changes, make them again.")
		}
		httpserver.WriteError(responseWriter, request, http.StatusConflict, "not_revertible", message)
		return
	}
	result, err := operations.Run(request.Context(), handlers.database, operations.Spec{
		ActorID: actor.ID, Type: operations.TypeRevert, Key: key,
		Fingerprint: operations.Fingerprint(map[string]any{"type": operations.TypeRevert, "operation_id": operationID}),
		RequestID:   request.Header.Get("X-Request-ID"),
	}, operations.RevertExecutor(kind, operationID))
	if err != nil {
		status, code, message := operations.Problem(err)
		if status >= http.StatusInternalServerError && !httpserver.ClientCanceled(request) {
			handlers.logger.Error("revert operation failed", "request_id", request.Header.Get("X-Request-ID"), "status", status, "error", err)
		}
		httpserver.WriteError(responseWriter, request, status, code, message)
		return
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, result.Response)
}
