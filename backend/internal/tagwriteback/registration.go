package tagwriteback

import (
	"context"
	"database/sql"
	"time"
)

type priorFile struct {
	original, written, observation []byte
	cover, fingerprint, metadata   string
}

type fileKey struct {
	Root string `json:"root"`
	Path string `json:"path"`
}

func (item *source) key() fileKey { return fileKey{item.RootID, item.RelativePath} }

func (service *Service) priorFiles(ctx context.Context, items []source) (map[fileKey]priorFile, error) {
	type target struct {
		fileKey
		Size     int64     `json:"size"`
		Modified time.Time `json:"modified"`
	}
	var targets []target
	for _, item := range items {
		if item.Reason == "" {
			targets = append(targets, target{item.key(), item.size, item.modified})
		}
	}
	if len(targets) == 0 {
		return nil, nil
	}
	rows, err := service.db.QueryContext(ctx, `SELECT f.root::text,f.path,w.original_tags,w.written_tags,coalesce(w.original_cover,''),
 coalesce(w.content_fingerprint,''),coalesce(w.written_metadata,''),c.observation
 FROM jsonb_to_recordset($1::jsonb) f(root uuid,path text,size bigint,modified timestamptz)
 LEFT JOIN tag_writeback_files w ON w.root_id=f.root AND w.relative_path=f.path AND w.state='done'
 LEFT JOIN library_parse_cache c ON w.root_id IS NULL AND c.root_id=f.root AND c.relative_path=f.path
 AND c.source_size=f.size AND c.source_modified_at=f.modified`, targets)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[fileKey]priorFile, len(targets))
	for rows.Next() {
		var key fileKey
		var prior priorFile
		if err := rows.Scan(&key.Root, &key.Path, &prior.original, &prior.written, &prior.cover, &prior.fingerprint, &prior.metadata, &prior.observation); err != nil {
			return nil, err
		}
		result[key] = prior
	}
	return result, rows.Err()
}

func (service *Service) registerFiles(ctx context.Context, files []*preparedFile) error {
	if len(files) == 0 {
		return nil
	}
	type registration struct {
		fileKey
		Track       string         `json:"track"`
		Previous    bool           `json:"previous"`
		Original    *snapshot      `json:"original"`
		Cover       string         `json:"cover"`
		Observation map[string]any `json:"observation"`
		Fingerprint string         `json:"fingerprint"`
		Job         pending        `json:"job"`
	}
	batch := make([]registration, 0, len(files))
	for _, file := range files {
		item := file.item
		entry := registration{item.key(), item.TrackID, item.state == "done", nil, file.cover, file.observation, item.fingerprint, file.pending}
		if !entry.Previous {
			entry.Original = &file.original
		}
		batch = append(batch, entry)
	}
	var count int
	err := service.db.QueryRowContext(ctx, `WITH batch AS MATERIALIZED (SELECT * FROM jsonb_to_recordset($1::jsonb)
 AS f(root uuid,path text,track uuid,previous bool,original jsonb,cover text,observation jsonb,fingerprint text,job jsonb)),
 existing AS (UPDATE tag_writeback_files w SET state='writing',pending=f.job,updated_at=now() FROM batch f
 WHERE f.previous AND w.root_id=f.root AND w.relative_path=f.path AND w.state='done' RETURNING 1),
 fresh AS (INSERT INTO tag_writeback_files(root_id,relative_path,track_ids,state,original_tags,original_cover,original_observation,content_fingerprint,pending)
 SELECT root,path,ARRAY[track],'writing',original,nullif(cover,''),observation,fingerprint,job FROM batch WHERE NOT previous
 ON CONFLICT(root_id,relative_path) DO UPDATE SET state='writing',pending=excluded.pending,updated_at=now(),
 original_tags=excluded.original_tags,original_cover=excluded.original_cover,original_observation=excluded.original_observation,
 track_ids=excluded.track_ids,content_fingerprint=excluded.content_fingerprint WHERE tag_writeback_files.state='failed' RETURNING 1)
 SELECT (SELECT count(*) FROM existing)+(SELECT count(*) FROM fresh)`, batch).Scan(&count)
	if err == nil && count != len(files) {
		return ErrBusy
	}
	return err
}

func (service *Service) saveCopies(ctx context.Context, files []*preparedFile) error {
	var jobs []pending
	for _, file := range files {
		if file.item.Reason == "" {
			jobs = append(jobs, file.pending)
		}
	}
	if len(jobs) == 0 {
		return nil
	}
	result, err := service.db.ExecContext(ctx, `UPDATE tag_writeback_files w SET pending=job,updated_at=now()
 FROM jsonb_array_elements($1::jsonb) job WHERE w.state='writing' AND w.pending->>'Temp'=job->>'Temp'`, jobs)
	if err != nil {
		return err
	}
	return requireCount(result, len(jobs))
}

func requireCount(result sql.Result, expected int) error {
	count, err := result.RowsAffected()
	if err == nil && count != int64(expected) {
		return ErrBusy
	}
	return err
}

func supersede(ctx context.Context, db executor, keys []fileKey) error {
	if len(keys) == 0 {
		return nil
	}
	_, err := db.ExecContext(ctx, `WITH changed AS (UPDATE tag_writeback_files w SET state='superseded',pending=NULL,updated_at=now()
 FROM jsonb_to_recordset($1::jsonb) f(root uuid,path text) WHERE w.root_id=f.root AND w.relative_path=f.path AND w.state IN ('done','writing')
 RETURNING w.root_id,w.relative_path) DELETE FROM tag_writeback_baselines b USING changed c WHERE b.root_id=c.root_id AND b.relative_path=c.relative_path`, keys)
	return err
}
