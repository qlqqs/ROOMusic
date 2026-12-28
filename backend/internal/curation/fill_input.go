// 试填只传扫描层的白名单字段，匹配结论和外部候选只用于选样。
package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

type FillFile struct {
	RoleCredits  []metadata.ArtistTagEvidence `json:"role_credits,omitempty"`
	TrackID      string                       `json:"-"`
	Artists      []string                     `json:"scan_artists,omitempty"`
	Readings     map[string]map[string]string `json:"readings,omitempty"`
	LegacyDigest string                       `json:"-"`
	ID           string                       `json:"file_id"`
	Path         string                       `json:"path"`
	Cue          string                       `json:"cue,omitempty"`
	Tags         map[string][]string          `json:"tags"`
	Scan         map[string]string            `json:"scan"`
	ScanTags     metadata.ScanTags            `json:"scan_tags"`
	// 标签原文按语义字段索引，供真实值保护与扫描署名比较使用。
	Real    map[string][]string `json:"real_tag_fields,omitempty"`
	CueTags []string            `json:"cue_tags,omitempty"`
}
type FillRelease struct {
	Artists []string          `json:"scan_artists,omitempty"`
	ID      string            `json:"release_id"`
	Scan    map[string]string `json:"scan"`
	HasCue  bool              `json:"has_cue"`
	HasLog  bool              `json:"has_log"`
	Files   []FillFile        `json:"files"`
}
type FillSample struct {
	Release string   `json:"release_id"`
	Status  string   `json:"status"`
	Shapes  []string `json:"shapes,omitempty"`
}

type FillItem struct {
	Previous    map[FillSlot][]FillCheck `json:"-"`
	Sample      []FillSample             `json:"-"`
	ID          string                   `json:"item_id"`
	Digest      string                   `json:"digest"`
	Directories []string                 `json:"directories"`
	Releases    []FillRelease            `json:"releases"`
}

// 角色格由标签出现位置定位，同一标签内的主署名和流派各占一格。
type FillSlot struct {
	Target, Field, Tag string
	Occurrence         int
}

// WalkFillSlots 的角色下标对应输入中 role_credits 的数组下标。
func WalkFillSlots(releases []FillRelease, visit func(FillSlot, int)) {
	for _, r := range releases {
		for _, field := range fillAlbumFields {
			visit(FillSlot{Target: r.ID, Field: field}, -1)
		}
		for _, f := range r.Files {
			for _, field := range fillTrackFields {
				visit(FillSlot{Target: f.ID, Field: field}, -1)
			}
			for i, role := range f.RoleCredits {
				visit(FillSlot{f.ID, role.Role, role.TagKey, role.OccurrenceIndex}, i)
			}
		}
	}
}

func (item FillItem) Slot(f FillField) FillSlot {
	key := FillSlot{Target: f.Target, Field: f.Field}
	if f.Field == "alias" {
		key.Field = "artist"
		if slices.ContainsFunc(item.Releases, func(r FillRelease) bool { return r.ID == f.Target }) {
			key.Field = "album_artist"
		}
	}
	if IsRoleCreditField(f.Field) {
		key.Tag, key.Occurrence = f.Source.Tag, -1
		if f.Source.Occurrence != nil {
			key.Occurrence = *f.Source.Occurrence
		}
	}
	return key
}

type fillSample struct {
	id, status string
	scan       map[string]string
	cue, log   bool
	shapes     []string
}

