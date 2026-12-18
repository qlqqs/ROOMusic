package tagwriteback

import (
	"context"
	"database/sql"
	"time"
)

type replacement struct {
	Root     string    `json:"root"`
	Path     string    `json:"path"`
	Track    string    `json:"track"`
	OldSize  int64     `json:"old_size"`
	OldNS    int64     `json:"old_ns"`
	OldTime  time.Time `json:"old_time"`
	Size     int64     `json:"size"`
	NS       int64     `json:"ns"`
	Modified time.Time `json:"modified"`
	Restore  bool      `json:"restore"`
	RunID    string    `json:"run_id"`
}

func (prepared *preparedFile) replacement() replacement {
	item, job := prepared.item, prepared.pending
	return replacement{item.RootID, item.RelativePath, item.TrackID, job.OldSize, job.OldNS, time.Unix(0, job.OldNS).UTC().Truncate(time.Microsecond),
		prepared.size, prepared.ns, time.Unix(0, prepared.ns).UTC().Truncate(time.Microsecond), job.Restore, job.RunID}
}

const replacementRows = `WITH files AS MATERIALIZED (SELECT * FROM jsonb_to_recordset($1::jsonb) AS f(
 root uuid,path text,track uuid,old_size bigint,old_ns bigint,old_time timestamptz,size bigint,ns bigint,modified timestamptz,restore bool,run_id text))`

func rebase(ctx context.Context, tx *sql.Tx, files []replacement) error {
	if len(files) == 0 {
		return nil
	}
	query := replacementRows + `, original AS MATERIALIZED (
 SELECT t.id,t.content_fingerprint,t.cue_index_frames,t.cue_end_frames,f.* FROM files f JOIN tracks t ON t.id=f.track
 WHERE t.source_root_id=f.root AND t.relative_path=f.path AND (t.source_size,t.source_modified_at) IN ((f.old_size,f.old_time),(f.size,f.modified))),`
	for _, table := range []string{"track_analyses", "track_embeddings", "track_acoustic_fingerprints"} {
		query += ` updated_` + table + ` AS (UPDATE ` + table + ` a SET source_size=f.size,source_modified_at=f.modified FROM original f
 WHERE a.track_id=f.id AND (a.source_size,a.source_modified_at,a.content_fingerprint,a.cue_index_frames,a.cue_end_frames)
 IS NOT DISTINCT FROM (f.old_size,f.old_time,f.content_fingerprint,f.cue_index_frames,f.cue_end_frames)),`
	}
	query += ` updated_cache AS (
 UPDATE library_parse_cache c SET source_size=f.size,source_modified_at=f.modified FROM original f
 WHERE c.root_id=f.root AND c.relative_path=f.path AND (c.source_size,c.source_modified_at)=(f.old_size,f.old_time)),
 baselines AS (
 INSERT INTO tag_writeback_baselines AS b(root_id,relative_path,original_size,original_ns,original_modified_at,physical_size,physical_ns,physical_modified_at,restored_fields)
 SELECT f.root,f.path,f.old_size,f.old_ns,f.old_time,f.size,f.ns,f.modified,CASE WHEN f.restore THEN
 (SELECT jsonb_object_agg(key,w.original_observation->key) FROM jsonb_object_keys(w.original_observation || (w.pending->'Observation')) key
 WHERE key<>'Artwork' AND w.original_observation->key IS DISTINCT FROM w.pending->'Observation'->key) END
 FROM original f JOIN tag_writeback_files w ON w.root_id=f.root AND w.relative_path=f.path
 ON CONFLICT(root_id,relative_path) DO UPDATE SET physical_size=excluded.physical_size,physical_ns=excluded.physical_ns,
 physical_modified_at=excluded.physical_modified_at,restored_fields=excluded.restored_fields),
 restored AS (DELETE FROM tag_writeback_files w USING original f WHERE w.root_id=f.root AND w.relative_path=f.path AND f.restore),
 completed AS (UPDATE tag_writeback_files w SET state='done',updated_at=now(),pending=NULL,
 written_size=f.size,written_modified_at=f.modified,written_tags=w.pending->'Written',written_observation=w.pending->'Observation',written_metadata=nullif(w.pending->>'Metadata',''),
 run_ids=CASE WHEN f.run_id='' OR nullif(f.run_id,'')::uuid=ANY(w.run_ids) THEN w.run_ids ELSE array_append(w.run_ids,f.run_id::uuid) END
 FROM original f WHERE w.root_id=f.root AND w.relative_path=f.path AND NOT f.restore)
 UPDATE tracks t SET source_size=f.size,source_modified_at=f.modified FROM original f WHERE t.id=f.id`
	if _, err := tx.ExecContext(ctx, `SET LOCAL roomusic.tag_writeback_rebase = 'on'`); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, query, files)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `SET LOCAL roomusic.tag_writeback_rebase = 'off'`); err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != int64(len(files)) {
		return errSourceChanged
	}
	return err
}
