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
	missing := `FROM tracks t WHERE source_status='present' AND source_root_id=ANY($1::uuid[])
	AND ` + directoryCoveredSQL("$3", "t.source_root_id", TrackDirectorySQL) + `
	AND observed_at<(SELECT started_at FROM scan_runs WHERE id=$2::uuid)`
	if err := LockProjectionWrites(ctx, tx); err != nil {
		return err
	}
	if err := feedback.attempt(ctx, tx, func() error {
		if err := createFeedbackTables(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE scan_feedback_tracks(id uuid PRIMARY KEY) ON COMMIT DROP;
        CREATE TEMP TABLE scan_feedback_releases(id uuid PRIMARY KEY) ON COMMIT DROP;
        CREATE TEMP TABLE scan_feedback_groups(id uuid PRIMARY KEY) ON COMMIT DROP`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO scan_feedback_tracks(id) SELECT id `+missing, rootIDs, scanID, directories); err != nil {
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
	var after string
	for {
		// 键集推进避免从头跳过已处理曲目；每批至多保留 256 个 ID 以刷新搜索可见性。
		rows, err := tx.QueryContext(ctx, `WITH batch AS (
   SELECT id `+missing+` AND ($4::uuid IS NULL OR id>$4::uuid) ORDER BY id LIMIT 256
  ), changed AS (
   UPDATE tracks SET source_status='missing' WHERE id IN (SELECT id FROM batch) RETURNING id,medium_id
  ) SELECT c.id::text,m.release_id FROM changed c JOIN media m ON m.id=c.medium_id ORDER BY c.id`, rootIDs, scanID, directories, nullableString(after))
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
		after = ids[len(ids)-1]
	}
	if len(releases) > 0 {
		ids := slices.Sorted(maps.Keys(releases))
		if err := projections.Refresh(ctx, tx, projections.Changes{Releases: ids, ArtistReleases: ids}); err != nil {
			return err
		}
	}
	if err := cleanupReplacedSources(ctx, tx, rootIDs, directories); err != nil {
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
	// 收尾对账可能覆盖全库。临时表需要在填充后显式更新统计。
	if _, err := tx.ExecContext(ctx, `ANALYZE scan_feedback_tracks`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO scan_feedback_releases(id)
  SELECT m.release_id FROM tracks t JOIN media m ON m.id=t.medium_id JOIN scan_feedback_tracks s ON s.id=t.id ON CONFLICT(id) DO NOTHING`); err != nil {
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
  JOIN scan_feedback_tracks s ON s.id=t.id WHERE NOT EXISTS(SELECT 1 FROM scan_feedback_releases r WHERE r.id=m.release_id))`).Scan(&changed); err != nil {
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
