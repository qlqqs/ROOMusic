// Package artistnames 查询角色署名中的整体艺人名。
package artistnames

import (
	"context"
	"database/sql"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"slices"
	"strings"
	"unicode"
)

// 旧键只可能在标点两侧多一个空格。常见名字枚举哈希走唯一索引；标点多的名字先按去空格等值筛选，再核对完整键。
func PunctuationSpaceVariants(key string) []string {
	variants := []string{""}
	var prev rune
	start := 0
	for i, r := range key {
		if i != 0 && (unicode.IsPunct(prev) || unicode.IsPunct(r)) {
			if len(variants) >= 32 {
				return nil
			}
			for n := range variants {
				variants[n] += key[start:i]
			}
			for _, v := range slices.Clone(variants) {
				variants = append(variants, v+" ")
			}
			start = i
		}
		prev = r
	}
	for i := range variants {
		variants[i] += key[start:]
	}
	return variants
}

// Protect 合并当前主署名和 MusicBrainz 对应使用的艺名。replaced 指定已由 known 提供本轮事实的发行。
func Protect(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, known map[string]bool, keys, replaced []string) (map[string]bool, error) {
	slices.Sort(keys)
	keys = slices.Compact(keys)
	if len(keys) == 0 {
		return known, nil
	}
	var variants, longKeys []string
	for _, key := range keys {
		names := PunctuationSpaceVariants(key)
		if names == nil {
			longKeys = append(longKeys, strings.ReplaceAll(key, " ", ""))
			names = []string{key}
		}
		variants = append(variants, names...)
	}
	args := []any{variants, replaced}
	longKeyMatches, longSearchMatches := "", ""
	if len(longKeys) > 0 {
		args = append(args, longKeys)
		longKeyMatches = ` UNION SELECT k.id,k.normalized_key,k.initial_artist_id FROM unnest($3::text[]) w(name) JOIN artist_name_keys k
 ON md5(replace(k.normalized_key,' ',''))=md5(w.name) AND replace(k.normalized_key,' ','')=w.name WHERE k.normalization_version=1`
		longSearchMatches = ` UNION ALL SELECT artist_id,original_value FROM unnest($3::text[]) w(name) JOIN artist_search_names s
 ON md5(replace(s.normalized_value,' ',''))=md5(w.name) AND replace(s.normalized_value,' ','')=w.name WHERE s.manual_alias_id IS NULL`
	}
	rows, err := q.QueryContext(ctx, `WITH lookup AS (SELECT unnest($1::text[]) AS name),
 matching AS (
 SELECT k.id,k.normalized_key,k.initial_artist_id FROM lookup w JOIN artist_name_keys k
 ON k.key_hash=sha256(convert_to(w.name,'UTF8')) AND k.normalized_key=w.name`+longKeyMatches+`
 ), checked AS MATERIALIZED (
 SELECT k.*,EXISTS(SELECT FROM artist_names n JOIN artist_credits c ON c.name_id=n.id
 LEFT JOIN tracks t ON t.id=c.track_id LEFT JOIN media m ON m.id=t.medium_id
 WHERE n.key_id=k.id AND c.role IN ('release_artist','album_artist','track_artist')
 AND coalesce(c.release_id,m.release_id)<>ALL(coalesce($2::uuid[],'{}'))) AS credited
 FROM matching k
 ), candidates AS (
 SELECT coalesce(o.redirect_artist_id,b.artist_id,k.initial_artist_id) AS artist_id,k.normalized_key AS name
 FROM checked k LEFT JOIN artist_name_bindings b ON b.key_id=k.id
 LEFT JOIN artist_overrides o ON o.artist_id=coalesce(b.artist_id,k.initial_artist_id)
 WHERE NOT k.credited
 UNION ALL
 SELECT s.artist_id,s.original_value FROM lookup w JOIN artist_search_names s ON md5(s.normalized_value)=md5(w.name)
 AND s.manual_alias_id IS NULL AND s.normalized_value=w.name`+longSearchMatches+`
 )
 SELECT normalized_key FROM checked WHERE credited
 UNION SELECT c.name FROM candidates c WHERE EXISTS (
   SELECT FROM external_links l WHERE l.source='musicbrainz' AND l.object_type='artist'
     AND l.object_id=c.artist_id AND NOT EXISTS (
       SELECT FROM artist_overrides o WHERE o.artist_id=c.artist_id AND o.redirect_artist_id IS NOT NULL)
   UNION ALL
   SELECT FROM artist_overrides o JOIN external_links l
     ON l.source='musicbrainz' AND l.object_type='artist' AND l.object_id=o.artist_id
   WHERE o.redirect_artist_id=c.artist_id
 )`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		known[textnorm.Text(name)] = true
	}
	return known, rows.Err()
}
