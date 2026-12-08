package artistgraph

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistnames"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

type roleSource struct {
	Role  string
	Raw   string
	Parts []string
}

// 角色标签的扫描输入与 ingest.trackChildren.persist 中 artist_tag_evidence 的变化判定同步。
func roleSources(ctx context.Context, tx *sql.Tx, ids []string) (map[string][]roleSource, error) {
	rows, err := tx.QueryContext(ctx, `WITH parts AS (
 SELECT p.target_id,p.role,p.source_ref,p.raw,p.parts
 FROM curation_correction_values v JOIN catalog_field_layers f ON f.track_id=v.track_id
 AND f.field='role_credits' AND f.valid AND f.layer='model' AND f.operation_id=v.operation_id
 JOIN local_credit_parts p ON (p.operation_id,p.target_id,p.role)=(v.operation_id,v.track_id,v.field)
 AND p.raw=v.before_value AND p.source_ref=p.target_id::text||'/'||(v.sources->0->>'tag')||'/'||(v.sources->0->>'occurrence_index')
 WHERE v.release_id=ANY($1::uuid[]) AND v.withdrawn_by IS NULL
 ) SELECT e.track_id,e.role,e.raw_value,p.parts
 FROM media m JOIN tracks t ON t.medium_id=m.id JOIN artist_tag_evidence e ON e.track_id=t.id
 LEFT JOIN parts p ON (p.target_id,p.role,p.raw)=(e.track_id,e.role,e.raw_value)
 AND p.source_ref=e.track_id::text||'/'||e.tag_key||'/'||e.occurrence_index::text
 WHERE m.release_id=ANY($1) AND e.role NOT IN ('release_artist','album_artist','track_artist')
 ORDER BY t.id,e.role,e.tag_key,e.occurrence_index`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]roleSource)
	for rows.Next() {
		var id string
		var src roleSource
		var parts []byte
		if err := rows.Scan(&id, &src.Role, &src.Raw, &parts); err != nil {
			return nil, err
		}
		if parts != nil {
			if err := json.Unmarshal(parts, &src.Parts); err != nil {
				return nil, err
			}
		}
		out[id] = append(out[id], src)
	}
	return out, rows.Err()
}

// 旧扫描可能已按明确分隔符或紧凑斜杠写成多条。用标签原文恢复各出处，同时保留歌词及乐器等独立扫描署名。
func trackRoleSources(credits []metadata.Credit, evidence []roleSource) []roleSource {
	type key struct{ role, name string }
	stored, covered := map[key]bool{}, map[key]bool{}
	for _, c := range credits {
		if c.Source != "lyrics" {
			stored[key{c.Role, c.Name}] = true
		}
	}
	var out []roleSource
	for _, e := range evidence {
		if e.Parts == nil && len(metadata.RoleCreditJoins(e.Raw, false)) == 0 {
			continue
		}
		var represented []key
		whole := true
		for _, segment := range metadata.CanonicalArtistNames(e.Raw) {
			name := metadata.NormalizeValue(segment)
			k := key{e.Role, name}
			if stored[k] {
				represented = append(represented, k)
				continue
			}
			// 演奏者的乐器括注在扫描时单独存为 detail。
			if e.Role == "performer" && (strings.HasSuffix(name, ")") || strings.HasSuffix(name, "）")) {
				if i := strings.LastIndexAny(name, "(（"); i > 0 {
					name = strings.TrimSpace(name[:i])
					whole = false
				}
			}
			for _, part := range metadata.SplitCompactCreditNames(name) {
				k.name = part
				if stored[k] {
					represented = append(represented, k)
				} else {
					whole = false
				}
			}
		}
		if e.Parts == nil && (!whole || len(represented) == 0) {
			continue
		}
		out = append(out, e)
		for _, k := range represented {
			covered[k] = true
		}
	}
	for _, c := range credits {
		if c.Source == "lyrics" || !covered[key{c.Role, c.Name}] {
			out = append(out, roleSource{Role: c.Role, Raw: c.Name})
		}
	}
	return out
}

