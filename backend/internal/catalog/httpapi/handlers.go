// Package httpapi 是 Release 目录的 REST 传输层：列表、详情、证据、按组读取、问题、封面读取与曲目歌词读取。
// handler 只做参数解析、鉴权和响应映射；查询与投影在 catalog，封面读取在 catalog/artwork。
package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/shortcache"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// Handlers 汇集目录相关的 HTTP handler：读取与发行信息的受治理写入。
type Handlers struct {
	totals          shortcache.Cache[catalog.LibraryTotals]
	database        *sql.DB
	guard           *identity.Guard
	store           *catalog.Store
	governance      *governance.Store
	artwork         *artwork.Store
	logger          *slog.Logger
	analysisVersion int16
}

// Option 配置目录 handler 的非默认能力。
type Option func(*Handlers)

// WithAnalysisVersion 注入当前后台分析器版本，用于读取与版本匹配的分析快照。
func WithAnalysisVersion(version int16) Option {
	return func(handlers *Handlers) { handlers.analysisVersion = version }
}

// WithStore 让目录接口与其他入口共用同一个 Store，浏览缓存全进程只有一份。
func WithStore(store *catalog.Store) Option {
	return func(handlers *Handlers) { handlers.store = store }
}

// WithGovernance 让目录接口、艺人治理接口与扫描报告共用同一个治理 Store，待认领集合与艺人候选计数全进程只有一份。
func WithGovernance(store *governance.Store) Option {
	return func(handlers *Handlers) { handlers.governance = store }
}

// New 返回目录 handler；dataDirectory 是受管封面所在的数据目录，logger 记录写入失败（500 与 503）的细节，可以为 nil。
func New(database *sql.DB, guard *identity.Guard, dataDirectory string, logger *slog.Logger, options ...Option) *Handlers {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	handlers := &Handlers{database: database, guard: guard, store: catalog.NewStore(database), governance: governance.NewStore(database), artwork: artwork.NewStore(dataDirectory), logger: logger}
	for _, option := range options {
		option(handlers)
	}
	return handlers
}

