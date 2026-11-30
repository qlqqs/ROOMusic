// 填空出处以物理来源的文字为准；搜索线索不进入核对器。
package curation

import (
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

type FillCitation struct {
	Occurrence  *int   `json:"occurrence_index,omitempty"`
	DecodeError string `json:"-"`
	File        string `json:"file_id,omitempty"`
	Directory   string `json:"directory_id,omitempty"`
	Tag         string `json:"tag,omitempty"`
	CueSegment  *int   `json:"cue_segment,omitempty"`
	Encoding    string `json:"encoding,omitempty"`
	Segment     *int   `json:"segment,omitempty"`
	Quote       string `json:"quote"`
}
type FillField struct {
	Target string       `json:"target"`
	Field  string       `json:"field"`
	Value  string       `json:"value"`
	Source FillCitation `json:"source"`
}
type FillCheck struct {
	Repaired   bool `json:"repaired"`
	Unverified bool `json:"unverified,omitempty"`
	omitted    bool
	FillField
	Parts     []string `json:"parts,omitempty"`
	Joins     []string `json:"joins,omitempty"`
	Accepted  bool     `json:"accepted"`
	Reason    string   `json:"reason,omitempty"`
	Scan      string   `json:"scan_value"`
	Different bool     `json:"different"`
}
type FillHint struct {
	Release string `json:"release_id"`
	Origin  string `json:"origin"`
	Title   string `json:"title,omitempty"`
	Artist  string `json:"artist,omitempty"`
	MBID    string `json:"mbid,omitempty"`
	Entity  string `json:"entity,omitempty"`
}

var fillAlbumFields = []string{"album", "album_artist", "year", "album_type", "region", "medium", "edition", "catalog_number", "barcode", "label", "genre", "release_date"}
var fillTrackFields = []string{"title", "artist", "isrc"}

const albumArtistRosterReason = "album_artist_track_roster"

const fillArtistSeparators = `\s+[-–—]\s+|[,，、;；&＆|×]|\s+(?i:feat\.?|ft\.?|featuring|with|x)\s+`

var fillSplitWithoutSlash = regexp.MustCompile(fillArtistSeparators)
var fillSplit = regexp.MustCompile(fillArtistSeparators + `|[/／]`)
var fillDash = regexp.MustCompile(`\s+[-–—]\s+`)
var fillRolePrefix = regexp.MustCompile(`(?i)^(?:feat|ft|featuring|with|cv|vo|vocal)[.．：:\s]+`)
var fillNote = regexp.MustCompile(`\([^()]*\)|（[^（）]*）|\[[^\[\]]*\]|【[^【】]*】|\{[^{}]*\}|｛[^｛｝]*｝`)

const FillNoiseWords = "FLAC|ALAC|MP3|WAV|APE|WEB-DL|WEB|CD-Rip|Hi-Res|Release|kbps|[0-9]+(?:[.][0-9]+)?(?:kbps|bit|kHz)"

var fillNoiseToken = regexp.MustCompile(`(?i)^(?:` + FillNoiseWords + `)$`)
var fillNoise = regexp.MustCompile(`(?i)(?:^|\s+)(?:` + FillNoiseWords + `)$`)
var fillVersion = regexp.MustCompile(`(?i)deluxe|edition|remaster|single|\b(?:ep|live|instrumental|remix|acoustic|edit|version|mix)\b|豪华版|豪華版|限定|初回|周年|特典`)
var roleMarker = regexp.MustCompile(`(?i)(?:^|[^a-z])(?:cv|vo|vocal|feat|ft|featuring|with)(?:$|[^a-z])`)

func noteText(s string) string {
	_, a := utf8.DecodeRuneInString(s)
	_, b := utf8.DecodeLastRuneInString(s)
	return strings.TrimSpace(s[a : len(s)-b])
}
func noiseNote(s string) bool {
	words := strings.FieldsFunc(noteText(s), func(r rune) bool { return strings.ContainsRune(" ,，/;+、", r) })
	return len(words) > 0 && !slices.ContainsFunc(words, func(w string) bool { return !fillNoiseToken.MatchString(w) })
}
func aliasNote(s string) bool {
	return !noiseNote(s) && !fillVersion.MatchString(s) && !roleMarker.MatchString(s) && noteText(s) != ""
}

const fillPositionPrefix = `[0-9]{1,3}\s*[-._ ]\s*`

var fillPosition = regexp.MustCompile(`(?i)^(?:cd|disc|disk|track)?\s*` + fillPositionPrefix + `(.+)$`)
var fillTrackPosition = regexp.MustCompile(`^` + fillPositionPrefix + `(.+)$`)

var fillReleaseDate = regexp.MustCompile(`\b[0-9]{4}(?:[-/.][0-9]+)*\b`)
var fillDateDigits = regexp.MustCompile(`[0-9]+`)
var fillISRCToken = regexp.MustCompile(`[A-Za-z0-9-]+`)

func FillFieldNames() []string {
	return slices.Concat(fillAlbumFields, fillTrackFields, []string{"group", "alias", "lyricist", "composer", "arranger", "conductor", "performer", "producer"})
}

func fillArtist(field string) bool {
	return field == "artist" || field == "album_artist"
}

func fillTitle(field string) bool {
	return field == "album" || field == "title"
}

// 横线落在括注内时属于括注原文，不能把其中一段单独提为标题。
func fillDashIndexes(s string, notes [][]int) [][]int {
	dashes := fillDash.FindAllStringIndex(s, -1)
	outer := dashes[:0]
	for _, d := range dashes {
		for len(notes) > 0 && notes[0][1] <= d[0] {
			notes = notes[1:]
		}
		if len(notes) > 0 && notes[0][0] <= d[0] && d[1] <= notes[0][1] {
			continue
		}
		outer = append(outer, d)
	}
	return outer
}

func fillDashParts(s string) []string {
	var parts []string
	start := 0
	for _, d := range fillDashIndexes(s, fillNote.FindAllStringIndex(s, -1)) {
		parts = append(parts, s[start:d[0]])
		start = d[1]
	}
	return append(parts, s[start:])
}

// 标题以完整的最外层括注为单位，避免改动版本或署名括注里的文字。
var fillTitleBrackets = map[rune]rune{'（': '）', '(': ')', '[': ']', '【': '】', '{': '}', '｛': '｝'}

func fillTitleNotes(s string) [][]int {
	var stack []rune
	var notes [][]int
	var start int
	for i, r := range s {
		if close, open := fillTitleBrackets[r]; open {
			if len(stack) == 0 {
				start = i
			}
			stack = append(stack, close)
		} else if len(stack) > 0 && stack[len(stack)-1] == r {
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				notes = append(notes, []int{start, i + utf8.RuneLen(r)})
			}
		}
	}
	return notes
}

