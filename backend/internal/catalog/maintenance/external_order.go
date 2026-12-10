package maintenance

import (
	"context"
	"database/sql"
	"log/slog"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/writegate"
)

// RunExternalOrderRefresh 轮流处理外部来源排序和关注项刷新，每类各提交一页。
func RunExternalOrderRefresh(ctx context.Context, db *sql.DB, logger *slog.Logger) {
	for ctx.Err() == nil {
		worked, err := refreshExternalOrderBatch(ctx, db)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			logger.ErrorContext(ctx, "外部来源排序投影刷新失败", "event", "catalog_external_order_refresh_failed", "module", "catalog", "error", err)
		}
		var attention bool
		if err := db.QueryRowContext(ctx, `SELECT catalog_refresh_attention_page()`).Scan(&attention); err != nil && ctx.Err() == nil {
			logger.ErrorContext(ctx, "关注项分批刷新失败", "event", "catalog_attention_refresh_failed", "module", "catalog", "error", err)
		}
		delay := time.Second
		if worked || attention {
			delay = 50 * time.Millisecond
		}
		if wait(ctx, delay) != nil {
			return
		}
	}
}

func refreshExternalOrderBatch(ctx context.Context, db *sql.DB) (bool, error) {
	var pending bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM catalog_external_order_refresh)`).Scan(&pending); err != nil || !pending {
		return false, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err := writegate.Lock(ctx, tx); err != nil {
		return false, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT release_id::text FROM catalog_external_order_refresh ORDER BY release_id LIMIT 20`)
	if err != nil {
		return false, err
	}
	releases, err := externalOrderRefreshIDs(rows)
	if err != nil || len(releases) == 0 {
		return false, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT DISTINCT v.track_id::text
        FROM media m JOIN tracks t ON t.medium_id=m.id JOIN track_external_values v ON v.track_id=t.id
        WHERE m.release_id=ANY($1::uuid[]) GROUP BY v.track_id,v.field HAVING count(DISTINCT v.source)>1`, releases)
	if err != nil {
		return false, err
	}
	tracks, err := externalOrderRefreshIDs(rows)
	if err != nil {
		return false, err
	}
	if err := projections.Refresh(ctx, tx, projections.Changes{Releases: releases, ArtistReleases: releases, SearchReleases: releases, SearchTracks: tracks}); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM catalog_external_order_refresh WHERE release_id=ANY($1::uuid[])`, releases); err != nil {
		return false, err
	}
	err = tx.Commit()
	return err == nil, err
}

func externalOrderRefreshIDs(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