// Register 在 mux 上注册目录路由。
func (handlers *Handlers) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/artists", handlers.listArtists)
	mux.HandleFunc("GET /api/v1/catalog/totals", handlers.libraryTotals)
	mux.HandleFunc("GET /api/v1/catalog/stats", handlers.catalogStats)
	mux.HandleFunc("GET /api/v1/artists/{id}/bio", handlers.artistBio)
	mux.HandleFunc("GET /api/v1/releases/{id}/description", handlers.releaseDescription)
	mux.HandleFunc("GET /api/v1/artists/{id}", handlers.artistDetail)
	mux.HandleFunc("GET /api/v1/artists/{id}/names", handlers.artistNames)
	mux.HandleFunc("GET /api/v1/artists/{id}/merged-sources", handlers.artistMergedSources)
	mux.HandleFunc("GET /api/v1/artists/{id}/albums", handlers.artistAlbums)
	mux.HandleFunc("GET /api/v1/artists/{id}/tracks", handlers.artistTracks)
	mux.HandleFunc("GET /api/v1/artists/{id}/queue", handlers.artistQueue)
	mux.HandleFunc("GET /api/v1/search", handlers.search)
	mux.HandleFunc("GET /api/v1/search/suggestions", handlers.searchSuggestions)
	mux.HandleFunc("GET /api/v1/catalog/status", handlers.catalogStatus)
	mux.HandleFunc("GET /api/v1/releases", handlers.listReleases)
	mux.HandleFunc("GET /api/v1/releases/{id}/evidence", handlers.releaseEvidence)
	mux.HandleFunc("GET /api/v1/tracks/{id}/corrections", handlers.trackCorrections)
	mux.HandleFunc("PATCH /api/v1/tracks/{id}/corrections", handlers.correctTrack)
	mux.HandleFunc("GET /api/v1/releases/{id}/corrections", handlers.releaseCorrections)
	mux.HandleFunc("PATCH /api/v1/releases/{id}/corrections", handlers.correctRelease)
	mux.HandleFunc("POST /api/v1/releases/{id}/group", handlers.changeReleaseGroup)
	mux.HandleFunc("GET /api/v1/releases/{id}/issues", handlers.releaseIssues)
	mux.HandleFunc("POST /api/v1/releases/{id}/issue-review", handlers.reviewReleaseIssue)
	mux.HandleFunc("GET /api/v1/releases/{id}/claim-preview", handlers.claimPreview)
	mux.HandleFunc("POST /api/v1/releases/{id}/claim", handlers.claimRelease)
	mux.HandleFunc("GET /api/v1/releases/{id}/merge-preview", handlers.releaseMergePreview)
	mux.HandleFunc("POST /api/v1/releases/{id}/merge", handlers.mergeReleases)
	mux.HandleFunc("GET /api/v1/releases/{id}/claim-hints", handlers.releaseClaimHints)
	mux.HandleFunc("GET /api/v1/release-claims", handlers.listReleaseClaims)
	mux.HandleFunc("GET /api/v1/release-claims/{id}", handlers.releaseClaim)
	mux.HandleFunc("GET /api/v1/releases/{id}", handlers.releaseDetail)
	mux.HandleFunc("GET /api/v1/release-issues", handlers.listReleaseIssues)
	mux.HandleFunc("GET /api/v1/release-groups", handlers.listReleaseGroups)
	mux.HandleFunc("GET /api/v1/release-groups/recently-added", handlers.recentlyAddedReleaseGroups)
	mux.HandleFunc("GET /api/v1/release-groups/{id}", handlers.releaseGroupDetail)
	mux.HandleFunc("GET /api/v1/release-groups/{id}/comparison", handlers.releaseGroupComparison)
	mux.HandleFunc("POST /api/v1/release-groups/{id}/default", handlers.setReleaseGroupDefault)
	mux.HandleFunc("GET /api/v1/artworks/{id}", handlers.artworkResource)
	mux.HandleFunc("GET /api/v1/tracks", handlers.listLibraryTracks)
	mux.HandleFunc("GET /api/v1/tracks/queue", handlers.libraryQueue)
	mux.HandleFunc("GET /api/v1/tracks/{id}", handlers.trackDetail)
	mux.HandleFunc("GET /api/v1/tracks/{id}/lyrics", handlers.trackLyrics)
	mux.HandleFunc("GET /api/v1/tracks/{id}/analysis", handlers.trackAnalysis)
	mux.HandleFunc("POST /api/v1/tracks/summaries", handlers.trackSummaries)
}

func parseReleaseSearch(request *http.Request) (string, error) {
	query := strings.TrimSpace(request.URL.Query().Get("q"))
	if len(query) > 200 {
		return "", fmt.Errorf("query too long")
	}
	return query, nil
}

func parseReleaseAttention(request *http.Request) (bool, error) {
	values, present := request.URL.Query()["attention"]
	if !present {
		return false, nil
	}
	if len(values) != 1 || values[0] != "required" {
		return false, fmt.Errorf("unsupported attention filter")
	}
	return true, nil
}

// 目录列表的页大小：默认 50、上限 100。上限只约束请求参数，Store 不重复限制。
const (
	defaultReleasePageSize = 50
	maxReleaseRows         = 100
)

// parseReleaseListParams 解析 /releases 与 /release-groups 共用的搜索、筛选和分页参数。组排序单独解析。
// 参数非法时写出 400 错误并返回 false。
func parseReleaseListParams(responseWriter http.ResponseWriter, request *http.Request) (catalog.ListParams, bool) {
	page, pageSize, err := httpserver.ParsePagination(request, defaultReleasePageSize, maxReleaseRows)
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_pagination", i18n.T("分页参数无效。", "The pagination parameters are invalid."))
		return catalog.ListParams{}, false
	}
	searchQuery, err := parseReleaseSearch(request)
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_query", i18n.T("搜索条件无效。", "The search criteria are invalid."))
		return catalog.ListParams{}, false
	}
	attentionRequired, err := parseReleaseAttention(request)
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_attention", i18n.T("检查筛选条件无效。", "The filter for albums that need attention is invalid."))
		return catalog.ListParams{}, false
	}
	return catalog.ListParams{Search: searchQuery, AttentionRequired: attentionRequired, Page: page, PageSize: pageSize}, true
}

