package program

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func strictAlbum(e catalog.CurationEvidence, r sources.Release) bool {
	return len(e.Tracks) <= 4 || e.Classical || strings.EqualFold(r.Group.PrimaryType, "Single")
}

// 先统计主要文字；汉字和假名共享日文计数。平票或没有文字时不认作译名。
func mainScript(s string) string {
	counts := map[string]int{}
	for _, r := range s {
		if !unicode.IsLetter(r) {
			continue
		}
		for name, table := range unicode.Scripts {
			if unicode.Is(table, r) && name != "Common" && name != "Inherited" {
				counts[name]++
				break
			}
		}
	}
	if kana := counts["Hiragana"] + counts["Katakana"]; kana > 0 {
		counts["Japanese"] = counts["Han"] + kana
		delete(counts, "Han")
		delete(counts, "Hiragana")
		delete(counts, "Katakana")
	}
	best, n := "", 0
	for script, count := range counts {
		if count > n {
			best, n = script, count
		} else if count == n {
			best = ""
		}
	}
	return best
}
func crossScript(a, b string) bool {
	x, y := mainScript(a), mainScript(b)
	return x != "" && y != "" && x != y
}

func equivalentName(a, b string) bool {
	if sameText(a, b) {
		return true
	}
	key := textnorm.SearchLoose(textnorm.MatchText(a))
	return key != "" && key == textnorm.SearchLoose(textnorm.MatchText(b))
}

func relaxedName(a, b string) bool {
	return equivalentName(relaxedTitle(a), relaxedTitle(b))
}

func (c comparison) trackIdentityProven(e catalog.CurationEvidence, r sources.Release) bool {
	expected := min(len(e.Tracks), recordingSampleSize)
	if (c.sampledRecordingMethod != "acoustid" && c.sampledRecordingMethod != "isrc") || !c.countEqual || expected == 0 ||
		c.recordingLookupCount != expected || c.sampledRecordingAgree != c.recordingLookupCount {
		return false
	}
	if !e.Compilation && slices.ContainsFunc(r.Group.SecondaryTypes, func(kind string) bool { return strings.EqualFold(kind, "Compilation") }) {
		return false
	}
	return !slices.Contains(c.conflicts, "acoustid_mismatch") && !slices.Contains(c.conflicts, "isrc_mismatch") && !slices.Contains(c.conflicts, "isrc_recording_mismatch")
}

func relatedEditionTitle(local string, scanTerms []string, titles ...string) bool {
	titleKey := func(s string) string {
		for {
			s = relaxedTitle(s, scanTerms...)
			suffix := scanTermSuffix.FindStringIndex(s)
			if suffix == nil || suffix[0] == 0 {
				return looseKey(s)
			}
			s = strings.TrimSpace(s[:suffix[0]])
		}
	}
	local = titleKey(local)
	return local != "" && slices.ContainsFunc(titles, func(s string) bool {
		remote := titleKey(s)
		return remote != "" && (strings.Contains(local, remote) || strings.Contains(remote, local))
	})
}

var volumeNumber = regexp.MustCompile(`(?i)\bvol\.?\s+([0-9]+)\b`)
var recordingTitleSeparator = regexp.MustCompile(`[:：]| \p{Pd} `)

// 逐首录音已证实后，才比较作曲家前缀、卷号写法和并列标题中的译名。
func relatedRecordingTitle(local, remote string, artists []sources.Credit, scanTerms []string, groupTitle string) bool {
	if relatedEditionTitle(local, scanTerms, remote, groupTitle) {
		return true
	}
	prepare := func(title string) string {
		title = relaxedTitle(title, scanTerms...)
		return volumeNumber.ReplaceAllString(title, "Volume ${1}")
	}
	local, remote = prepare(local), prepare(remote)
	// 保留词间空格，使作品列表中的冒号、引号及连接符可以按分词比较。
	key := func(title string) string { return textnorm.SearchLoose(textnorm.SearchText(title)) }
	if k := key(local); k != "" && k == key(remote) {
		return true
	}
	stripCredit := func(title string) string {
		title = recordingTitleSeparator.ReplaceAllString(title, ":")
		prefix, rest, ok := strings.Cut(title, ":")
		if ok && slices.ContainsFunc(artists, func(a sources.Credit) bool {
			words := strings.Fields(a.Name)
			return relaxedName(prefix, a.Name) || len(words) > 1 && relaxedName(prefix, words[len(words)-1])
		}) {
			return strings.TrimSpace(rest)
		}
		return title
	}
	if relaxedName(stripCredit(local), stripCredit(remote)) {
		return true
	}
	left, right := strings.Split(local, " / "), strings.Split(remote, " / ")
	if len(left) < 2 || len(left) != len(right) {
		return false
	}
	for i, part := range left {
		if !relaxedName(part, right[i]) && !crossScript(part, right[i]) {
			return false
		}
	}
	return true
}

