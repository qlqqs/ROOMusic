package catalog

import (
	"context"
	"database/sql"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

// 扫描器保存根目录相对路径；只有引用为局部路径时才拼接父音频的目录。
const playlistAudioPath = `CASE
 WHEN t.source_kind <> 'cue_virtual' THEN t.relative_path
 WHEN t.cue_referenced_file = t.cue_parent_relative_path THEN t.cue_parent_relative_path
 ELSE regexp_replace(t.cue_parent_relative_path,'[^/]*$','') || t.cue_referenced_file END`

type PlaylistPath struct {
	TrackID, Path string
}

// PlaylistPathCandidates 按文件名批量筛出候选，保留目录段供调用方区分重名文件。
func (s *Store) PlaylistPathCandidates(ctx context.Context, filenames []string) ([]PlaylistPath, error) {
	if len(filenames) == 0 {
		return nil, nil
	}
	rows, err := s.database.QueryContext(ctx, `WITH paths AS (
 SELECT t.id,t.relative_path AS path FROM tracks t WHERE t.source_status='present'
 UNION ALL
 SELECT t.id,`+playlistAudioPath+` FROM tracks t WHERE t.source_status='present' AND t.source_kind='cue_virtual'
 ) SELECT id::text,path FROM paths
 WHERE lower(normalize(split_part(replace(path,chr(92),'/'),'/',-1)) COLLATE "pg_c_utf8")
 IN (SELECT unnest($1::text[]))`, filenames)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []PlaylistPath
	for rows.Next() {
		var p PlaylistPath
		if err := rows.Scan(&p.TrackID, &p.Path); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

type PlaylistFileTrack struct {
	ID, Path, Title, Artist, RawTitle, RawArtist string
	Seconds                                      float64
}

// PlaylistNameCandidates 先按原始或显示歌名筛选，再投影候选曲目的显示署名。
func (s *Store) PlaylistNameCandidates(ctx context.Context, titles []string) ([]PlaylistFileTrack, error) {
	if len(titles) == 0 {
		return nil, nil
	}
	const byTitle = `WITH wanted AS MATERIALIZED (SELECT unnest($1::text[]) AS title), ids AS (
 SELECT t.id FROM tracks t JOIN wanted w ON lower(normalize(trim(t.title)) COLLATE "pg_c_utf8")=w.title
 UNION
 SELECT o.track_id FROM track_observations o JOIN wanted w ON lower(normalize(trim(o.value)) COLLATE "pg_c_utf8")=w.title
 WHERE o.field_name='title'
 UNION
 SELECT f.track_id FROM catalog_field_layers f JOIN wanted w
 ON lower(normalize(trim(f.value #>> '{}')) COLLATE "pg_c_utf8")=w.title
 WHERE f.track_id IS NOT NULL AND f.field='title' AND f.shown
 ) SELECT t.id FROM tracks t JOIN ids ON ids.id=t.id WHERE t.source_status='present'`
	return s.playlistFileTracks(ctx, byTitle, titles)
}

// PlaylistExportTracks 按本批 ID 读取导出所需字段，保留缺失曲目的最后一次扫描信息。
func (s *Store) PlaylistExportTracks(ctx context.Context, ids []string) ([]PlaylistFileTrack, error) {
	return s.playlistFileTracks(ctx, `SELECT unnest($1::text[]::uuid[]) AS id`, ids)
}

func (s *Store) playlistFileTracks(ctx context.Context, selection string, keys []string) ([]PlaylistFileTrack, error) {
	rows, err := s.database.QueryContext(ctx, `WITH selected_tracks AS MATERIALIZED (`+selection+`), `+releasesql.SelectedTrackArtistRefsCTE+`
 SELECT t.id::text,`+playlistAudioPath+`,t.title,t.artist,COALESCE(title_tag.value,raw.title),COALESCE(artist_tag.value,raw.artist),d.duration_seconds,
 COALESCE(refs.artist_refs,'[]'::jsonb),`+releasesql.TrackArtistTagText+`
 FROM selected_tracks s JOIN track_effective t ON t.id=s.id JOIN tracks raw ON raw.id=t.id
 LEFT JOIN track_observations title_tag ON title_tag.track_id=t.id AND title_tag.field_name='title'
 LEFT JOIN track_observations artist_tag ON artist_tag.track_id=t.id AND artist_tag.field_name='artist'
 LEFT JOIN track_display_durations d ON d.track_id=t.id LEFT JOIN track_artist_refs refs ON refs.track_id=t.id`, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []PlaylistFileTrack
	for rows.Next() {
		var t PlaylistFileTrack
		var seconds sql.NullFloat64
		var refs []byte
		var tagText *string
		if err := rows.Scan(&t.ID, &t.Path, &t.Title, &t.Artist, &t.RawTitle, &t.RawArtist, &seconds, &refs, &tagText); err != nil {
			return nil, err
		}
		p, err := readArtistProjection(refs)
		if err != nil {
			return nil, err
		}
		t.Artist = p.displayText(t.Artist, tagText, p.displayRefs())
		t.Seconds = seconds.Float64
		result = append(result, t)
	}
	return result, rows.Err()
}
