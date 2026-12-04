package ingest

import (
	"context"
	"database/sql"
)

// 清扫只在成功提交时记下截止时间；中途取消的运行仍保护尚未撤销的决定。
const activeSourceOperation = `op.origin->>'source' IS DISTINCT FROM 'curation' AND op.operation_type<>'revert'
 AND NOT EXISTS (SELECT FROM operations undone WHERE undone.reverts_operation_id=op.id)
 AND op.created_at>coalesce((SELECT max((reset->>'swept_through')::timestamptz) FROM curation_redo_runs
 WHERE reset ? 'swept_through'),'-infinity'::timestamptz)`

// 身份规划和负向清理共用此判定。t、r 分别是来源曲目及其展示发行。
const hasSourceUserData = `(
 EXISTS (SELECT FROM favorite_tracks WHERE track_id=t.id)
 OR EXISTS (SELECT FROM rating_tracks WHERE track_id=t.id)
 OR EXISTS (SELECT FROM play_history WHERE track_id=t.id)
 OR EXISTS (SELECT FROM personal_playlist_items WHERE track_id=t.id)
 OR EXISTS (SELECT FROM personal_playlist_undo WHERE track_id=t.id OR previous_track_id=t.id)
 OR EXISTS (SELECT FROM playback_queue_entries WHERE track_id=t.id)
 OR EXISTS (SELECT FROM track_corrections WHERE track_id=t.id)
 OR EXISTS (SELECT FROM artist_assignment_overrides WHERE track_id=t.id OR release_id=r.id)
 OR EXISTS (SELECT FROM release_corrections WHERE release_id=r.id)
 OR EXISTS (SELECT FROM release_issue_reviews WHERE release_id=r.id)
 OR EXISTS (SELECT FROM releases sibling WHERE sibling.group_id=r.group_id AND sibling.id<>r.id)
 OR EXISTS (SELECT FROM release_groups WHERE default_release_id=r.id)
 OR EXISTS (SELECT FROM favorite_albums WHERE group_id=r.group_id)
 OR EXISTS (SELECT FROM rating_albums WHERE group_id=r.group_id)
 OR EXISTS (SELECT FROM release_merges WHERE source_release_id=r.id OR target_release_id=r.id)
 OR EXISTS (SELECT FROM operations_release_targets ref JOIN operations op ON op.id=ref.operation_id
            WHERE ref.release_id=r.id AND ` + activeSourceOperation + `)
 OR EXISTS (SELECT FROM operations op WHERE ` + activeSourceOperation + `
            AND ((op.target_type='track' AND op.target_id=t.id) OR (op.target_type='release' AND op.target_id=r.id)
              OR (op.target_type='release_group' AND op.target_id=r.group_id)
              OR op.after_state #>> '{source,release_id}'=r.id::text))
 OR EXISTS (SELECT FROM external_links link WHERE link.method='manual' AND
            ((link.object_type='track' AND link.object_id=t.id) OR (link.object_type='release' AND link.object_id=r.id)
              OR (link.object_type='release_group' AND link.object_id=r.group_id)))
 OR EXISTS (SELECT FROM curation_suppressions s WHERE
            (s.target_type='track' AND s.target_id=t.id) OR (s.target_type IN ('release','release_group_match') AND s.target_id=r.id)
            OR (s.target_type='release_group' AND s.target_id=r.group_id))
)`

// 规划不占锁。持久化前按发行、组、曲目加锁，新出现的个人数据随旧身份保留。
func protectLateReplacements(ctx context.Context, tx *sql.Tx, scanID, rootID string, candidate OrganizedCandidate, plans map[string]trackPlan) (bool, error) {
	var ids []string
	for _, plan := range plans {
		if plan.InPlaceReplacement {
			ids = append(ids, plan.TrackID)
		}
	}
	if len(ids) == 0 {
		return false, nil
	}
	const releasesOfTracks = `SELECT m.release_id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=ANY($1::uuid[])`
	for _, query := range []string{
		`SELECT id FROM releases WHERE id IN (` + releasesOfTracks + `) ORDER BY id FOR UPDATE`,
		`SELECT id FROM release_groups WHERE id IN (SELECT group_id FROM releases WHERE id IN (` + releasesOfTracks + `)) ORDER BY id FOR UPDATE`,
		`SELECT id FROM tracks WHERE id=ANY($1::uuid[]) ORDER BY id FOR UPDATE`,
	} {
		if _, err := tx.ExecContext(ctx, query, ids); err != nil {
			return false, err
		}
	}
	key := CandidateIdentity(rootID, candidate.Anchor)
	var changed bool
	err := tx.QueryRowContext(ctx, `WITH replaced AS (
		UPDATE scan_observations o SET planned_track_id=NULL, previous_release_id=NULL
		FROM tracks t JOIN media m ON m.id=t.medium_id JOIN releases r ON r.id=m.release_id
		WHERE o.scan_run_id=$1 AND o.root_id=$2 AND o.candidate_key=$3 AND o.planned
		  AND o.planned_track_id=t.id AND t.id=ANY($4::uuid[]) AND `+hasSourceUserData+`
		RETURNING COALESCE(o.fingerprint_path,o.relative_path) AS path
	), diagnostics AS (
		INSERT INTO scan_diagnostics(scan_run_id,relative_path,kind,message)
		SELECT DISTINCT $1::uuid,path,'content_replaced','同一路径的音频内容已变化，已作为新曲目'
		FROM replaced ORDER BY path LIMIT (SELECT GREATEST(100-COUNT(*),0) FROM scan_diagnostics WHERE scan_run_id=$1)
	) SELECT EXISTS(SELECT FROM replaced)`, scanID, rootID, key, ids).Scan(&changed)
	if err != nil || !changed {
		return false, err
	}
	// 剩余沿用成员仍严格过半时保留原发行，否则此候选按原规则新建发行。
	_, err = tx.ExecContext(ctx, `UPDATE scan_observations SET planned_release_id=NULL
		WHERE scan_run_id=$1 AND root_id=$2 AND candidate_key=$3 AND planned AND planned_release_id IS NOT NULL
		  AND (SELECT COUNT(*) FILTER (WHERE previous_release_id=planned_release_id)*2 <= COUNT(*)
		       FROM scan_observations WHERE scan_run_id=$1 AND root_id=$2 AND candidate_key=$3 AND planned)`, scanID, rootID, key)
	return true, err
}

