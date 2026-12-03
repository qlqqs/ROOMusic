package catalog

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

// LoadArtistArtworks 补齐艺人摘要已选中的图片资源的 MIME 与尺寸。
func (s *Store) LoadArtistArtworks(ctx context.Context, resourceIDs []string) (map[string]*ReleaseArtwork, error) {
	return s.loadReferenceArtworks(ctx, `SELECT DISTINCT ON (storage_key) storage_key,storage_key,mime,width,height
 FROM (SELECT storage_key,mime,width,height,0 AS priority FROM artist_manual_artworks WHERE storage_key=ANY($1::text[])
 UNION ALL SELECT storage_key,mime,width,height,1 FROM artist_external_artworks WHERE storage_key=ANY($1::text[])) images
 ORDER BY storage_key,priority`, resourceIDs)
}

// LoadMusicBrainzReleaseArtworks 返回已下载且关联到可见发行的外部封面，按 MusicBrainz 发行编号索引。
func (s *Store) LoadMusicBrainzReleaseArtworks(ctx context.Context, mbids []string) (map[string]*ReleaseArtwork, error) {
	// Cover Art Archive 通常记录图片编号，发行编号可以由已有的 MusicBrainz 对应获得。
	return s.loadReferenceArtworks(ctx, `WITH candidates AS (
 SELECT a.external_id AS mbid,a.release_id,a.storage_key,a.mime_type,a.width,a.height,a.created_at,0 AS priority
 FROM release_external_artworks a WHERE a.source IN ('coverartarchive','musicbrainz') AND a.external_id=ANY($1::text[])
 UNION ALL
 SELECT l.external_id,a.release_id,a.storage_key,a.mime_type,a.width,a.height,a.created_at,1
 FROM external_links l JOIN release_external_artworks a ON a.release_id=l.object_id
 WHERE l.object_type='release' AND l.source='musicbrainz' AND l.external_id=ANY($1::text[])
 AND a.source='coverartarchive'
)
SELECT DISTINCT ON (c.mbid) c.mbid,c.storage_key,c.mime_type,c.width,c.height
FROM candidates c JOIN releases ON releases.id=c.release_id
WHERE `+releasesql.ReleaseVisiblePredicate+`
ORDER BY c.mbid,c.priority,c.created_at DESC,c.release_id`, mbids)
}

func (s *Store) loadReferenceArtworks(ctx context.Context, query string, keys []string) (map[string]*ReleaseArtwork, error) {
	result := make(map[string]*ReleaseArtwork, len(keys))
	if len(keys) == 0 {
		return result, nil
	}
	rows, err := s.database.QueryContext(ctx, query, keys)
	if err != nil {
		return nil, fmt.Errorf("%w: load reference artworks: %w", ErrQuery, err)
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var resourceID, mime sql.NullString
		var width, height sql.NullInt64
		if err := rows.Scan(&key, &resourceID, &mime, &width, &height); err != nil {
			return nil, fmt.Errorf("load reference artworks: %w", err)
		}
		image, err := releaseArtworkFromProjection(resourceID, mime, width, height)
		if err != nil {
			return nil, fmt.Errorf("load reference artworks: %w", err)
		}
		result[key] = image
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load reference artworks: %w", err)
	}
	return result, nil
}
