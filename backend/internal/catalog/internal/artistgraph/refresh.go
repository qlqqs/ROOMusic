package artistgraph

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/searchindex"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

// Refresh 调用者须已取CATP；每次从锁内当前事实重建，没有扫描前快照覆盖新意图的窗口。
func Refresh(ctx context.Context, tx *sql.Tx, releaseIDs []string) error {
	restored, err := RefreshForBatch(ctx, tx, releaseIDs, nil)
	if err != nil {
		return err
	}
	return searchindex.RefreshTracks(ctx, tx, restored)
}

// RefreshForBatch 返回按标签恢复了显示艺名的曲目，由批末搜索发布统一推进 revision。
func RefreshForBatch(ctx context.Context, tx *sql.Tx, releaseIDs, checkRoles []string) ([]string, error) {
	ids := uniqueIDs(append(append([]string(nil), releaseIDs...), checkRoles...))
	if len(ids) == 0 {
		return nil, nil
	}
	if err := textnorm.LoadEmbedded(); err != nil {
		return nil, err
	}
	gen, err := generation(ctx, tx)
	if err != nil {
		return nil, err
	}
	facts := factRefresh{releases: uniqueIDs(releaseIDs)}
	created, err := refreshFacts(ctx, tx, ids, checkRoles, &facts)
	if err != nil {
		return nil, fmt.Errorf("artist facts: %w", err)
	}
	ids = facts.releases
	if len(ids) == 0 {
		return facts.restored, nil
	}
	if err = refreshEffective(ctx, tx, ids); err != nil {
		return nil, fmt.Errorf("artist effective: %w", err)
	}
	current, err := affected(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	artists := uniqueIDs(append(append(facts.previousArtists, current...), created...))
	if err = refreshProfiles(ctx, tx, artists, gen); err != nil {
		return nil, fmt.Errorf("artist profiles: %w", err)
	}
	if err = refreshCandidates(ctx, tx, ids); err != nil {
		return nil, fmt.Errorf("artist candidates: %w", err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO artist_projection_releases(release_id,applied_generation)
  SELECT id,$2 FROM releases WHERE id=ANY($1::uuid[]) ON CONFLICT(release_id) DO UPDATE SET applied_generation=EXCLUDED.applied_generation`, ids, gen)
	return facts.restored, err
}
func affected(ctx context.Context, tx *sql.Tx, ids []string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT artist_id::text FROM artist_effective_credits WHERE release_id=ANY($1::uuid[])
 UNION SELECT c.artist_id::text FROM media m JOIN tracks t ON t.medium_id=m.id
 JOIN artist_effective_credits c ON c.track_id=t.id WHERE m.release_id=ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
func refreshEffective(ctx context.Context, tx *sql.Tx, ids []string) error {
	// release 与 track 署名互斥，先沿所属发行索引取本批，避免跨表 OR 在全库连接后才过滤。
	_, err := tx.ExecContext(ctx, `DELETE FROM artist_effective_credits WHERE release_id=ANY($1::uuid[])`, ids)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM artist_effective_credits c USING tracks t,media m
 WHERE c.track_id=t.id AND t.medium_id=m.id AND m.release_id=ANY($1::uuid[])`, ids)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `WITH `+shownArtistCreditsCTE+` INSERT INTO artist_effective_credits(credit_id,release_id,track_id,role,name_id,artist_id,position)
 SELECT id,release_id,track_id,role,name_id,artist_id,position FROM routed`, ids)
	return err
}
