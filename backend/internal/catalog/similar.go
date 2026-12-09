package catalog

import (
	"context"
	"database/sql"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

// SimilarRevision 只读取行元数据，不解码向量或展开目录视图。
type SimilarRevision struct {
	Count, Embeddings                                           int64
	Analyzed                                                    sql.NullTime
	Tracks, Media, Releases, Groups, Roots, Credits, Projection int64
}

func (s *Store) SimilarRevision(ctx context.Context) (SimilarRevision, error) {
	var rev SimilarRevision
	// 曲目和组没有通用更新时间。对行版本求和可检测在场、源快照、默认版本及署名的变更，
	// 包括修改一个比全表最大版本更旧的对象，以及在同一次扫描中交换两首曲目的在场状态。
	err := s.database.QueryRowContext(ctx, `SELECT count(*),max(analyzed_at),coalesce(sum(xmin::text::bigint),0),
 (SELECT coalesce(sum(xmin::text::bigint),0) FROM tracks),
 (SELECT coalesce(sum(xmin::text::bigint),0) FROM media),
 (SELECT coalesce(sum(xmin::text::bigint),0) FROM releases),
 (SELECT coalesce(sum(xmin::text::bigint),0) FROM release_groups),
 (SELECT coalesce(sum(xmin::text::bigint),0) FROM library_roots),
 (SELECT coalesce(sum(xmin::text::bigint),0) FROM artist_effective_credits WHERE role='track_artist'),
 (SELECT coalesce(sum(xmin::text::bigint),0) FROM catalog_projection_state)
 FROM track_embeddings`).Scan(&rev.Count, &rev.Analyzed, &rev.Embeddings, &rev.Tracks, &rev.Media, &rev.Releases, &rev.Groups, &rev.Roots, &rev.Credits, &rev.Projection)
	return rev, err
}

const similarTrackSource = ` FROM representatives r JOIN media m ON m.release_id=r.id
 JOIN track_effective t ON t.medium_id=m.id AND t.source_status='present'
 JOIN library_roots lr ON lr.id=t.source_root_id AND lr.status='active' `

var similarPrimaryArtist = ` LEFT JOIN LATERAL (SELECT e.artist_id FROM artist_effective_credits e
 WHERE e.track_id=t.id AND e.role='track_artist' AND ` + releasesql.ArtistRefsReady + `
 ORDER BY e.position,e.artist_id LIMIT 1) a ON true `

// ReadSimilarEmbeddings 流式交付当前代表版本的有效向量，避免在内存中同时保留两份全库向量。
func (s *Store) ReadSimilarEmbeddings(ctx context.Context, model string, tagsVersion int16, visit func(id, album, artist, title string, data, tags []byte) error) error {
	rows, err := s.database.QueryContext(ctx, "WITH "+browseReleases+`
 SELECT t.id,r.group_id,COALESCE(a.artist_id::text,'name:' || lower(t.artist)),t.title,e.embedding,CASE WHEN e.tags_version=$2 THEN e.tags END`+similarTrackSource+similarPrimaryArtist+`
 JOIN track_embeddings e ON e.track_id=t.id AND e.model=$1 AND e.status='done' AND `+analysisSnapshotSQL("e", "t")+`
 ORDER BY t.id`, model, tagsVersion)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, album, artist, title string
		var data, tags sql.RawBytes
		if err := rows.Scan(&id, &album, &artist, &title, &data, &tags); err != nil {
			return err
		}
		if err := visit(id, album, artist, title, data, tags); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Store) SimilarPriorityTracks(ctx context.Context, kind, id string) ([]string, error) {
	switch kind {
	case "track":
		return []string{id}, nil
	case "album":
		return s.artistIDs(ctx, "WITH "+browseReleases+" SELECT t.id::text"+similarTrackSource+` WHERE r.group_id=$1 ORDER BY m.position,t.position,t.id LIMIT 50`, id)
	default:
		return s.artistIDs(ctx, "WITH "+browseReleases+" SELECT t.id::text"+similarTrackSource+similarPrimaryArtist+` WHERE a.artist_id=$1 ORDER BY r.group_id,m.position,t.position,t.id LIMIT 50`, id)
	}
}