func removeFillTitleNoise(s string) string {
	var out strings.Builder
	start := 0
	for _, span := range fillTitleNotes(s) {
		if noiseNote(s[span[0]:span[1]]) {
			out.WriteString(s[start:span[0]])
			start = span[1]
		}
	}
	if start == 0 {
		return strings.TrimSpace(s)
	}
	out.WriteString(s[start:])
	return strings.TrimSpace(out.String())
}

func fillTitleArtist(s string, artists []string) bool {
	if s == "" || fillVersion.MatchString(s) {
		return false
	}
	if !slices.Contains(artists, s) && !slices.Contains(artists, removeFillTitleNoise(s)) {
		return false
	}
	return !slices.ContainsFunc(fillTitleNotes(s), func(span []int) bool {
		return roleMarker.MatchString(s[span[0]:span[1]])
	})
}

func fillValues(source, field string, filename bool, artists []string, artistSeparator *regexp.Regexp) []string {
	s := strings.TrimSpace(source)
	switch field {
	case "release_date":
		return fillReleaseDate.FindAllString(s, -1)
	case "isrc":
		return fillISRCToken.FindAllString(s, -1)
	}
	bases := []string{s}
	isArtist := fillArtist(field)
	if filename {
		ext := path.Ext(s)
		switch strings.ToLower(ext) {
		case ".cue", ".mp3", ".m4a", ".flac", ".alac", ".ogg", ".opus", ".wav", ".ape", ".aiff", ".wma", ".aac", ".dsf", ".wv":
			bases = append(bases, strings.TrimSuffix(s, ext))
		}
		for _, base := range slices.Clone(bases) {
			if m := fillPosition.FindStringSubmatch(base); m != nil && field == "title" {
				bases = append(bases, m[1])
				if field == "title" {
					if track := fillTrackPosition.FindStringSubmatch(m[1]); track != nil {
						bases = append(bases, track[1])
					}
				}
			}
		}
	}
	values := slices.Clone(bases)
	for _, base := range bases {
		if isArtist {
			values = append(values, artistSeparator.Split(base, -1)...)
		} else if fillTitle(field) {
			for _, dash := range fillDashIndexes(base, fillTitleNotes(base)) {
				left, right := base[:dash[0]], base[dash[1]:]
				if fillTitleArtist(left, artists) {
					values = append(values, right)
				}
				if fillTitleArtist(right, artists) {
					values = append(values, left)
				}
			}
		} else if field == "group" {
			values = append(values, fillDashParts(base)...)
		}
	}
	for i := range values {
		values[i] = strings.TrimSpace(values[i])
	}
	for _, v := range slices.Clone(values) {
		if isArtist {
			clean := fillNote.ReplaceAllStringFunc(v, func(note string) string {
				if aliasNote(note) {
					return ""
				}
				return note
			})
			values = append(values, strings.TrimSpace(clean), strings.TrimSpace(fillRolePrefix.ReplaceAllString(v, "")))
			continue
		}
		if fillTitle(field) {
			values = append(values, removeFillTitleNoise(v))
			continue
		}
		if field == "group" {
			clean := strings.TrimSpace(fillNote.ReplaceAllString(v, ""))
			values = append(values, clean, strings.TrimSpace(fillNoise.ReplaceAllString(clean, "")))
		}
	}
	return values
}