func relatedRecordingArtist(local string, artists []sources.Credit) bool {
	if i := slices.IndexFunc(artists, func(a sources.Credit) bool { return strings.ContainsAny(a.JoinPhrase, ";；") }); i >= 0 {
		artists = artists[i+1:]
	}
	parts := artistJoin.Split(creditCommas.Replace(textnorm.MatchText(local)), -1)
	return slices.ContainsFunc(artists, func(a sources.Credit) bool {
		return relaxedName(local, a.Name) || slices.ContainsFunc(parts, func(part string) bool { return relaxedName(part, a.Name) })
	})
}

// 每条线索须在候选中有命中才参与取交集。分别命中不同版本时仍只认组。
func versionCandidates(e catalog.CurationEvidence, rows []sources.Release) []int {
	hits := make([]int, len(rows))
	required := 0
	count := func(minimum int, matches func(sources.Release) bool) {
		found := false
		for i, r := range rows {
			if hits[i] >= minimum && matches(r) {
				hits[i]++
				found = true
			}
		}
		if found {
			required++
		}
	}
	clues := e.LocalVersionClues()
	containsTerm := func(r sources.Release, term string) bool {
		key := textnorm.MatchText(term)
		return key != "" && strings.Contains(textnorm.MatchText(r.Title+" "+r.Disambiguation), key)
	}
	editionMatches := func(r sources.Release) bool { return containsTerm(r, clues.Edition) }
	mediaMatches := func(r sources.Release) bool { return releaseHasMedia(e, r) }
	preferEdition := e.Corrected["edition"] || e.ModelVersionClues.Edition != ""
	if preferEdition && clues.Edition != "" {
		count(0, editionMatches)
	}
	if clues.Region != "" {
		count(0, func(r sources.Release) bool { return sameText(r.Country, clues.Region) })
	}
	if e.ModelVersionClues.Medium != "" {
		count(0, mediaMatches)
	}
	// 扫描括注混合版本词和地区，先在人工或模型字段命中的候选中核对。
	preferred := required
	for _, term := range e.ScanVersionTerms {
		count(preferred, func(r sources.Release) bool { return containsTerm(r, term) || sameText(r.Country, term) })
	}
	if !preferEdition && clues.Edition != "" {
		count(0, editionMatches)
	}
	if e.ModelVersionClues.Medium == "" && clues.Medium != "" {
		count(0, mediaMatches)
	}
	var matches []int
	for i, n := range hits {
		if required > 0 && n == required {
			matches = append(matches, i)
		}
	}
	return matches
}

// 发行已经确定（文件里唯一的发行编号就是它，或它就是现有对应）时，文件里的其他编号可能是 MusicBrainz 合并或换号前的旧编号。
func releaseSettled(e catalog.CurationEvidence, r sources.Release) bool {
	ids := tags(e.Tracks, "mb_release")
	return len(ids) == 1 && ids[0] == r.ID || e.ExternalID != "" && e.ExternalID == r.ID
}

func tagIDDifference(code string) bool {
	switch code {
	case "group_tag_mismatch", "artist_tag_mismatch", "disc_tag_mismatch", "recording_tag_mismatch", "track_tag_mismatch":
		return true
	}
	return false
}

func editionDifference(s string) bool {
	return s == "catalog_mismatch" || s == "barcode_mismatch" || s == "media_format_mismatch"
}
func (c comparison) groupOnly() bool {
	return slices.ContainsFunc(c.accepted, editionDifference) && !(c.regional && !slices.ContainsFunc(c.accepted, func(code string) bool {
		return code != "barcode_mismatch" && code != "video_media_absent" && code != "isrc_mismatch"
	}))
}

// 所有软差异共用结构、时长、文字下限；方法自己的通过条件仍由 passes 核对。
func (c *comparison) classify(e catalog.CurationEvidence, r sources.Release, method string) {
	c.classifyDifferences(e, r, method)
	if len(c.conflicts) == 0 && c.videoDropped {
		c.accepted = append(c.accepted, "video_media_absent")
	}
}

