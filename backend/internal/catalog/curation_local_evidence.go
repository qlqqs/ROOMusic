package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

// LocalFile 保存核对本地辅助所需的扫描事实。SourcePath 对 CUE 虚轨仍唯一。
type LocalFile struct {
	LegacyDigest string                       `json:"-"`
	SourcePath   string                       `json:"source_path"`
	Size         int64                        `json:"size"`
	Modified     int64                        `json:"modified_us"`
	ScanTags     metadata.ScanTags            `json:"scan_tags"`
	Credits      []metadata.ArtistTagEvidence `json:"credit_tags,omitempty"`
	Observations map[string]LocalObservation  `json:"observations,omitempty"`
	Readings     map[string]map[string]string `json:"readings,omitempty"`
}
type LocalObservation struct {
	Value    string `json:"value"`
	Source   string `json:"source"`
	Inferred bool   `json:"inferred"`
}

type LocalScopeTrack struct {
	Path     string
	Position int
	Album    LocalObservation
}

type LocalScopeRelease struct {
	ID, Root, Artist, AlbumArtist string
	AlbumArtistLayer              string
	Tracks                        []LocalScopeTrack
}

func localScopeIDs(rows *sql.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result = append(result, id)
	}
	return result, rows.Err()
}

// 范围按种子曲目的实际根和直属目录确定。跨目录的发行在任一目录命中即可。
const localScopeBoundary = `WITH audio AS NOT MATERIALIZED (
 SELECT m.release_id,t.root_id,scan_path_directory(t.audio_path) AS dir
 FROM scan_track_paths t JOIN media m ON m.id=t.medium_id
), boundary AS MATERIALIZED (
 SELECT DISTINCT root_id,dir,CASE WHEN strpos(dir,'/')>0 THEN scan_path_directory(dir) END AS parent
 FROM audio WHERE release_id=ANY($1::uuid[])
), candidates AS MATERIALIZED (`

const localScopeWithinBoundary = `)
 SELECT c.release_id::text FROM (SELECT DISTINCT release_id FROM candidates) c
 CROSS JOIN LATERAL (SELECT FROM curation_eligible_releases e WHERE e.id=c.release_id LIMIT 1) eligible
 WHERE c.release_id=ANY($1::uuid[]) OR EXISTS (
 SELECT FROM (SELECT root_id,dir FROM audio WHERE release_id=c.release_id OFFSET 0) a
 JOIN boundary b ON b.root_id=a.root_id
 AND ((b.dir<>'' AND a.dir=b.dir) OR (strpos(a.dir,'/')>0 AND scan_path_directory(a.dir)=b.parent)))`

// LocalScopeDirtyCandidates 从脏表取得候选；版本切换前，旧版键全部需要现算。
func LocalScopeDirtyCandidates(ctx context.Context, q Queryer, seeds []string, version string) ([]string, error) {
	return localScopeIDs(q.QueryContext(ctx, localScopeBoundary+`
 SELECT release_id FROM local_scope_dirty
 UNION ALL SELECT id FROM releases WHERE NOT EXISTS(SELECT FROM local_scope_key_version WHERE id AND version=$2)
 UNION ALL SELECT id FROM unnest($1::uuid[]) AS id WHERE NOT EXISTS(SELECT FROM local_scope_key_state WHERE release_id=id)
 `+localScopeWithinBoundary, seeds, version))
}

// LocalScopeKeyMatches 用完整键复核摘要命中。目录键的根取发行首轨，
// 同一发行的其他曲目可能来自另一曲库根，目录命中还要由调用方核对实际键。
func LocalScopeKeyMatches(ctx context.Context, q Queryer, seeds, keys, dirs []string) ([]string, error) {
	return localScopeIDs(q.QueryContext(ctx, localScopeBoundary+`
 SELECT k.release_id FROM unnest($2::text[]) w(key) JOIN local_scope_keys k
 ON md5(k.scope_key)=md5(w.key) AND k.scope_key=w.key
 UNION ALL
 SELECT m.release_id FROM unnest($3::text[]) w(dir) CROSS JOIN library_roots r
 CROSS JOIN LATERAL (SELECT medium_id FROM scan_track_paths t WHERE t.root_id=r.id
 AND scan_same_directory(scan_path_directory(t.audio_path),w.dir) OFFSET 0) matched
 JOIN media m ON m.id=matched.medium_id
 `+localScopeWithinBoundary, seeds, keys, dirs))
}