func (c FillCitation) Valid() bool {
	if strings.TrimSpace(c.Quote) == "" || (c.File == "") == (c.Directory == "") {
		return false
	}
	if c.Directory != "" {
		return c.Segment != nil && c.Tag == "" && c.Encoding == "" && c.CueSegment == nil
	}
	if c.Tag != "" {
		return c.Segment == nil && c.CueSegment == nil
	}
	return c.Encoding == "" && (c.Segment != nil) != (c.CueSegment != nil)
}

func fillSubstringField(field string) bool {
	switch field {
	case "label", "catalog_number", "barcode", "region", "medium", "edition", "album_type", "genre", "year":
		return true
	}
	return false
}

func mergedFillAlbumTypes(scan, value string) []string {
	canonical, ok := metadata.AlbumTypeSynonym(value)
	if !ok {
		return nil
	}
	// 首个主类型优先，副类型由类型表排序并去重。
	types, _ := metadata.NormalizeAlbumTypes(append([]string{canonical}, strings.Split(scan, ";")...))
	return types
}

func fillEquivalent(field, scan, value string) bool {
	switch field {
	case "medium":
		family := metadata.MediaFamily(value)
		return family != "" && family == metadata.MediaFamily(scan)
	case "album_type":
		types := mergedFillAlbumTypes(scan, value)
		stored, _ := metadata.NormalizeAlbumTypes(strings.Split(scan, ";"))
		return len(types) > 0 && slices.Equal(types, stored)
	case "label", "edition", "catalog_number", "region", "barcode":
		return metadata.GenreKey(scan) == metadata.GenreKey(value)
	}
	return false
}

func fillGenreKeys(values ...string) []string {
	genres := metadata.SplitGenres(values...)
	for i, genre := range genres {
		genres[i] = metadata.GenreKey(genre)
	}
	slices.Sort(genres)
	return genres
}

func CheckFillFields(item FillItem, fields []FillField) []FillCheck {
	return checkFillFields(item, fields)
}

func fillFormatError(reason string) bool {
	switch reason {
	case "invalid_source", "invalid_split", "invalid_target_or_field", "unknown_source_file", "unknown_source_directory":
		return true
	}
	return false
}

