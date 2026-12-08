package ingest

import (
	"context"
	"database/sql"
	"errors"
)

var errFeedbackLockSetChanged = errors.New("scan feedback release lock set changed")

// 连接池可能换连接，首次建表的事务也可能回滚，以当前会话实际可见的表为准。
func createFeedbackTables(ctx context.Context, tx *sql.Tx) error {
	var initialized bool
	if err := tx.QueryRowContext(ctx, `SELECT to_regclass('pg_temp.scan_feedback_scope') IS NOT NULL`).Scan(&initialized); err != nil || initialized {
		return err
	}
	_, err := tx.ExecContext(ctx, `CREATE TEMP TABLE scan_feedback_scope(kind text NOT NULL,id uuid NOT NULL,
        PRIMARY KEY(kind,id)) ON COMMIT DELETE ROWS;
    CREATE TEMP TABLE scan_feedback_before(kind text NOT NULL,id uuid NOT NULL,present boolean NOT NULL,
        metadata text,location text,release_id uuid,group_id uuid,artwork text,source_identity text,PRIMARY KEY(kind,id)) ON COMMIT DELETE ROWS;
    CREATE TEMP TABLE scan_feedback_after(LIKE scan_feedback_before INCLUDING ALL) ON COMMIT DELETE ROWS;
    CREATE TEMP TABLE scan_feedback_changes(kind text NOT NULL,id uuid NOT NULL,existed_before boolean NOT NULL,
        present_before boolean NOT NULL,present_after boolean NOT NULL,change_mask integer NOT NULL,PRIMARY KEY(kind,id)) ON COMMIT DELETE ROWS`)
	return err
}

type feedbackSources struct {
	tracks, releases, groups string
	captureSourceIdentity    bool
}

// 候选集合有批大小上限，用 UUID 数组按主键读取。终态对账可能涉及全库，使用已分析的临时集合。
var batchFeedbackSources = feedbackSources{
	tracks:                `=ANY(ARRAY(SELECT id FROM scan_feedback_scope WHERE kind='track'))`,
	releases:              `=ANY(ARRAY(SELECT id FROM scan_feedback_scope WHERE kind='release'))`,
	groups:                `=ANY(ARRAY(SELECT id FROM scan_feedback_scope WHERE kind='album'))`,
	captureSourceIdentity: true,
}
var missingFeedbackSources = feedbackSources{
	tracks:   `IN (SELECT id FROM scan_feedback_tracks)`,
	releases: `IN (SELECT id FROM scan_feedback_releases)`,
	groups:   `IN (SELECT id FROM scan_feedback_groups)`,
}

// 歌词只保留数据库内的比较摘要。来源身份仅用于圈定成功候选曾腾位的曲目。
func snapshotFeedbackGraph(ctx context.Context, tx *sql.Tx, after bool, sources feedbackSources) error {
	table := "scan_feedback_before"
	if after {
		table = "scan_feedback_after"
	}
	sourceIdentity := "NULL"
	if !after && sources.captureSourceIdentity {
		sourceIdentity = "t.source_identity"
	}
	statements := []string{
		`INSERT INTO ` + table + `(kind,id,present,metadata,location,release_id,group_id,artwork,source_identity)
  SELECT 'track',t.id,t.source_status='present',md5(jsonb_build_array(
   t.title,t.artist,t.position,t.disc_number,COALESCE(t.duration_seconds,0),COALESCE(t.codec,''),COALESCE(t.sample_rate,0),COALESCE(t.channels,0),COALESCE(t.bitrate,0),COALESCE(t.bit_depth,0),
   t.source_kind,t.cue_index_frames,t.cue_end_frames,COALESCE(t.cue_isrc,''),COALESCE(t.lyrics,''),COALESCE(t.lyrics_source,''),
   COALESCE((SELECT jsonb_agg(jsonb_build_array(c.role,c.name,c.detail) ORDER BY c.role,c.detail NULLS FIRST,c.name) FROM track_credits c WHERE c.track_id=t.id),'[]'::jsonb))::text),
   md5(jsonb_build_array(t.source_root_id,t.relative_path,t.cue_sheet_path,t.cue_parent_relative_path,t.cue_referenced_file)::text),
   m.release_id,r.group_id,'',` + sourceIdentity + ` FROM tracks t
   JOIN media m ON m.id=t.medium_id JOIN releases r ON r.id=m.release_id WHERE t.id ` + sources.tracks,
		`INSERT INTO ` + table + `(kind,id,present,metadata,location,release_id,group_id,artwork)
  SELECT 'release',r.id,EXISTS(SELECT 1 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=r.id AND t.source_status='present'),
   md5(jsonb_build_array(r.title,r.artist,COALESCE(r.album_artist,''),COALESCE(r.year,0),COALESCE(r.source_type,''),COALESCE(r.media_type,''),to_jsonb(r.genres),to_jsonb(r.album_types),COALESCE(r.catalog_number,''),COALESCE(r.edition,''),COALESCE(r.label,''),COALESCE(r.barcode,''),
   COALESCE((SELECT jsonb_object_agg(v.field,v.value) FROM release_scan_values v WHERE v.release_id=r.id),'{}'::jsonb),
   COALESCE((SELECT jsonb_agg(jsonb_build_array(c.role,c.name) ORDER BY c.role,c.name) FROM release_credits c WHERE c.release_id=r.id),'[]'::jsonb))::text),
   md5(jsonb_build_array(r.source_root_id,r.relative_directory,r.candidate_kind)::text),r.id,r.group_id,
   COALESCE((SELECT storage_key FROM release_artworks a WHERE a.release_id=r.id),'')
   FROM releases r WHERE r.id ` + sources.releases,
		`INSERT INTO ` + table + `(kind,id,present,metadata,location,release_id,group_id,artwork)
  SELECT 'album',g.id,EXISTS(SELECT 1 FROM releases r JOIN media m ON m.release_id=r.id JOIN tracks t ON t.medium_id=m.id
   WHERE r.group_id=g.id AND t.source_status='present'),'','',NULL,g.id,''
   FROM release_groups g WHERE g.id ` + sources.groups,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}