// LoadCleanLocalScopePaths 只读取已就绪发行的目录键输入，排序与完整证据一致。
func LoadCleanLocalScopePaths(ctx context.Context, q Queryer, ids []string) ([]LocalScopeRelease, error) {
	rows, err := q.QueryContext(ctx, `SELECT m.release_id::text,t.source_root_id::text,coalesce(t.cue_parent_relative_path,t.relative_path,'')
 FROM media m JOIN tracks t ON t.medium_id=m.id JOIN curation_eligible_releases e ON e.id=m.release_id
 JOIN local_scope_key_state s ON s.release_id=m.release_id
 WHERE m.release_id=ANY($1::uuid[]) AND t.source_status='present' AND NOT EXISTS (
 SELECT FROM local_scope_dirty d WHERE d.release_id=m.release_id)`+curationTrackOrder, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []LocalScopeRelease
	for rows.Next() {
		var r LocalScopeRelease
		var t LocalScopeTrack
		if err := rows.Scan(&r.ID, &r.Root, &t.Path); err != nil {
			return nil, err
		}
		if len(result) == 0 || result[len(result)-1].ID != r.ID {
			result = append(result, r)
		}
		last := &result[len(result)-1]
		last.Tracks = append(last.Tracks, t)
	}
	return result, rows.Err()
}

var localScopeReleasesSQL = `WITH artists AS (` + localFirstSQL("f.release_id=ANY($1::uuid[]) AND f.track_id IS NULL AND f.field='album_artist'") + `),
 positions AS (` + localFirstSQL("f.release_id=ANY($1::uuid[]) AND f.track_id IS NOT NULL AND f.field='track_number'") + `)
 SELECT m.release_id::text,r.artist,coalesce(a.value #>> '{}',''),coalesce(a.layer,''),
 t.source_root_id::text,coalesce(t.cue_parent_relative_path,t.relative_path,''),
 CASE WHEN pg_input_is_valid(p.value #>> '{}','integer') THEN (p.value #>> '{}')::integer ELSE 0 END,
 coalesce(o.value,''),coalesce(o.source_kind,''),coalesce(o.inferred,false)
 FROM media m JOIN releases r ON r.id=m.release_id JOIN tracks t ON t.medium_id=m.id
 LEFT JOIN artists a ON a.release_id=m.release_id LEFT JOIN positions p ON p.track_id=t.id
 LEFT JOIN track_observations o ON o.track_id=t.id AND o.field_name='album'
 WHERE m.release_id=ANY($1::uuid[]) AND t.source_status='present'` + curationTrackOrder

// LoadLocalScopeReleases 只取连通判断所需的本地字段，根取完整证据排序后的首轨。
func LoadLocalScopeReleases(ctx context.Context, q Queryer, ids []string) ([]LocalScopeRelease, error) {
	rows, err := q.QueryContext(ctx, localScopeReleasesSQL, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []LocalScopeRelease
	for rows.Next() {
		var r LocalScopeRelease
		var t LocalScopeTrack
		if err := rows.Scan(&r.ID, &r.Artist, &r.AlbumArtist, &r.AlbumArtistLayer, &r.Root, &t.Path, &t.Position,
			&t.Album.Value, &t.Album.Source, &t.Album.Inferred); err != nil {
			return nil, err
		}
		if len(result) == 0 || result[len(result)-1].ID != r.ID {
			result = append(result, r)
		}
		last := &result[len(result)-1]
		last.Tracks = append(last.Tracks, t)
	}
	return result, rows.Err()
}

func LoadLocalFiles(ctx context.Context, q Queryer, ids []string) (map[string]LocalFile, error) {
	rows, err := q.QueryContext(ctx, `SELECT t.id::text,COALESCE(t.relative_path,''),COALESCE(b.original_size,t.source_size,0),COALESCE((extract(epoch FROM coalesce(b.original_modified_at,t.source_modified_at))*1000000)::bigint,0),
 COALESCE(t.scan_tags,'{}'), COALESCE((SELECT jsonb_agg(to_jsonb(a)-'track_id'-'id' ORDER BY role,tag_key,source_kind,occurrence_index) FROM artist_tag_evidence a WHERE track_id=t.id),'[]'),
 COALESCE((SELECT jsonb_object_agg(field_name,jsonb_build_object('value',value,'source',source_kind,'inferred',inferred)) FROM track_observations WHERE track_id=t.id AND field_name IS NOT NULL),'{}')
 FROM media m JOIN tracks t ON t.medium_id=m.id
 LEFT JOIN tag_writeback_baselines b ON b.root_id=t.source_root_id AND b.relative_path=t.relative_path
 AND (b.physical_size,b.physical_modified_at)=(t.source_size,t.source_modified_at)
 WHERE t.source_status='present' AND m.release_id=ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := map[string]LocalFile{}
	for rows.Next() {
		var id string
		var f LocalFile
		var tags, credits, obs []byte
		if err := rows.Scan(&id, &f.SourcePath, &f.Size, &f.Modified, &tags, &credits, &obs); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(tags, &f.ScanTags); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(credits, &f.Credits); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(obs, &f.Observations); err != nil {
			return nil, err
		}
		f.Readings = localReadings(f)
		for _, field := range []string{"album", "title", "artist", "album_artist"} {
			if raw := f.Observations["legacy_bytes_"+field].Value; raw != "" {
				f.LegacyDigest = fmt.Sprintf("%x", sha256.Sum256([]byte(f.LegacyDigest+field+raw)))
			}
			delete(f.Observations, "legacy_bytes_"+field)
		}
		f.ScanTags.LegacyArtistParts = nil
		files[id] = f
	}
	return files, rows.Err()
}

func localReadings(f LocalFile) map[string]map[string]string {
	choices := []string{"GBK", "Big5", "Shift-JIS"}
	if f.ScanTags.LegacyEncodings != nil {
		choices = slices.Clone(*f.ScanTags.LegacyEncodings)
	}
	out := map[string]map[string]string{}
	readings := map[string][]metadata.LegacyReading{}
	for _, enc := range choices {
		decode := func(raw []byte) string {
			list, ok := readings[string(raw)]
			if !ok {
				list = metadata.LegacyReadings(raw)
				readings[string(raw)] = list
			}
			for _, r := range list {
				if r.Encoding == enc {
					return r.Value
				}
			}
			return ""
		}
		fields := map[string]string{}
		ok := true
		for _, field := range []string{"album", "title", "album_artist", "artist"} {
			if f.Observations[field].Source != "garbled" {
				continue
			}
			raw, _ := base64.StdEncoding.DecodeString(f.Observations["legacy_bytes_"+field].Value)
			value := metadata.DecodeLegacyField(field, raw, f.ScanTags.LegacyArtistParts[field], decode)
			if value == "" {
				ok = false
				break
			}
			fields[field] = value
		}
		if ok && len(fields) > 0 {
			out[enc] = fields
		}
	}
	return out
}
