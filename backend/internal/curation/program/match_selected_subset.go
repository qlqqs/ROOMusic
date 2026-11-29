package program

import (
	"regexp"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// 点名子集和加曲版都仅建立本地发行的组级对应。
func selectedSubsetMatch(e catalog.CurationEvidence, candidate Candidate, snapshot MatchSnapshot, match MatchResult) (MatchResult, error) {
	r := candidate.Release
	rule, _, issue := comparePartialAlbum(e, *r, snapshot, true)
	if rule == "" {
		return MatchResult{}, selectedMismatch(e, candidate, candidate.Conflicts, snapshot, issue)
	}
	match.Route, match.Conflicts = "", nil
	match.AcceptedDifferences = slices.DeleteFunc(slices.Clone(candidate.Conflicts), func(code string) bool { return !editionDifference(code) })
	match.Snapshot.RecordingIDs = snapshot.RecordingIDs
	return groupMatch(match, []sources.Release{*r}, rule), nil
}

func selectedSubsetTitle(e catalog.CurationEvidence, r sources.Release) bool {
	titleKey := func(s string) string {
		for {
			s = relaxedTitle(s, e.ScanVersionTerms...)
			suffix := scanTermSuffix.FindStringIndex(s)
			if suffix == nil || suffix[0] == 0 {
				return looseKey(s)
			}
			s = strings.TrimSpace(s[:suffix[0]])
		}
	}
	local := titleKey(e.Title)
	return !e.TitlePlaceholder && local != "" && slices.ContainsFunc([]string{r.Group.Title, r.Title}, func(s string) bool {
		remote := titleKey(s)
		return remote != "" && (strings.Contains(local, remote) || strings.Contains(remote, local))
	})
}

var versusCredit = regexp.MustCompile(`(?i)\s+vs\.?\s+`)

func selectedSubsetArtist(e catalog.CurationEvidence, artists []sources.Credit) bool {
	if e.ArtistMBID != "" && slices.ContainsFunc(artists, func(a sources.Credit) bool { return a.ArtistID == e.ArtistMBID }) {
		return true
	}
	if e.ArtistPlaceholder {
		return false
	}
	if matchesSearchArtist(albumArtist(e), credits(artists)) {
		return true
	}
	keys := func(name string) []string {
		var parts []string
		for _, part := range versusCredit.Split(name, -1) {
			parts = append(parts, artistNameKeys(part)...)
		}
		return parts
	}
	local := keys(albumArtist(e))
	return slices.ContainsFunc(artists, func(a sources.Credit) bool {
		return slices.ContainsFunc(keys(a.Name), func(name string) bool { return slices.Contains(local, name) })
	})
}
