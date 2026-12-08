package ingest

import (
	"context"
	"database/sql"
)

// 所有查询都使用在投影写锁和治理行锁内确定的集合；组范围只包含最后一个版本也被移除的组。
func clearRootReferences(ctx context.Context, tx *sql.Tx, rootID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM scan_diagnostics WHERE root_id=$1`, rootID); err != nil {
		return err
	}
	for _, query := range []string{
		`WITH songs AS (DELETE FROM favorite_tracks WHERE track_id IN (SELECT id FROM removed_tracks) RETURNING user_id),
		 albums AS (DELETE FROM favorite_albums WHERE group_id IN (SELECT id FROM removed_groups) RETURNING user_id)
		 UPDATE personal_favorite_state SET revision=revision+1 WHERE user_id IN (SELECT user_id FROM songs UNION SELECT user_id FROM albums)`,
		`DELETE FROM rating_tracks WHERE track_id IN (SELECT id FROM removed_tracks)`,
		`DELETE FROM rating_albums WHERE group_id IN (SELECT id FROM removed_groups)`,
		`DELETE FROM play_history WHERE track_id IN (SELECT id FROM removed_tracks)`,
		`DELETE FROM personal_playlist_undo WHERE track_id IN (SELECT id FROM removed_tracks) OR previous_track_id IN (SELECT id FROM removed_tracks)`,
		`WITH entries AS (DELETE FROM personal_playlist_items WHERE track_id IN (SELECT id FROM removed_tracks) RETURNING playlist_id),
		 changed AS (SELECT playlist_id,count(*) AS removed FROM entries GROUP BY playlist_id)
		 UPDATE personal_playlists p SET revision=revision+1,updated_at=clock_timestamp(),
		   track_count=(SELECT count(*) FROM personal_playlist_items i WHERE i.playlist_id=p.id)-c.removed
		 FROM changed c WHERE p.id=c.playlist_id`,
		`DELETE FROM artist_assignment_overrides WHERE track_id IN (SELECT id FROM removed_tracks) OR release_id IN (SELECT id FROM removed_releases)`,
		`DELETE FROM curation_work_states WHERE subject IN ('lyrics','fingerprint') AND target_id IN (SELECT id FROM removed_tracks)
		 OR subject IN ('release','artwork','plugin_release') AND target_id IN (SELECT id FROM removed_releases)`,
		// release_group_match 是发行自己的组级匹配，release_group 才指向本地组。
		`DELETE FROM external_links WHERE object_type='track' AND object_id IN (SELECT id FROM removed_tracks)
		 OR object_type IN ('release','release_group_match') AND object_id IN (SELECT id FROM removed_releases)
		 OR object_type='release_group' AND object_id IN (SELECT id FROM removed_groups)`,
		`DELETE FROM curation_suppressions WHERE target_type='track' AND target_id IN (SELECT id FROM removed_tracks)
		 OR target_type IN ('release','release_group_match') AND target_id IN (SELECT id FROM removed_releases)
		 OR target_type='release_group' AND target_id IN (SELECT id FROM removed_groups)
		 OR target_type='release' AND subject='release_merge' AND value->>'release_id' IN (SELECT id::text FROM removed_releases)
		 OR target_type='release' AND subject='group_join' AND value->>'group_id' IN (SELECT id::text FROM removed_groups)`,
		// 保持维护阶段计数与剩余工作一致，避免待办删完后阶段仍等待最后一批。
		`WITH work AS (DELETE FROM catalog_projection_work WHERE
		   subject_kind='track' AND subject_id IN (SELECT id FROM removed_tracks)
		   OR subject_kind='release' AND subject_id IN (SELECT id FROM removed_releases)
		   RETURNING build_id,phase,completed),
		 delta AS (SELECT build_id,phase,count(*) FILTER (WHERE NOT completed) AS pending FROM work GROUP BY build_id,phase)
		 UPDATE catalog_projection_phases p SET completed=p.completed+d.pending
		 FROM delta d WHERE (p.build_id,p.phase)=(d.build_id,d.phase)`,
		`DELETE FROM catalog_projection_subject_state WHERE subject_kind='track' AND subject_id IN (SELECT id FROM removed_tracks)
		 OR subject_kind='release' AND subject_id IN (SELECT id FROM removed_releases)`,
		`DELETE FROM scan_added_releases WHERE release_id IN (SELECT id FROM removed_releases)`,
		`DELETE FROM scan_catalog_changes WHERE entity_kind='track' AND entity_id IN (SELECT id FROM removed_tracks)
		 OR entity_kind='release' AND entity_id IN (SELECT id FROM removed_releases)
		 OR entity_kind='album' AND entity_id IN (SELECT id FROM removed_groups)`,
		`DELETE FROM scan_candidate_states WHERE release_id IN (SELECT id FROM removed_releases)`,
		// 删除收藏的触发器也会写入 love 队列，因此在收藏之后清理队列。
		`DELETE FROM scrobble_love_queue WHERE track_id IN (SELECT id FROM removed_tracks)`,
		`DELETE FROM scrobble_remote_loves WHERE track_id IN (SELECT id FROM removed_tracks)`,
		`DELETE FROM listenbrainz_msids WHERE track_id IN (SELECT id FROM removed_tracks)`,
		`DELETE FROM local_credit_parts WHERE role IN ('album_artist','release_artist') AND target_id IN (SELECT id FROM removed_releases)
		 OR role NOT IN ('album_artist','release_artist') AND target_id IN (SELECT id FROM removed_tracks)
		 OR split_part(source_ref,'/',1) IN (SELECT id::text FROM removed_tracks)`,
	} {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	return nil
}
