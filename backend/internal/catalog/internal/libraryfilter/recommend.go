package libraryfilter

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

// CandidateIDs 只投影候选身份，在同一代表版本上评估所有条件，限制正则筛选的耗时。
func CandidateIDs(ctx context.Context, tx *sql.Tx, where json.RawMessage, admin bool, excludeArtists []string) ([]string, error) {
	plan := Plan{Predicate: "true"}
	columns := ""
	if len(where) > 0 {
		var err error
		plan, err = compile(where, true, admin, false)
		if err != nil {
			return nil, err
		}
		columns = "," + plan.Columns
		if _, err = tx.ExecContext(ctx, "SET LOCAL statement_timeout = '8s'"); err != nil {
			return nil, err
		}
		for _, p := range plan.Patterns {
			if _, err = tx.ExecContext(ctx, "SELECT '' ~ $1", p.Value); err != nil {
				return nil, filterQueryError(ctx, err)
			}
		}
	}
	artistPredicate := ""
	if len(excludeArtists) > 0 {
		artistPredicate = " AND NOT EXISTS (SELECT FROM artist_effective_credits e WHERE e.track_id=t.id AND e.role='track_artist' AND " + releasesql.ArtistRefsReady + " AND e.artist_id=ANY(" + plan.Bind(excludeArtists) + "::text[]::uuid[]))"
	}
	const representatives = "SELECT DISTINCT ON (releases.group_id) releases.id FROM " + releasesql.ReleaseSource + " WHERE " + releasesql.ReleaseVisiblePredicate + " ORDER BY releases.group_id," + releasesql.ReleaseGroupMemberOrder
	query := "WITH representatives AS (" + representatives + "), candidates AS (SELECT t.id" + columns +
		` FROM representatives chosen JOIN releases ON releases.id=chosen.id JOIN media m ON m.release_id=releases.id
 JOIN tracks t ON t.medium_id=m.id AND t.source_status='present'
 JOIN library_roots lr ON lr.id=t.source_root_id AND lr.status='active' WHERE true` + artistPredicate +
		") SELECT id FROM candidates WHERE " + plan.Predicate
	rows, err := tx.QueryContext(ctx, query, plan.Args...)
	if err != nil {
		return nil, filterQueryError(ctx, err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, filterQueryError(ctx, rows.Err())
}

func filterQueryError(ctx context.Context, err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && ctx.Err() == nil {
		switch pg.Code {
		case "2201B":
			return Invalid("where 正则无效")
		case "57014":
			return Invalid("条件命中范围太大或太慢，加条件缩小范围")
		}
	}
	return err
}
