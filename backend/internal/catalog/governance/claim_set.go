package governance

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/platform/revisioncache"
)

// 判定一张发行是否待认领要逐张查可见性，而结果通常很少。这里把整库的待认领集合缓存下来，
// 提示与列表只在集合内查找，返回前再用 confirmClaims 现查一次，已处理的立即消失。

const (
	claimRefreshWait = time.Second
	// 扫描期间修订号一直变，每次重建都要判断全部发行。新的待认领项最多晚这么久（重建较慢时为耗时的两倍）出现。
	claimRefreshGap = 30 * time.Second
)

// claimRevisionSQL 是待认领集合的修订号。判定与排序读到的表都在这四个域里；归组依据不在，但只随发行与曲目同事务写入。
// 目录观察时间也不在，它只影响 present 曲目，而待认领的发行没有 present 曲目。
const claimRevisionSQL = `SELECT catalog+indexes+merge_inputs+inbox FROM catalog_read_versions WHERE id`

// claimPlace 是一个发行和它最后所在的目录。lastSeen 是最后一次被看到的时间，只在待认领集合里有。
type claimPlace struct {
	id              string
	root, directory sql.NullString
	lastSeen        sql.NullTime
}

func (p claimPlace) sameDirectory(other claimPlace) bool {
	return p.root.Valid && p.directory.Valid && p.root == other.root && p.directory == other.directory
}

// ClaimSet 是待认领集合，最近看到的在前，再按 ID。它可能落后，用到的项要经 confirmClaims 复核；由缓存共享，只读。
type ClaimSet []claimPlace

// Entry 返回第 i 项的发行 ID 与最后一次被看到的时间。
func (set ClaimSet) Entry(i int) (id string, lastSeen time.Time) {
	return set[i].id, set[i].lastSeen.Time
}

type claimCache struct {
	lifecycle context.Context
	pool      catalog.ReadTransactionBeginner
	set       *revisioncache.Cache[ClaimSet]
}

func newClaimCache(pool catalog.ReadTransactionBeginner) *claimCache {
	return &claimCache{lifecycle: context.Background(), pool: pool, set: &revisioncache.Cache[ClaimSet]{
		Wait: claimRefreshWait, Gap: claimRefreshGap, RebuildFailed: func(err error) {
			slog.Warn("待认领集合重建失败，继续使用旧集合", "event", "catalog_claim_cache_rebuild_failed", "module", "catalog", "error", err)
		}}}
}

func (c *claimCache) build(ctx context.Context) (ClaimSet, int64, error) {
	var revision int64
	set, err := catalog.ReadWithLocalJITOff(ctx, c.pool, func(tx *sql.Tx) (ClaimSet, error) {
		if err := tx.QueryRowContext(ctx, claimRevisionSQL).Scan(&revision); err != nil {
			return nil, err
		}
		return readClaimPlaces(ctx, tx, claimLastSeen, releaseClaimablePredicate+` ORDER BY last_seen DESC,releases.id`)
	})
	return set, revision, err
}

// ClaimSet 从缓存取待认领集合，只用于读取连接池的 Store。可能等待后台重建，调用方不能占着数据库连接，要在开启事务之前取。
func (s *Store) ClaimSet(ctx context.Context) (ClaimSet, error) {
	var latest int64
	if err := s.database.QueryRowContext(ctx, claimRevisionSQL).Scan(&latest); err != nil {
		return nil, fmt.Errorf("%w: claim revision: %w", catalog.ErrQuery, err)
	}
	set, _, err := s.claims.set.Get(ctx, s.claims.lifecycle, latest, s.claims.build)
	return set, err
}

// readClaimPlaces 读取 where 选中的发行，lastSeen 是取最后看到时间的表达式。
func readClaimPlaces(ctx context.Context, database catalog.Queryer, lastSeen, where string, args ...any) ([]claimPlace, error) {
	rows, err := database.QueryContext(ctx, `SELECT releases.id::text,releases.source_root_id::text,releases.relative_directory,`+lastSeen+` AS last_seen FROM releases WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("%w: claim releases: %w", catalog.ErrQuery, err)
	}
	defer rows.Close()
	var places []claimPlace
	for rows.Next() {
		var place claimPlace
		if err := rows.Scan(&place.id, &place.root, &place.directory, &place.lastSeen); err != nil {
			return nil, err
		}
		places = append(places, place)
	}
	return places, rows.Err()
}

// confirmClaims 现查 ids 里仍然待认领的发行，返回它们的有效标题。
func (s *Store) confirmClaims(ctx context.Context, ids []string) (map[string]string, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT releases.id::text,releases.title FROM `+releasesql.ReleaseSource+`
 WHERE releases.id=ANY($1::uuid[]) AND `+releaseClaimablePredicate, ids)
	if err != nil {
		return nil, fmt.Errorf("%w: confirm claims: %w", catalog.ErrQuery, err)
	}
	defer rows.Close()
	titles := make(map[string]string, len(ids))
	for rows.Next() {
		var id, title string
		if err := rows.Scan(&id, &title); err != nil {
			return nil, err
		}
		titles[id] = title
	}
	return titles, rows.Err()
}
