// Package httpapi 是播放历史的 REST 传输层：最近发行、按曲目历史、队列候选与删除自己的历史。
// 播放记录由播放区和 Subsonic 在服务端写入，不经这里。
// 所有路由都只作用于当前会话用户，路径与请求体里没有用户 ID，管理员也只能操作自己的记录；
// handler 只做同源校验、鉴权、解码与响应映射，SQL 与规则在 listening。
package httpapi

import (
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/listening"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// Handlers 汇集播放历史的 HTTP handler。
type Handlers struct {
	guard   *identity.Guard
	service *listening.Service
}

// New 返回播放历史 handler。
func New(guard *identity.Guard, service *listening.Service) *Handlers {
	return &Handlers{guard: guard, service: service}
}

// Register 在 mux 上注册播放历史路由。
func (handlers *Handlers) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/me/plays/recent-releases", handlers.recentReleases)
	mux.HandleFunc("DELETE /api/v1/me/plays", handlers.clear)
	mux.HandleFunc("GET /api/v1/me/plays/tracks", handlers.tracks)
	mux.HandleFunc("GET /api/v1/me/plays/queue", handlers.queue)
	mux.HandleFunc("DELETE /api/v1/me/plays/tracks/{track_id}", handlers.deleteTrack)
}

// recentReleases 返回当前用户最近播放的发行（最多 8 个）与是否有任何历史。
func (handlers *Handlers) recentReleases(responseWriter http.ResponseWriter, request *http.Request) {
	user, err := handlers.guard.Authenticate(request)
	if err != nil {
		handlers.guard.WriteUnauthenticated(responseWriter, request)
		return
	}
	recent, err := handlers.service.RecentReleases(request.Context(), user.ID)
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_unavailable", i18n.T("无法加载最近播放。", "Couldn't load recently played tracks."))
		return
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, recent)
}

// clear 清除当前用户的全部播放历史，返回删除的条数；没有记录时是 0，所以重复调用安全。
func (handlers *Handlers) clear(responseWriter http.ResponseWriter, request *http.Request) {
	if !handlers.guard.RequireSameOrigin(responseWriter, request) {
		return
	}
	user, err := handlers.guard.Authenticate(request)
	if err != nil {
		handlers.guard.WriteUnauthenticated(responseWriter, request)
		return
	}
	deleted, err := handlers.service.Clear(request.Context(), user.ID)
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_unavailable", i18n.T("无法清除播放历史。", "Couldn't clear play history."))
		return
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, map[string]int64{"deleted": deleted})
}