func (handlers *Handlers) listReleases(responseWriter http.ResponseWriter, request *http.Request) {
	if _, err := handlers.guard.Authenticate(request); err != nil {
		handlers.guard.WriteUnauthenticated(responseWriter, request)
		return
	}
	params, ok := parseReleaseListParams(responseWriter, request)
	if !ok {
		return
	}

	result, err := handlers.store.ListReleases(request.Context(), params)
	if errors.Is(err, catalog.ErrQuery) {
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_unavailable", i18n.T("服务暂时不可用。", "The service is temporarily unavailable."))
		return
	}
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_error", i18n.T("无法加载发行。", "Couldn't load the release."))
		return
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, map[string]any{
		"items":      result.Items,
		"pagination": map[string]any{"page": params.Page, "page_size": params.PageSize, "total": result.Total},
	})
}

func (handlers *Handlers) releaseDetail(responseWriter http.ResponseWriter, request *http.Request) {
	user, err := handlers.guard.Authenticate(request)
	if err != nil {
		handlers.guard.WriteUnauthenticated(responseWriter, request)
		return
	}
	releaseID := request.PathValue("id")
	if !uuid.Valid(releaseID) {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_id", i18n.T("发行标识无效。", "The release ID is invalid."))
		return
	}

	store := handlers.store
	detail, err := store.LoadReleaseDetail(request.Context(), releaseID)
	if err != nil {
		handlers.writeReleaseLoadError(responseWriter, request, err)
		return
	}
	names, err := store.MatchNames(request.Context(), releaseID)
	if err != nil {
		handlers.writeReleaseLoadError(responseWriter, request, err)
		return
	}
	for i := range names {
		names[i].CanAdopt = names[i].CanAdopt && user.Role == "admin"
	}
	detail.MusicBrainzNames = names
	response := struct {
		catalog.ReleaseDetail
		MergedReleases *[]governance.MergedRelease `json:"merged_releases,omitempty"`
	}{ReleaseDetail: detail}
	if user.Role == "admin" {
		merged, err := handlers.governance.LoadMergedReleases(request.Context(), releaseID)
		if err != nil {
			httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_error", i18n.T("无法加载已并入的发行。", "Couldn't load the merged releases."))
			return
		}
		response.MergedReleases = &merged
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, response)
}

func (handlers *Handlers) writeReleaseLoadError(responseWriter http.ResponseWriter, request *http.Request, err error) {
	if errors.Is(err, catalog.ErrReleaseNotFound) {
		httpserver.WriteError(responseWriter, request, http.StatusNotFound, "not_found", i18n.T("发行不存在。", "Release not found."))
		return
	}
	httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_unavailable", i18n.T("无法加载发行。", "Couldn't load the release."))
}

func (handlers *Handlers) releaseEvidence(responseWriter http.ResponseWriter, request *http.Request) {
	if _, ok := handlers.guard.RequireAdmin(responseWriter, request); !ok {
		return
	}
	releaseID := request.PathValue("id")
	if !uuid.Valid(releaseID) {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_id", i18n.T("发行标识无效。", "The release ID is invalid."))
		return
	}
	store := handlers.store
	exists, err := store.ReleaseExists(request.Context(), releaseID)
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_unavailable", i18n.T("无法加载整理证据。", "Couldn't load the curation evidence."))
		return
	}
	if !exists {
		httpserver.WriteError(responseWriter, request, http.StatusNotFound, "not_found", i18n.T("发行不存在。", "Release not found."))
		return
	}

	result, err := store.LoadReleaseEvidence(request.Context(), releaseID)
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_error", i18n.T("无法加载整理证据。", "Couldn't load the curation evidence."))
		return
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, result)
}