func checkFillFields(item FillItem, fields []FillField) []FillCheck {
	checks := make([]FillCheck, len(fields))
	type location struct{ owner, locator string }
	type citedText struct {
		location
		text string
	}
	const (
		albumRole = 1 << iota
		artistRole
		bothRoles = albumRole | artistRole
	)
	type fileRef struct {
		release *FillRelease
		file    *FillFile
	}
	lookup := map[string]fileRef{}
	type directoryMember struct{ dir, release string }
	directories := map[directoryMember]fileRef{}
	first := map[string]fileRef{}
	var directoryFile FillFile
	refs := make([]fileRef, len(fields))
	primaryArtists := map[string]metadata.PrimaryArtistCounts{}
	for j := range item.Releases {
		r := &item.Releases[j]
		counts := metadata.PrimaryArtistCounts{}
		for k := range r.Files {
			f := &r.Files[k]
			if raw := f.Real["artist"]; len(raw) > 0 {
				counts.Add(raw[0])
			}
			lookup[f.ID] = fileRef{r, f}
			dir := path.Dir(f.Path)
			ref := fileRef{r, &directoryFile}
			directories[directoryMember{dir, r.ID}] = ref
			if first[dir].release == nil {
				first[dir] = ref
			}
		}
		primaryArtists[r.ID] = counts
	}
	type fieldKey struct{ target, field string }
	count := map[fieldKey]int{}
	quoteRoles := map[citedText]int{}
	valueRoles := map[citedText]int{}
	locations := make([]location, len(fields))
	for i, p := range fields {
		if fillSubstringField(p.Field) && strings.IndexFunc(p.Value, unicode.IsControl) < 0 {
			p.Value = strings.TrimSpace(p.Value)
		}
		c := FillCheck{FillField: p}
		// 保留答复位置供修复轮关联原文，空答复不参与字段核对。
		if p.Field != "" && strings.TrimSpace(p.Value) == "" && strings.TrimSpace(p.Source.Quote) == "" {
			c.Accepted, c.omitted = true, true
			checks[i] = c
			continue
		}
		checks[i] = c
		if fillArtist(p.Field) {
			count[fieldKey{p.Target, p.Field}]++
		}
		if p.Source.DecodeError != "" {
			checks[i].Reason = p.Source.DecodeError
			continue
		}
		if !p.Source.Valid() {
			checks[i].Reason = "invalid_source"
			continue
		}
		ref := lookup[p.Source.File]
		if dir := p.Source.Directory; dir != "" {
			if !slices.Contains(item.Directories, dir) || first[dir].release == nil {
				checks[i].Reason = "unknown_source_directory"
				continue
			}
			ref = directories[directoryMember{dir, p.Target}]
			if p.Field == "group" && p.Target == dir {
				ref = first[dir]
			}
			if ref.release == nil || p.Field == "group" && p.Target != dir {
				checks[i].Reason = "invalid_source"
				continue
			}
		}
		refs[i] = ref
		r, f := ref.release, ref.file
		if f == nil {
			checks[i].Reason = "unknown_source_file"
			continue
		}
		switch {
		case p.Field == "alias" && (p.Target == r.ID || p.Target == f.ID):
		case slices.Contains(fillAlbumFields, p.Field) && p.Target == r.ID:
			checks[i].Scan = r.Scan[p.Field]
		case slices.Contains(fillTrackFields, p.Field) && p.Target == f.ID:
			checks[i].Scan = f.Scan[p.Field]
		case p.Field == "group" && (p.Source.Directory != "" || p.Target == path.Dir(f.Path)):
			checks[i].Scan = r.Scan["album"]
		default:
			checks[i].Reason = "invalid_target_or_field"
			continue
		}
		if !fillArtist(p.Field) {
			count[fieldKey{p.Target, p.Field}]++
		}
		p.Source = f.reanchorCitation(p.Source)
		checks[i].Source = p.Source
		if !fillTitle(p.Field) && p.Field != "alias" {
			checks[i].Reason = verifyFillField(*r, *f, p, nil, primaryArtists[r.ID])
		}
		var role int
		switch p.Field {
		case "album":
			role = albumRole
		case "artist", "album_artist":
			role = artistRole
		default:
			continue
		}
		loc := location{f.ID, "tag/" + p.Source.Tag}
		n, parts := f.citationPath(p.Source)
		if n != nil {
			if p.Source.Tag != "" || *n < 0 || *n >= len(parts) {
				continue
			}
			loc = location{r.ID, "path/" + strings.Join(parts[:*n+1], "/")}
		} else if p.Source.Tag == "" {
			continue
		}
		locations[i] = loc
		if p.Source.Quote != "" {
			quoteRoles[citedText{loc, p.Source.Quote}] |= role
		}
		if p.Value != "" {
			valueRoles[citedText{loc, p.Value}] |= role
		}
	}
	artists := map[fieldKey][]int{}
	protected := map[fieldKey]bool{}
	years := map[string]string{}
	genres := map[string][]int{}
	for i := range checks {
		c := &checks[i]
		if c.omitted {
			continue
		}
		if c.Reason == albumArtistRosterReason {
			c.Accepted = true
			continue
		}
		loc := locations[i]
		if quoteRoles[citedText{loc, c.Source.Quote}] == bothRoles || valueRoles[citedText{loc, c.Value}] == bothRoles {
			c.Reason = "album_artist_reused_fragment"
		}
		if c.Reason == "real_tag_replacement" && fillEquivalent(c.Field, c.Scan, c.Value) {
			c.Reason = ""
		}
		if c.Reason == "" && !fillArtist(c.Field) && c.Field != "genre" && count[fieldKey{c.Target, c.Field}] > 1 {
			c.Reason = "duplicate_field"
		}
		if c.Reason == "stored_single_artist" {
			protected[fieldKey{c.Target, c.Field}] = true
		}
		c.Accepted = c.Reason == ""
		if !c.Accepted {
			continue
		}
		switch c.Field {
		case "year":
			years[c.Target] = c.Value
		case "genre":
			genres[c.Target] = append(genres[c.Target], i)
		}
		if fillArtist(c.Field) {
			k := fieldKey{c.Target, c.Field}
			artists[k] = append(artists[k], i)
		} else {
			c.Different = c.Scan != c.Value && !fillEquivalent(c.Field, c.Scan, c.Value)
		}
	}
	// 一条署名可能分多行提交，比较同一目标字段的完整通过值集合。
	for key, indices := range artists {
		scan := map[string]bool{}
		c := checks[indices[0]]
		ref := refs[indices[0]]
		stored := scannedFillArtists(ref.release, ref.file, c.Field)
		if len(stored) == 0 && c.Scan != "" {
			scan[c.Scan] = true
		}
		for _, v := range stored {
			if v != "" {
				scan[v] = true
			}
		}
		names := map[string]bool{}
		for _, i := range indices {
			names[checks[i].Value] = true
		}
		tagValues := ref.file.Tags[c.Source.Tag]
		wholeTagValue := c.Source.Encoding == "" && len(tagValues) > 1 && c.Value == c.Source.Quote && slices.Contains(tagValues, c.Value)
		if count[key] > 1 || wholeTagValue {
			split, source, ok := findArtistSplit(*ref.file, checks, indices)
			reason := ""
			switch {
			case protected[key], fillArtistSeparator(stored, source) == fillSplitWithoutSlash && slices.ContainsFunc(split.Joins, func(join string) bool { return strings.ContainsAny(join, "/／") }):
				reason = "stored_single_artist"
			case !ok || len(indices) != count[key]:
				reason = "split_mismatch"
			}
			if reason != "" {
				for _, i := range indices {
					checks[i].Reason = reason
					checks[i].Accepted = false
				}
				continue
			}
		}
		different := !maps.Equal(scan, names)
		for _, i := range indices {
			checks[i].Different = different
		}
	}
	for _, indices := range genres {
		values := make([]string, 0, len(indices))
		for _, i := range indices {
			values = append(values, checks[i].Value)
		}
		different := !slices.Equal(fillGenreKeys(checks[indices[0]].Scan), fillGenreKeys(values...))
		for _, i := range indices {
			checks[i].Different = different
		}
	}
	for i := range checks {
		c := &checks[i]
		if !c.Accepted || c.omitted {
			continue
		}
		switch c.Field {
		case "release_date":
			year := c.Value[:4]
			scan, proposed := refs[i].release.Scan["year"], years[c.Target]
			if (scan != "" && year != scan) || (proposed != "" && year != proposed) {
				c.Reason, c.Accepted, c.Different = "year_conflict", false, false
			}
		case "isrc":
			c.Different = strings.ReplaceAll(c.Scan, "-", "") != strings.ReplaceAll(c.Value, "-", "")
		}
		if !fillTitle(c.Field) && c.Field != "alias" {
			continue
		}
		ref := refs[i]
		r, f := ref.release, ref.file
		names := slices.Concat(r.Artists, f.Artists, f.Real["album_artist"], f.Real["artist"], []string{r.Scan["album_artist"], f.Scan["artist"]})
		for _, key := range []fieldKey{{r.ID, "album_artist"}, {f.ID, "artist"}} {
			for _, j := range artists[key] {
				if checks[j].Accepted {
					names = append(names, checks[j].Value)
				}
			}
		}
		c.Reason = verifyFillField(*r, *f, c.FillField, names, nil)
		c.Accepted = c.Reason == ""
		c.Different = c.Accepted && c.Scan != c.Value
	}
	return checks
}

