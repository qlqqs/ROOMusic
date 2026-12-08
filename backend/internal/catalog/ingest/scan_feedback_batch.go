package ingest

import (
	"context"
	"database/sql"
)

// 在持有 CATP 的事务中读本批的规划。版本组可能跨批，其沿用发行也决定新发行加入哪个已有组。
type feedbackInput struct {
	paths, identities, versionKeys []string
	tracks, releases, groups       []string
}

func batchFeedbackInput(rootID string, candidates []BatchCandidate) feedbackInput {
	var input feedbackInput
	seenGroups := make(map[*CandidateVersionGroup]bool)
	for _, candidate := range candidates {
		groupID := candidate.JoinGroupID
		if group := candidate.Group; group != nil {
			groupID = group.id
			if groupID == "" && !seenGroups[group] {
				seenGroups[group] = true
				input.versionKeys = append(input.versionKeys, group.Keys...)
			}
		}
		if groupID != "" {
			input.groups = append(input.groups, groupID)
		}
		for _, disc := range candidate.Mediums {
			for _, track := range disc {
				input.paths = append(input.paths, NormalizedPath(track.Observation.RelativePath))
				input.identities = append(input.identities, SourceIdentityForObservation(rootID, track.Observation))
			}
		}
	}
	return input
}

func (in *feedbackInput) loadPlans(ctx context.Context, tx *sql.Tx, scanID, rootID string) error {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT planned_track_id::text,planned_release_id::text FROM scan_observations
		WHERE scan_run_id=$1 AND root_id=$2 AND planned AND relative_path=ANY($3::text[])
		UNION SELECT NULL,planned_release_id::text FROM scan_observations
		WHERE scan_run_id=$1 AND root_id=$2 AND planned AND candidate_key=ANY($4::text[]) AND planned_release_id IS NOT NULL`,
		scanID, rootID, in.paths, in.versionKeys)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var track, release sql.NullString
		if err := rows.Scan(&track, &release); err != nil {
			return err
		}
		if track.Valid {
			in.tracks = append(in.tracks, track.String)
		}
		if release.Valid {
			in.releases = append(in.releases, release.String)
		}
	}
	return rows.Err()
}

func (f *ScanFeedback) captureBatch(ctx context.Context, tx *sql.Tx, rootID string, input feedbackInput) error {
	return f.attempt(ctx, tx, func() error {
		if err := createFeedbackTables(ctx, tx); err != nil {
			return err
		}
		return captureBatchFeedback(ctx, tx, f.scanID, rootID, input)
	})
}

// 发行锁、锁后复查、组锁是三条独立语句；复查发现新发行时由反馈保存点释放已经取得的锁。
func captureBatchFeedback(ctx context.Context, tx *sql.Tx, scanID, rootID string, input feedbackInput) error {
	if err := input.loadPlans(ctx, tx, scanID, rootID); err != nil {
		return err
	}
	const graph = `WITH old_tracks AS MATERIALIZED (
		SELECT t.id,m.release_id FROM tracks t JOIN media m ON m.id=t.medium_id
		WHERE t.id=ANY($1::uuid[]) OR t.source_identity=ANY($2::text[])
	), scope(kind,id) AS (
		SELECT 'track',id FROM old_tracks UNION SELECT 'release',release_id FROM old_tracks
		UNION SELECT 'release',id FROM releases WHERE id=ANY($3::uuid[])
		UNION SELECT 'release',target_release_id FROM release_merges WHERE source_release_id=ANY($3::uuid[])
	) `
	if _, err := tx.ExecContext(ctx, graph+`INSERT INTO scan_feedback_scope(kind,id) SELECT kind,id FROM scope`,
		input.tracks, input.identities, input.releases); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `SELECT COUNT(*) FROM (SELECT r.id FROM releases r WHERE r.id `+batchFeedbackSources.releases+`
		ORDER BY r.id FOR UPDATE OF r) locked`); err != nil {
		return err
	}
	var changed bool
	if err := tx.QueryRowContext(ctx, graph+`SELECT EXISTS(SELECT kind,id FROM scope EXCEPT SELECT kind,id FROM scan_feedback_scope)`,
		input.tracks, input.identities, input.releases).Scan(&changed); err != nil {
		return err
	}
	if changed {
		return errFeedbackLockSetChanged
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO scan_feedback_scope(kind,id)
		SELECT 'album',group_id FROM releases WHERE id `+batchFeedbackSources.releases+`
		UNION SELECT 'album',id FROM release_groups WHERE id=ANY($1::uuid[])`, input.groups); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `SELECT COUNT(*) FROM (SELECT id FROM release_groups WHERE id `+batchFeedbackSources.groups+`
		ORDER BY id FOR SHARE) locked`); err != nil {
		return err
	}
	return snapshotFeedbackGraph(ctx, tx, false, batchFeedbackSources)
}

type feedbackWritten struct {
	tracks, identities, releases              []string
	createdIDs, createdTitles, createdArtists []string
}

func (w *feedbackWritten) include(rootID string, input CandidateWrite, saved savedCandidate) {
	w.releases = append(w.releases, saved.ReleaseID)
	w.tracks = append(w.tracks, saved.TrackIDs...)
	if saved.Created {
		// persistRelease 的新发行 INSERT 直接写入这两个值；创建历史保留投影发布前的输入。
		w.createdIDs = append(w.createdIDs, saved.ReleaseID)
		w.createdTitles = append(w.createdTitles, input.Title)
		w.createdArtists = append(w.createdArtists, input.Artist)
	}
	for _, disc := range input.Mediums {
		for _, track := range disc {
			w.identities = append(w.identities, SourceIdentityForObservation(rootID, track.Observation))
		}
	}
}

// 只有 RELEASE SAVEPOINT 成功的候选进入集合。沿用批首的来源身份和发行归属，找回腾位的旧曲目和旧组。
func (w *feedbackWritten) collect(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM scan_feedback_scope`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `WITH old_tracks AS MATERIALIZED (
		SELECT id,release_id FROM scan_feedback_before WHERE kind='track' AND (id=ANY($1::uuid[]) OR source_identity=ANY($2::text[]))
	), touched_releases(id) AS (
		SELECT unnest($3::uuid[]) UNION SELECT release_id FROM old_tracks
		UNION SELECT target_release_id FROM release_merges WHERE source_release_id=ANY($3::uuid[])
	), albums(id) AS (
		SELECT group_id FROM releases WHERE id IN (SELECT id FROM touched_releases)
		UNION SELECT group_id FROM scan_feedback_before WHERE kind='release' AND id IN (SELECT id FROM touched_releases)
	)
	INSERT INTO scan_feedback_scope(kind,id)
	SELECT 'track',id FROM (SELECT unnest($1::uuid[]) AS id UNION SELECT id FROM old_tracks) t
	UNION ALL SELECT 'album',id FROM albums
	UNION ALL SELECT 'release',id FROM touched_releases`, w.tracks, w.identities, w.releases); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM scan_feedback_before b WHERE NOT EXISTS (
		SELECT FROM scan_feedback_scope s WHERE s.kind=b.kind AND s.id=b.id)`)
	return err
}