func (handlers *Handlers) trackDetail(responseWriter http.ResponseWriter, request *http.Request) {
	if _, err := handlers.guard.Authenticate(request); err != nil {
		handlers.guard.WriteUnauthenticated(responseWriter, request)
		return
	}
	trackID := request.PathValue("id")
	if !uuid.Valid(trackID) {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_id", i18n.T("曲目标识无效。", "The track ID is invalid."))
		return
	}
	track, err := handlers.store.LoadTrackDetail(request.Context(), trackID)
	if errors.Is(err, catalog.ErrTrackNotFound) {
		httpserver.WriteError(responseWriter, request, http.StatusNotFound, "not_found", i18n.T("曲目不存在。", "Track not found."))
		return
	}
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_unavailable", i18n.T("无法加载曲目详情。", "Couldn't load the track details."))
		return
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, track)
}

// trackLyrics 返回曲目的内嵌歌词：所有登录成员可读；检查顺序是 401、400（非 UUID）、404（不存在或非 present）、200。
// 没有可显示的歌词时 lyrics 为 null，不是 404。
func (handlers *Handlers) trackLyrics(responseWriter http.ResponseWriter, request *http.Request) {
	if _, err := handlers.guard.Authenticate(request); err != nil {
		handlers.guard.WriteUnauthenticated(responseWriter, request)
		return
	}
	trackID := request.PathValue("id")
	if !uuid.Valid(trackID) {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_id", i18n.T("曲目标识无效。", "The track ID is invalid."))
		return
	}
	lyrics, err := handlers.store.LoadTrackLyrics(request.Context(), trackID)
	if errors.Is(err, catalog.ErrTrackNotFound) {
		httpserver.WriteError(responseWriter, request, http.StatusNotFound, "not_found", i18n.T("曲目不存在。", "Track not found."))
		return
	}
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_unavailable", i18n.T("无法加载歌词。", "Couldn't load the lyrics."))
		return
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, lyrics)
}

// trackAnalysis 返回曲目的当前有效分析；未分析时以 pending 返回，分析失败信息不向用户暴露。
func (handlers *Handlers) trackAnalysis(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, err := handlers.guard.Authenticate(r); err != nil {
		handlers.guard.WriteUnauthenticated(w, r)
		return
	}
	trackID := r.PathValue("id")
	if !uuid.Valid(trackID) {
		httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_id", i18n.T("曲目标识无效。", "The track ID is invalid."))
		return
	}
	result, err := handlers.store.LoadTrackAnalysis(r.Context(), strings.ToLower(trackID), handlers.analysisVersion)
	if errors.Is(err, catalog.ErrAnalysisTrackNotFound) {
		httpserver.WriteError(w, r, http.StatusNotFound, "not_found", i18n.T("曲目不存在。", "Track not found."))
		return
	}
	if err != nil {
		if !httpserver.ClientCanceled(r) {
			handlers.logger.ErrorContext(r.Context(), "曲目分析读取失败", "error", err)
		}
		httpserver.WriteError(w, r, http.StatusServiceUnavailable, "database_unavailable", i18n.T("暂时无法加载曲目分析。", "Track analysis is temporarily unavailable."))
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, result)
}