func (f FillFile) citationPath(c FillCitation) (*int, []string) {
	if c.Directory != "" {
		return c.Segment, strings.Split(c.Directory, "/")
	}
	if c.CueSegment != nil {
		if f.Cue == "" {
			return c.CueSegment, nil
		}
		return c.CueSegment, strings.Split(path.Clean(f.Cue), "/")
	}
	return c.Segment, f.segments()
}

func (f FillFile) citationText(cit FillCitation) (raw []string, filename, validSegment bool) {
	index, parts := f.citationPath(cit)
	if index != nil {
		i := *index
		if i < 0 || i >= len(parts) {
			return nil, false, false
		}
		return []string{parts[i]}, cit.Directory == "" && i == len(parts)-1, true
	}
	if cit.Encoding == "" {
		return f.Tags[cit.Tag], false, true
	}
	if v := f.Readings[cit.Encoding][cit.Tag]; v != "" {
		return []string{v}, false, true
	}
	return nil, false, true
}

func (f FillFile) reanchorCitation(cit FillCitation) FillCitation {
	if cit.File == "" {
		return cit
	}
	raw, _, validSegment := f.citationText(cit)
	if !validSegment || slices.ContainsFunc(raw, func(text string) bool { return strings.Contains(text, cit.Quote) }) {
		return cit
	}
	match := FillCitation{File: cit.File, Quote: cit.Quote}
	for _, source := range []struct {
		path string
		cue  bool
	}{{f.Cue, true}, {f.Path, false}} {
		if source.path == "" {
			continue
		}
		for i, part := range strings.Split(path.Clean(source.path), "/") {
			if !strings.Contains(part, cit.Quote) {
				continue
			}
			if match.Segment != nil || match.CueSegment != nil {
				return cit
			}
			if source.cue {
				match.CueSegment = &i
			} else {
				match.Segment = &i
			}
		}
	}
	if match.Segment != nil || match.CueSegment != nil {
		return match
	}
	return cit
}

