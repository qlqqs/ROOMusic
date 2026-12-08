package artistgraph

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistnames"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

type legacyRoute struct {
	id, key, artist, resolved string
	manual                    bool
}

func legacyKeyFilter(key string) (string, any) {
	variants := artistnames.PunctuationSpaceVariants(key)
	if variants == nil {
		return "replace(k.normalized_key,' ','')=$1", strings.ReplaceAll(key, " ", "")
	}
	hashes := make([][]byte, 0, len(variants))
	for _, variant := range variants {
		sum := sha256.Sum256([]byte(variant))
		hashes = append(hashes, sum[:])
	}
	return "k.key_hash=ANY($1::bytea[])", hashes
}

// 调用方持 CATP。只提升一个默认入口；其它旧键仍保存原拼写、作用域决定和撤销记录的锚点。
func promoteLegacyKeys(ctx context.Context, tx *sql.Tx, key string) (string, error) {
	filter, arg := legacyKeyFilter(key)
	rows, err := tx.QueryContext(ctx, `SELECT k.id,k.normalized_key,k.key_hash,k.initial_artist_id,
 COALESCE(o.redirect_artist_id,b.artist_id,k.initial_artist_id),
 b.key_id IS NOT NULL OR o.artist_id IS NOT NULL
 OR EXISTS(SELECT FROM artist_name_bindings m WHERE m.artist_id=k.initial_artist_id)
 OR EXISTS(SELECT FROM artist_assignment_overrides m WHERE m.artist_id=k.initial_artist_id)
 OR EXISTS(SELECT FROM artist_overrides m WHERE m.redirect_artist_id=k.initial_artist_id)
 FROM artist_name_keys k LEFT JOIN artist_name_bindings b ON b.key_id=k.id
 LEFT JOIN artist_overrides o ON o.artist_id=COALESCE(b.artist_id,k.initial_artist_id)
 WHERE k.normalization_version=1 AND `+filter+` ORDER BY (k.normalized_key=$2) DESC,k.id`, arg, key)
	if err != nil {
		return "", err
	}
	var routes []legacyRoute
	for rows.Next() {
		var r legacyRoute
		var hash []byte
		if err = rows.Scan(&r.id, &r.key, &hash, &r.artist, &r.resolved, &r.manual); err != nil {
			rows.Close()
			return "", err
		}
		sum := sha256.Sum256([]byte(r.key))
		if !bytes.Equal(sum[:], hash) {
			rows.Close()
			return "", errors.New("artist name hash collision")
		}
		if textnorm.CompactPunctuationSpaces(r.key) == key {
			routes = append(routes, r)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", err
	}
	if len(routes) == 0 {
		return "", sql.ErrNoRows
	}
	if len(routes) > 1 {
		if err = convergeAutomaticRoutes(ctx, tx, routes); err != nil {
			return "", err
		}
	}
	winner := routes[0]
	sum := sha256.Sum256([]byte(key))
	_, err = tx.ExecContext(ctx, `UPDATE artist_name_keys SET normalization_version=$2,normalized_key=$3,key_hash=$4 WHERE id=$1`, winner.id, textnorm.Version, key, sum[:])
	return winner.id, err
}

func convergeAutomaticRoutes(ctx context.Context, tx *sql.Tx, routes []legacyRoute) error {
	ids := make([]string, len(routes))
	artists := make([]string, len(routes))
	var keyIDs, labels []string
	addLabels := func(id string, values ...string) {
		for _, value := range values {
			if value != "" {
				keyIDs = append(keyIDs, id)
				labels = append(labels, value)
			}
		}
	}
	for i, r := range routes {
		ids[i], artists[i] = r.id, r.resolved
		addLabels(r.id, r.key, textnorm.Loose(r.key))
	}
	// 否定对使用名字比对键。V1 取已保存的历史键，V2 从原文重算比对键。
	rows, err := tx.QueryContext(ctx, `SELECT r.id,s.original_value,s.normalized_value,COALESCE(s.loose_value,''),s.normalization_version
 FROM unnest($1::uuid[],$2::uuid[]) r(id,artist_id) JOIN artist_search_names s USING(artist_id) WHERE s.manual_alias_id IS NULL`, ids, artists)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, original, normalized, loose string
		var version int
		if err = rows.Scan(&id, &original, &normalized, &loose, &version); err != nil {
			rows.Close()
			return err
		}
		if version == textnorm.Version {
			normalized = textnorm.Text(original)
			loose = textnorm.Loose(normalized)
		}
		addLabels(id, original, normalized, loose)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	rows, err = tx.QueryContext(ctx, `WITH labels AS (
 SELECT * FROM unnest($2::uuid[],$3::text[]) l(id,name)
 UNION SELECT n.key_id,n.spelling FROM artist_names n WHERE n.key_id=ANY($1::uuid[])
 ), denied AS (
 SELECT left_key_id AS a,right_key_id AS b FROM artist_candidate_ignores WHERE left_key_id=ANY($1) AND right_key_id=ANY($1)
 UNION ALL SELECT a.id,b.id FROM curation_artist_negative_pairs p JOIN labels a ON a.name=p.name_low
 JOIN labels b ON b.name=p.name_high WHERE a.id<>b.id
 ) SELECT a FROM denied UNION SELECT b FROM denied`, ids, keyIDs, labels)
	if err != nil {
		return err
	}
	protected := map[string]bool{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		protected[id] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	// SQL 已按原文等于新键、键 ID 排序，否定对两端与其它明确决定同级优先。
	slices.SortStableFunc(routes, func(a, b legacyRoute) int {
		left, right := a.manual || protected[a.id], b.manual || protected[b.id]
		if left != right {
			if left {
				return -1
			}
			return 1
		}
		return 0
	})
	winner := routes[0]
	protectedIDs := slices.Collect(maps.Keys(protected))
	for _, r := range routes[1:] {
		if r.manual || protected[r.id] || r.resolved == winner.resolved {
			continue
		}
		var shared bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM artist_name_keys WHERE initial_artist_id=$1 AND id<>ALL($2::uuid[]))
 OR EXISTS(SELECT FROM artist_name_keys WHERE initial_artist_id=$1 AND id=ANY($3::uuid[]))`, r.artist, ids, protectedIDs).Scan(&shared); err != nil {
			return err
		}
		if shared {
			_, err = tx.ExecContext(ctx, `UPDATE artist_name_keys SET initial_artist_id=$2 WHERE id=$1`, r.id, winner.resolved)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO artist_overrides(artist_id,redirect_artist_id) VALUES($1,$2) ON CONFLICT(artist_id) DO NOTHING`, r.artist, winner.resolved)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// UpgradeLegacyKeyBatch 连没有可见署名的旧键也一并升级；重启后通过已存在的 V2 键跳过完成的组。
func UpgradeLegacyKeyBatch(ctx context.Context, tx *sql.Tx, after string) (string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,normalized_key FROM artist_name_keys
 WHERE normalization_version=1 AND id>COALESCE(NULLIF($1,'')::uuid,'00000000-0000-0000-0000-000000000000') ORDER BY id LIMIT 64`, after)
	if err != nil {
		return "", err
	}
	var next string
	keys := map[string]bool{}
	var unchanged []string
	for rows.Next() {
		var old string
		if err = rows.Scan(&next, &old); err != nil {
			rows.Close()
			return "", err
		}
		if strings.IndexFunc(old, unicode.IsPunct) < 0 {
			unchanged = append(unchanged, next)
		} else {
			keys[textnorm.CompactPunctuationSpaces(old)] = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", err
	}
	// 无标点的旧键无法与其它键收敛，整批沿用其 ID 和哈希。
	if len(unchanged) > 0 {
		result, err := tx.ExecContext(ctx, `UPDATE artist_name_keys SET normalization_version=$2
 WHERE id=ANY($1::uuid[]) AND key_hash=sha256(convert_to(normalized_key,'UTF8'))`, unchanged, textnorm.Version)
		if err != nil {
			return "", err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return "", err
		}
		if count != int64(len(unchanged)) {
			return "", errors.New("artist name hash collision")
		}
	}
	for key := range keys {
		sum := sha256.Sum256([]byte(key))
		var stored string
		err = tx.QueryRowContext(ctx, `SELECT normalized_key FROM artist_name_keys WHERE normalization_version=$1 AND key_hash=$2`, textnorm.Version, sum[:]).Scan(&stored)
		if errors.Is(err, sql.ErrNoRows) {
			_, err = promoteLegacyKeys(ctx, tx, key)
		} else if err == nil && stored != key {
			return "", errors.New("artist name hash collision")
		}
		if err != nil {
			return "", err
		}
	}
	return next, nil
}

// KnownName 在发行写事务中核对单个完整艺名。
func KnownName(ctx context.Context, tx *sql.Tx, raw string) (bool, error) {
	known, err := KnownNames(ctx, tx, []string{raw})
	return known[raw], err
}

// KnownNames 批量核对完整名字键和主名、别名的搜索投影，返回命中的原始拼写。
func KnownNames(ctx context.Context, tx *sql.Tx, names []string) (map[string]bool, error) {
	if len(names) == 0 {
		return nil, nil
	}
	if err := textnorm.LoadEmbedded(); err != nil {
		return nil, err
	}
	type lookup struct {
		Key      string   `json:"key"`
		Variants []string `json:"variants"`
	}
	var lookups []lookup
	byKey := make(map[string][]string)
	for _, raw := range names {
		key := textnorm.Text(raw)
		if _, seen := byKey[key]; !seen {
			lookups = append(lookups, lookup{key, artistnames.PunctuationSpaceVariants(key)})
		}
		byKey[key] = append(byKey[key], raw)
	}
	data, err := json.Marshal(lookups)
	if err != nil {
		return nil, err
	}
	// 先按索引核对当前键和搜索投影。只有尚未命中的名字需要查旧版本或标点较多的拼写。
	rows, err := tx.QueryContext(ctx, `WITH checked AS MATERIALIZED (
		SELECT w.key,w.variants,state.published_textnorm_version=$2 AS published,
			EXISTS (SELECT FROM artist_name_keys k WHERE k.normalization_version=$2
				AND k.key_hash=sha256(convert_to(w.key,'UTF8')) AND k.normalized_key=w.key)
			OR EXISTS (SELECT FROM unnest(w.variants) v(name) JOIN artist_search_names s
				ON md5(s.normalized_value)=md5(v.name) AND s.normalized_value=v.name
				WHERE s.normalization_version=$2 AND s.manual_alias_id IS NULL) AS known
		FROM jsonb_to_recordset($1::jsonb) w(key text,variants text[])
		CROSS JOIN catalog_projection_state state WHERE state.capability='artists'
	)
	SELECT w.key,w.known,m.spelling FROM checked w LEFT JOIN LATERAL (
		SELECT k.normalized_key AS spelling FROM unnest(w.variants) v(name) JOIN artist_name_keys k
			ON k.key_hash=sha256(convert_to(v.name,'UTF8'))
			WHERE NOT w.known AND NOT w.published AND k.normalization_version=1
		UNION ALL SELECT k.normalized_key FROM artist_name_keys k
			WHERE NOT w.known AND NOT w.published AND w.variants IS NULL AND k.normalization_version=1
			AND replace(k.normalized_key,' ','')=replace(w.key,' ','')
		UNION ALL SELECT s.normalized_value FROM artist_search_names s
			WHERE NOT w.known AND s.manual_alias_id IS NULL
			AND ((NOT w.published AND s.normalization_version=1) OR (w.variants IS NULL AND s.normalization_version=$2))
			AND replace(s.normalized_value,' ','')=replace(w.key,' ','')
	) m ON true`, data, textnorm.Version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]bool)
	foundState := false
	for rows.Next() {
		foundState = true
		var key string
		var known bool
		var spelling sql.NullString
		if err := rows.Scan(&key, &known, &spelling); err != nil {
			return nil, err
		}
		if known || spelling.Valid && textnorm.CompactPunctuationSpaces(spelling.String) == key {
			for _, raw := range byKey[key] {
				result[raw] = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !foundState {
		return nil, sql.ErrNoRows
	}
	return result, nil
}
