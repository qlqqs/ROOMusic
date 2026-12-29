package program

import (
	"context"
	"database/sql"
	"maps"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
)

// 扫描记账保存了曲目改挂时的新旧发行；修正成员来自已提交的范围，用户与管家的写入来自操作和忽略记录的目标。
func (w *Worker) refreshChangedReleases(ctx context.Context, from, to sql.NullTime, corrected []string) error {
	opts, err := w.projectionOptions(ctx)
	if err != nil {
		return err
	}
	w.requeueCandidates()
	var after string
	for {
		if err := w.ready(ctx); err != nil {
			return err
		}
		rows, err := w.db.QueryContext(ctx, `WITH runs AS MATERIALIZED (
 SELECT id FROM scan_runs WHERE finished_at>coalesce($1,'-infinity'::timestamptz) AND finished_at<=$2
 ), changed(id) AS (
 SELECT c.entity_id FROM runs JOIN scan_catalog_changes c ON c.scan_run_id=runs.id WHERE c.entity_kind='release'
 UNION SELECT m.release_id FROM runs JOIN scan_catalog_changes c ON c.scan_run_id=runs.id AND c.entity_kind='track'
 JOIN tracks t ON t.id=c.entity_id JOIN media m ON m.id=t.medium_id
 UNION SELECT a.release_id FROM runs JOIN scan_added_releases a ON a.scan_run_id=runs.id
 UNION SELECT unnest($3::uuid[])
 ) SELECT c.id,r.created_at,NOT EXISTS (SELECT FROM curation_stable_releases s WHERE s.id=c.id) FROM changed c LEFT JOIN (releases r JOIN curation_eligible_releases e ON e.id=r.id) ON r.id=c.id
 WHERE c.id>coalesce(nullif($4,'')::uuid,'00000000-0000-0000-0000-000000000000') ORDER BY c.id LIMIT $5`,
			from, to, corrected, after, pageSize)
		if err != nil {
			return err
		}
		var ids, removed []string
		var page []catalog.CurationCursor
		for rows.Next() {
			var id string
			var added sql.NullTime
			var unstable bool
			if err := rows.Scan(&id, &added, &unstable); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
			if added.Valid {
				page = append(page, catalog.CurationCursor{ID: id, AddedAt: added.Time, Unstable: unstable})
			} else {
				removed = append(removed, id)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(ids) == 0 {
			return w.refreshPendingArtists(ctx)
		}
		w.touchCandidates(ids...)
		err = w.refreshChangedPage(ctx, ids, page, removed, opts)
		if retrySnapshot(err) {
			continue
		}
		if err != nil {
			return err
		}
		w.trackReleaseStability(page)
		for _, id := range removed {
			delete(w.unstableReleases, id)
		}
		after = ids[len(ids)-1]
	}
}

func (w *Worker) refreshChangedPage(ctx context.Context, ids []string, page []catalog.CurationCursor, removed []string, opts projectionOptions) error {
	if len(page) > 0 {
		// 启动时目录可能为空，首次有变动的扫描也要建立排序基线。
		_, err := w.db.ExecContext(ctx, `UPDATE curation_settings SET queue_baseline_at=(
 SELECT r.created_at FROM releases r JOIN curation_eligible_releases e ON e.id=r.id ORDER BY r.created_at DESC,r.id DESC LIMIT 1)
 WHERE id=1 AND queue_baseline_at IS NULL`)
		if err != nil {
			return err
		}
		if err := w.projectReleasePage(ctx, page, opts); err != nil {
			return err
		}
	}
	if len(removed) > 0 {
		tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := curation.ProjectReleaseScopes(ctx, tx, removed, map[string]catalog.CurationEvidence{}, MatchRuleVersion); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	if err := w.writer.RefreshLocalAlbumGroups(ctx, ids); err != nil {
		return err
	}
	artists, err := queueIDs(w.db.QueryContext(ctx, "WITH "+catalog.CurationReleaseCreditsCTE("SELECT unnest($1::uuid[])")+`
 SELECT artist_id FROM credits UNION SELECT target_id FROM curation_work_states WHERE subject='artist_media' AND queue_release_id=ANY($1::uuid[])`, ids))
	w.touchArtists(artists)
	return err
}

// addedSuppressions 列出还没投影过的忽略记录。条数与新增对不上时 mismatch 写明原因，只能整轮投影：
// 少了是有记录被删除，多了是有记录的时间早于回看范围（提交太晚，或撤销认领时按原时间写回）。
func addedSuppressions(window curation.SuppressionWindow, previousTotal int64, projected map[string]bool) (added []string, mismatch string) {
	added = unprojected(window.IDs, projected)
	switch expected := previousTotal + int64(len(added)); {
	case window.Total < expected:
		mismatch = "suppression_removed"
	case window.Total > expected:
		mismatch = "suppression_unseen"
	}
	return added, mismatch
}

func unprojected(ids []string, projected map[string]bool) []string {
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return projected[id] })
}

func idSet(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

func (w *Worker) trackReleaseStability(page []catalog.CurationCursor) {
	for _, row := range page {
		if row.Unstable {
			w.unstableReleases[row.ID] = true
		} else {
			delete(w.unstableReleases, row.ID)
		}
	}
}

// 确认扫描可能只更新稳定性，不产生目录变更。只检查上次投影时仍在等待确认的发行。
func (w *Worker) confirmedReleases(ctx context.Context) ([]string, error) {
	now := w.opts.Now()
	if len(w.unstableReleases) == 0 || now.Before(w.nextStabilityCheck) {
		return nil, nil
	}
	ids, err := queueIDs(w.db.QueryContext(ctx, `SELECT waiting.id FROM unnest($1::uuid[]) waiting(id)
 WHERE EXISTS (SELECT FROM curation_stable_releases s WHERE s.id=waiting.id)
 OR NOT EXISTS (SELECT FROM curation_eligible_releases e WHERE e.id=waiting.id)`, slices.Collect(maps.Keys(w.unstableReleases))))
	if err != nil {
		return nil, err
	}
	w.nextStabilityCheck = now.Add(w.opts.PollInterval)
	return ids, nil
}
