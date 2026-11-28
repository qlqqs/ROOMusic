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
	routes := map[string]bool{}
	for _, pattern := range application.RegisteredPatterns() {
		routes[pattern] = true
	}
	covered := map[string]bool{}
	for _, endpoint := range apitools.Endpoints {
		pattern := endpoint.Method + " " + endpoint.Pattern
		if covered[pattern] {
			t.Errorf("接口重复登记 %s", pattern)
		}
		if !routes[pattern] {
			t.Errorf("清单中的路由不存在 %s", pattern)
		}
		covered[pattern] = true
	}
	for pattern, reason := range apitools.Exclusions {
		if covered[pattern] {
			t.Errorf("路由同时存在于清单和排除表 %s", pattern)
		}
		if !routes[pattern] {
			t.Errorf("排除表中的路由不存在 %s", pattern)
		}
		if strings.TrimSpace(reason) == "" {
			t.Errorf("排除项缺少原因 %s", pattern)
		}
		covered[pattern] = true
	}
	for pattern := range routes {
		if !covered[pattern] {
			t.Errorf("路由未登记或排除 %s", pattern)
		}
	}
	if !strings.Contains(apitools.Exclusions["PUT /api/v1/system/backups/retention"], "set_backup_retention") {
		t.Error("备份保留规则须由会复核清理范围的专用工具处理")
	}
}
