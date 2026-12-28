package curation

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

const localScopeKeyRuleVersion = 1

const LocalScopeKeyPageSize = 500

var localScopeKeyVersion = fmt.Sprintf("%d/%d/%d", textnorm.Version, LocalRuleVersion, localScopeKeyRuleVersion)

func currentLocalKeys(ctx context.Context, tx *sql.Tx, ids []string) (map[string][]string, error) {
	result := make(map[string][]string, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	releases, err := catalog.LoadLocalScopeReleases(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range releases {
		result[r.ID] = localScopeKeys(r)
	}
	return result, nil
}

func cleanLocalKeys(ctx context.Context, tx *sql.Tx, ids []string) (map[string][]string, error) {
	result := make(map[string][]string, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	releases, err := catalog.LoadCleanLocalScopePaths(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range releases {
		result[r.ID] = localScopeKeys(r)
	}
	rows, err := tx.QueryContext(ctx, `SELECT release_id::text,scope_key FROM local_scope_keys WHERE release_id=ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, key string
		if err := rows.Scan(&id, &key); err != nil {
			return nil, err
		}
		if _, ok := result[id]; ok {
			result[id] = append(result[id], key)
		}
	}
	return result, rows.Err()
}

// indexedLocalKeys 从种子出发沿范围键求连通，返回每个相连发行的键。不带艺人键时只沿目录和专辑标签连通。
func indexedLocalKeys(ctx context.Context, tx *sql.Tx, seeds []string, withArtist bool) (map[string][]string, error) {
	members := map[string][]string{}
	if len(seeds) == 0 {
		return members, nil
	}
	dirtyIDs, err := catalog.LocalScopeDirtyCandidates(ctx, tx, seeds, localScopeKeyVersion)
	if err != nil {
		return nil, err
	}
	dirty, err := currentLocalKeys(ctx, tx, dirtyIDs)
	if err != nil {
		return nil, err
	}
	if !withArtist {
		for id, keys := range dirty {
			dirty[id] = withoutArtistKeys(keys)
		}
	}
	dirtyByKey := map[string][]string{}
	for id, keys := range dirty {
		for _, key := range keys {
			dirtyByKey[key] = append(dirtyByKey[key], id)
		}
	}

	visitedKeys := map[string]bool{}
	frontier := seeds
	for len(frontier) > 0 {
		var cleanIDs []string
		for _, id := range frontier {
			if _, seen := members[id]; seen {
				continue
			}
			if _, ok := dirty[id]; !ok {
				cleanIDs = append(cleanIDs, id)
			}
		}
		clean, err := cleanLocalKeys(ctx, tx, cleanIDs)
		if err != nil {
			return nil, err
		}
		var keys, dirs, next []string
		for _, id := range frontier {
			if _, seen := members[id]; seen {
				continue
			}
			values, ok := dirty[id]
			if !ok {
				values, ok = clean[id]
			}
			if !ok {
				continue
			}
			if !withArtist {
				values = withoutArtistKeys(values)
			}
			// 目录索引按实际路径查找，跨根曲目仍须按首轨根核对连通性。
			if !slices.Contains(seeds, id) && !slices.ContainsFunc(values, func(key string) bool { return visitedKeys[key] }) {
				continue
			}
			members[id] = values
			for _, key := range values {
				if visitedKeys[key] {
					continue
				}
				visitedKeys[key] = true
				if rest, ok := strings.CutPrefix(key, "dir/"); ok {
					_, dir, _ := strings.Cut(rest, "/")
					dirs = append(dirs, dir)
				} else {
					keys = append(keys, key)
				}
				next = append(next, dirtyByKey[key]...)
			}
		}
		if len(keys)+len(dirs) == 0 {
			break
		}
		matches, err := catalog.LocalScopeKeyMatches(ctx, tx, seeds, keys, dirs)
		if err != nil {
			return nil, err
		}
		frontier = append(next, matches...)
	}
	return members, nil
}

func withoutArtistKeys(keys []string) []string {
	return slices.DeleteFunc(slices.Clone(keys), func(key string) bool { return strings.HasPrefix(key, localArtistScopeKey) })
}

// EnsureLocalScopeKeyVersion 在工作循环启动时原子地作废旧规则的结果。
func EnsureLocalScopeKeyVersion(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO local_scope_key_version(id,version) VALUES(true,$1)
 ON CONFLICT(id) DO UPDATE SET version=excluded.version WHERE local_scope_key_version.version<>excluded.version`, localScopeKeyVersion)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM local_scope_key_state`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO local_scope_dirty(release_id) SELECT id FROM releases ORDER BY id
 ON CONFLICT(release_id) DO UPDATE SET generation=local_scope_dirty.generation+1`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RefreshLocalScopeKeyPage 每页计算至多 500 张发行。计算期间业务写者可递增代次。
func RefreshLocalScopeKeyPage(ctx context.Context, db *sql.DB) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var ready bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM local_scope_key_version
 WHERE id AND version=$1 FOR UPDATE SKIP LOCKED)`, localScopeKeyVersion).Scan(&ready); err != nil || !ready {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT release_id::text,generation FROM local_scope_dirty ORDER BY release_id LIMIT $1`, LocalScopeKeyPageSize)
	if err != nil {
		return 0, err
	}
	var ids []string
	var generations []int64
	for rows.Next() {
		var id string
		var generation int64
		if err := rows.Scan(&id, &generation); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
		generations = append(generations, generation)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return 0, err
	}
	keys, err := currentLocalKeys(ctx, tx, ids)
	if err != nil {
		return 0, err
	}
	// 先固定尚存发行，再认领代次；并发删除与外键插入按相同顺序取锁。
	existing, err := modelStrings(tx.QueryContext(ctx, `SELECT id::text FROM releases WHERE id=ANY($1::uuid[]) ORDER BY id FOR KEY SHARE`, ids))
	if err != nil {
		return 0, err
	}
	claimed, err := modelStrings(tx.QueryContext(ctx, `DELETE FROM local_scope_dirty d USING unnest($1::uuid[],$2::bigint[]) p(id,generation)
 WHERE d.release_id=p.id AND d.generation=p.generation RETURNING d.release_id::text`, ids, generations))
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM local_scope_keys WHERE release_id=ANY($1::uuid[])`, claimed); err != nil {
		return 0, err
	}
	var owners, values, state []string
	for _, id := range claimed {
		if !slices.Contains(existing, id) {
			continue
		}
		state = append(state, id)
		for _, key := range keys[id] {
			if !strings.HasPrefix(key, "dir/") {
				owners = append(owners, id)
				values = append(values, key)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO local_scope_keys(release_id,scope_key) SELECT * FROM unnest($1::uuid[],$2::text[])`, owners, values); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO local_scope_key_state(release_id) SELECT unnest($1::uuid[]) ON CONFLICT DO NOTHING`, state); err != nil {
		return 0, err
	}
	return len(ids), tx.Commit()
}