func fillSeeds(ctx context.Context, tx *sql.Tx, ids []string) ([]fillSample, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.id::text, coalesce(mr.status,ws.status,'pending'),
 jsonb_strip_nulls(jsonb_build_object('album',r.title,'album_artist',coalesce(nullif(r.album_artist,''),r.artist),'year',r.year::text,
 'label',r.label,'genre',array_to_string(r.genres,'; '),'album_type',array_to_string(r.album_types,'; '),
 'release_date',dates.scan->>'release_date','region',dates.scan->>'country','medium',r.media_type,'edition',r.edition,'catalog_number',r.catalog_number,'barcode',r.barcode)),
 a.n,a.multidisc,a.m4a,a.cue OR coalesce(g.source_refs @? '$[*] ? (@ like_regex "[.]cue$" flag "i")',false),coalesce(g.source_refs @? '$[*] ? (@ like_regex "[.]log$" flag "i")',false),
 coalesce(mr.reason='partial_subset' OR ws.result->>'rule'='partial_subset',false) OR a.partial,
 coalesce(array_length(r.scan_version_terms,1),0)>0,coalesce(a.compilation,false)
 FROM curation_eligible_releases v JOIN releases r ON r.id=v.id
 LEFT JOIN LATERAL (SELECT jsonb_object_agg(field,value) scan FROM catalog_layer_values
 WHERE release_id=r.id AND track_id IS NULL AND layer='scan' AND field IN ('release_date','country')) dates ON true
 LEFT JOIN curation_release_match_results mr ON mr.release_id=r.id AND mr.source='musicbrainz'
 LEFT JOIN curation_work_states ws ON ws.subject='release' AND ws.target_id=r.id
 LEFT JOIN release_grouping_evidence g ON g.release_id=r.id
 JOIN LATERAL (SELECT count(*) n,count(DISTINCT m.position)>1 multidisc,
 bool_or(lower(t.relative_path) LIKE '%.m4a') m4a,bool_or(nullif(t.cue_sheet_path,'') IS NOT NULL) cue,
 coalesce(max((t.scan_tags->>'track_total')::numeric)>count(*),false) partial,
 count(DISTINCT t.artist)>1 AND EXISTS(SELECT FROM release_field_decisions d WHERE d.release_id=r.id AND d.selected_source='compilation') compilation
 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=r.id AND t.source_status='present') a ON true
 WHERE ($1::uuid[] IS NULL OR r.id=ANY($1)) ORDER BY r.id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []fillSample
	for rows.Next() {
		var s fillSample
		var raw []byte
		var n int
		var multi, m4a, partial, version, comp bool
		if err := rows.Scan(&s.id, &s.status, &raw, &n, &multi, &m4a, &s.cue, &s.log, &partial, &version, &comp); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &s.scan); err != nil {
			return nil, err
		}
		for _, p := range []struct {
			name string
			yes  bool
		}{{"single", n == 1}, {"partial", partial}, {"m4a", m4a}, {"multidisc", multi}, {"rip", s.cue || s.log}, {"compilation", comp || metadata.IsCompilationPlaceholder(s.scan["album_artist"])}, {"edition", version}} {
			if p.yes {
				s.shapes = append(s.shapes, p.name)
			}
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func LoadFillItems(ctx context.Context, tx *sql.Tx, limit int) ([]FillItem, error) {
	seeds, err := fillSeeds(ctx, tx, nil)
	if err != nil {
		return nil, err
	}
	byID := map[string]fillSample{}
	var priority, other []string
	controls := map[string][]string{}
	for _, s := range seeds {
		byID[s.id] = s
		switch s.status {
		case "unmatched", "conflict":
			priority = append(priority, s.id)
		case "matched":
			for _, shape := range s.shapes {
				controls[shape] = append(controls[shape], s.id)
			}
		default:
			other = append(other, s.id)
		}
	}
	var controlIDs []string
	for round := 0; round < 2; round++ {
		for _, shape := range []string{"single", "partial", "m4a", "multidisc", "rip", "compilation", "edition"} {
			for len(controls[shape]) > 0 {
				id := controls[shape][0]
				controls[shape] = controls[shape][1:]
				if !slices.Contains(controlIDs, id) {
					controlIDs = append(controlIDs, id)
					break
				}
			}
		}
	}
	// 优先保留问题样本，多形态对照最多占三分之一；不足时用剩余样本补足。
	first := min(len(priority), limit-min(len(controlIDs), limit/3))
	order := slices.Concat(priority[:first], controlIDs, priority[first:], other)
	seen := map[string]bool{}
	out := []FillItem{}
	for len(order) > 0 && len(out) < limit {
		n := min(limit-len(out), len(order), 64)
		ids := slices.DeleteFunc(slices.Clone(order[:n]), func(id string) bool { return seen[id] })
		order = order[n:]
		if len(ids) == 0 {
			continue
		}
		items, err := loadFillScopes(ctx, tx, ids, nil, byID)
		if err != nil {
			return nil, err
		}
		byRelease := make(map[string]FillItem)
		for _, item := range items {
			for _, r := range item.Releases {
				byRelease[r.ID] = item
			}
		}
		for _, id := range ids {
			item, ok := byRelease[id]
			if !ok || seen[id] {
				continue
			}
			for _, r := range item.Releases {
				seen[r.ID] = true
			}
			out = append(out, item)
		}
	}
	return out, nil
}

func loadFillScopes(ctx context.Context, tx *sql.Tx, ids []string, entries map[string]catalog.CurationEvidence, seeds map[string]fillSample) ([]FillItem, error) {
	scopes, err := loadCorrectionScopes(ctx, tx, ids, entries)
	if err != nil {
		return nil, err
	}
	return fillItemsForScopes(ctx, tx, scopes, seeds)
}

func fillItemsForScopes(ctx context.Context, tx *sql.Tx, scopes []localAlbum, seeds map[string]fillSample) ([]FillItem, error) {
	var members []string
	for _, a := range scopes {
		members = append(members, a.ReleaseIDs...)
	}
	if len(members) == 0 {
		return nil, nil
	}
	if seeds == nil {
		rows, err := fillSeeds(ctx, tx, members)
		if err != nil {
			return nil, err
		}
		seeds = map[string]fillSample{}
		for _, r := range rows {
			seeds[r.id] = r
		}
	}
	scans, err := fillScanValues(ctx, tx, members)
	if err != nil {
		return nil, err
	}
	artists, err := scanArtists(ctx, tx, members)
	if err != nil {
		return nil, err
	}
	var out []FillItem
	for _, a := range scopes {
		item := FillItem{ID: a.DirectoryKey, Directories: a.Directories}
		var sources []string
		for _, r := range a.Releases {
			s := seeds[r.ID]
			item.Sample = append(item.Sample, FillSample{Release: r.ID, Status: s.status, Shapes: s.shapes})
			fr := FillRelease{ID: r.ID, Scan: s.scan, HasCue: s.cue, HasLog: s.log, Artists: artists[r.ID]}
			for _, t := range r.Tracks {
				f := fillFile(t, scans[t.ID])
				f.Artists = artists[t.ID]
				fr.Files = append(fr.Files, f)
				sources = append(sources, fillFileSource(f))
			}
			item.Releases = append(item.Releases, fr)
		}
		item.Digest = fillSourceDigest(sources)
		out = append(out, item)
	}
	return out, nil
}

// 范围的出处摘要由各文件的指纹排序后合成；换编号时按同一算法核对来源的文件是否未变。
func fillFileSource(f FillFile) string {
	src := []any{f.ID, f.Path, f.Cue, f.Tags, f.CueTags}
	if f.LegacyDigest != "" {
		src = append(src, f.LegacyDigest)
	}
	return operations.Fingerprint(src)
}

func fillSourceDigest(sources []string) string {
	slices.Sort(sources)
	return operations.Fingerprint(sources)
}

func scanArtists(ctx context.Context, tx *sql.Tx, ids []string) (map[string][]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT ON (target) target::text,names FROM (
 SELECT c.release_id target,c.role,jsonb_agg(n.spelling ORDER BY c.position,c.id) names
 FROM artist_credits c JOIN artist_names n ON n.id=c.name_id
 WHERE c.layer='scan' AND c.release_id=ANY($1::uuid[]) AND c.role IN ('album_artist','release_artist')
 GROUP BY c.release_id,c.role
 UNION ALL
 SELECT c.track_id,c.role,jsonb_agg(n.spelling ORDER BY c.position,c.id)
 FROM media m JOIN tracks t ON t.medium_id=m.id JOIN artist_credits c ON c.track_id=t.id
 JOIN artist_names n ON n.id=c.name_id
 WHERE c.layer='scan' AND c.role='track_artist' AND m.release_id=ANY($1::uuid[])
 GROUP BY c.track_id,c.role) credits ORDER BY target,role`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var id string
		var raw []byte
		var names []string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &names); err != nil {
			return nil, err
		}
		out[id] = names
	}
	return out, rows.Err()
}

func fillFile(t localTrack, scan map[string]string) FillFile {
	f := FillFile{Readings: t.Readings, LegacyDigest: t.LegacyDigest, TrackID: t.ID, ID: t.FileID, Path: t.Path, Cue: t.Cue, Tags: map[string][]string{}, Scan: map[string]string{}, Real: map[string][]string{}, ScanTags: t.ScanTags}
	// 歌词和编码诊断不参与修正。
	f.ScanTags.SyncedLyrics = ""
	f.ScanTags.LegacyEncodings = nil
	f.ScanTags.LegacyArtistParts = nil
	f.ScanTags.TrackGain, f.ScanTags.AlbumGain = nil, nil
	f.ScanTags.TrackPeak, f.ScanTags.AlbumPeak = nil, nil
	rawRoles := map[string]bool{}
	for _, c := range t.Credits {
		rawRoles[fillCreditField(c.Role)] = true
	}
	for k, o := range t.Observations {
		f.Scan[k] = o.Value
		// 拼接后的展示署名可能含有原标签没有的分隔符。
		if rawRoles[k] {
			continue
		}
		auth := metadata.FieldAuthenticity(k, o.Value, o.Source, o.Inferred, false)
		if o.Value != "" && !o.Inferred && auth != metadata.Inferred && o.Source != "garbled" && o.Source != "default_fallback" && o.Source != "display_fallback" && o.Source != "compilation" && o.Source != "model_inferred" {
			if strings.HasPrefix(o.Source, "cue_") {
				f.CueTags = appendOnce(f.CueTags, k)
			}
			f.Tags[k] = append(f.Tags[k], o.Value)
			if auth == metadata.Real {
				f.Real[k] = append(f.Real[k], o.Value)
			}
		}
	}
	maps.Copy(f.Scan, scan)
	if t.SourcePath != "" {
		f.ID = operations.Fingerprint([]string{t.Root, t.SourcePath})
	}
	for _, c := range t.Credits {
		if IsRoleCreditField(c.Role) {
			f.RoleCredits = append(f.RoleCredits, c)
		}
		if strings.HasPrefix(c.SourceKind, "cue") {
			f.CueTags = appendOnce(f.CueTags, c.TagKey)
		}
		f.Tags[c.TagKey] = appendOnce(f.Tags[c.TagKey], c.RawValue)
		role := fillCreditField(c.Role)
		f.Real[role] = appendOnce(f.Real[role], c.RawValue)
	}
	for _, c := range t.ScanTags.Comments {
		f.Tags[c.Key] = appendOnce(f.Tags[c.Key], c.Value)
	}
	if raw := scan["isrc"]; raw != "" {
		for id := range strings.SplitSeq(raw, "; ") {
			f.Real["isrc"] = appendOnce(f.Real["isrc"], id)
			f.Tags["isrc"] = appendOnce(f.Tags["isrc"], id)
		}
	}
	for k, v := range t.Identifiers {
		// 识别用的 ISRC 可以来自人工或模型，核对只引用上面的文件值。
		if k == "isrc" {
			continue
		}
		for _, s := range v {
			f.Tags[k] = appendOnce(f.Tags[k], s)
		}
	}

	slices.Sort(f.CueTags)
	return f
}

func fillCreditField(role string) string {
	if role == "track_artist" {
		return "artist"
	}
	return role
}

// 校验出处时使用补全前的姓名集合；模型仍看到扫描实际采用的完整署名。
func (f FillFile) originalArtistNames() []string {
	return metadata.CanonicalArtistNames(strings.Join(f.Real["artist"], " / "))
}

func (f FillFile) missingTitleGuests(proposed string) []string {
	full := metadata.CanonicalArtistNames(f.ScanTags.TitleFeaturedArtist)
	added := metadata.MissingFeaturedArtists(strings.Join(f.Real["artist"], " / "), full)
	return metadata.MissingFeaturedArtists(proposed, added)
}

func (f FillFile) sameFeaturedArtist(proposed string) bool {
	names := append(metadata.CanonicalArtistNames(proposed), f.missingTitleGuests(proposed)...)
	full := metadata.CanonicalArtistNames(f.ScanTags.TitleFeaturedArtist)
	slices.Sort(names)
	slices.Sort(full)
	return slices.Equal(names, full)
}

func (f FillFile) segments() []string { return strings.Split(path.Clean(f.Path), "/") }

func fillScanValues(ctx context.Context, tx *sql.Tx, ids []string) (map[string]map[string]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT t.id::text,jsonb_build_object('title',t.title,'artist',t.artist,'disc_number',t.disc_number::text,'track_number',t.position::text,
 'isrc',coalesce((SELECT string_agg(i.value,'; ' ORDER BY i.ordinal,i.value) FROM track_identifiers i
 WHERE i.track_id=t.id AND i.kind='isrc'),t.cue_isrc))
 || coalesce((SELECT jsonb_object_agg(role,names) FROM (SELECT c.role,string_agg(c.name,' / ' ORDER BY c.position) names
 FROM track_credits c WHERE c.track_id=t.id AND c.role IN ('lyricist','composer','arranger','conductor','performer','producer') GROUP BY c.role) credits),'{}'::jsonb)
 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=ANY($1::uuid[]) AND t.source_status='present'`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	scans := map[string]map[string]string{}
	for rows.Next() {
		var id string
		var data []byte
		var fields map[string]string
		if err := rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &fields); err != nil {
			return nil, err
		}
		scans[id] = fields
	}
	return scans, rows.Err()
}
