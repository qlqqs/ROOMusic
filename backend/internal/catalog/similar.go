package catalog

import (
	"context"
	"database/sql"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

// SimilarRevision 返回与当前快照内的目录和分析写入一同提交的版本。
func (s *Store) SimilarRevision(ctx context.Context) (int64, error) {
	var revision int64
	err := s.database.QueryRowContext(ctx, "SELECT catalog+sonic FROM catalog_read_versions WHERE id").Scan(&revision)
	return revision, err
}

func (s *Store) ArtistIndexRevision(ctx context.Context) (int64, error) {
	var revision int64
	err := s.database.QueryRowContext(ctx, "SELECT catalog+indexes FROM catalog_read_versions WHERE id").Scan(&revision)
	return revision, err
}

const similarTrackSource = ` FROM representatives r JOIN media m ON m.release_id=r.id
 JOIN track_effective t ON t.medium_id=m.id AND t.source_status='present'
 JOIN library_roots lr ON lr.id=t.source_root_id AND lr.status='active' `

var similarPrimaryArtist = ` LEFT JOIN LATERAL (SELECT e.artist_id FROM artist_effective_credits e
 WHERE e.track_id=t.id AND e.role='track_artist' AND ` + releasesql.ArtistRefsReady + `
 ORDER BY e.position,e.artist_id LIMIT 1) a ON true `

type SimilarTrack struct {
	ID, Album, Artist, Title string
	AnalyzedAt               time.Time
	RowVersion               string
}

// 元数据包括所有当前成员，分析时间和行版本共同识别晚提交、同时间重写的向量。
func (s *Store) SimilarTracks(ctx context.Context, model string) ([]SimilarTrack, error) {
	rows, err := s.database.QueryContext(ctx, "WITH "+browseReleases+`
 SELECT t.id,r.group_id,coalesce(a.artist_id::text,'name:' || lower(coalesce(artist.value #>> '{}',''))),
 coalesce(title.value #>> '{}',''),e.analyzed_at,e.xmin::text
 FROM representatives r JOIN media m ON m.release_id=r.id JOIN tracks t ON t.medium_id=m.id AND t.source_status='present'
 JOIN library_roots lr ON lr.id=t.source_root_id AND lr.status='active'
 LEFT JOIN catalog_field_layers title ON title.track_id=t.id AND title.field='title' AND title.shown
 LEFT JOIN catalog_field_layers artist ON artist.track_id=t.id AND artist.field='artist' AND artist.shown`+similarPrimaryArtist+`
 JOIN track_embeddings e ON e.track_id=t.id AND e.model=$1 AND e.status='done' AND `+analysisSnapshotSQL("e", "t")+` ORDER BY t.id`, model)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SimilarTrack
	for rows.Next() {
		var t SimilarTrack
		if err := rows.Scan(&t.ID, &t.Album, &t.Artist, &t.Title, &t.AnalyzedAt, &t.RowVersion); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) ReadSimilarVectors(ctx context.Context, ids []string, tagsVersion int16, visit func(string, []byte, []byte) error) error {
	rows, err := s.database.QueryContext(ctx, `SELECT track_id,embedding,CASE WHEN tags_version=$2 THEN tags END
 FROM track_embeddings WHERE track_id=ANY($1::uuid[])`, ids, tagsVersion)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var data, tags sql.RawBytes
		if err := rows.Scan(&id, &data, &tags); err != nil {
			return err
		}
		if err := visit(id, data, tags); err != nil {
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
