package curation

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

const LocalRuleVersion int16 = 5

type localCredit struct {
	Target    string `json:"target_id"`
	Role      string `json:"role"`
	Ref       string `json:"source_ref"`
	Raw       string `json:"raw"`
	Requested bool   `json:"requested,omitempty"`
}
type localTrack struct {
	catalog.LocalFile
	ID          string              `json:"track_id"`
	FileID      string              `json:"file_id"`
	Path        string              `json:"path"`
	Root        string              `json:"root_id"`
	Cue         string              `json:"cue,omitempty"`
	Title       string              `json:"title"`
	Artist      string              `json:"artist"`
	Fields      []string            `json:"fields,omitempty"`
	Disc        int                 `json:"disc"`
	Track       int                 `json:"track"`
	CueStart    *int                `json:"cue_start,omitempty"`
	CueEnd      *int                `json:"cue_end,omitempty"`
	Seconds     int                 `json:"seconds"`
	Identifiers map[string][]string `json:"identifiers,omitempty"`
}
type localRelease struct {
	displayTitle   string
	protection     []i18n.Text
	stewardGrouped bool
	ID             string          `json:"release_id"`
	Title          string          `json:"title"`
	Artist         string          `json:"artist"`
	Kind           string          `json:"scan_grouping"`
	Fields         []string        `json:"fields,omitempty"`
	Encodings      []string        `json:"encodings,omitempty"`
	Credits        []localCredit   `json:"credits,omitempty"`
	Tracks         []localTrack    `json:"tracks"`
	Reasons        []string        `json:"reasons,omitempty"`
	Protected      bool            `json:"protected_structure,omitempty"`
	Conflicts      json.RawMessage `json:"conflicts,omitempty"`
}
type localAlbum struct {
	DirectoryKey string         `json:"directory_key"`
	ReleaseIDs   []string       `json:"release_ids"`
	Directories  []string       `json:"directories"`
	Releases     []localRelease `json:"releases"`
	Group        bool           `json:"grouping_requested,omitempty"`
}

func appendOnce[T comparable](xs []T, x T) []T {
	if !slices.Contains(xs, x) {
		return append(xs, x)
	}
	return xs
}
func localAlbumArtist(albumArtist, artist string, corrected, automatic bool) string {
	if corrected {
		return ""
	}
	if automatic || albumArtist != "" {
		return albumArtist
	}
	return artist
}

func makeLocalRelease(e catalog.CurationEvidence, files map[string]catalog.LocalFile) localRelease {
	artist := localAlbumArtist(e.AlbumArtist, e.Artist, e.Corrected["album_artist"], e.Automatic["album_artist"])
	r := localRelease{ID: e.ID, Title: e.Title, Artist: artist, Kind: e.CandidateKind, Protected: e.ExternalID != "" || e.ReleaseGroupMatchID != ""}
	if e.Corrected["title"] {
		r.Title = ""
	}
	positions := map[[2]int]bool{}
	repeated := false
	unknownDisc := false
	for _, t := range e.Tracks {
		f := files[t.ID]
		tr := localTrack{LocalFile: f, ID: t.ID, FileID: operations.Fingerprint([]string{t.SourceRootID, t.RelativePath}), Path: t.RelativePath, Root: t.SourceRootID, Cue: t.CueSheetPath, CueStart: t.CueIndexFrames, CueEnd: t.CueEndFrames, Title: t.Title, Artist: t.Artist, Disc: t.Disc, Track: t.Position, Seconds: t.DurationSeconds, Identifiers: t.Identifiers}
		if t.TitleCorrected {
			tr.Title = ""
		}
		if t.ArtistCorrected {
			tr.Artist = ""
		}
		if t.Position == 0 {
			r.Reasons = appendOnce(r.Reasons, "missing_position")
		}
		pair := [2]int{t.Disc, t.Position}
		repeated = repeated || t.Position > 0 && positions[pair]
		positions[pair] = true
		disc := f.Observations["disc_number"]
		noDisc := disc.Value == "" || disc.Source == "default_fallback"
		unknownDisc = unknownDisc || noDisc
		if noDisc && (f.ScanTags.DiscTotal > 1 || len(e.Media) > 1) {
			r.Reasons = appendOnce(r.Reasons, "missing_disc")
		}
		r.Tracks = append(r.Tracks, tr)
	}
	if repeated && unknownDisc {
		r.Reasons = appendOnce(r.Reasons, "missing_disc")
	}
	return r
}
func directoryKeys(r localRelease) []string {
	var dirs []string
	for _, t := range r.Tracks {
		dirs = appendOnce(dirs, path.Dir(t.Path))
	}
	slices.Sort(dirs)
	return dirs
}

