package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
)

func TestStewardAPIRouteCoverage(t *testing.T) {
	dataDir := t.TempDir()
	backups := backup.NewService(config.Backup{Directory: filepath.Join(dataDir, "backups")}, nil)
	application := New(t.Context(), config.Server{DataDirectory: dataDir}, nil, testFrontend(), nil, WithBackups(backups))
	patterns := application.RegisteredPatterns()
	checkStewardRouteManifest(t, application.mux, patterns)
	routes := map[string]bool{}
	for _, pattern := range patterns {
		routes[pattern] = true
	}
	covered := map[string]apitools.Endpoint{}
	artworkReaders := map[string]string{
		"GET /api/v1/releases/{id}/attachments":    "api_list_release_attachments",
		"GET /api/v1/releases/{id}/external-cover": "api_get_external_cover",
	}
	for _, endpoint := range apitools.Endpoints {
		pattern := endpoint.Method + " " + endpoint.Pattern
		if _, ok := covered[pattern]; ok {
			t.Errorf("接口重复登记 %s", pattern)
		}
		if !routes[pattern] {
			t.Errorf("清单中的路由不存在 %s", pattern)
		}
		if want := artworkReaders[pattern]; want != "" {
			if endpoint.Tool != want || endpoint.Write {
				t.Errorf("封面路由 %s 应登记为只读工具 %s", pattern, want)
			}
			delete(artworkReaders, pattern)
		}
		covered[pattern] = endpoint
	}
	for pattern, tool := range artworkReaders {
		t.Errorf("封面路由 %s 缺少管家只读工具 %s", pattern, tool)
	}
	for pattern, reason := range apitools.Exclusions {
		if _, ok := covered[pattern]; ok {
			t.Errorf("路由同时存在于清单和排除表 %s", pattern)
		}
		if !routes[pattern] {
			t.Errorf("排除表中的路由不存在 %s", pattern)
		}
		if strings.TrimSpace(reason) == "" {
			t.Errorf("排除项缺少原因 %s", pattern)
		}
	}
	for _, pattern := range patterns {
		endpoint, named := covered[pattern]
		checkStewardRouteAccess(t, pattern, endpoint, named)
	}

	for _, pattern := range []string{
		"POST /api/v1/me/steward/tokens",
		"POST /api/v1/me/subsonic/api-keys",
		"GET /api/v1/me/subsonic/api-keys/{id}/secret",
		"GET /api/v1/library-folders",
		"GET /api/v1/admin/diagnostics",
	} {
		method, path, _ := strings.Cut(pattern, " ")
		if apitools.ClassifyRoute(method, path, pattern).Exclusion == "" || !routes[pattern] {
			t.Errorf("敏感路由应拒用并给出理由 %s", pattern)
		}
	}
}

func checkStewardRouteAccess(t *testing.T, pattern string, endpoint apitools.Endpoint, named bool) {
	t.Helper()
	method, path, qualified := strings.Cut(pattern, " ")
	if !qualified {
		method, path = "*", pattern
	}
	access := apitools.ClassifyRoute(method, path, pattern)
	conversationWrite := method != "GET" && method != "HEAD" && (path == "/api/v1/me/steward/conversations" || strings.HasPrefix(path, "/api/v1/me/steward/conversations/"))
	switch {
	case conversationWrite, apitools.Exclusions[pattern] != "", path == "/api", path == "/api/", named && !endpoint.Write && !endpoint.ModelSafe:
		if access.Tool != "" || strings.TrimSpace(access.Exclusion) == "" {
			t.Errorf("拒用路由 %s 的最终判定错误：%+v", pattern, access)
		}
	case named:
		if access.Tool != endpoint.Tool || access.Exclusion != "" {
			t.Errorf("具名路由 %s 的最终判定错误：%+v", pattern, access)
		}
	default:
		if access.Tool != "" || access.Exclusion != "" {
			t.Errorf("通用路由 %s 的最终判定错误：%+v", pattern, access)
		}
	}
}
