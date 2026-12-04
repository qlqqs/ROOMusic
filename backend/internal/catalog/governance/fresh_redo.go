package governance

import (
	"context"
	"database/sql"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
)

// RefreshFreshRedoCatalog 在清扫事务内按发行分批重算字段、署名、搜索与关注项。
func RefreshFreshRedoCatalog(ctx context.Context, tx *sql.Tx) error {
	last := "00000000-0000-0000-0000-000000000000"
	for {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM releases WHERE id>$1 ORDER BY id LIMIT 128`, last)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil || len(ids) == 0 {
			return err
		}
		if err := projections.Refresh(ctx, tx, projections.Changes{Releases: ids, ArtistReleases: ids, SearchReleases: ids}); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `SELECT catalog_refresh_attention($1::uuid[])`, ids); err != nil {
			return err
		}
		last = ids[len(ids)-1]
	}
}
