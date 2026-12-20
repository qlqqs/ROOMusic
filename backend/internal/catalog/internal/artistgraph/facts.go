package artistgraph

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"slices"
	"sort"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/fieldlayers"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

// artistSubjectNameBudget 限制一个署名取值（角色标签为一条来源）建立事实时采用的名字数。
const artistSubjectNameBudget = 100

type creditFact struct {
	ReleaseID *string `json:"release_id"`
	TrackID   *string `json:"track_id"`
	Role      string  `json:"role"`
	NameID    string  `json:"name_id"`
	Name      string  `json:"-"`
	Position  int     `json:"position"`
	Layer     string  `json:"layer"`
}

// 同一标签原文可以包含重复空白。用引用和原始字节找分段，展示文字仅用于选中当前采用的整组标签。
type localArtistSource struct {
	raw   []string
	names []string
}

func localArtistNames(ctx context.Context, tx *sql.Tx, ids []string) (map[string][]localArtistSource, error) {
	rows, err := tx.QueryContext(ctx, `WITH owners AS (
 SELECT operation_id,coalesce(track_id,release_id) AS target FROM catalog_field_layers
 WHERE shown AND layer='model' AND `+ArtistFieldsScope+`
 ), parts AS (
 SELECT p.* FROM owners o JOIN local_credit_parts p ON (p.operation_id,p.target_id)=(o.operation_id,o.target) WHERE p.role IN ('album_artist','track_artist','release_artist')
 ), sources AS (
 SELECT DISTINCT p.operation_id,p.target_id,e.track_id,e.role FROM parts p JOIN artist_tag_evidence e
 ON e.track_id=CASE WHEN pg_input_is_valid(split_part(p.source_ref,'/',1),'uuid') THEN split_part(p.source_ref,'/',1)::uuid END
 AND p.source_ref=e.track_id::text||'/'||e.tag_key||'/'||e.occurrence_index::text
 AND p.raw=e.raw_value AND e.role=CASE p.role WHEN 'release_artist' THEN 'track_artist' ELSE p.role END
 ), entries AS (
 SELECT s.target_id,s.track_id::text||'/'||s.role AS source,e.occurrence_index,e.tag_key,e.raw_value,p.parts
 FROM sources s JOIN artist_tag_evidence e ON (e.track_id,e.role)=(s.track_id,s.role)
 LEFT JOIN parts p ON p.operation_id=s.operation_id AND p.target_id=s.target_id AND p.raw=e.raw_value
 AND p.source_ref=e.track_id::text||'/'||e.tag_key||'/'||e.occurrence_index::text
 AND e.role=CASE p.role WHEN 'release_artist' THEN 'track_artist' ELSE p.role END
 UNION ALL SELECT target_id,source_ref,0,'',raw,parts FROM parts WHERE source_ref=target_id::text||'/scan/'||role
 ) SELECT target_id::text,source,raw_value,parts FROM entries ORDER BY target_id,source,occurrence_index,tag_key`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string][]localArtistSource{}
	var previousID, previousSource string
	for rows.Next() {
		var id, source, raw string
		var data []byte
		if err := rows.Scan(&id, &source, &raw, &data); err != nil {
			return nil, err
		}
		if id != previousID || source != previousSource {
			result[id] = append(result[id], localArtistSource{})
			previousID, previousSource = id, source
		}
		entry := &result[id][len(result[id])-1]
		entry.raw = append(entry.raw, raw)
		names := metadata.CanonicalArtistNames(raw)
		if data != nil {
			if err := json.Unmarshal(data, &names); err != nil {
				return nil, err
			}
		}
		for _, name := range names {
			if !slices.Contains(entry.names, name) {
				entry.names = append(entry.names, name)
			}
		}
	}
	return result, rows.Err()
}

