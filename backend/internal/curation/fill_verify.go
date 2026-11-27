// 填空出处以物理来源的文字为准；搜索线索不进入核对器。
package curation

import (
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type FillCitation struct {
	File    string `json:"file_id"`
	Tag     string `json:"tag,omitempty"`
	Segment *int   `json:"segment,omitempty"`
	Quote   string `json:"quote"`
}
type FillField struct {
	Target string       `json:"target"`
	Field  string       `json:"field"`
	Value  string       `json:"value"`
	Source FillCitation `json:"source"`
}
type FillCheck struct {
	FillField
	Accepted  bool   `json:"accepted"`
	Reason    string `json:"reason,omitempty"`
	Scan      string `json:"scan_value"`
	Different bool   `json:"different"`
}
type FillHint struct {
	Release string `json:"release_id"`
	Origin  string `json:"origin"`
	Title   string `json:"title,omitempty"`
	Artist  string `json:"artist,omitempty"`
	MBID    string `json:"mbid,omitempty"`
	Entity  string `json:"entity,omitempty"`
}

var fillAlbumFields = []string{"album", "album_artist", "year", "album_type", "region", "medium", "edition", "catalog_number", "barcode"}
var fillTrackFields = []string{"disc_number", "track_number", "title", "artist", "lyricist", "composer", "arranger", "conductor", "performer", "producer"}
var fillSplit = regexp.MustCompile(`\s+[-–—]\s+|[,，、;/；&＆|×]|\s+(?i:feat\.?|ft\.?|featuring|with|x)\s+`)
var fillDash = regexp.MustCompile(`\s+[-–—]\s+`)
var fillDigits = regexp.MustCompile(`[0-9]+`)
var fillRolePrefix = regexp.MustCompile(`(?i)^(?:feat|ft|featuring|with|cv|vo|vocal)[.．：:\s]+`)
var fillNote = regexp.MustCompile(`\([^()]*\)|（[^（）]*）|\[[^\[\]]*\]|【[^【】]*】`)
var fillNoise = regexp.MustCompile(`(?i)(?:\s+|^)(?:flac|alac|mp3|wav|ape|web-dl|cd-rip|[0-9]+kbps)$`)

const fillPositionPrefix = `[0-9]{1,3}\s*[-._ ]\s*`

var fillPosition = regexp.MustCompile(`(?i)^(?:cd|disc|disk|track)?\s*` + fillPositionPrefix + `(.+)$`)
var fillTrackPosition = regexp.MustCompile(`^` + fillPositionPrefix + `(.+)$`)
var fillDate = regexp.MustCompile(`^([0-9]{4})(?:[-/.][0-9]{1,2}){1,2}$`)

func FillFieldNames() []string {
	return slices.Concat(fillAlbumFields, fillTrackFields, []string{"group"})
}

func fillArtist(field string) bool {
	return field == "artist" || field == "album_artist" || slices.Contains(fillTrackFields[4:], field)
}

// 横线落在括注内时属于括注原文，不能把其中一段单独提为标题。
func fillDashParts(s string) []string {
	notes := fillNote.FindAllStringIndex(s, -1)
	var parts []string
	start := 0
	for _, d := range fillDash.FindAllStringIndex(s, -1) {
		for len(notes) > 0 && notes[0][1] <= d[0] {
			notes = notes[1:]
		}
		if len(notes) > 0 && notes[0][0] <= d[0] && d[1] <= notes[0][1] {
			continue
		}
		parts = append(parts, s[start:d[0]])
		start = d[1]
	}
	return append(parts, s[start:])
}

func fillValues(source, field string, filename bool) []string {
	s := strings.TrimSpace(source)
	bases := []string{s}
	isArtist := fillArtist(field)
	switch field {
	case "album", "title", "group":
	default:
		for _, note := range fillNote.FindAllString(s, -1) {
			_, left := utf8.DecodeRuneInString(note)
			_, right := utf8.DecodeLastRuneInString(note)
			bases = append(bases, strings.TrimSpace(note[left:len(note)-right]))
		}
	}
	if filename {
		ext := path.Ext(s)
		switch strings.ToLower(ext) {
		case ".mp3", ".m4a", ".flac", ".alac", ".ogg", ".opus", ".wav", ".ape", ".aiff", ".wma", ".aac", ".dsf", ".wv":
			bases = append(bases, strings.TrimSuffix(s, ext))
		}
		for _, base := range slices.Clone(bases) {
			if m := fillPosition.FindStringSubmatch(base); m != nil {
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
			values = append(values, fillSplit.Split(base, -1)...)
		} else {
			values = append(values, fillDashParts(base)...)
		}
	}
	for i := range values {
		values[i] = strings.TrimSpace(values[i])
	}
	for _, v := range slices.Clone(values) {
		if isArtist {
			values = append(values, strings.TrimSpace(fillRolePrefix.ReplaceAllString(v, "")))
			continue
		}
		clean := strings.TrimSpace(fillNote.ReplaceAllString(v, ""))
		values = append(values, clean, strings.TrimSpace(fillNoise.ReplaceAllString(clean, "")))
		if field == "year" {
			if m := fillDate.FindStringSubmatch(clean); m != nil {
				values = append(values, m[1])
			}
		}
	}
	return values
}

func fillNumberField(field string) bool { return field == "track_number" || field == "disc_number" }

func sameFillNumber(a, b string) bool {
	x, err := strconv.Atoi(a)
	if err != nil || x <= 0 {
		return false
	}
	y, err := strconv.Atoi(b)
	return err == nil && x == y
}

// 在完整路径段中定位数字串，并确认一次完整的引文出现覆盖它的全部数字。
func fillNumberQuoted(segment, quote, value string) bool {
	for _, span := range fillDigits.FindAllStringIndex(segment, -1) {
		if span[1]-span[0] > 3 || span[1]-span[0] > len(quote) || !sameFillNumber(segment[span[0]:span[1]], value) {
			continue
		}
		first := max(0, span[1]-len(quote))
		last := min(len(segment), span[0]+len(quote))
		if strings.Contains(segment[first:last], quote) {
			return true
		}
	}
	return false
}

func CheckFillFields(item FillItem, fields []FillField) []FillCheck {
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
	for j := range item.Releases {
		r := &item.Releases[j]
		for k := range r.Files {
			f := &r.Files[k]
			lookup[f.ID] = fileRef{r, f}
		}
	}
	type fieldKey struct{ target, field string }
	count := map[fieldKey]int{}
	quoteRoles := map[citedText]int{}
	valueRoles := map[citedText]int{}
	locations := make([]location, len(fields))
	for i, p := range fields {
		c := FillCheck{FillField: p}
		checks[i] = c
		ref := lookup[p.Source.File]
		r, f := ref.release, ref.file
		if f == nil {
			checks[i].Reason = "unknown_source_file"
			continue
		}
		switch {
		case slices.Contains(fillAlbumFields, p.Field) && p.Target == r.ID:
			checks[i].Scan = r.Scan[p.Field]
		case slices.Contains(fillTrackFields, p.Field) && p.Target == f.ID:
			checks[i].Scan = f.Scan[p.Field]
		case p.Field == "group" && p.Target == path.Dir(f.Path):
			checks[i].Scan = r.Scan["album"]
		default:
			checks[i].Reason = "invalid_target_or_field"
			continue
		}
		count[fieldKey{p.Target, p.Field}]++
		checks[i].Reason = verifyFillField(*r, *f, p)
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
		if n := p.Source.Segment; n != nil {
			parts := f.segments()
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
	for i := range checks {
		c := &checks[i]
		loc := locations[i]
		if quoteRoles[citedText{loc, c.Source.Quote}] == bothRoles || valueRoles[citedText{loc, c.Value}] == bothRoles {
			c.Reason = "album_artist_reused_fragment"
		}
		if c.Reason == "" && !fillArtist(c.Field) && count[fieldKey{c.Target, c.Field}] > 1 {
			c.Reason = "duplicate_field"
		}
		c.Accepted = c.Reason == ""
		if !c.Accepted {
			continue
		}
		if fillArtist(c.Field) {
			k := fieldKey{c.Target, c.Field}
			artists[k] = append(artists[k], i)
		} else if fillNumberField(c.Field) {
			c.Different = !sameFillNumber(c.Scan, c.Value)
		} else {
			c.Different = c.Scan != c.Value
		}
	}
	// 一条署名可能分多行提交，比较同一目标字段的完整通过值集合。
	for _, indices := range artists {
		scan := map[string]bool{}
		for _, v := range fillSplit.Split(checks[indices[0]].Scan, -1) {
			if name := strings.TrimSpace(v); name != "" {
				scan[name] = true
			}
		}
		names := map[string]bool{}
		for _, i := range indices {
			names[checks[i].Value] = true
		}
		different := !maps.Equal(scan, names)
		for _, i := range indices {
			checks[i].Different = different
		}
	}
	return checks
}

func verifyFillField(r FillRelease, f FillFile, p FillField) string {
	cit := p.Source
	if p.Value == "" || strings.TrimSpace(cit.Quote) == "" {
		return "empty_value_or_quote"
	}
	isPath := cit.Segment != nil
	if isPath == (cit.Tag != "") {
		return "invalid_source_selector"
	}
	var raw []string
	filename := false
	if isPath {
		parts := f.segments()
		i := *cit.Segment
		if i < 0 || i >= len(parts) {
			return "unknown_path_segment"
		}
		raw = []string{parts[i]}
		filename = i == len(parts)-1
	} else {
		raw = f.Tags[cit.Tag]
	}
	if fillNumberField(p.Field) {
		if !isPath {
			return "position_requires_path"
		}
		n, err := strconv.Atoi(p.Value)
		if err != nil || n < 1 || strings.Trim(p.Value, "0123456789") != "" {
			return "invalid_position"
		}
	}
	if p.Field == "year" {
		n, err := strconv.Atoi(p.Value)
		if err != nil || len(p.Value) != 4 || n < 1000 {
			return "invalid_year"
		}
	}
	found, derived := false, false
	for _, s := range raw {
		if !strings.Contains(s, cit.Quote) {
			continue
		}
		found = true
		// 同时核对整个标签或路径段，防止用任意截短的引文绕过允许的变换。
		if fillNumberField(p.Field) {
			if fillNumberQuoted(s, cit.Quote, p.Value) {
				derived = true
				break
			}
			continue
		}
		if slices.Contains(fillValues(s, p.Field, filename), p.Value) && slices.Contains(fillValues(cit.Quote, p.Field, filename), p.Value) {
			derived = true
			break
		}
	}
	if !found {
		return "quote_not_found"
	}
	switch p.Field {
	case "region", "medium", "edition", "catalog_number", "barcode", "album_type":
		derived = derived && strings.Contains(cit.Quote, p.Value)
	}
	if !derived {
		return "unsupported_transformation"
	}
	tag := p.Field
	if tag == "medium" {
		tag = "media_type"
	}
	reals := f.Real[tag]
	if p.Target == r.ID {
		reals = nil
		for _, t := range r.Files {
			reals = append(reals, t.Real[tag]...)
		}
	}
	if len(reals) > 0 && !slices.ContainsFunc(reals, func(s string) bool {
		if fillNumberField(p.Field) {
			return sameFillNumber(s, p.Value)
		}
		return slices.Contains(fillValues(s, p.Field, false), p.Value)
	}) {
		return "real_tag_replacement"
	}
	return ""
}
