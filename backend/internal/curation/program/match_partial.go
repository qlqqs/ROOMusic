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
	return !t.ArtistPlaceholder && matchesSearchArtist(t.Artist, credits(rt.Artists))
}

// 群星子集在曲目配对时核对艺人，摘要只能按标题筛选。
func partialAlbumNames(e catalog.CurationEvidence, r sources.Release, remoteCount int) (same, relaxed bool) {
	if remoteCount > len(e.Tracks) && isVariousArtistsRelease(r) {
		return !e.TitlePlaceholder && equivalentName(e.Title, r.Title),
			!e.Classical && !e.TitlePlaceholder && relaxedName(e.Title, r.Title)
	}
	return sameAlbumNames(e, r), !e.Classical && partialNames(e, r)
}

// 部分结构只支持组级对应。所有用于配对的曲目都要有标题、时长，且没有标识反证。
func partialAlbumRule(e catalog.CurationEvidence, r sources.Release, snapshot MatchSnapshot) (rule string, externalTracks int) {
	if !r.Complete || !completeRelease(&r, r.ID) || r.Group.ID == "" {
		return "", 0
	}
	remoteCount := 0
	for _, medium := range r.Media {
		remoteCount += len(medium.Tracks)
	}
	same, relaxed := partialAlbumNames(e, r, remoteCount)
	if !same && !relaxed {
		return "", 0
	}
	var c comparison
	c.compareRelease(e, "model", r)
	if slices.ContainsFunc(c.conflicts, func(code string) bool { return !editionDifference(code) }) {
		return "", 0
	}
	local := e.SortedTracks()
	remote := partialAlbumTracks(r)
	expanded := relaxed && len(local) < len(remote)
	if !expanded && (!same || len(tags(e.Tracks, "mb_release")) != 0) {
		return "", 0
	}
	if expanded {
		for i := range remote {
			t := remote[i].track
			remote[i].title = partialTitleKey(cmp.Or(t.Title, t.RecordingTitle))
		}
	}
	slices.SortFunc(remote, func(a, b partialTrack) int {
		return cmp.Or(cmp.Compare(a.disc, b.disc), cmp.Compare(a.position, b.position))
	})
	if snapshot.Method == "acoustid" && !slices.ContainsFunc(local, func(t catalog.CurationTrack) bool {
		return len(snapshot.RecordingIDs[t.ID]) > 0
	}) {
		return "", 0
	}
	if len(local) == len(remote) || len(local) == 0 || len(remote) == 0 {
		return "", 0
	}
	for i := 1; i < len(remote); i++ {
		if remote[i].trackPosition == remote[i-1].trackPosition {
			return "", 0
		}
	}
	titles := make([]string, len(local))
	for i, t := range local {
		if i > 0 && t.Disc == local[i-1].Disc && t.Position == local[i-1].Position {
			return "", 0
		}
		if !t.TitlePlaceholder {
			titles[i] = looseKey(t.Title)
			if expanded {
				titles[i] = partialTitleKey(t.Title)
			}
		}
	}
	matches := func(i, j int) bool {
		t, rt := local[i], remote[j].track
		if titles[i] == "" || titles[i] != remote[j].title {
			return false
		}
		_, within := compareLength(t.DurationSeconds, rt.LengthMS)
		if !within || !withinHardLength(t.DurationSeconds, *rt.LengthMS) {
			return false
		}
		_, compatible := partialTrackRecording(e, t, rt, snapshot.RecordingIDs[t.ID])
		return compatible
	}
	if len(local) > len(remote) {
		for i, rt := range remote {
			t := local[i]
			if t.Disc != rt.disc || !t.PositionInferred && t.Position != rt.position || !matches(i, i) {
				return "", 0
			}
		}
		return "partial_superset", len(remote)
	}
	if !expanded && !snapshot.possiblePartialCount(len(local), len(remote)) {
		return "", 0
	}
	variousArtists := isVariousArtistsRelease(r)
	// 同名曲和重叠的时长容差可能有多种配对，允许前一首让出位置。
	byTitle := make(map[string][]int)
	for j, track := range remote {
		byTitle[track.title] = append(byTitle[track.title], j)
	}
	options := make([][]int, len(local))
	for i := range local {
		for _, j := range byTitle[titles[i]] {
			if matches(i, j) && (!variousArtists || partialTrackArtistMatches(local[i], remote[j].track)) {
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

// 已知的对应、文件标签和声纹都要指向同一轨。ISRC 或识别结果可以独立证实录音。
func partialTrackRecording(e catalog.CurationEvidence, t catalog.CurationTrack, rt sources.Track, recordings map[string]bool) (identified, compatible bool) {
	if len(linkConflicts(e, "track", t.ID, t.ExternalID, rt.RecordingID)) != 0 ||
		slices.ContainsFunc(t.Identifiers["mb_recording"], func(id string) bool { return id != rt.RecordingID }) ||
		slices.ContainsFunc(t.Identifiers["mb_track"], func(id string) bool { return id != rt.ID }) {
		return false, false
	}
	agree, bad := compareISRCs(trackISRCs(t), rt.ISRCs)
	return agree || recordings[rt.RecordingID], !bad && (recordings == nil || recordings[rt.RecordingID])
}

func coversDistinctTracks(options [][]int, remoteCount int) bool {
	assigned := make([]int, remoteCount)
	seen := make([]int, remoteCount)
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