func (r FillRelease) supportsPathDateYear(year string) bool {
	if scan := r.Scan["year"]; scan != "" {
		return scan == year
	}
	found := false
	for _, f := range r.Files {
		for _, tag := range f.Real["year"] {
			if strings.TrimSpace(tag) != year {
				return false
			}
			found = true
		}
	}
	return found
}

// 六位码必须完整落在引文内，两侧按实际路径段的相邻字符判断。
func fillQuotedDateCode(raw, quote, code string) bool {
	isDigit := func(b byte) bool { return b >= '0' && b <= '9' }
	for _, span := range fillDateDigits.FindAllStringIndex(quote, -1) {
		if quote[span[0]:span[1]] != code {
			continue
		}
		for offset := 0; offset < len(raw); {
			i := strings.Index(raw[offset:], quote)
			if i < 0 {
				break
			}
			start := offset + i
			left, right := start+span[0], start+span[1]
			if (left == 0 || !isDigit(raw[left-1])) && (right == len(raw) || !isDigit(raw[right])) {
				return true
			}
			offset = start + 1
		}
	}
	return false
}

func verifyFillField(r FillRelease, f FillFile, p FillField, artists []string, primaryArtists metadata.PrimaryArtistCounts) string {
	cit := p.Source
	if p.Value == "" || strings.TrimSpace(cit.Quote) == "" {
		return "empty_value_or_quote"
	}
	isPath := cit.Segment != nil || cit.CueSegment != nil
	raw, filename, validSegment := f.citationText(cit)
	if !validSegment {
		return "unknown_path_segment"
	}
	if len(p.Value) > metadata.MaxTextBytes || strings.IndexFunc(p.Value, unicode.IsControl) >= 0 {
		return "invalid_value"
	}
	if p.Field == "year" {
		n, err := strconv.Atoi(p.Value)
		if err != nil || len(p.Value) != 4 || n < 1000 {
			return "invalid_year"
		}
	}
	switch p.Field {
	case "release_date":
		if !metadata.ValidDate(p.Value) {
			return "invalid_date"
		}
	case "isrc":
		ids := metadata.AppendIdentifierValues(nil, metadata.IdentifierISRC, p.Value)
		if len(ids) != 1 || ids[0].Value != strings.ReplaceAll(p.Value, "-", "") {
			return "invalid_isrc"
		}
	case "medium":
		if metadata.MediaFamily(p.Value) == "" {
			return "invalid_value"
		}
	case "barcode":
		if !metadata.ValidBarcode(p.Value) {
			return "invalid_value"
		}
	case "genre":
		if strings.ContainsAny(p.Value, ";；、") {
			return "invalid_genre"
		}
	}
	var dateCode string
	if p.Field == "release_date" && isPath && len(p.Value) == len("YYYY-MM-DD") && r.supportsPathDateYear(p.Value[:4]) {
		dateCode = p.Value[2:4] + p.Value[5:7] + p.Value[8:]
	}
	stored := scannedFillArtists(&r, &f, p.Field)
	containsValue := func(source string, filename bool, separator *regexp.Regexp) bool {
		values := fillValues(source, p.Field, filename, artists, separator)
		if p.Field == "isrc" {
			return slices.ContainsFunc(values, func(value string) bool {
				return strings.ReplaceAll(value, "-", "") == strings.ReplaceAll(p.Value, "-", "")
			})
		}
		return slices.Contains(values, p.Value)
	}
	reason := "unsupported_transformation"
	found, derived, derivedDateCode := false, false, false
	for _, s := range raw {
		if !strings.Contains(s, cit.Quote) {
			continue
		}
		found = true
		if p.Field == "album_artist" && cit.Tag != "" && cit.Encoding == "" && strings.Contains(cit.Quote, p.Value) &&
			primaryArtists.MatchesAlbumArtistRoster(s, len(r.Files)) {
			return albumArtistRosterReason
		}
		// 同时核对整个标签或路径段，防止用任意截短的引文绕过允许的变换。
		if p.Field == "alias" {
			if !isPath && !strings.EqualFold(cit.Tag, "artist") && !strings.EqualFold(cit.Tag, "albumartist") && !strings.EqualFold(cit.Tag, "album_artist") && !slices.Contains(f.Real["artist"], s) && !slices.Contains(f.Real["album_artist"], s) {
				continue
			}
			text := s
			if isPath {
				text = cit.Quote
			}
			for _, span := range fillNote.FindAllStringIndex(text, -1) {
				note := text[span[0]:span[1]]
				if !aliasNote(note) || noteText(note) != p.Value || !strings.Contains(cit.Quote, p.Value) {
					continue
				}
				before := strings.TrimSpace(text[:span[0]])
				if !isPath || slices.ContainsFunc(artists, func(name string) bool {
					prefix, found := strings.CutSuffix(before, name)
					if name == "" || !found {
						return false
					}
					if prefix == "" {
						return true
					}
					last, _ := utf8.DecodeLastRuneInString(prefix)
					return !unicode.IsLetter(last) && !unicode.IsDigit(last)
				}) {
					derived = true
					break
				}
			}
			if derived {
				break
			}
			continue
		}
		if cit.Encoding != "" && cit.Tag != p.Field {
			continue
		}
		if fillSubstringField(p.Field) {
			derived = strings.Contains(metadata.GenreKey(cit.Quote), metadata.GenreKey(p.Value))
			break
		}
		matches := func(separator *regexp.Regexp) bool {
			return containsValue(s, filename, separator) && containsValue(cit.Quote, filename, separator)
		}
		separator := fillArtistSeparator(stored, s)
		if matches(separator) {
			derived = true
			break
		}
		if dateCode != "" && fillQuotedDateCode(s, cit.Quote, dateCode) {
			derived, derivedDateCode = true, true
			break
		}
		if separator == fillSplitWithoutSlash && matches(fillSplit) {
			reason = "stored_single_artist"
		}
	}
	if !found {
		return "quote_not_found"
	}
	if fillSubstringField(p.Field) && !derived {
		return "value_not_in_quote"
	}
	if p.Field == "album_type" {
		if _, ok := metadata.AlbumTypeSynonym(p.Value); !ok {
			return "album_type_unknown"
		}
	}
	if !derived {
		return reason
	}
	tag := p.Field
	switch tag {
	case "medium":
		tag = "media_type"
	case "region":
		tag = "country"
	}
	if p.Field == "alias" {
		return ""
	}
	reals := slices.Clone(f.Real[tag])
	if p.Target == r.ID {
		reals = nil
		for _, t := range r.Files {
			reals = append(reals, t.Real[tag]...)
		}
	}
	if cit.Encoding != "" && cit.Tag == tag {
		reals = append(reals, f.Readings[cit.Encoding][tag])
	}
	if derivedDateCode && !slices.ContainsFunc(reals, func(s string) bool { return strings.TrimSpace(s) != p.Value[:4] }) {
		// 仅到年份精度的真实日期标签可由路径中的合法日期码补全。
		return ""
	}
	if len(reals) > 0 && !slices.ContainsFunc(reals, func(s string) bool {
		if p.Field == "medium" {
			return fillEquivalent(p.Field, s, p.Value)
		}
		if fillSubstringField(p.Field) {
			return strings.Contains(metadata.GenreKey(s), metadata.GenreKey(p.Value))
		}
		return containsValue(s, false, fillArtistSeparator(stored, s))
	}) {
		return "real_tag_replacement"
	}
	return ""
}

