package tagwriteback

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

var (
	ErrInvalidScope     = errors.New("标签写入范围无效")
	ErrInvalidRun       = errors.New("标签运行参数无效")
	ErrRunning          = errors.New("已有文件标签任务正在运行")
	ErrNoAuthorizedRoot = errors.New("尚未允许任何音乐目录写入标签")
)

type Scope struct {
	Type       string   `json:"type"`
	ReleaseID  string   `json:"release_id,omitempty"`
	ReleaseIDs []string `json:"release_ids,omitempty"`
	RootID     string   `json:"root_id,omitempty"`
	RunID      string   `json:"run_id,omitempty"`
	Query      string   `json:"q,omitempty"`
	Attention  string   `json:"attention,omitempty"`
	Name       string   `json:"name,omitempty"`
}

func (scope *Scope) validate(restore bool) error {
	if scope.Name != "" || scope.Type != "release" && scope.ReleaseID != "" || scope.Type != "releases" && scope.ReleaseIDs != nil ||
		scope.Type != "root" && scope.RootID != "" || scope.Type != "run" && scope.RunID != "" ||
		scope.Type != "filter" && (scope.Query != "" || scope.Attention != "") {
		return ErrInvalidScope
	}
	switch scope.Type {
	case "library":
	case "filter":
		scope.Query = strings.TrimSpace(scope.Query)
		if len(scope.Query) > 200 || scope.Attention != "" && scope.Attention != "required" {
			return ErrInvalidScope
		}
		scope.Name = scope.Query
	case "release":
		if !uuid.Valid(scope.ReleaseID) {
			return ErrInvalidScope
		}
	case "root":
		if !uuid.Valid(scope.RootID) {
			return ErrInvalidScope
		}
	case "run":
		if !restore || !uuid.Valid(scope.RunID) {
			return ErrInvalidScope
		}
	case "releases":
		if len(scope.ReleaseIDs) < 1 || len(scope.ReleaseIDs) > 200 {
			return ErrInvalidScope
		}
		seen := make(map[string]bool)
		var ids []string
		for _, id := range scope.ReleaseIDs {
			if !uuid.Valid(id) {
				return ErrInvalidScope
			}
			id = strings.ToLower(id)
			if !seen[id] {
				ids = append(ids, id)
				seen[id] = true
			}
		}
		scope.ReleaseIDs = ids
	default:
		return ErrInvalidScope
	}
	return nil
}

func (service *Service) resolve(ctx context.Context, scope *Scope) ([]string, error) {
	query := `SELECT id::text FROM releases ORDER BY id`
	var args []any
	switch scope.Type {
	case "filter":
		return catalog.NewStore(service.db).WritebackReleaseIDs(ctx, catalog.ListParams{Search: scope.Query, AttentionRequired: scope.Attention == "required"})
	case "run":
		var kind string
		if err := service.db.QueryRowContext(ctx, `SELECT kind FROM tag_writeback_runs WHERE id=$1`, scope.RunID).Scan(&kind); err != nil {
			return nil, err
		}
		if kind != "write" {
			return nil, ErrInvalidScope
		}
		return service.RestoreReleaseIDs(ctx, scope.RunID)
	case "root":
		var path string
		if err := service.db.QueryRowContext(ctx, `SELECT path FROM library_roots WHERE id=$1`, scope.RootID).Scan(&path); err != nil {
			return nil, err
		}
		scope.Name = filepath.Base(path)
		query = `SELECT DISTINCT m.release_id::text FROM media m JOIN tracks t ON t.medium_id=m.id WHERE t.source_root_id=$1 ORDER BY 1`
		args = []any{scope.RootID}
	case "release", "releases":
		ids := scope.ReleaseIDs
		if scope.Type == "release" {
			ids = []string{scope.ReleaseID}
		}
		var found int
		if err := service.db.QueryRowContext(ctx, `SELECT count(*) FROM releases WHERE id=ANY($1::uuid[])`, ids).Scan(&found); err != nil {
			return nil, err
		}
		if found != len(ids) {
			return nil, sql.ErrNoRows
		}
		return ids, nil
	}
	rows, err := service.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (service *Service) Summary(ctx context.Context, scope Scope) (Summary, error) {
	if err := scope.validate(false); err != nil {
		return Summary{}, err
	}
	ids, err := service.resolve(ctx, &scope)
	if err != nil {
		return Summary{}, err
	}
	return service.summarize(ctx, ids, scope.RootID)
}
