package catalog

import "context"

// 插件编号与快照中的媒体引用仅供媒体队列使用。
type PluginAlbumMedia struct{ Source, AlbumID, CoverURL string }
type PluginLyricsRef struct{ Source, TrackID, LyricsID string }

func loadPluginMedia(ctx context.Context, q Queryer, ids []string, entries map[string]CurationEvidence) error {
	rows, err := q.QueryContext(ctx, `WITH albums AS (
 SELECT l.object_id release_id,l.source,l.external_id,s.body FROM external_links l
 LEFT JOIN external_snapshots s ON (s.source,s.entity_type,s.entity_id,s.request)=(l.source,'release',l.external_id,'album_tracks')
 WHERE l.object_id=ANY($1::uuid[]) AND l.object_type='release' AND l.source LIKE 'plugin:%'
 ), linked_tracks AS (
 SELECT m.release_id,l.object_id,l.source,l.external_id FROM media m JOIN tracks t ON t.medium_id=m.id
 JOIN external_links l ON l.object_type='track' AND l.object_id=t.id AND l.source LIKE 'plugin:%' WHERE m.release_id=ANY($1::uuid[])
 ), refs AS (
 SELECT a.release_id,a.source,t->>'ID' external_id,ref->>'external_id' lyrics_id,n
 FROM albums a CROSS JOIN LATERAL jsonb_array_elements(nullif(a.body->'Media','null')) d
 CROSS JOIN LATERAL jsonb_array_elements(nullif(d->'Tracks','null')) t
 CROSS JOIN LATERAL jsonb_array_elements(t->'lyric_refs') WITH ORDINALITY x(ref,n)
 UNION ALL
 SELECT s.entity_id::uuid,s.source,t->>'external_id',ref->>'external_id',n FROM external_snapshots s
 CROSS JOIN LATERAL jsonb_array_elements(nullif(s.body#>'{evidence,tracks}','null')) t
 CROSS JOIN LATERAL jsonb_array_elements(t->'lyric_refs') WITH ORDINALITY x(ref,n)
 WHERE s.entity_type='identification' AND s.request='plugin_search' AND s.entity_id=ANY($2::text[])
 )
 SELECT release_id::text,'' track_id,source,external_id,coalesce((SELECT art->>'url' FROM jsonb_array_elements(body->'artwork') art
 WHERE art->>'scope'='release' AND art->>'kind'='front' LIMIT 1),body->>'cover_url','') resource,0::bigint n FROM albums
 UNION ALL SELECT l.release_id::text,l.object_id::text,l.source,l.external_id,r.lyrics_id,r.n FROM linked_tracks l
 JOIN refs r USING(release_id,source,external_id) WHERE coalesce(r.lyrics_id,'')<>''
 ORDER BY 1,2,3,6,4,5`, ids, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	trackIndex := make(map[string]int)
	for _, e := range entries {
		for i, track := range e.Tracks {
			trackIndex[track.ID] = i
		}
	}
	for rows.Next() {
		var release, track, source, id, ref string
		var ordinal int
		if err := rows.Scan(&release, &track, &source, &id, &ref, &ordinal); err != nil {
			return err
		}
		e, ok := entries[release]
		if !ok {
			continue
		}
		if track == "" {
			e.PluginAlbums = append(e.PluginAlbums, PluginAlbumMedia{source, id, ref})
		} else if i, ok := trackIndex[track]; ok {
			e.Tracks[i].PluginLyrics = append(e.Tracks[i].PluginLyrics, PluginLyricsRef{source, id, ref})
		}
		entries[release] = e
	}
	return rows.Err()
}
