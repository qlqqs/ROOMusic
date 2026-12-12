package library

import (
	"context"
	"encoding/json"
	"path/filepath"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// RootInfo 是目录列表与排除操作共用的安全投影；Path 只含目录名。
type RootInfo struct {
	*RootMonitoring
	interval      int
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Path          string    `json:"path"`
	Status        string    `json:"status"`
	Revision      int64     `json:"revision"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	ExcludedPaths []string  `json:"excluded_paths"`
}

// RootMonitoring 仅出现在目录列表，已持久化的操作收据保持原字段。
type RootMonitoring struct {
	TagWritebackEnabled bool    `json:"tag_writeback_enabled"`
	Writable            bool    `json:"writable"`
	TrackCount          int     `json:"track_count"`
	ScanWatchMode       *string `json:"scan_watch_mode"`
	PollIntervalMinutes int     `json:"poll_interval_minutes"`
}

// 数组先转 JSON 再解码，避免 database/sql 把 PostgreSQL text[] 当作原生切片扫描。
const rootResponseQuery = `SELECT r.id::text,r.path,r.status,r.revision,r.created_at,r.updated_at,r.poll_interval_minutes,
	COALESCE(to_json(array_agg(e.relative_path ORDER BY e.relative_path COLLATE "C")
		FILTER (WHERE e.relative_path IS NOT NULL)), '[]'::json)
	FROM library_roots r LEFT JOIN library_root_exclusions e ON e.root_id=r.id`

func scanRootResponse(row interface{ Scan(...any) error }, monitoring *RootMonitoring) (RootInfo, error) {
	root := RootInfo{RootMonitoring: monitoring}
	var path string
	var exclusions []byte
	fields := []any{&root.ID, &path, &root.Status, &root.Revision, &root.CreatedAt, &root.UpdatedAt, &root.interval, &exclusions}
	if monitoring != nil {
		fields = append(fields, &monitoring.TrackCount, &monitoring.TagWritebackEnabled)
	}
	if err := row.Scan(fields...); err != nil {
		return RootInfo{}, err
	}
	if err := json.Unmarshal(exclusions, &root.ExcludedPaths); err != nil {
		return RootInfo{}, err
	}
	root.Path = filepath.Base(path)
	root.Name = root.Path
	if monitoring != nil && root.Status == "active" {
		monitoring.Writable, _, _ = ProbeTarget(path)
	}
	return root, nil
}

// ListRoots 返回按登记路径排序的目录及排除项。
func (service *Service) ListRoots(ctx context.Context) ([]RootInfo, error) {
	rows, err := service.database.QueryContext(ctx, `SELECT roots.*, COALESCE(counts.track_count,0), settings.tag_writeback_enabled
		FROM (`+rootResponseQuery+` GROUP BY r.id) roots JOIN library_roots settings ON settings.id=roots.id::uuid
		LEFT JOIN (SELECT source_root_id, count(*) AS track_count FROM tracks WHERE source_status='present' GROUP BY source_root_id) counts
			ON counts.source_root_id=roots.id::uuid
		ORDER BY roots.path`)
	if err != nil {
		return nil, &RootOperationError{Code: "database_unavailable", Message: i18n.T("服务暂时不可用。", "The service is temporarily unavailable."), Err: err}
	}
	defer rows.Close()
	roots := []RootInfo{}
	for rows.Next() {
		root, scanErr := scanRootResponse(rows, &RootMonitoring{})
		if scanErr != nil {
			return nil, &RootOperationError{Code: "database_unavailable", Message: i18n.T("服务暂时不可用。", "The service is temporarily unavailable."), Err: scanErr}
		}
		root.PollIntervalMinutes = root.interval
		root.ScanWatchMode = service.watchMode(root.ID, root.Revision)
		roots = append(roots, root)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, &RootOperationError{Code: "database_unavailable", Message: i18n.T("服务暂时不可用。", "The service is temporarily unavailable."), Err: rowsErr}
	}
	return roots, nil
}
