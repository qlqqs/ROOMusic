package program

import (
	"regexp"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type selectedGroupDifferences []string

func (d *selectedGroupDifferences) accept(code string, recording bool) bool {
	if !selectedGroupDifference(code, recording) {
		return false
	}
	if !slices.Contains(*d, code) {
		*d = append(*d, code)
	}
	return true
}

// 文件中其他版本的发行标签还须在点名入口查询发行组。
func selectedGroupDifference(code string, recording bool) bool {
	switch code {
	case "existing_link", "artist_tag_mismatch":
		return recording
	case "recording_tag_mismatch", "track_tag_mismatch", "isrc_mismatch", "isrc_recording_mismatch", "acoustid_mismatch",
		"release_tag_mismatch", "mixed_release_tags", "disc_tag_mismatch", "pseudo_release", "track_count",
		"video_media_absent", "flattened_discs", "media_count_mismatch", "inferred_positions":
		return true
	default:
		return editionDifference(code)
	}
}

func selectedSubsetMatch(e catalog.CurationEvidence, candidate Candidate, snapshot MatchSnapshot, match MatchResult) (MatchResult, error) {
	r := candidate.Release
	if group, ok := majorityISRCGroup(e, match, snapshot); ok {
		return group, nil
	}
	differences := selectedGroupDifferences(slices.Clone(match.AcceptedDifferences))
	rule, _, issue := comparePartialAlbum(e, *r, snapshot, &differences)
	if rule == "" {
		return MatchResult{}, selectedMismatch(e, candidate, candidate.Conflicts, snapshot, issue)
	}
	if match.Level != "release_group" || match.Rule != rule {
		match = groupMatch(match, []sources.Release{*r}, rule)
	}
	match.Route, match.Conflicts = "", nil
	match.Release, match.Pairs, match.Verification = nil, nil, nil
	match.AcceptedDifferences = differences
	match.Snapshot.RecordingIDs = snapshot.RecordingIDs
	return match, nil
}

func selectedSubsetTitle(e catalog.CurationEvidence, r sources.Release) bool {
	return !e.TitlePlaceholder && relatedEditionTitle(e.Title, e.ScanVersionTerms, r.Group.Title, r.Title)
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
