package upload

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

const batchFields = `b.id,b.status,b.root_id,CASE WHEN r.path='/' THEN '/' ELSE regexp_replace(r.path,'^.*/','') END,
	b.created_at,b.updated_at,b.finished_at,b.scan_id,s.status,b.token_name`

func (b *BatchInfo) fields() []any {
	return []any{&b.ID, &b.Status, &b.RootID, &b.RootName, &b.CreatedAt, &b.UpdatedAt, &b.FinishedAt, &b.ScanID, &b.ScanStatus, &b.TokenName}
}

func (s *Service) Get(ctx context.Context, id string) (Batch, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+batchFields+`,d.id,d.name,d.status,d.track_count,d.total_bytes,f.id,f.relative_path,f.size,f.received,f.state,f.error
		FROM upload_batches b LEFT JOIN library_roots r ON r.id=b.root_id LEFT JOIN scan_runs s ON s.id=b.scan_id JOIN upload_folders d ON d.batch_id=b.id
		JOIN upload_files f ON f.folder_id=d.id WHERE b.id=$1 ORDER BY d.position,f.relative_path COLLATE "C"`, id)
	if err != nil {
		return Batch{}, err
	}
	defer rows.Close()
	var b Batch
	for rows.Next() {
		var d Folder
		var f File
		err = rows.Scan(append(b.fields(), &d.ID, &d.Name, &d.Status, &d.TrackCount, &d.TotalBytes, &f.ID, &f.RelativePath, &f.Size, &f.Received, &f.State, &f.Error)...)
		if err != nil {
			return Batch{}, err
		}
		if len(b.Folders) == 0 || b.Folders[len(b.Folders)-1].ID != d.ID {
			b.Folders = append(b.Folders, d)
		}
		last := &b.Folders[len(b.Folders)-1]
		last.Files = append(last.Files, f)
	}
	if err = rows.Err(); err != nil {
		return Batch{}, err
	}
	if b.ID == "" {
		return Batch{}, errMissing
	}
	return b, nil
}

func (s *Service) Recent(ctx context.Context, page int) (RecentPage, error) {
	out := RecentPage{Items: []RecentItem{}}
	out.Pagination.Page = page
	out.Pagination.PageSize = 10
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM upload_batches").Scan(&out.Pagination.Total)
	if err != nil {
		return out, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+batchFields+`,d.names,f.tracks,f.loose,f.failed,f.skipped
		FROM (SELECT * FROM upload_batches ORDER BY created_at DESC,id DESC LIMIT 10 OFFSET $1) b
		LEFT JOIN library_roots r ON r.id=b.root_id LEFT JOIN scan_runs s ON s.id=b.scan_id
		CROSS JOIN LATERAL (SELECT coalesce(json_agg(name ORDER BY position) FILTER (WHERE name IS NOT NULL),'[]'::json) names
			FROM upload_folders WHERE batch_id=b.id) d
		CROSS JOIN LATERAL (SELECT count(*) FILTER (WHERE f.state='published' AND f.is_audio) tracks,
			count(*) FILTER (WHERE g.name IS NULL) loose, count(*) FILTER (WHERE f.state='failed') failed,
			count(*) FILTER (WHERE f.state='skipped') skipped FROM upload_folders g JOIN upload_files f ON f.folder_id=g.id WHERE g.batch_id=b.id) f
		ORDER BY b.created_at DESC,b.id DESC`, int64(page-1)*10)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item RecentItem
		var names []byte
		if err = rows.Scan(append(item.fields(), &names, &item.TrackCount, &item.LooseCount, &item.FailedCount, &item.SkippedCount)...); err != nil {
			return out, err
		}
		if err = json.Unmarshal(names, &item.FolderNames); err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

func missing(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errMissing
	}
	return err
}
