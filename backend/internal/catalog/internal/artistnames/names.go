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
	rows, err := q.QueryContext(ctx, `WITH lookup AS (SELECT unnest($1::text[]) AS name),
 matching AS (
 SELECT k.id,k.normalized_key,k.initial_artist_id FROM lookup w JOIN artist_name_keys k ON k.key_hash=sha256(convert_to(w.name,'UTF8')) AND k.normalized_key=w.name
 UNION ALL SELECT k.id,k.normalized_key,k.initial_artist_id FROM artist_name_keys k WHERE k.normalization_version=1 AND replace(k.normalized_key,' ','')=ANY($2::text[])
 ), linked AS (
 SELECT coalesce(o.redirect_artist_id,l.object_id) artist_id FROM external_links l LEFT JOIN artist_overrides o ON o.artist_id=l.object_id
 WHERE l.source='musicbrainz' AND l.object_type='artist'
 )
 SELECT k.normalized_key FROM matching k LEFT JOIN artist_name_bindings b ON b.key_id=k.id
 LEFT JOIN artist_overrides o ON o.artist_id=coalesce(b.artist_id,k.initial_artist_id)
 WHERE EXISTS(SELECT FROM artist_names n JOIN artist_credits c ON c.name_id=n.id
 LEFT JOIN tracks t ON t.id=c.track_id LEFT JOIN media m ON m.id=t.medium_id
 WHERE n.key_id=k.id AND c.role IN ('release_artist','album_artist','track_artist')
 AND coalesce(c.release_id,m.release_id)<>ALL(coalesce($3::uuid[],'{}')))
 OR EXISTS(SELECT FROM linked l WHERE l.artist_id=coalesce(o.redirect_artist_id,b.artist_id,k.initial_artist_id))
 UNION SELECT s.original_value FROM lookup w JOIN artist_search_names s ON md5(s.normalized_value)=md5(w.name)
 AND s.manual_alias_id IS NULL AND s.normalized_value=w.name JOIN linked l USING(artist_id)
 UNION SELECT s.original_value FROM linked l JOIN artist_search_names s USING(artist_id)
 WHERE s.manual_alias_id IS NULL AND replace(s.normalized_value,' ','')=ANY($2::text[])`, variants, longKeys, replaced)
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
