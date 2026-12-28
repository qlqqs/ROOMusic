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
		WHERE t.source_status='present' AND NOT `+trackObservedSinceSQL("(SELECT started_at FROM scan_runs WHERE id=$4::uuid)")+`
	), covered AS (`+scopedTrackRowsSQL("$1", "$2", "$3")+`)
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
   UPDATE tracks t SET source_status='missing',observed_at=`+TrackObservedAtSQL+` WHERE t.id IN (SELECT id FROM batch) RETURNING t.id,t.medium_id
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
		if err := refreshMissingReleases(ctx, tx, slices.Sorted(maps.Keys(releases))); err != nil {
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

// missingReleaseRefreshChunk 限制一次载入内存、写成一个 JSON 参数的发行数。
const missingReleaseRefreshChunk = 128

// refreshMissingReleases 在同一事务内按块发布取值与艺人投影，结果与一次刷新全部发行相同。
func refreshMissingReleases(ctx context.Context, tx *sql.Tx, ids []string) error {
	if len(ids) > missingReleaseRefreshChunk {
		// 分块后多次取锁不再整体有序，与不持有目录写锁的关注项刷新可能互相等待。
		// 先按一次刷新的次序取齐发行行锁和关注项桶锁；桶的算法与 catalog_refresh_attention 相同。
		if _, err := tx.ExecContext(ctx, `SELECT id FROM releases WHERE id=ANY($1::uuid[]) ORDER BY id FOR NO KEY UPDATE`, ids); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':attention'),bucket)
 FROM (SELECT DISTINCT (hashtext(id::text) & 1023) AS bucket FROM unnest($1::uuid[]) id) affected ORDER BY bucket`, ids); err != nil {
			return err
		}
	}
	for chunk := range slices.Chunk(ids, missingReleaseRefreshChunk) {
		if err := projections.Refresh(ctx, tx, projections.Changes{Releases: chunk, ArtistReleases: chunk}); err != nil {
			return err
		}
	}
	if len(ids) <= missingReleaseRefreshChunk {
		return nil
	}
	// 角色署名是否拆开取决于其他发行的主署名。各块的主署名都已换新后再核对一遍，前面的块不会留下旧依据。
	for chunk := range slices.Chunk(ids, missingReleaseRefreshChunk) {
		if err := projections.RefreshScan(ctx, tx, projections.Changes{}, chunk, nil); err != nil {
			return err
		}
	}
	return nil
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
