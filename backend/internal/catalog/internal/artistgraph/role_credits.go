package artistgraph

import (
	"context"
	"database/sql"
	"encoding/json"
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
func protectedRoleNames(ctx context.Context, tx *sql.Tx, inputs map[string][]roleSource, facts []creditFact) (map[string]bool, error) {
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
	return artistnames.Protect(ctx, tx, known, keys)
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