const localArtistScopeKey = "artist/"

// 以目录、父目录内专辑标签和从 1 开始的共同艺人建索引，一次连通所有有关发行。
// 修正范围不用艺人键：出处只能来自本专辑的文件和目录，同艺人的其他专辑在请求里用不上。
func localScopeKeys(r catalog.LocalScopeRelease) []string {
	var dirs []string
	for _, t := range r.Tracks {
		dirs = appendOnce(dirs, path.Dir(t.Path))
	}
	var keys []string
	for _, dir := range dirs {
		if dir != "." {
			keys = append(keys, "dir/"+r.Root+"/"+dir)
		}
	}
	if len(dirs) != 1 || path.Dir(dirs[0]) == "." {
		return keys
	}
	artist := localAlbumArtist(r.AlbumArtist, r.Artist, r.AlbumArtistLayer == "manual", r.AlbumArtistLayer == "model")
	prefix := r.Root + "/" + path.Dir(dirs[0]) + "/"
	for _, t := range r.Tracks {
		tag := t.Album
		if !tag.Inferred && tag.Value != "" && tag.Source != "garbled" {
			keys = appendOnce(keys, "album/"+prefix+textnorm.MergeKey(tag.Value))
		}
		if t.Position == 1 && artist != "" && !metadata.IsCompilationPlaceholder(artist) && metadata.FieldAuthenticity("artist", artist, "", false, false) != metadata.Placeholder {
			keys = appendOnce(keys, localArtistScopeKey+prefix+textnorm.Text(artist))
		}
	}
	return keys
}

func connectedLocalGroups(keys map[string][]string, ids []string) [][]string {
	byKey := map[string][]string{}
	for id, values := range keys {
		for _, key := range values {
			byKey[key] = append(byKey[key], id)
		}
	}
	var groups [][]string
	seen := map[string]bool{}
	for _, id := range ids {
		if _, ok := keys[id]; !ok || seen[id] {
			continue
		}
		members := []string{id}
		seen[id] = true
		for n := 0; n < len(members); n++ {
			for _, key := range keys[members[n]] {
				for _, peer := range byKey[key] {
					if !seen[peer] {
						members = append(members, peer)
						seen[peer] = true
					}
				}
				delete(byKey, key)
			}
		}
		slices.Sort(members)
		groups = append(groups, members)
	}
	// 沿用完整证据按发行 ID 遍历时的范围顺序。
	slices.SortFunc(groups, func(a, b []string) int { return cmp.Compare(a[0], b[0]) })
	return groups
}

func localScopes(ctx context.Context, tx *sql.Tx, ids []string, entries map[string]catalog.CurationEvidence) ([]localAlbum, error) {
	data, err := readLocalScopeData(ctx, tx, ids, entries)
	if err != nil {
		return nil, err
	}
	return data.scopes(ids, false), nil
}

const manualGroupingOperation = `op.operation_type='local_model_grouping' AND (op.origin->>'source') IS DISTINCT FROM 'curation'
 AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=op.id)`

// loadCorrectionScopes 只沿目录和专辑标签连通，不为修正加载同艺人的其他专辑。
func loadCorrectionScopes(ctx context.Context, tx *sql.Tx, ids []string, entries map[string]catalog.CurationEvidence) ([]localAlbum, error) {
	data, err := readScopeData(ctx, tx, ids, entries, false)
	if err != nil {
		return nil, err
	}
	return data.correctionScopes(ids), nil
}

type localScopeRow struct {
	id                 string
	protected, grouped bool
	conflicts          []byte
}

// groups 按全部范围键连通，供归组问题和管家重新归组；correctionGroups 不用艺人键，供修正。
type localScopeData struct {
	entries          map[string]catalog.CurationEvidence
	files            map[string]catalog.LocalFile
	rows             []localScopeRow
	groups           [][]string
	correctionGroups [][]string
}