func (c *comparison) classifyDifferences(e catalog.CurationEvidence, r sources.Release, method string) {
	c.classified = true
	strict := strictAlbum(e, r)
	localArtist, artist := albumArtist(e), credits(r.Artists)
	if !strict && !c.titleMatch && !c.artistMatch && !e.TitlePlaceholder && !e.ArtistPlaceholder && e.Title != "" && localArtist != "" && r.Title != "" && artist != "" && (method == "search" || method == "model" || method == "disc_id") {
		c.conflict("title_artist_mismatch")
	}
	if strict && method != "file_id" && !slices.Contains(c.conflicts, "title_artist_mismatch") && !slices.Contains(c.conflicts, "tag_text_mismatch") {
		if !c.titleMatch && (method == "search" || method == "model" || !e.TitlePlaceholder && e.Title != "" && r.Title != "") {
			c.conflict("title_mismatch")
		}
		if !c.artistMatch && (method == "search" || method == "model" || !e.ArtistPlaceholder && localArtist != "" && artist != "") {
			c.conflict("artist_mismatch")
		}
	}
	n := len(e.Tracks)
	if len(c.pairs) > 0 && c.comparable*2 < n {
		c.conflict("duration_missing")
	}
	if len(c.conflicts) == 0 {
		return
	}
	settled := releaseSettled(e, r)
	if settled && !c.countEqual {
		// 标签子集只放宽编号差异，其他差异照旧是冲突。
		if !slices.ContainsFunc(c.conflicts, func(code string) bool { return !tagIDDifference(code) }) {
			c.accepted, c.conflicts = append(c.accepted, c.conflicts...), nil
		}
		return
	}
	bothNamesDiffer := !c.titleMatch && !c.artistMatch
	titleCross := !e.TitlePlaceholder && crossScript(e.Title, r.Title)
	artistCross := !e.ArtistPlaceholder && crossScript(localArtist, artist)
	titleSpelling := !e.TitlePlaceholder && relaxedName(e.Title, r.Title)
	artistSpelling := !e.ArtistPlaceholder && relaxedName(localArtist, artist)
	provenNames := c.trackIdentityProven(e, r) && !e.TitlePlaceholder && !e.ArtistPlaceholder &&
		relatedRecordingTitle(e.Title, r.Title, r.Artists, e.ScanVersionTerms, r.Group.Title) && relatedRecordingArtist(localArtist, r.Artists)
	corroborated := c.exactEdition || c.isrcAgree > 0 || c.acoustidAgree > 0 ||
		r.Group.ID != "" && slices.Contains(tags(e.Tracks, "mb_release_group"), r.Group.ID) ||
		c.tagText.Matches*5 >= 4*n && (e.Authenticity["title"] == metadata.Real && c.titleMatch ||
			e.SelectedArtistAuth() == metadata.Real && sameArtist(localArtist, artist))
	textOK := provenNames || titleSpelling || artistSpelling || !e.ArtistPlaceholder && matchesSearchArtist(localArtist, artist) || c.tagText.Matches*2 > n ||
		(titleCross || artistCross) && n > 4 && c.comparable == n
	if !c.countEqual || !textOK || strict && (c.comparable != n || c.within != n || bothNamesDiffer && !provenNames) {
		return
	}
	for _, code := range c.conflicts {
		switch code {
		case "barcode_mismatch", "catalog_mismatch", "media_format_mismatch", "flattened_discs", "duration_soft", "duration_outlier":
		case "duration_missing":
			if strict || !corroborated {
				return
			}
		case "title_mismatch":
			if !provenNames && (bothNamesDiffer || !(titleSpelling || titleCross)) {
				return
			}
		case "artist_mismatch":
			if !provenNames && (bothNamesDiffer || !(artistSpelling || artistCross)) {
				return
			}
		case "title_artist_mismatch":
			if !provenNames && (!(titleCross || titleSpelling) || !(artistCross || artistSpelling)) {
				return
			}
		case "tag_text_mismatch":
			if !titleCross && !artistCross && !corroborated {
				return
			}
		default:
			if !settled || !tagIDDifference(code) {
				return
			}
		}
	}
	c.accepted, c.conflicts = append(c.accepted, c.conflicts...), nil
}

func partialNames(e catalog.CurationEvidence, r sources.Release) bool {
	return !e.TitlePlaceholder && !e.ArtistPlaceholder && relaxedName(e.Title, r.Title) && (sameArtist(albumArtist(e), credits(r.Artists)) || relaxedName(albumArtist(e), credits(r.Artists)))
}

// 比对中保留西文词间空格，避免合并键误把两个名字当成相同。
func partialTitleKey(s string) string { return textnorm.Loose(textnorm.MatchText(relaxedTitle(s))) }