// refreshFacts 重建当前扫描事实与发行和曲目艺人的自动层、修正层，返回本次新建身份；解析旧名字键时保留人工治理意图。
// 调整发行、曲目或署名的扫描输入时，同步更新 ingest 的 readReleaseInputs、candidateTracks.persist 和 trackChildren.persist。
func refreshFacts(ctx context.Context, tx *sql.Tx, ids, checkRoles []string, result *factRefresh) ([]string, error) {
	resolver := nameResolver{tx: tx, names: map[string]string{}}
	facts := []creditFact{}
	// 同一曲目同人同角色的多种细分只建一条事实，避免同批 upsert 重复命中。
	seenTrackCredits := make(map[[4]string]bool)
	var localSources map[string][]localArtistSource
	addNames := func(releaseID, trackID, role, layer string, names []string) {
		if len(names) > artistSubjectNameBudget {
			slog.Default().Warn("艺人名字超过上限，已截断",
				"event", "catalog.artist.name_budget_truncated", "module", "catalog",
				"release_id", releaseID, "track_id", trackID, "role", role, "layer", layer,
				"names", len(names), "kept", artistSubjectNameBudget)
			names = names[:artistSubjectNameBudget]
		}
		for i, name := range names {
			if layer == "scan" && metadata.FieldAuthenticity("artist", name, "", false, false) == metadata.Placeholder {
				continue
			}
			if trackID != "" {
				key := [4]string{trackID, role, name, layer}
				if seenTrackCredits[key] {
					continue
				}
				seenTrackCredits[key] = true
			}
			f := creditFact{Role: role, Name: name, Position: i + 1, Layer: layer}
			if trackID != "" {
				v := trackID
				f.TrackID = &v
			} else {
				v := releaseID
				f.ReleaseID = &v
			}
			facts = append(facts, f)
		}
	}
	add := func(releaseID, trackID, role, raw, layer string) {
		if !nonempty(raw) {
			return
		}
		names := metadata.CanonicalArtistNames(raw)
		if layer == "auto" {
			id := trackID
			if id == "" {
				id = releaseID
			}
			for _, source := range localSources[id] {
				if metadata.CanonicalTrackArtist(metadata.NormalizeValue(strings.Join(source.raw, " / "))) == metadata.CanonicalTrackArtist(metadata.NormalizeValue(raw)) {
					names = source.names
					break
				}
			}
		}
		addNames(releaseID, trackID, role, layer, names)
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.id::text,r.artist,COALESCE(r.album_artist,''),
 COALESCE((SELECT selected_source FROM release_field_decisions WHERE release_id=r.id AND field_key='artist'),''),
 COALESCE((SELECT selected_source FROM release_field_decisions WHERE release_id=r.id AND field_key='album_artist'),'')
 FROM releases r WHERE r.id=ANY($1::uuid[]) ORDER BY r.id`, ids)
	if err != nil {
		return nil, err
	}
	type release struct {
		id, artist, album         string
		artistSource, albumSource string
	}
	var releases []release
	for rows.Next() {
		var r release
		if err = rows.Scan(&r.id, &r.artist, &r.album, &r.artistSource, &r.albumSource); err != nil {
			rows.Close()
			return nil, err
		}
		releases = append(releases, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for _, r := range releases {
		if metadata.FieldAuthenticity("artist", r.artist, r.artistSource, false, false) != metadata.Placeholder && !metadata.IsCompilationPlaceholder(r.artist) {
			add(r.id, "", "release_artist", r.artist, "scan")
		}
		if metadata.FieldAuthenticity("album_artist", r.album, r.albumSource, false, false) != metadata.Placeholder && !metadata.IsCompilationPlaceholder(r.album) {
			add(r.id, "", "album_artist", r.album, "scan")
		}
	}
	rows, err = tx.QueryContext(ctx, `SELECT t.id::text,m.release_id::text,t.artist,o.value,COALESCE(o.source_kind,''), COALESCE(o.inferred,false),
 COALESCE(t.scan_tags->>'title_featured_artist',''),
 COALESCE((SELECT jsonb_agg(e.raw_value ORDER BY e.occurrence_index,e.tag_key) FROM artist_tag_evidence e WHERE e.track_id=t.id AND e.role='track_artist'),'[]'::jsonb),
 COALESCE((SELECT jsonb_agg(jsonb_build_object('role',c.role,'name',c.name,'source',c.source) ORDER BY c.role,c.position,c.id) FROM track_credits c WHERE c.track_id=t.id),'[]'::jsonb)
 FROM tracks t JOIN media m ON m.id=t.medium_id LEFT JOIN track_observations o ON o.track_id=t.id AND o.field_name='artist'
 WHERE m.release_id=ANY($1::uuid[]) ORDER BY t.id`, ids)
	if err != nil {
		return nil, err
	}
	type track struct {
		id, release, artist string
		raw                 sql.NullString
		source              string
		inferred            bool
		titleFeatured       string
		evidence, credits   []byte
	}
	var tracks []track
	for rows.Next() {
		var t track
		if err = rows.Scan(&t.id, &t.release, &t.artist, &t.raw, &t.source, &t.inferred, &t.titleFeatured, &t.evidence, &t.credits); err != nil {
			rows.Close()
			return nil, err
		}
		tracks = append(tracks, t)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	type trackArtistChange struct {
		ID     string `json:"id"`
		Artist string `json:"artist"`
	}
	roleEvidence, err := roleSources(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	roleInputs := make(map[string][]roleSource)
	changes := []trackArtistChange{}
	for _, t := range tracks {
		var rawNames []string
		var credits []metadata.Credit
		if err = json.Unmarshal(t.evidence, &rawNames); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(t.credits, &credits); err != nil {
			return nil, err
		}
		raw := t.artist
		if t.titleFeatured != "" {
			raw = t.titleFeatured
		} else if len(rawNames) > 0 {
			raw = strings.Join(rawNames, " / ")
		} else if t.raw.Valid {
			raw = t.raw.String
		}
		display := t.artist
		if metadata.FieldAuthenticity("artist", raw, t.source, t.inferred, false) != metadata.Placeholder {
			add(t.release, t.id, "track_artist", raw, "scan")
			display = metadata.CanonicalTrackArtist(raw)
		} else if t.raw.Valid || t.titleFeatured != "" {
			// 占位证据不建立署名，显示值采用本轮扫描的客串或观察原文。
			display = metadata.CanonicalTrackArtist(cmp.Or(t.titleFeatured, t.raw.String))
		}
		if display != t.artist {
			changes = append(changes, trackArtistChange{t.id, display})
		}
		roleInputs[t.id] = trackRoleSources(credits, roleEvidence[t.id])
	}
	// 只写实际恢复了显示署名的轨，按固定小批完整推进；搜索私表及 revision 仍由 searchindex 拥有。
	changedIDs := make([]string, 0, len(changes))
	for start := 0; start < len(changes); start += 128 {
		batch := changes[start:min(start+128, len(changes))]
		data, err := json.Marshal(batch)
		if err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE tracks t SET artist=v.artist
 FROM jsonb_to_recordset($1::jsonb) AS v(id uuid,artist text) WHERE t.id=v.id`, string(data)); err != nil {
			return nil, err
		}
		for _, c := range batch {
			changedIDs = append(changedIDs, c.ID)
		}
	}
	if err = fieldlayers.RefreshTracks(ctx, tx, changedIDs); err != nil {
		return nil, err
	}
	result.restored = changedIDs

	localSources, err = localArtistNames(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT release_id::text,coalesce(track_id::text,''),layer,value #>> '{}'
 FROM catalog_field_layers WHERE shown AND layer<>'scan' AND value<>'null' AND `+ArtistFieldsScope, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var releaseID, trackID, layer, name string
		if err = rows.Scan(&releaseID, &trackID, &layer, &name); err != nil {
			rows.Close()
			return nil, err
		}
		factLayer := "auto"
		if layer == "manual" {
			factLayer = "correction"
		}
		roles := []string{"track_artist"}
		if trackID == "" {
			if metadata.IsCompilationPlaceholder(name) {
				continue
			}
			roles = []string{"release_artist", "album_artist"}
		}
		for _, role := range roles {
			add(releaseID, trackID, role, name, factLayer)
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}

	// 扫描全文或字段层变化即撤下旧依据；保留原扫描事实以便恢复。
	if _, err = tx.ExecContext(ctx, `DELETE FROM release_match_credit_parts p USING releases r
 WHERE r.id=p.release_id AND r.id=ANY($1::uuid[]) AND
 CASE WHEN p.track_id IS NULL THEN
    EXISTS(SELECT FROM catalog_field_layers a WHERE a.track_id IS NULL AND a.release_id=r.id
        AND a.field='album_artist' AND a.shown AND a.layer<>'scan')
    OR p.local_text<>btrim(CASE p.role WHEN 'release_artist' THEN r.artist ELSE coalesce(r.album_artist,'') END)
 ELSE NOT EXISTS(SELECT FROM tracks t JOIN media m ON m.id=t.medium_id
    WHERE t.id=p.track_id AND m.release_id=p.release_id AND t.source_status='present' AND btrim(t.artist)=p.local_text
    AND NOT EXISTS(SELECT FROM catalog_field_layers a WHERE a.track_id=t.id AND a.field='artist' AND a.shown AND a.layer<>'scan')) END`, ids); err != nil {
		return nil, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT CASE WHEN track_id IS NULL THEN release_id::text END,track_id::text,role,name,position
 FROM release_match_credit_parts WHERE release_id=ANY($1::uuid[]) ORDER BY release_id,track_id,role,position`, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		f := creditFact{Layer: "auto"}
		if err := rows.Scan(&f.ReleaseID, &f.TrackID, &f.Role, &f.Name, &f.Position); err != nil {
			rows.Close()
			return nil, err
		}
		facts = append(facts, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	known, err := protectedRoleNames(ctx, tx, roleInputs, facts, ids)
	if err != nil {
		return nil, err
	}
	for _, t := range tracks {
		positions := map[string]int{}
		for _, source := range roleInputs[t.id] {
			first := len(facts)
			addNames(t.release, t.id, source.Role, "scan", roleNames(source, known))
			for i := first; i < len(facts); i++ {
				positions[source.Role]++
				facts[i].Position = positions[source.Role]
			}
		}
	}
	if len(checkRoles) > 0 {
		owners := make(map[string]string, len(tracks))
		for _, t := range tracks {
			owners[t.id] = t.release
		}
		changed, err := changedRoleFacts(ctx, tx, checkRoles, facts, owners)
		if err != nil {
			return nil, err
		}
		for _, id := range changedIDs {
			changed = append(changed, owners[id])
		}
		result.releases = uniqueIDs(append(result.releases, changed...))
		ids = result.releases
		if len(ids) == 0 {
			return nil, nil
		}
		facts = slices.DeleteFunc(facts, func(f creditFact) bool {
			var owner string
			if f.ReleaseID != nil {
				owner = *f.ReleaseID
			} else {
				owner = owners[*f.TrackID]
			}
			_, ok := slices.BinarySearch(ids, owner)
			return !ok
		})
	}
	result.previousArtists, err = affected(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(facts))
	for _, f := range facts {
		names = append(names, f.Name)
	}
	if err = resolver.prefetch(ctx, names); err != nil {
		return nil, err
	}
	for i := range facts {
		facts[i].NameID, err = resolver.ensure(ctx, facts[i].Name, facts[i].Layer)
		if err != nil {
			return nil, err
		}
	}
	// 以事实键upsert保留行ID，使无变化重扫不会制造新的候选依据。
	data, err := json.Marshal(facts)
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `WITH scoped AS MATERIALIZED (
 SELECT id,release_id,track_id,role,name_id,layer FROM artist_credits WHERE release_id=ANY($1::uuid[])
 UNION ALL SELECT c.id,c.release_id,c.track_id,c.role,c.name_id,c.layer FROM media m JOIN tracks t ON t.medium_id=m.id
 JOIN artist_credits c ON c.track_id=t.id WHERE m.release_id=ANY($1::uuid[])
 ) DELETE FROM artist_credits target USING scoped c WHERE target.id=c.id AND NOT EXISTS
 (SELECT 1 FROM jsonb_to_recordset($2::jsonb) AS f(release_id uuid,track_id uuid,role text,name_id uuid,position int,layer text)
 WHERE coalesce(f.track_id,f.release_id)=coalesce(c.track_id,c.release_id) AND (f.track_id IS NULL)=(c.track_id IS NULL) AND f.role=c.role AND f.name_id=c.name_id AND f.layer=c.layer)`, ids, string(data)); err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO artist_credits(id,release_id,track_id,role,name_id,position,layer)
 SELECT gen_random_uuid(),f.release_id,f.track_id,f.role,f.name_id,f.position,f.layer
 FROM jsonb_to_recordset($1::jsonb) AS f(release_id uuid,track_id uuid,role text,name_id uuid,position int,layer text)
 ON CONFLICT(release_id,track_id,role,name_id,layer) DO UPDATE SET position=EXCLUDED.position`, string(data))
	return resolver.createdArtistIDs, err
}
func uniqueIDs(ids []string) []string {
	m := map[string]bool{}
	for _, id := range ids {
		if id != "" {
			m[id] = true
		}
	}
	out := make([]string, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
