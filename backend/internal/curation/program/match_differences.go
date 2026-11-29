package program

import (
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
	if strict && !slices.Contains(c.conflicts, "title_artist_mismatch") && !slices.Contains(c.conflicts, "tag_text_mismatch") {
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
	bothNamesDiffer := !c.titleMatch && !c.artistMatch
	titleCross := !e.TitlePlaceholder && crossScript(e.Title, r.Title)
	artistCross := !e.ArtistPlaceholder && crossScript(localArtist, artist)
	titleSpelling := !e.TitlePlaceholder && relaxedName(e.Title, r.Title)
	artistSpelling := !e.ArtistPlaceholder && relaxedName(localArtist, artist)
	corroborated := c.exactEdition || c.isrcAgree > 0 || c.acoustidAgree > 0 ||
		r.Group.ID != "" && slices.Contains(tags(e.Tracks, "mb_release_group"), r.Group.ID) ||
		c.tagText.Matches*5 >= 4*n && (e.Authenticity["title"] == metadata.Real && c.titleMatch ||
			e.SelectedArtistAuth() == metadata.Real && sameArtist(localArtist, artist))
	textOK := titleSpelling || artistSpelling || !e.ArtistPlaceholder && matchesSearchArtist(localArtist, artist) || c.tagText.Matches*2 > n ||
		(titleCross || artistCross) && n > 4 && c.comparable == n
	if !c.countEqual || !textOK || strict && (c.comparable != n || c.within != n || bothNamesDiffer) {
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
			if bothNamesDiffer || !(titleSpelling || titleCross) {
				return
			}
		case "artist_mismatch":
			if bothNamesDiffer || !(artistSpelling || artistCross) {
				return
			}
		case "title_artist_mismatch":
			if !(titleCross || titleSpelling) || !(artistCross || artistSpelling) {
				return
			}
		case "tag_text_mismatch":
			if !titleCross && !artistCross && !corroborated {
				return
			}
		default:
			return
		}
	}
	c.accepted, c.conflicts = append(c.accepted, c.conflicts...), nil
}

func partialNames(e catalog.CurationEvidence, r sources.Release) bool {
	return !e.TitlePlaceholder && !e.ArtistPlaceholder && relaxedName(e.Title, r.Title) && (sameArtist(albumArtist(e), credits(r.Artists)) || relaxedName(albumArtist(e), credits(r.Artists)))
}

// 比对中保留西文词间空格，避免合并键误把两个名字当成相同。
func partialTitleKey(s string) string { return textnorm.Loose(textnorm.MatchText(relaxedTitle(s))) }