func readLocalScopeData(ctx context.Context, tx *sql.Tx, ids []string, entries map[string]catalog.CurationEvidence) (*localScopeData, error) {
	return readScopeData(ctx, tx, ids, entries, true)
}

// 不需要归组问题时不沿艺人键连通，只读取修正范围的成员。
func readScopeData(ctx context.Context, tx *sql.Tx, ids []string, entries map[string]catalog.CurationEvidence, grouping bool) (*localScopeData, error) {
	keys, err := indexedLocalKeys(ctx, tx, ids, grouping)
	if err != nil {
		return nil, err
	}
	data := &localScopeData{}
	if grouping {
		data.groups = connectedLocalGroups(keys, ids)
		for id, values := range keys {
			keys[id] = withoutArtistKeys(values)
		}
	}
	data.correctionGroups = connectedLocalGroups(keys, ids)
	connected := slices.Concat(data.groups...)
	if !grouping {
		connected = slices.Concat(data.correctionGroups...)
	}
	missing := []string{}
	for _, id := range connected {
		if _, ok := entries[id]; !ok {
			missing = append(missing, id)
		}
	}
	full, err := catalog.LoadCurationEvidence(ctx, tx, missing)
	if err != nil {
		return nil, err
	}
	maps.Copy(full, entries)
	files, err := catalog.LoadLocalFiles(ctx, tx, connected)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `WITH grouped AS (
 SELECT op.target_id AS release_id FROM operations op
 WHERE op.target_type='release' AND op.target_id=ANY($1::uuid[]) AND `+manualGroupingOperation+`
 UNION
 SELECT m.release_id FROM media m JOIN tracks t ON t.medium_id=m.id
 JOIN local_model_groupings g ON g.root_id=t.source_root_id AND jsonb_path_query_array(g.assignments,'$[*].path') ? t.relative_path
 JOIN operations op ON op.id=g.operation_id WHERE m.release_id=ANY($1::uuid[]) AND t.source_status='present' AND `+manualGroupingOperation+`
 ) SELECT id::text, EXISTS(SELECT FROM release_merges WHERE source_release_id=r.id OR target_release_id=r.id) OR EXISTS(SELECT FROM operations o WHERE o.target_id=r.id AND o.operation_type IN ('release_merge','release_group_change') AND ((o.origin->>'source') IS DISTINCT FROM 'curation' OR o.origin->>'review_decision'='human') AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=o.id)),
 EXISTS(SELECT FROM grouped g WHERE g.release_id=r.id),
 (SELECT jsonb_object_agg(field_key,candidates) FROM release_field_decisions WHERE release_id=r.id AND reason='tied_candidates')
 FROM releases r WHERE id=ANY($1::uuid[]) ORDER BY id`, connected)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	data.entries, data.files = full, files
	for rows.Next() {
		var row localScopeRow
		if err := rows.Scan(&row.id, &row.protected, &row.grouped, &row.conflicts); err != nil {
			return nil, err
		}
		data.rows = append(data.rows, row)
	}
	return data, rows.Err()
}

func (data *localScopeData) mergeGroups() {
	if len(data.groups) > 1 {
		members := slices.Concat(data.groups...)
		slices.Sort(members)
		data.groups = [][]string{members}
	}
}

func (data *localScopeData) scopes(ids []string, explicit bool) []localAlbum {
	return data.build(data.groups, ids, explicit)
}

func (data *localScopeData) correctionScopes(ids []string) []localAlbum {
	return data.build(data.correctionGroups, ids, true)
}

