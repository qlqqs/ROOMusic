package ingest

import (
	"context"
	"database/sql"
	"maps"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/searchindex"
)

// MarkMissingSourcesWithFeedback 保持全根一个终态事务；核心更新和变更记账各按 256 行处理。
// 所有既有发行锁均先于组锁；报告锁失败会释放该尝试的锁并降级到原有核心路径。
func MarkMissingSourcesWithFeedback(ctx context.Context, tx *sql.Tx, scanID string, rootIDs []string, feedback *ScanFeedback) error {
	return MarkMissingInDirectories(ctx, tx, scanID, rootIDs, nil, feedback)
}

// MarkMissingInDirectories 在同一终态事务内更新本轮覆盖的来源和反馈。
// directories 按根 ID 指定直属目录数组；JSON null 代表该根整树，nil 参数代表所有指定根均已遍历全树。
func MarkMissingInDirectories(ctx context.Context, tx *sql.Tx, scanID string, rootIDs []string, directories []byte, feedback *ScanFeedback) error {
	scope, err := scanTracksInScope(rootIDs, directories)
	if err != nil {
		return err
	}
	if err := LockProjectionWrites(ctx, tx); err != nil {
		return err
	}
	// 缺失集合属于核心事务，反馈保存点回滚后仍用同一份 ID 继续分批。
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE scan_missing_ids(id uuid PRIMARY KEY) ON COMMIT DROP`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `WITH candidates AS NOT MATERIALIZED (
		SELECT t.id,t.source_root_id,`+TrackDirectorySQL+` AS directory FROM tracks t
		WHERE t.source_status='present' AND t.observed_at<(SELECT started_at FROM scan_runs WHERE id=$4::uuid)
	), covered AS (`+scopedTrackRowsSQL+`)
	INSERT INTO scan_missing_ids SELECT id FROM covered`, scope.wholeRoots, scope.roots, scope.directories, scanID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `ANALYZE scan_missing_ids`); err != nil {
		return err
	}
	if err := feedback.attempt(ctx, tx, func() error {
		if err := createFeedbackTables(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE scan_feedback_releases(id uuid PRIMARY KEY) ON COMMIT DROP;
        CREATE TEMP TABLE scan_feedback_groups(id uuid PRIMARY KEY) ON COMMIT DROP`); err != nil {
			return err
		}
		if err := collectFeedbackReleases(ctx, tx); err != nil {
			return err
		}
		if err := lockMissingFeedbackGraph(ctx, tx); err != nil {
			return err
		}
		return snapshotFeedbackGraph(ctx, tx, false, missingFeedbackSources)
	}); err != nil {
		return err
	}
	releases := map[string]bool{}
	batch := `SELECT id FROM scan_missing_ids ORDER BY id LIMIT 256`
	var args []any
	for {
		// 键集推进避免从头跳过已处理曲目；每批至多保留 256 个 ID 以刷新搜索可见性。
		rows, err := tx.QueryContext(ctx, `WITH batch AS (
`+batch+`
  ), changed AS (
   UPDATE tracks SET source_status='missing' WHERE id IN (SELECT id FROM batch) RETURNING id,medium_id
  ) SELECT c.id::text,m.release_id FROM changed c JOIN media m ON m.id=c.medium_id ORDER BY c.id`, args...)
		if err != nil {
			return err
		}
		ids := make([]string, 0, 256)
		for rows.Next() {
			var id, release string
			if err := rows.Scan(&id, &release); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
			releases[release] = true
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
		// 取值、艺人与搜索投影属于核心目录事务，不放入可降级的反馈保存点。
		if err := searchindex.RefreshTrackVisibility(ctx, tx, ids); err != nil {
			return err
		}
		batch = `SELECT id FROM scan_missing_ids WHERE id>$1::uuid ORDER BY id LIMIT 256`
		args = []any{ids[len(ids)-1]}
	}
	if len(releases) > 0 {
		ids := slices.Sorted(maps.Keys(releases))
		if err := projections.Refresh(ctx, tx, projections.Changes{Releases: ids, ArtistReleases: ids}); err != nil {
			return err
		}
	}
	if err := cleanupReplacedSources(ctx, tx, scope); err != nil {
		return err
	}
	return feedback.attempt(ctx, tx, func() error {
		if err := snapshotFeedbackGraph(ctx, tx, true, missingFeedbackSources); err != nil {
			return err
		}
		return feedback.recordChanges(ctx, tx)
	})
}

func collectFeedbackReleases(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO scan_feedback_releases(id)
  SELECT m.release_id FROM tracks t JOIN media m ON m.id=t.medium_id JOIN scan_missing_ids s ON s.id=t.id ON CONFLICT(id) DO NOTHING`); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `ANALYZE scan_feedback_releases`)
	return err
}

func collectFeedbackGroups(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO scan_feedback_groups(id)
  SELECT DISTINCT r.group_id FROM releases r JOIN scan_feedback_releases s ON s.id=r.id ON CONFLICT(id) DO NOTHING`); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `ANALYZE scan_feedback_groups`)
	return err
}

func lockMissingFeedbackGraph(ctx context.Context, tx *sql.Tx) error {
	// 聚合只返回一个计数，锁集合按 UUID 升序在服务端消费。不可把关联读取合进此语句。
	if _, err := tx.ExecContext(ctx, `SELECT COUNT(*) FROM (SELECT r.id FROM releases r
  JOIN scan_feedback_releases s ON s.id=r.id ORDER BY r.id FOR UPDATE OF r) locked`); err != nil {
		return err
	}
	var changed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tracks t JOIN media m ON m.id=t.medium_id
  JOIN scan_missing_ids s ON s.id=t.id WHERE NOT EXISTS(SELECT 1 FROM scan_feedback_releases r WHERE r.id=m.release_id))`).Scan(&changed); err != nil {
		return err
	}
	if changed {
		// 集合失效时不追加锁、不重试：回滚当前反馈尝试后立即降级，保持核心路径。
		return errFeedbackLockSetChanged
	}
	if err := collectFeedbackGroups(ctx, tx); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `SELECT COUNT(*) FROM (SELECT g.id FROM release_groups g
  JOIN scan_feedback_groups s ON s.id=g.id ORDER BY g.id FOR SHARE OF g) locked`)
	return err
}