// 按答案顺序在一份完整署名中定位，别名不属于相邻两人的连接符。
func fillSplitParts(raw string, names []string) (LocalSplit, bool) {
	raw = strings.TrimSpace(fillNote.ReplaceAllStringFunc(raw, func(s string) string {
		if aliasNote(s) {
			return ""
		}
		return s
	}))
	out := LocalSplit{Parts: names}
	rest := raw
	for i, name := range names {
		before, after, ok := strings.Cut(rest, name)
		if !ok {
			return LocalSplit{}, false
		}
		if i == 0 && strings.TrimSpace(before) != "" {
			return LocalSplit{}, false
		}
		if i > 0 {
			if len(fillSplit.FindStringIndex(before)) == 0 || strings.TrimSpace(fillSplit.ReplaceAllString(before, "")) != "" {
				return LocalSplit{}, false
			}
			out.Joins = append(out.Joins, before)
		}
		rest = after
	}
	return out, strings.TrimSpace(rest) == ""
}

func sameSegment(a, b *int) bool { return a == b || a != nil && b != nil && *a == *b }

func scannedFillArtists(r *FillRelease, f *FillFile, field string) []string {
	switch field {
	case "album_artist":
		return r.Artists
	case "artist":
		return f.Artists
	}
	return nil
}