func (data *localScopeData) build(groups [][]string, ids []string, explicit bool) []localAlbum {
	releases := make(map[string]localRelease, len(data.rows))
	for _, row := range data.rows {
		r := makeLocalRelease(data.entries[row.id], data.files)
		if !explicit {
			for j := range r.Tracks {
				r.Tracks[j].Readings = nil
			}
		}
		r.displayTitle = data.entries[row.id].Title
		if data.entries[row.id].AutomaticTitle != "" {
			r.displayTitle = data.entries[row.id].AutomaticTitle
		}
		if explicit && slices.ContainsFunc(data.entries[row.id].Tracks, func(t catalog.CurationTrack) bool { return t.ExternalID != "" }) {
			r.Protected = true
		}
		if r.Protected {
			r.protection = append(r.protection, i18n.T("已有外部对应", "Existing external match"))
		}
		if row.protected {
			r.protection = append(r.protection, i18n.T("人工合并或调整专辑组", "Manual album merge or regrouping"))
		}
		if row.grouped {
			r.protection = append(r.protection, i18n.T("管家已人工重新归组", "Manually regrouped by the Steward"))
			r.stewardGrouped = true
			r.Reasons, r.Fields, r.Encodings, r.Credits = nil, nil, nil, nil
			for i := range r.Tracks {
				r.Tracks[i].Fields = nil
			}
		}
		r.Protected = r.Protected || row.protected || row.grouped
		if r.Protected {
			r.Reasons = nil
		}
		r.Conflicts = row.conflicts
		releases[row.id] = r
	}
	var scopes []localAlbum
	for _, members := range groups {
		var a localAlbum
		included := false
		var source []string
		tags := map[string]bool{}
		split := false
		for _, id := range members {
			r := releases[id]
			if len(r.Tracks) == 0 {
				continue
			}
			included = included || slices.Contains(ids, r.ID)
			a.ReleaseIDs = append(a.ReleaseIDs, r.ID)
			a.Releases = append(a.Releases, r)
			for _, dir := range directoryKeys(r) {
				a.Directories = appendOnce(a.Directories, dir)
			}
			split = split || r.Kind == "same_dir_split"
			for _, t := range r.Tracks {
				source = append(source, t.Root)
				if v := t.Observations["album"]; v.Value != "" && !v.Inferred {
					tags[textnorm.MergeKey(v.Value)] = true
				}
			}
			a.Group = a.Group || slices.Contains(r.Reasons, "missing_disc") || slices.Contains(r.Reasons, "missing_position")
		}
		if !included {
			continue
		}
		modifiable := slices.ContainsFunc(a.Releases, func(r localRelease) bool { return !r.Protected })
		unknown := modifiable && len(members) > 1 && len(a.Directories) > 1
		mixed := modifiable && split && len(tags) > 1
		a.Group = a.Group || unknown || mixed
		if explicit {
			a.Group = true
		} else if slices.ContainsFunc(a.Releases, func(r localRelease) bool { return r.stewardGrouped }) {
			// 替换同一目录的分配会连带覆盖人工归组。
			a.Group = false
			unknown, mixed = false, false
		}
		if !a.Group {
			continue
		}
		for j := range a.Releases {
			if unknown {
				a.Releases[j].Reasons = appendOnce(a.Releases[j].Reasons, "unknown_disc_directory")
			}
			if mixed {
				a.Releases[j].Reasons = appendOnce(a.Releases[j].Reasons, "mixed_directory")
			}
		}
		slices.Sort(a.Directories)
		slices.Sort(source)
		scope := a.Directories
		if len(scope) == 1 && scope[0] == "." {
			scope = a.ReleaseIDs
		}
		a.DirectoryKey = operations.Fingerprint([]any{slices.Compact(source), scope})
		scopes = append(scopes, a)
	}
	return scopes
}

func ProjectLocalItems(ctx context.Context, tx *sql.Tx, ids []string, entries map[string]catalog.CurationEvidence) error {
	data, err := readLocalScopeData(ctx, tx, ids, entries)
	if err != nil {
		return err
	}
	return projectLocalScopes(ctx, tx, ids, data)
}

// $1 是发行编号。
const openLocalItems = `kind='local_cleanup' AND status<>'resolved' AND (target_id=ANY($1::uuid[]) OR member_release_ids ?| $1::uuid[]::text[])`

// expandLocalScopes 计算 ids 所在的归组范围，再把被牵动的未结束归组项的成员补进来重算，直到成员不再增加。
// 这些项随后会让位，移走一张时留下的成员要在同一次投影里重新提出，它们自己不会再被投影到。
func expandLocalScopes(ctx context.Context, tx *sql.Tx, ids []string, data *localScopeData) ([]string, []localAlbum, error) {
	for {
		scopes := data.scopes(ids, false)
		known := slices.Clone(ids)
		for _, a := range scopes {
			for _, id := range a.ReleaseIDs {
				known = appendOnce(known, id)
			}
		}
		stored, err := modelStrings(tx.QueryContext(ctx, `SELECT DISTINCT jsonb_array_elements_text(member_release_ids) FROM curation_pending_items WHERE `+openLocalItems, known))
		if err != nil {
			return nil, nil, err
		}
		added := false
		for _, id := range stored {
			if !slices.Contains(known, id) {
				known, added = append(known, id), true
			}
		}
		if !added {
			return known, scopes, nil
		}
		ids = known
		if data, err = readLocalScopeData(ctx, tx, ids, data.entries); err != nil {
			return nil, nil, err
		}
	}
}

