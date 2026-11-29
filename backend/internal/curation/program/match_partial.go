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

// 部分结构只支持组级对应。后台和点名入口共用配对及整段前缀核对。
func partialAlbumRule(e catalog.CurationEvidence, r sources.Release, snapshot MatchSnapshot) (string, int) {
	rule, count, _ := comparePartialAlbum(e, r, snapshot, false)
	return rule, count
}

type partialMismatch struct {
	code   string
	local  *catalog.CurationTrack
	remote *partialTrack
}

func comparePartialAlbum(e catalog.CurationEvidence, r sources.Release, snapshot MatchSnapshot, selected bool) (string, int, partialMismatch) {
	if !r.Complete || !completeRelease(&r, r.ID) {
		return "", 0, partialMismatch{code: "incomplete_release"}
	}
	if r.Group.ID == "" {
		return "", 0, partialMismatch{code: "missing_group"}
	}
	var c comparison
	c.compareRelease(e, "model", r)
	for _, code := range c.conflicts {
		if !editionDifference(code) {
			return "", 0, partialMismatch{code: code}
		}
	}
	local := e.SortedTracks()
	remote := partialAlbumTracks(r)
	if len(local) == len(remote) || len(local) == 0 || len(remote) == 0 {
		return "", 0, partialMismatch{code: "track_count"}
	}
	subset := len(local) < len(remote)
	namedSubset := selected && subset
	same, relaxed := partialAlbumNames(e, r, len(remote))
	expanded := relaxed && subset
	if !same && !expanded {
		if !namedSubset || !selectedSubsetTitle(e, r) || !isVariousArtistsRelease(r) && !selectedSubsetArtist(e, r.Artists) {
			code := "artist_mismatch"
			if !equivalentName(e.Title, r.Title) && !(namedSubset && selectedSubsetTitle(e, r)) {
				code = "title_mismatch"
			}
			return "", 0, partialMismatch{code: code}
		}
	}
	if !namedSubset && !expanded && len(tags(e.Tracks, "mb_release")) != 0 {
		return "", 0, partialMismatch{code: "partial_release_tag"}
	}
	if !selected && snapshot.Method == "acoustid" && !slices.ContainsFunc(local, func(t catalog.CurationTrack) bool { return len(snapshot.RecordingIDs[t.ID]) > 0 }) {
		return "", 0, partialMismatch{code: "fingerprint_missing"}
	}
	if subset && !namedSubset && !expanded && !snapshot.possiblePartialCount(len(local), len(remote)) {
		return "", 0, partialMismatch{code: "track_count"}
	}
	slices.SortFunc(remote, func(a, b partialTrack) int {
		return cmp.Or(cmp.Compare(a.disc, b.disc), cmp.Compare(a.position, b.position))
	})
	for i := 1; i < len(remote); i++ {
		if remote[i].trackPosition == remote[i-1].trackPosition {
			return "", 0, partialMismatch{code: "position_conflict", remote: &remote[i]}
		}
	}
	for i := 1; i < len(local); i++ {
		if local[i].Disc == local[i-1].Disc && local[i].Position == local[i-1].Position {
			return "", 0, partialMismatch{code: "position_conflict", local: &local[i]}
		}
	}
	titleKey := looseKey
	if expanded {
		titleKey = partialTitleKey
		for i := range remote {
			remote[i].title = titleKey(cmp.Or(remote[i].track.Title, remote[i].track.RecordingTitle))
		}
	}
	pairConflict := func(t catalog.CurationTrack, title string, other partialTrack) string {
		rt := other.track
		identified, code := partialTrackRecording(e, t, rt, snapshot.RecordingIDs[t.ID], snapshot.Method)
		if code != "" {
			return code
		}
		if namedSubset && identified && rt.RecordingID != "" {
			return ""
		}
		if t.TitlePlaceholder || title == "" || title != other.title && !(namedSubset && sameText(t.Title, rt.RecordingTitle)) {
			return "track_title_mismatch"
		}
		known, within := compareLength(t.DurationSeconds, rt.LengthMS)
		if !known {
			return "duration_missing"
		}
		if !within || !withinHardLength(t.DurationSeconds, *rt.LengthMS) {
			return "duration_mismatch"
		}
		return ""
	}
	if !subset {
		for i := range remote {
			t := local[i]
			if t.Disc != remote[i].disc || !t.PositionInferred && t.Position != remote[i].position {
				return "", 0, partialMismatch{"position_conflict", &local[i], &remote[i]}
			}
			if code := pairConflict(local[i], titleKey(local[i].Title), remote[i]); code != "" {
				return "", 0, partialMismatch{code, &local[i], &remote[i]}
			}
		}
		return "partial_superset", len(remote), partialMismatch{}
	}
	// 同名曲和重叠的时长容差可能有多种配对，允许前一首让出位置。
	byTitle := make(map[string][]int)
	var all []int
	for j, track := range remote {
		if namedSubset {
			all = append(all, j)
		} else {
			byTitle[track.title] = append(byTitle[track.title], j)
		}
	}
	various := isVariousArtistsRelease(r)
	options := make([][]int, len(local))
	for i, t := range local {
		title := titleKey(t.Title)
		indices := byTitle[title]
		if namedSubset {
			indices = all
		}
		mismatch := partialMismatch{code: "track_count", local: &local[i]}
		for _, j := range indices {
			other := &remote[j]
			code := pairConflict(t, title, *other)
			atPosition := other.trackPosition == (trackPosition{t.Disc, t.Position})
			if code == "" && namedSubset && !t.PositionInferred && !atPosition {
				code = "position_conflict"
			}
			if code == "" && various && !partialTrackArtistMatches(t, other.track) {
				code = "artist_mismatch"
			}
			if code == "" {
				options[i] = append(options[i], j)
				continue
			}
			// 优先解释同一录音的错位，否则引用本地标记位置上的外部值。
			if code == "position_conflict" || mismatch.code != "position_conflict" && (atPosition || mismatch.remote == nil && title == other.title) {
				mismatch = partialMismatch{code, &local[i], other}
			}
		}
		if len(options[i]) == 0 {
			return "", 0, mismatch
		}
	}
	if i := unpairedTrack(options, len(remote)); i >= 0 {
		return "", 0, partialMismatch{"overlapping_positions", &local[i], &remote[options[i][0]]}
	}
	return "partial_subset", len(remote), partialMismatch{}
}

// 已知的对应、文件标签和声纹都要指向同一轨。ISRC 或识别结果可以独立证实录音。
func partialTrackRecording(e catalog.CurationEvidence, t catalog.CurationTrack, rt sources.Track, recordings map[string]bool, method string) (bool, string) {
	if codes := linkConflicts(e, "track", t.ID, t.ExternalID, rt.RecordingID); len(codes) > 0 {
		return false, codes[0]
	}
	for _, id := range t.Identifiers["mb_recording"] {
		if id != rt.RecordingID {
			return false, "recording_tag_mismatch"
		}
	}
	for _, id := range t.Identifiers["mb_track"] {
		if id != rt.ID {
			return false, "track_tag_mismatch"
		}
	}
	agree, bad := compareISRCs(trackISRCs(t), rt.ISRCs)
	if bad {
		return false, "isrc_mismatch"
	}
	if recordings != nil && !recordings[rt.RecordingID] {
		if method == "isrc" {
			return false, "isrc_recording_mismatch"
		}
		return false, "acoustid_mismatch"
	}
	return agree || recordings[rt.RecordingID], ""
}

func unpairedTrack(options [][]int, remoteCount int) int {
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
			return i
		}
	}
	return -1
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
