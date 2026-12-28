package catalog

import (
	"context"
	"database/sql"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

// SimilarRevision 是与目录写入、分析写入一同提交的两个版本。根目录的变化记在 Sonic 一侧。
type SimilarRevision struct{ Catalog, Sonic int64 }

// SimilarRevision 返回当前快照的目录与分析版本。
func (s *Store) SimilarRevision(ctx context.Context) (SimilarRevision, error) {
	var revision SimilarRevision
	err := s.database.QueryRowContext(ctx, "SELECT catalog,sonic FROM catalog_read_versions WHERE id").Scan(&revision.Catalog, &revision.Sonic)
	return revision, err
}

// SimilarActiveRoots 返回启用中的根目录标识。启停根目录不推进目录版本，却会改变索引成员。
func (s *Store) SimilarActiveRoots(ctx context.Context) (string, error) {
	var roots string
	err := s.database.QueryRowContext(ctx, "SELECT coalesce(string_agg(id::text,',' ORDER BY id),'') FROM library_roots WHERE status='active'").Scan(&roots)
	return roots, err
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

// representativesOf 只为给定专辑组选代表版。代表版在组内比较，限定组不改变选出的版本。
func representativesOf(groups string) string {
	return browseRepresentativeSelect + ` AND releases.group_id IN (` + groups + `)` + browseRepresentativeOrder
}

type SimilarTrack struct {
	ID, Album, Artist, Title string
	AnalyzedAt               time.Time
	RowVersion               uint32
}

// SimilarTracks 按曲目 ID 升序逐首给出当前成员的元数据，ids 为 nil 时读全部。
// 分析时间和行版本共同识别晚提交、同时间重写的向量。
func (s *Store) SimilarTracks(ctx context.Context, model string, ids []string, visit func(SimilarTrack) error) error {
	representatives, only, args := browseReleases, "", []any{model}
	if ids != nil {
		representatives = representativesOf(`SELECT member.group_id FROM tracks picked JOIN media ON media.id=picked.medium_id
 JOIN releases member ON member.id=media.release_id WHERE picked.id=ANY($2::uuid[])`)
		only, args = ` WHERE t.id=ANY($2::uuid[])`, append(args, ids)
	}
	rows, err := s.database.QueryContext(ctx, "WITH "+representatives+`
 SELECT t.id,r.group_id,coalesce(a.artist_id::text,'name:' || lower(coalesce(artist.value #>> '{}',''))),
 coalesce(title.value #>> '{}',''),e.analyzed_at,e.xmin::text::bigint
 FROM representatives r JOIN media m ON m.release_id=r.id JOIN tracks t ON t.medium_id=m.id AND t.source_status='present'
 JOIN library_roots lr ON lr.id=t.source_root_id AND lr.status='active'
 LEFT JOIN catalog_field_layers title ON title.track_id=t.id AND title.field='title' AND title.shown
 LEFT JOIN catalog_field_layers artist ON artist.track_id=t.id AND artist.field='artist' AND artist.shown`+similarPrimaryArtist+`
 JOIN track_embeddings e ON e.track_id=t.id AND e.model=$1 AND e.status='done' AND `+analysisSnapshotSQL("e", "t")+only+` ORDER BY t.id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var t SimilarTrack
		if err := rows.Scan(&t.ID, &t.Album, &t.Artist, &t.Title, &t.AnalyzedAt, &t.RowVersion); err != nil {
			return err
		}
		if err := visit(t); err != nil {
			return err
		}
	}
	return rows.Err()
}

// SimilarVectorVersions 按曲目 ID 升序给出当前模型全部成功向量的版本，不核对曲目是否为索引成员。
func (s *Store) SimilarVectorVersions(ctx context.Context, model string, visit func(id string, analyzedAt time.Time, rowVersion uint32) error) error {
	rows, err := s.database.QueryContext(ctx, `SELECT track_id,analyzed_at,xmin::text::bigint
 FROM track_embeddings WHERE model=$1 AND status='done' ORDER BY track_id`, model)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var analyzedAt time.Time
		var rowVersion uint32
		if err := rows.Scan(&id, &analyzedAt, &rowVersion); err != nil {
			return err
		}
		if err := visit(id, analyzedAt, rowVersion); err != nil {
			return err
		}
	}
	return rows.Err()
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

// SimilarPriorityTracks 从起点自身的专辑组或署名出发选取最多 50 首候选，不展开全库代表版。
func (s *Store) SimilarPriorityTracks(ctx context.Context, kind, id string) ([]string, error) {
	switch kind {
	case "track":
		return []string{id}, nil
	case "album":
		return s.artistIDs(ctx, "WITH "+representativesOf("$1::uuid")+" SELECT t.id::text"+similarTrackSource+` ORDER BY m.position,t.position,t.id LIMIT 50`, id)
	default:
		return s.artistIDs(ctx, `WITH credited AS MATERIALIZED (
 SELECT DISTINCT track_id FROM artist_effective_credits WHERE artist_id=$1::uuid AND role='track_artist' AND track_id IS NOT NULL
 ), `+representativesOf(`SELECT member.group_id FROM credited JOIN tracks picked ON picked.id=credited.track_id
 JOIN media ON media.id=picked.medium_id JOIN releases member ON member.id=media.release_id`)+
			" SELECT t.id::text"+similarTrackSource+" JOIN credited ON credited.track_id=t.id "+similarPrimaryArtist+
			` WHERE a.artist_id=$1::uuid ORDER BY r.group_id,m.position,t.position,t.id LIMIT 50`, id)
	}
}
