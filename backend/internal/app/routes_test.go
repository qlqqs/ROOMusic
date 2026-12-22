package app

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
)

// TestRoutesResolveToRegisteredPatterns 固定 REST 路由表：每个“方法 + 路径”都解析到原来的注册模式。
// 完成日志的 route_template 就是这个模式，改动它会破坏日志合同；缺失的路由会落入 /api 兜底。
func TestRoutesResolveToRegisteredPatterns(t *testing.T) {
	application := New(t.Context(), config.Server{}, nil, testFrontend(), nil)
	const id = "01234567-89ab-cdef-0123-456789abcdef"
	for _, route := range []struct {
		method, path, pattern string
	}{
		{http.MethodGet, "/healthz", "GET /healthz"},
		{http.MethodGet, "/readyz", "GET /readyz"},
		{http.MethodGet, "/api/v1/setup/status", "GET /api/v1/setup/status"},
		{http.MethodPost, "/api/v1/setup/admin", "POST /api/v1/setup/admin"},
		{http.MethodPost, "/api/v1/auth/login", "POST /api/v1/auth/login"},
		{http.MethodPost, "/api/v1/auth/logout", "POST /api/v1/auth/logout"},
		{http.MethodGet, "/api/v1/auth/me", "GET /api/v1/auth/me"},
		{http.MethodPost, "/api/v1/auth/password", "POST /api/v1/auth/password"},
		{http.MethodGet, "/api/v1/me/ratings/tracks", "GET /api/v1/me/ratings/tracks"},
		{http.MethodGet, "/api/v1/me/ratings/tracks/queue", "GET /api/v1/me/ratings/tracks/queue"},
		{http.MethodGet, "/api/v1/me/ratings/albums", "GET /api/v1/me/ratings/albums"},
		{http.MethodGet, "/api/v1/me/ratings/artists", "GET /api/v1/me/ratings/artists"},
		{http.MethodPut, "/api/v1/me/ratings/tracks/" + id, "PUT /api/v1/me/ratings/tracks/{track_id}"},
		{http.MethodDelete, "/api/v1/me/ratings/tracks/" + id, "DELETE /api/v1/me/ratings/tracks/{track_id}"},
		{http.MethodPut, "/api/v1/me/ratings/albums/" + id, "PUT /api/v1/me/ratings/albums/{group_id}"},
		{http.MethodDelete, "/api/v1/me/ratings/albums/" + id, "DELETE /api/v1/me/ratings/albums/{group_id}"},
		{http.MethodPut, "/api/v1/me/ratings/artists/" + id, "PUT /api/v1/me/ratings/artists/{artist_id}"},
		{http.MethodDelete, "/api/v1/me/ratings/artists/" + id, "DELETE /api/v1/me/ratings/artists/{artist_id}"},
		{http.MethodPost, "/api/v1/me/ratings/lookup", "POST /api/v1/me/ratings/lookup"},
		{http.MethodGet, "/api/v1/me/subsonic", "GET /api/v1/me/subsonic"},
		{http.MethodPost, "/api/v1/me/subsonic/confirm-password", "POST /api/v1/me/subsonic/confirm-password"},
		{http.MethodGet, "/api/v1/admin/subsonic", "GET /api/v1/admin/subsonic"},
		{http.MethodPut, "/api/v1/admin/subsonic", "PUT /api/v1/admin/subsonic"},
		{http.MethodGet, "/api/v1/users", "GET /api/v1/users"},
		{http.MethodPost, "/api/v1/users", "POST /api/v1/users"},
		{http.MethodPatch, "/api/v1/users/" + id, "PATCH /api/v1/users/{id}"},
		{http.MethodPost, "/api/v1/users/" + id + "/password", "POST /api/v1/users/{id}/password"},
		{http.MethodPost, "/api/v1/users/" + id + "/sessions/revoke", "POST /api/v1/users/{id}/sessions/revoke"},
		{http.MethodGet, "/api/v1/library-roots", "GET /api/v1/library-roots"},
		{http.MethodPost, "/api/v1/library-roots", "POST /api/v1/library-roots"},
		{http.MethodPatch, "/api/v1/library-roots/" + id, "PATCH /api/v1/library-roots/{id}"},
		{http.MethodDelete, "/api/v1/library-roots/" + id, "DELETE /api/v1/library-roots/{id}"},
		{http.MethodPost, "/api/v1/library-roots/" + id + "/restore", "POST /api/v1/library-roots/{id}/restore"},
		{http.MethodGet, "/api/v1/library-root-operations", "GET /api/v1/library-root-operations"},
		{http.MethodGet, "/api/v1/scans", "GET /api/v1/scans"},
		{http.MethodPost, "/api/v1/scans", "POST /api/v1/scans"},
		{http.MethodGet, "/api/v1/scans/active", "GET /api/v1/scans/active"},
		{http.MethodGet, "/api/v1/scans/" + id, "GET /api/v1/scans/{id}"},
		{http.MethodPost, "/api/v1/scans/" + id + "/cancel", "POST /api/v1/scans/{id}/cancel"},
		{http.MethodGet, "/api/v1/scans/" + id + "/diagnostics", "GET /api/v1/scans/{id}/diagnostics"},
		{http.MethodGet, "/api/v1/operations", "GET /api/v1/operations"},
		{http.MethodPost, "/api/v1/operations/" + id + "/revert", "POST /api/v1/operations/{id}/revert"},
		{http.MethodGet, "/api/v1/catalog/status", "GET /api/v1/catalog/status"},
		{http.MethodGet, "/api/v1/artists/" + id + "/merged-sources", "GET /api/v1/artists/{id}/merged-sources"},
		{http.MethodGet, "/api/v1/tracks", "GET /api/v1/tracks"},
		{http.MethodGet, "/api/v1/tracks/queue", "GET /api/v1/tracks/queue"},
		{http.MethodPost, "/api/v1/tracks/summaries", "POST /api/v1/tracks/summaries"},
		{http.MethodGet, "/api/v1/search", "GET /api/v1/search"},
		{http.MethodGet, "/api/v1/search/suggestions", "GET /api/v1/search/suggestions"},
		{http.MethodGet, "/api/v1/releases", "GET /api/v1/releases"},
		{http.MethodGet, "/api/v1/releases/" + id + "/evidence", "GET /api/v1/releases/{id}/evidence"},
		{http.MethodGet, "/api/v1/releases/" + id + "/corrections", "GET /api/v1/releases/{id}/corrections"},
		{http.MethodPatch, "/api/v1/releases/" + id + "/corrections", "PATCH /api/v1/releases/{id}/corrections"},
		{http.MethodPost, "/api/v1/releases/" + id + "/group", "POST /api/v1/releases/{id}/group"},
		{http.MethodGet, "/api/v1/releases/" + id, "GET /api/v1/releases/{id}"},
		{http.MethodGet, "/api/v1/release-groups", "GET /api/v1/release-groups"},
		{http.MethodGet, "/api/v1/release-groups/" + id, "GET /api/v1/release-groups/{id}"},
		{http.MethodGet, "/api/v1/artworks/" + id, "GET /api/v1/artworks/{id}"},
		{http.MethodGet, "/api/v1/me/plays/recent-releases", "GET /api/v1/me/plays/recent-releases"},
		{http.MethodDelete, "/api/v1/me/plays", "DELETE /api/v1/me/plays"},
		{http.MethodGet, "/api/v1/me/plays/tracks", "GET /api/v1/me/plays/tracks"},
		{http.MethodGet, "/api/v1/me/plays/queue", "GET /api/v1/me/plays/queue"},
		{http.MethodDelete, "/api/v1/me/plays/tracks/" + id, "DELETE /api/v1/me/plays/tracks/{track_id}"},
		{http.MethodGet, "/api/v1/me/steward/memories", "GET /api/v1/me/steward/memories"},
		{http.MethodPost, "/api/v1/me/steward/memories", "POST /api/v1/me/steward/memories"},
		{http.MethodDelete, "/api/v1/me/steward/memories", "DELETE /api/v1/me/steward/memories"},
		{http.MethodPatch, "/api/v1/me/steward/memories/" + id + "", "PATCH /api/v1/me/steward/memories/{id}"},
		{http.MethodDelete, "/api/v1/me/steward/memories/" + id + "", "DELETE /api/v1/me/steward/memories/{id}"},
		{http.MethodGet, "/api/v1/me/steward/conversations/" + id + "/events", "GET /api/v1/me/steward/conversations/{id}/events"},
		{http.MethodPost, "/api/v1/me/steward/conversations/" + id + "/read", "POST /api/v1/me/steward/conversations/{id}/read"},
		{http.MethodGet, "/api/v1/me/steward/settings", "GET /api/v1/me/steward/settings"},
		{http.MethodGet, "/api/v1/me/steward/tokens", "GET /api/v1/me/steward/tokens"},
		{http.MethodPost, "/api/v1/me/steward/tokens", "POST /api/v1/me/steward/tokens"},
		{http.MethodDelete, "/api/v1/me/steward/tokens/" + id, "DELETE /api/v1/me/steward/tokens/{id}"},
		{http.MethodPost, "/api/v1/mcp", "/api/v1/mcp"},
		{http.MethodGet, "/api/v1/mcp", "/api/v1/mcp"},
		{http.MethodDelete, "/api/v1/mcp", "/api/v1/mcp"},
		{http.MethodPut, "/api/v1/me/steward/settings", "PUT /api/v1/me/steward/settings"},
		{http.MethodPost, "/api/v1/me/steward/settings/probe", "POST /api/v1/me/steward/settings/probe"},
		{http.MethodGet, "/api/v1/me/steward/conversations", "GET /api/v1/me/steward/conversations"},
		{http.MethodPost, "/api/v1/me/steward/conversations", "POST /api/v1/me/steward/conversations"},
		{http.MethodGet, "/api/v1/me/steward/conversations/" + id, "GET /api/v1/me/steward/conversations/{id}"},
		{http.MethodDelete, "/api/v1/me/steward/conversations/" + id, "DELETE /api/v1/me/steward/conversations/{id}"},
		{http.MethodPatch, "/api/v1/me/steward/conversations/" + id, "PATCH /api/v1/me/steward/conversations/{id}"},
		{http.MethodPost, "/api/v1/me/steward/conversations/" + id + "/messages", "POST /api/v1/me/steward/conversations/{id}/messages"},
		{http.MethodPost, "/api/v1/me/steward/conversations/" + id + "/continue", "POST /api/v1/me/steward/conversations/{id}/continue"},
		{http.MethodPost, "/api/v1/me/steward/conversations/" + id + "/cancel", "POST /api/v1/me/steward/conversations/{id}/cancel"},
		{http.MethodGet, "/api/v1/admin/steward/settings", "GET /api/v1/admin/steward/settings"},
		{http.MethodPut, "/api/v1/admin/steward/settings", "PUT /api/v1/admin/steward/settings"},
		{http.MethodGet, "/api/v1/admin/steward/egress-allowlist", "GET /api/v1/admin/steward/egress-allowlist"},
		{http.MethodPost, "/api/v1/admin/steward/egress-allowlist", "POST /api/v1/admin/steward/egress-allowlist"},
		{http.MethodDelete, "/api/v1/admin/steward/egress-allowlist", "DELETE /api/v1/admin/steward/egress-allowlist"},
		{http.MethodGet, "/some/page", "/"},
		{http.MethodGet, "/api/v1/not-registered", "/api/"},
		{http.MethodGet, "/api", "/api"},
	} {
		request := httptest.NewRequest(route.method, route.path, nil)
		_, pattern := application.mux.Handler(request)
		switch pattern {
		case "/api/v1/me/ratings/tracks", "/api/v1/me/ratings/tracks/", "/api/v1/me/ratings/tracks/queue":
			application.mux.ServeHTTP(httptest.NewRecorder(), request)
			pattern = request.Pattern
		}
		if pattern != route.pattern {
			t.Errorf("%s %s resolved to %q, want %q", route.method, route.path, pattern, route.pattern)
		}
	}
}