func projectLocalScopes(ctx context.Context, tx *sql.Tx, ids []string, data *localScopeData) error {
	ids, scopes, err := expandLocalScopes(ctx, tx, ids, data)
	if err != nil {
		return err
	}
	current := make([]string, 0, len(scopes))
	var ns freshSweepNamespace
	if len(scopes) > 0 {
		ns, err = loadFreshSweepNamespace(ctx, tx)
		if err != nil {
			return err
		}
	}
	for _, a := range scopes {
		current = append(current, ns.key(a.itemID()))
	}
	// 范围会连到传入发行之外的成员，那些发行原有的未结束项也要让位。
	_, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET status='resolved',resolution='inputs_changed',resolved_at=now(),updated_at=now() WHERE `+openLocalItems+` AND NOT(id=ANY($2::uuid[]))`, ids, current)
	if err != nil {
		return err
	}
	for i, a := range scopes {
		covered, err := existingLocalDecision(ctx, tx, a)
		if err != nil {
			return err
		}
		if covered {
			continue
		}
		digest := operations.Fingerprint(a)
		id := current[i]
		raw, err := json.Marshal(a)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO curation_pending_items(id,target_type,target_id,kind,status,rule_version,input_digest,identity_digest,evidence)
 VALUES($1,'release',$2,'local_cleanup','waiting_model',$3,$4,$5,$6) ON CONFLICT(id) DO UPDATE SET status='waiting_model',resolution=NULL,resolved_at=NULL,conversation_id=NULL,claimed_at=NULL,next_attempt_at=NULL,attempts=0,empty_count=0,model_stop_code=NULL,single_request=false,updated_at=now() WHERE curation_pending_items.resolution='inputs_changed'`, id, a.ReleaseIDs[0], LocalRuleVersion, digest, a.fileDigest(), raw)
		if err != nil {
			return err
		}
	}
	return nil
}

// 按物理文件核对已经决定的归组，发行 ID 会随重新归组改变。
func (a localAlbum) requests() map[string]bool {
	keys := map[string]bool{}
	for _, r := range a.Releases {
		if !a.Group || r.Protected {
			continue
		}
		for _, t := range r.Tracks {
			keys[t.Root+"/"+t.SourcePath] = true
		}
	}
	return keys
}
func existingLocalDecision(ctx context.Context, tx *sql.Tx, a localAlbum) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT evidence FROM curation_pending_items
 WHERE kind='local_cleanup' AND status='resolved' AND resolution IN ('local_cleanup','undetermined','kept')
 AND rule_version BETWEEN 4 AND $1 AND identity_digest=$2`, LocalRuleVersion, a.fileDigest())
	if err != nil {
		return false, err
	}
	defer rows.Close()
	wanted := a.requests()
	for rows.Next() {
		var raw []byte
		var prior localAlbum
		if err := rows.Scan(&raw); err != nil {
			return false, err
		}
		if err := json.Unmarshal(raw, &prior); err != nil {
			return false, err
		}
		for k := range prior.requests() {
			delete(wanted, k)
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	return len(wanted) == 0, nil
}

func (a localAlbum) itemID() string {
	return DerivedKey(a.ReleaseIDs[0], "local:"+strconv.Itoa(int(LocalRuleVersion))+":"+operations.Fingerprint(a))
}
func (a localAlbum) fileDigest() string {
	var data []string
	for _, r := range a.Releases {
		for _, t := range r.Tracks {
			data = append(data, operations.Fingerprint([]any{t.FileID, t.Size, t.Modified, t.SourcePath, t.Cue, t.CueStart, t.CueEnd}))
		}
	}
	slices.Sort(data)
	return operations.Fingerprint(data)
}
