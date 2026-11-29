package program

import (
	"regexp"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// 点名版本的曲表比本地长时，保留原核对的硬反证，重新判定标题、署名和本地曲目的归属。
func selectedSubsetMatch(e catalog.CurationEvidence, candidate Candidate, snapshot MatchSnapshot, match MatchResult) (MatchResult, error) {
	r := candidate.Release
	codes := candidate.Conflicts
	if slices.Contains(codes, "suppressed") {
		return MatchResult{}, externalSuppressed()
	}
	if r.Group.ID == "" || !r.Complete || !completeRelease(r, candidate.ExternalID) || len(e.Tracks) == 0 {
		return MatchResult{}, insufficientCorroboration(codes)
	}
	for _, code := range codes {
		switch code {
		case "title_mismatch", "artist_mismatch", "title_artist_mismatch", "track_count", "media_count_mismatch":
		default:
			if !editionDifference(code) {
				return MatchResult{}, insufficientCorroboration(codes)
			}
		}
	}
	if !selectedSubsetTitle(e, *r) || !isVariousArtistsRelease(*r) && !selectedSubsetArtist(e, r.Artists) {
		return MatchResult{}, insufficientCorroboration(codes)
	}
	if reason := selectedSubsetTracks(e, *r, snapshot); reason != "" {
		if !slices.Contains(codes, reason) {
			codes = append(slices.Clone(codes), reason)
		}
		return MatchResult{}, insufficientCorroboration(codes)
	}
	match.Route, match.Conflicts = "", nil
	match.AcceptedDifferences = slices.DeleteFunc(slices.Clone(codes), func(code string) bool { return !editionDifference(code) })
	match.Snapshot.RecordingIDs = snapshot.RecordingIDs
	return groupMatch(match, []sources.Release{*r}, "partial_subset"), nil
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

func selectedSubsetTracks(e catalog.CurationEvidence, r sources.Release, snapshot MatchSnapshot) string {
	variousArtists := isVariousArtistsRelease(r)
	remote := partialAlbumTracks(r)
	options := make([][]int, len(e.Tracks))
	for i, t := range e.Tracks {
		title := looseKey(t.Title)
		positionMismatch := false
		artistMismatch := false
		for j, other := range remote {
			rt := other.track
			if rt.RecordingID == "" {
				continue
			}
			identified, compatible := partialTrackRecording(e, t, rt, snapshot.RecordingIDs[t.ID])
			if !compatible {
				continue
			}
			if !identified {
				_, within := compareLength(t.DurationSeconds, rt.LengthMS)
				if t.TitlePlaceholder || title == "" || !within || !withinHardLength(t.DurationSeconds, *rt.LengthMS) ||
					title != other.title && title != looseKey(rt.RecordingTitle) {
					continue
				}
			}
			if !t.PositionInferred && (t.Disc != other.disc || t.Position != other.position) {
				positionMismatch = true
				continue
			}
			if variousArtists && !partialTrackArtistMatches(t, rt) {
				artistMismatch = true
				continue
			}
			options[i] = append(options[i], j)
		}
		if len(options[i]) == 0 {
			if artistMismatch {
				return "artist_mismatch"
			}
			if positionMismatch {
				return "position_conflict"
			}
			return "track_count"
		}
	}
	if !coversDistinctTracks(options, len(remote)) {
		return "position_conflict"
	}
	return ""
}