func (handlers *Handlers) artworkResource(w http.ResponseWriter, r *http.Request) {
	if _, err := handlers.guard.Authenticate(r); err != nil {
		handlers.guard.WriteUnauthenticated(w, r)
		return
	}
	size, ok := artworkSize(r)
	if !ok {
		httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_size", i18n.T("封面尺寸无效。", "The cover art size is invalid."))
		return
	}
	// 资源标识是内容哈希加扩展名，同一个标识的字节永远不变，直接作为强校验值，缩略图再加上档位。private, no-cache 让浏览器
	// 每次显示前都带着凭据重新验证：内容没变只花一次 304（不读文件），退出登录后验证得到 401，旧封面不再显示。
	id := r.PathValue("id")
	tag := id
	if size != 0 {
		tag = artwork.ThumbnailTag(id, size)
	}
	// 先鉴权、再确认资源存在，最后才答复 304：未登录与不存在的资源不会因为带着匹配的 ETag 得到 304。
	// 校验值匹配而且近期已确认存在的，不再查库。
	unchanged := httpserver.IfNoneMatchHits(r, tag)
	resource, known := handlers.artwork.Known(id)
	if !unchanged || !known {
		var err error
		if resource, err = handlers.artwork.Lookup(r.Context(), handlers.database, id); err != nil {
			httpserver.WriteError(w, r, http.StatusNotFound, "not_found", i18n.T("封面不存在。", "Cover art not found."))
			return
		}
	}
	if unchanged {
		setArtworkCacheHeaders(w, tag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	mime, data, err := handlers.readArtwork(r.Context(), resource, size)
	if err != nil {
		if !httpserver.ClientCanceled(r) && !errors.Is(err, fs.ErrNotExist) {
			handlers.logger.ErrorContext(r.Context(), "封面读取失败", "error", err)
		}
		httpserver.WriteError(w, r, http.StatusNotFound, "not_found", i18n.T("封面不存在。", "Cover art not found."))
		return
	}
	setArtworkCacheHeaders(w, tag)
	w.Header().Set("Content-Type", mime)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// artworkSize 解析缩略图档位，没有 size 参数时为 0（原图）；只接受档位本身，不向上取整。
func artworkSize(r *http.Request) (int, bool) {
	values, present := r.URL.Query()["size"]
	if !present {
		return 0, true
	}
	size, err := strconv.Atoi(values[0])
	return size, err == nil && len(values) == 1 && artwork.ThumbnailSize(size) == size
}

func (handlers *Handlers) readArtwork(ctx context.Context, resource artwork.Resource, size int) (string, []byte, error) {
	if size != 0 {
		return handlers.artwork.Display(ctx, resource, size)
	}
	data, err := handlers.artwork.Read(resource)
	return resource.MIMEType, data, err
}

// setArtworkCacheHeaders 写出封面 200 与 304 共用的缓存头（304 必须带上与 200 相同的 ETag 与 Cache-Control）。
func setArtworkCacheHeaders(w http.ResponseWriter, tag string) {
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", httpserver.EntityTag(tag))
}

func (h *Handlers) descriptionLanguage(w http.ResponseWriter, r *http.Request) (string, bool) {
	if _, ok := h.guard.RequireAdmin(w, r); !ok {
		return "", false
	}
	langs := r.URL.Query()["lang"]
	var lang string
	if len(langs) == 1 {
		lang = langs[0]
	}
	if err := governance.ValidateDescriptionLanguage(lang); err != nil {
		h.writeOperationError(w, r, err)
		return "", false
	}
	return lang, true
}

func (h *Handlers) releaseDescription(w http.ResponseWriter, r *http.Request) {
	lang, ok := h.descriptionLanguage(w, r)
	if !ok {
		return
	}
	id, ok := releaseIDFromPath(w, r)
	if !ok {
		return
	}
	d, err := h.store.LoadReleaseDescription(r.Context(), id, lang)
	if err != nil {
		h.writeReleaseLoadError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, 200, map[string]any{"description": d})
}

func (h *Handlers) artistBio(w http.ResponseWriter, r *http.Request) {
	lang, ok := h.descriptionLanguage(w, r)
	if !ok {
		return
	}
	id, ok := artistReadID(w, r)
	if !ok {
		return
	}
	bio, err := h.store.LoadArtistBio(r.Context(), id, lang)
	if err != nil {
		h.writeArtistReadError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, 200, map[string]any{"bio": bio})
}