func fillArtistSeparator(stored []string, source string) *regexp.Regexp {
	if len(stored) == 1 && stored[0] == source && strings.ContainsAny(source, "/／") {
		return fillSplitWithoutSlash
	}
	return fillSplit
}

func fillArtistSplit(f FillFile, checks []FillCheck, indices []int) (LocalSplit, bool) {
	split, _, ok := findArtistSplit(f, checks, indices)
	return split, ok
}

func findArtistSplit(f FillFile, checks []FillCheck, indices []int) (LocalSplit, string, bool) {
	var names, raw []string
	first := checks[indices[0]].Source
	for _, i := range indices {
		c := checks[i]
		// 相同姓名的普通拆分仍可写连接词；群星名单不产生拆分写入。
		if c.Reason == albumArtistRosterReason {
			return LocalSplit{}, "", false
		}
		if c.Source.File != first.File || c.Source.Directory != first.Directory || c.Source.Tag != first.Tag || c.Source.Encoding != first.Encoding || !sameSegment(c.Source.Segment, first.Segment) || !sameSegment(c.Source.CueSegment, first.CueSegment) {
			return LocalSplit{}, "", false
		}
		names = append(names, c.Value)
	}
	if n, parts := f.citationPath(first); n != nil && *n >= 0 && *n < len(parts) {
		raw = []string{parts[*n]}
	} else if first.Encoding != "" {
		raw = []string{f.Readings[first.Encoding][first.Tag]}
	} else {
		raw = f.Tags[first.Tag]
	}
	for _, s := range raw {
		if slices.ContainsFunc(indices, func(i int) bool { return !strings.Contains(s, checks[i].Source.Quote) }) {
			continue
		}
		if split, ok := fillSplitParts(s, names); ok && len(indices) > 1 && len(split.raw()) <= metadata.MaxTextBytes {
			return split, s, true
		}
	}
	if len(raw) > 1 {
		if len(raw) != len(indices) {
			return LocalSplit{}, "", false
		}
		for n, i := range indices {
			if checks[i].Source.Quote != raw[n] {
				return LocalSplit{}, "", false
			}
		}
		split := LocalSplit{Parts: names, Joins: make([]string, len(names)-1)}
		return split, "", len(strings.Join(names, " / ")) <= metadata.MaxTextBytes
	}
	return LocalSplit{}, "", false
}