// cleanupReplacedSources 在成功扫描的终态事务中，只从实际删除的曲目向上收集空发行及组。
func cleanupReplacedSources(ctx context.Context, tx *sql.Tx, rootIDs []string, directories []byte) error {
	result, err := tx.ExecContext(ctx, `CREATE TEMP TABLE replaced_sources ON COMMIT DROP AS
		SELECT missing_track.id AS track_id, m.release_id, r.group_id
		FROM replaced_missing_sources replaced JOIN tracks missing_track ON missing_track.id=replaced.id JOIN media m ON m.id=missing_track.medium_id JOIN releases r ON r.id=m.release_id
		WHERE missing_track.source_root_id=ANY($1::uuid[])
		AND ($2::jsonb IS NULL OR ($2::jsonb->missing_track.source_root_id::text) ? regexp_replace(
		  CASE WHEN missing_track.source_kind='cue_virtual' THEN missing_track.cue_sheet_path ELSE missing_track.relative_path END,'(^|/)[^/]*$',''))`, rootIDs, directories)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	// 已经缺失的旧轨也可能刚刚被替代，含人工状态而保留的旧轨同样退出待办。
	if _, err := tx.ExecContext(ctx, `SELECT catalog_refresh_attention(ARRAY(SELECT DISTINCT release_id FROM replaced_sources))`); err != nil {
		return err
	}
	// 先按治理锁序锁住待检查对象，再用新快照读取人工状态。收藏和歌单的外键插入也会等待这些锁。
	for _, query := range []string{
		`SELECT id FROM releases WHERE id IN (SELECT release_id FROM replaced_sources) ORDER BY id FOR UPDATE`,
		`SELECT id FROM release_groups WHERE id IN (SELECT group_id FROM replaced_sources) ORDER BY id FOR UPDATE`,
		`SELECT id FROM tracks WHERE id IN (SELECT track_id FROM replaced_sources) ORDER BY id FOR UPDATE`,
		`DELETE FROM replaced_sources x USING tracks t, releases r WHERE t.id=x.track_id AND r.id=x.release_id AND (r.group_id<>x.group_id OR ` + hasSourceUserData + `)`,
		`DELETE FROM tracks WHERE id IN (SELECT track_id FROM replaced_sources)`,
		`DELETE FROM curation_work_states WHERE subject IN ('lyrics','fingerprint') AND target_id IN (SELECT track_id FROM replaced_sources)`,
		`DELETE FROM external_links WHERE object_type='track' AND object_id IN (SELECT track_id FROM replaced_sources)`,
		`DELETE FROM releases r WHERE r.id IN (SELECT release_id FROM replaced_sources)
		  AND NOT EXISTS (SELECT FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=r.id)`,
		`DELETE FROM curation_work_states w WHERE (w.subject IN ('release','artwork','plugin_release') AND w.target_id IN
		  (SELECT x.release_id FROM replaced_sources x WHERE NOT EXISTS (SELECT FROM releases WHERE id=x.release_id)))`,
		`DELETE FROM scan_candidate_states WHERE release_id IN (SELECT x.release_id FROM replaced_sources x WHERE NOT EXISTS (SELECT FROM releases WHERE id=x.release_id))`,
		`DELETE FROM external_links WHERE object_type='release' AND object_id IN
		  (SELECT x.release_id FROM replaced_sources x WHERE NOT EXISTS (SELECT FROM releases WHERE id=x.release_id))`,
		`DELETE FROM release_groups g WHERE g.id IN (SELECT group_id FROM replaced_sources)
		  AND NOT EXISTS (SELECT FROM releases WHERE group_id=g.id)`,
		`DELETE FROM external_links WHERE object_type='release_group' AND object_id IN
		  (SELECT x.group_id FROM replaced_sources x WHERE NOT EXISTS (SELECT FROM release_groups WHERE id=x.group_id))`,
	} {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	return nil
}