// 只有本批可能拆开的键参与查找。主署名事实和 MusicBrainz 对应提供独立的姓名依据。
func protectedRoleNames(ctx context.Context, tx *sql.Tx, inputs map[string][]roleSource, facts []creditFact, releases []string) (map[string]bool, error) {
	known := map[string]bool{}
	for _, f := range facts {
		known[textnorm.Text(f.Name)] = true
	}
	var keys []string
	for _, sources := range inputs {
		for _, s := range sources {
			if s.Parts != nil {
				continue
			}
			for _, name := range metadata.CanonicalArtistNames(s.Raw) {
				if len(metadata.RoleCreditJoins(name, false)) > 0 {
					k := textnorm.Text(name)
					if !known[k] {
						keys = append(keys, k)
					}
				}
			}
		}
	}
	return artistnames.Protect(ctx, tx, known, keys, releases)
}

func roleNames(s roleSource, known map[string]bool) []string {
	if s.Parts != nil {
		names := make([]string, 0, len(s.Parts))
		for _, part := range s.Parts {
			names = append(names, strings.TrimSpace(part))
		}
		return names
	}
	var names []string
	for _, part := range metadata.CanonicalArtistNames(s.Raw) {
		part = metadata.NormalizeValue(part)
		if known[textnorm.Text(part)] {
			names = append(names, part)
		} else {
			names = append(names, metadata.SplitRoleCreditNames(part)...)
		}
	}
	return names
}

type factRefresh struct {
	releases, previousArtists, restored []string
}

// 只有可拆角色会读取其他发行提供的整体艺名。用本批同一次造出的角色事实核对旧署名，
// 选中发生变化的发行后，再替换它的完整事实和派生行。
func changedRoleFacts(ctx context.Context, tx *sql.Tx, check []string, facts []creditFact, owners map[string]string) ([]string, error) {
	type role struct {
		Track    string `json:"track"`
		Role     string `json:"role"`
		Name     string `json:"name"`
		Position int    `json:"position"`
	}
	inputs := []role{}
	for _, f := range facts {
		if f.TrackID == nil || f.Layer != "scan" || f.Role == "track_artist" {
			continue
		}
		if _, ok := slices.BinarySearch(check, owners[*f.TrackID]); ok {
			inputs = append(inputs, role{*f.TrackID, f.Role, f.Name, f.Position})
		}
	}
	data, err := json.Marshal(inputs)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `WITH prior AS (
 SELECT c.track_id,c.role,n.spelling,c.position FROM media m JOIN tracks t ON t.medium_id=m.id
 JOIN artist_credits c ON c.track_id=t.id JOIN artist_names n ON n.id=c.name_id
 WHERE m.release_id=ANY($1::uuid[]) AND c.layer='scan' AND c.role<>'track_artist'
 ), wanted AS (SELECT * FROM jsonb_to_recordset($2::jsonb) v(track uuid,role text,name text,position integer)),
 diff AS ((SELECT * FROM prior EXCEPT SELECT * FROM wanted) UNION ALL (SELECT * FROM wanted EXCEPT SELECT * FROM prior))
 SELECT DISTINCT m.release_id::text FROM diff JOIN tracks t ON t.id=diff.track_id JOIN media m ON m.id=t.medium_id`, check, data)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// RoleDependentReleases 按当前角色输入寻找会读取整体艺名依据的发行，同时覆盖只重扫发行部分曲目的情况。
func RoleDependentReleases(ctx context.Context, tx *sql.Tx, releases []string) ([]string, error) {
	if len(releases) == 0 {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, `WITH scoped AS MATERIALIZED (SELECT m.release_id,t.id FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=ANY($1::uuid[]))
 SELECT s.release_id::text,c.name FROM scoped s JOIN track_credits c ON c.track_id=s.id
 UNION SELECT s.release_id::text,e.raw_value FROM scoped s JOIN artist_tag_evidence e ON e.track_id=s.id WHERE e.role NOT IN ('release_artist','album_artist','track_artist')`, releases)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		for _, name := range metadata.CanonicalArtistNames(raw) {
			if len(metadata.RoleCreditJoins(name, false)) > 0 {
				ids = append(ids, id)
				break
			}
		}
	}
	return uniqueIDs(ids), rows.Err()
}