// 已删除的旧直出与计次上报接口：曲目路径落入 /api 兜底得到 404，/me/plays 只剩 DELETE，POST 得到 405。
func TestRemovedDirectDeliveryRoutesAreRejected(t *testing.T) {
	application := New(t.Context(), config.Server{}, nil, testFrontend(), nil)
	const id = "01234567-89ab-cdef-0123-456789abcdef"
	for _, route := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/api/v1/tracks/" + id + "/playback", http.StatusNotFound},
		{http.MethodGet, "/api/v1/tracks/" + id + "/audio", http.StatusNotFound},
		{http.MethodHead, "/api/v1/tracks/" + id + "/audio", http.StatusNotFound},
		{http.MethodPost, "/api/v1/me/plays", http.StatusMethodNotAllowed},
	} {
		request := httptest.NewRequest(route.method, route.path, nil)
		response := httptest.NewRecorder()
		application.mux.ServeHTTP(response, request)
		if response.Code != route.status {
			t.Errorf("%s %s = HTTP %d，期望 %d", route.method, route.path, response.Code, route.status)
		}
	}
}

func TestDiagnosticRoutesResolveToRegisteredPatterns(t *testing.T) {
	application := New(t.Context(), config.Server{}, nil, testFrontend(), nil)
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/admin/diagnostics"},
		{http.MethodPost, "/api/v1/diagnostics/client-events"},
	} {
		request := httptest.NewRequest(route.method, route.path, nil)
		want := route.method + " " + route.path
		if _, pattern := application.mux.Handler(request); pattern != want {
			t.Errorf("%s resolved to %q", want, pattern)
		}
	}
}

func TestSubsonicRoutesResolveToPrefix(t *testing.T) {
	application := New(t.Context(), config.Server{}, nil, testFrontend(), nil)
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/rest/ping.view"},
		{http.MethodPost, "/rest/ping"},
		{http.MethodGet, "/rest/setRating.view"},
		{http.MethodPost, "/rest/setRating"},
	} {
		request := httptest.NewRequest(route.method, route.path, nil)
		if _, pattern := application.mux.Handler(request); pattern != "/rest/" {
			t.Errorf("%s %s 解析为 %q，期望 /rest/", route.method, route.path, pattern)
		}
	}
}
