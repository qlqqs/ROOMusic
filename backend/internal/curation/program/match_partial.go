package program

import (
	"cmp"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type partialTrack struct {
	trackPosition
	track sources.Track
	title string
}

func partialAlbumTracks(r sources.Release) []partialTrack {
	var tracks []partialTrack
	for _, m := range r.Media {
		for _, t := range m.Tracks {
			tracks = append(tracks, partialTrack{trackPosition{m.Position, t.Position}, t, looseKey(cmp.Or(t.Title, t.RecordingTitle))})
		}
	}
	return tracks
}

func isVariousArtistsRelease(r sources.Release) bool {
	return slices.ContainsFunc(r.Artists, func(a sources.Credit) bool { return a.ArtistID == variousArtistsID })
}

func partialTrackArtistMatches(t catalog.CurationTrack, rt sources.Track) bool {
	credit := matchingTrackCredit(t)
	return !t.ArtistPlaceholder && matchesSearchArtist(credit.artist, credits(credit.external(rt.Artists)))
}

// 群星子集在曲目配对时核对艺人，摘要只能按标题筛选。
func partialAlbumNames(e catalog.CurationEvidence, r sources.Release, remoteCount int) (same, relaxed bool) {
	if remoteCount > len(e.Tracks) && isVariousArtistsRelease(r) {
		return !e.TitlePlaceholder && equivalentName(e.Title, r.Title),
			!e.Classical && !e.TitlePlaceholder && relaxedName(e.Title, r.Title)
	}
	return sameAlbumNames(e, r), !e.Classical && partialNames(e, r)
}

// 部分结构只支持后台的组级对应。参与配对的曲目须有曲名、时长且没有标识反证。
func partialAlbumRule(e catalog.CurationEvidence, r sources.Release, snapshot MatchSnapshot) (string, int) {
	media, _ := orderedMatchMedia(r, len(e.DiscPositions()))
	if !r.Complete || !completeMedia(media) || r.Group.ID == "" {
		return "", 0
	}
	return partialStructureRule(e, r, snapshot, false)
}

func partialStructureRule(e catalog.CurationEvidence, r sources.Release, snapshot MatchSnapshot, incompletePlugin bool) (string, int) {
	discs := e.DiscPositions()
	media, dropped := orderedMatchMedia(r, len(discs))
	var c comparison
	c.compareRelease(e, "model", r)
	if slices.ContainsFunc(c.conflicts, func(code string) bool { return !editionDifference(code) }) {
		return "", 0
	}
	if dropped {
		r.Media = media
		for i := range r.Media {
			r.Media[i].Position = discs[i]
		}
	}
	local := e.SortedTracks()
	remote := partialAlbumTracks(r)
	if len(local) == 0 || len(remote) == 0 {
		return "", 0
	}
	subset := len(local) < len(remote)
	nameCount := len(remote)
	if incompletePlugin {
		// 返回的曲目可以恰好覆盖本地整张，但只能证明本地是该发行的子集。
		if len(local) > len(remote) {
			return "", 0
		}
		subset = true
		nameCount = max(nameCount, r.TotalTracks)
	} else if len(local) == len(remote) {
		return "", 0
	}
	same, relaxed := partialAlbumNames(e, r, nameCount)
	if snapshot.Method == "file_id" {
		same = true
	}
	expanded := relaxed && subset
	if !expanded && (!same || len(tags(e.Tracks, "mb_release")) != 0) {
		return "", 0
	}
	if snapshot.Method == "acoustid" && !slices.ContainsFunc(local, func(t catalog.CurationTrack) bool { return len(snapshot.RecordingIDs[t.ID]) > 0 }) {
		return "", 0
	}
	if subset && !incompletePlugin && !expanded && !snapshot.possiblePartialCount(len(local), len(remote)) {
		return "", 0
	}
	slices.SortFunc(remote, func(a, b partialTrack) int {
		return cmp.Or(cmp.Compare(a.disc, b.disc), cmp.Compare(a.position, b.position))
	})
	for i := 1; i < len(remote); i++ {
		if remote[i].trackPosition == remote[i-1].trackPosition {
			return "", 0
		}
	}
	for i := 1; i < len(local); i++ {
		if local[i].Disc == local[i-1].Disc && local[i].Position == local[i-1].Position {
			return "", 0
		}
	}
	titleKey := looseKey
	if expanded {
		titleKey = partialTitleKey
		for i := range remote {
			remote[i].title = titleKey(cmp.Or(remote[i].track.Title, remote[i].track.RecordingTitle))
		}
	}
	byTrackArtist := subset && isVariousArtistsRelease(r)
	matches := func(t catalog.CurationTrack, title string, other partialTrack) bool {
		rt := other.track
		if t.TitlePlaceholder || title == "" || title != other.title {
			return false
		}
		_, within := compareLength(t.DurationSeconds, rt.LengthMS)
		if !within || !withinHardLength(t.DurationSeconds, *rt.LengthMS) {
			return false
		}
		_, conflicts := partialTrackRecording(e, t, rt, snapshot.RecordingIDs[t.ID], snapshot.Method)
		return len(conflicts) == 0 && (!byTrackArtist || partialTrackArtistMatches(t, rt))
	}
	if !subset {
		for i, other := range remote {
			t := local[i]
			if t.Disc != other.disc || !t.PositionInferred && t.Position != other.position || !matches(t, titleKey(t.Title), other) {
				return "", 0
			}
		}
		return "partial_superset", len(remote)
	}
	// 同名曲和重叠的时长容差可能有多种配对，允许前一首让出位置。
	byTitle := make(map[string][]int)
	for j, track := range remote {
		byTitle[track.title] = append(byTitle[track.title], j)
	}
	options := make([][]int, len(local))
	for i, t := range local {
		title := titleKey(t.Title)
		for _, j := range byTitle[title] {
			if matches(t, title, remote[j]) {
				options[i] = append(options[i], j)
			}
		}
		if len(options[i]) == 0 {
			return "", 0
		}
	}
	if coversDistinctTracks(options, len(remote)) {
		return "partial_subset", len(remote)
	}
	return "", 0
}

func partialTrackRecording(e catalog.CurationEvidence, t catalog.CurationTrack, rt sources.Track, recordings map[string]bool, method string) (bool, []string) {
	codes := linkConflicts(e, "track", t.ID, t.ExternalID, rt.RecordingID)
	if slices.ContainsFunc(t.Identifiers["mb_recording"], func(id string) bool { return id != rt.RecordingID }) {
		codes = append(codes, "recording_tag_mismatch")
	}
	if slices.ContainsFunc(t.Identifiers["mb_track"], func(id string) bool { return id != rt.ID }) {
		codes = append(codes, "track_tag_mismatch")
	}
	agree, bad := compareISRCs(trackISRCs(t), rt.ISRCs)
	if bad {
		codes = append(codes, "isrc_mismatch")
	}
	if recordings != nil && !recordings[rt.RecordingID] {
		if method == "isrc" {
			codes = append(codes, "isrc_recording_mismatch")
		} else {
			codes = append(codes, "acoustid_mismatch")
		}
	}
	identified := agree || rt.RecordingID != "" && (recordings[rt.RecordingID] || slices.Contains(t.Identifiers["mb_recording"], rt.RecordingID))
	return identified, codes
}

func coversDistinctTracks(options [][]int, count int) bool {
	assigned := make([]int, count)
	seen := make([]int, len(assigned))
	var pair func(i, round int) bool
	pair = func(i, round int) bool {
		for _, j := range options[i] {
			if seen[j] == round {
				continue
			}
			seen[j] = round
			if assigned[j] == 0 || pair(assigned[j]-1, round) {
				assigned[j] = i + 1
				return true
			}
		}
		return false
	}
	for i := range options {
		if !pair(i, i+1) {
			return false
		}
	}
	return true
}

// 摘要没有曲数时仍须核实。已知曲数要能支持完整吻合或部分吻合。
func (s MatchSnapshot) needsPartialDetail(e catalog.CurationEvidence, candidate Candidate) bool {
	local := len(e.Tracks)
	variousArtistsSubset := candidate.TrackCount > local && candidate.Release != nil && isVariousArtistsRelease(*candidate.Release)
	// 确知曲数不等时只能部分吻合，摘要中的异名已经足以排除。
	if candidate.TrackCount > 0 && candidate.TrackCount != local &&
		((candidate.Title != "" && !relaxedName(candidate.Title, e.Title)) ||
			(!variousArtistsSubset && candidate.Artist != "" && !sameArtist(candidate.Artist, albumArtist(e)) && !relaxedName(candidate.Artist, albumArtist(e)))) {
		return false
	}
	if candidate.Release != nil && candidate.Release.Complete && completeRelease(candidate.Release, candidate.ExternalID) {
		return false
	}
	if n := candidate.Counts; n != nil && n.Total == nil && slices.Contains(n.Media, nil) {
		return true
	}
	// 超集的完整前缀可以少于四曲。
	return !e.Classical || candidate.TrackCount <= local || s.possiblePartialCount(local, candidate.TrackCount)
}

func partialAlbumMatch(e catalog.CurationEvidence, result MatchResult) MatchResult {
	checked, _ := checkPartialAlbumMatch(e, result)
	return checked
}

// 只使用已经取得的详情。另一组仍有未核实的候选时不能宣告组唯一。
func checkPartialAlbumMatch(e catalog.CurationEvidence, result MatchResult) (MatchResult, []sources.Release) {
	if result.Method == "tag_id" || slices.Contains(result.Conflicts, "list_truncated") ||
		slices.Contains(result.Conflicts, "ambiguous") || slices.Contains(result.Conflicts, "too_many") {
		return result, nil
	}
	var rows []sources.Release
	var unknownGroups []string
	var rule string
	for _, candidate := range result.Candidates {
		r := candidate.Release
		if blockedCodes(candidate.Conflicts) {
			continue
		}
		if r == nil || !r.Complete {
			// 声纹摘要可能缺艺人名；详情缺失时仍要保留这个尚未核实的组。
			if result.Method != "acoustid" && r != nil && candidate.TrackCount > 0 && candidate.TrackCount != len(e.Tracks) {
				same, relaxed := partialAlbumNames(e, *r, candidate.TrackCount)
				if !same && !relaxed {
					continue
				}
			}
			if result.Method != "model" || result.Snapshot.needsPartialDetail(e, candidate) {
				unknownGroups = append(unknownGroups, candidate.ReleaseGroupID)
			}
			continue
		}
		if matched, _ := partialAlbumRule(e, *r, result.Snapshot); matched != "" {
			rows = append(rows, *r)
			if rule == "" {
				rule = matched
			}
		}
	}
	if result.Method == "model" && len(rows) > 0 {
		for _, candidate := range result.Candidates {
			r := candidate.Release
			if r == nil || !r.Complete || r.Group.ID == rows[0].Group.ID || blockedCodes(candidate.Conflicts) {
				continue
			}
			if full := decideAlbum(e, "search", []sources.Release{*r}, result.Snapshot); full.Status == "matched" {
				rows = append(rows, *r)
			}
		}
	}
	group := sharedGroup(rows)
	if group == "" && len(rows) > 1 {
		return uncertain(result, "different_release_groups"), rows
	}
	if group == "" || slices.ContainsFunc(unknownGroups, func(id string) bool { return id != group }) {
		return result, rows
	}
	result.Route, result.Conflicts = "", nil
	for _, r := range rows {
		if _, dropped := matchMedia(r, len(e.DiscPositions())); dropped && !slices.Contains(result.AcceptedDifferences, "video_media_absent") {
			result.AcceptedDifferences = append(result.AcceptedDifferences, "video_media_absent")
		}
		var c comparison
		c.compareRelease(e, result.Method, r)
		for _, code := range c.conflicts {
			if editionDifference(code) && !slices.Contains(result.AcceptedDifferences, code) {
				result.AcceptedDifferences = append(result.AcceptedDifferences, code)
			}
		}
	}
	return groupMatch(result, rows, rule), nil
}
