package program

import (
	"cmp"
	"context"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// 发行名字页已读全，整版及部分核对都未认上时，再核对同组版本的曲序。
func (d *searchDetails) partialSearch(ctx context.Context, e catalog.CurationEvidence, m MatchResult, indices []int) (MatchResult, error) {
	m, err := d.partial(ctx, e, m, indices)
	if err != nil || m.Status != "uncertain" || e.Classical || e.Compilation || len(e.Tracks) <= 4 ||
		len(tags(e.Tracks, "mb_release")) > 0 || slices.Contains(m.Conflicts, "different_release_groups") || slices.Contains(m.Conflicts, "list_truncated") {
		return m, err
	}
	type edition struct{ index, discMismatch, distance int }
	var candidates []edition
	var rows []sources.Release
	counts := localDiscCounts(e)
	discs := len(counts)
	for i, c := range m.Candidates {
		r := c.Release
		if r == nil || !partialNames(e, *r) {
			continue
		}
		if blockedCodes(c.Conflicts) || !alignmentEditionAllowed(e, *r) {
			return m, nil
		}
		media, _ := matchMedia(*r, discs)
		count := mediaTrackCount(media)
		distance := max(count-len(e.Tracks), len(e.Tracks)-count)
		item := edition{index: i, distance: distance}
		if discs != len(media) {
			item.discMismatch = 1
		}
		candidates = append(candidates, item)
		rows = append(rows, *r)
	}
	group := sharedGroup(rows)
	if group == "" || len(linkConflicts(e, "release_group", e.GroupID, e.GroupExternalID, group)) > 0 {
		return m, nil
	}
	slices.SortStableFunc(candidates, func(a, b edition) int {
		return cmp.Or(cmp.Compare(a.discMismatch, b.discMismatch), cmp.Compare(a.distance, b.distance))
	})
	for _, item := range candidates {
		c := &m.Candidates[item.index]
		if err := d.read(ctx, c); err != nil {
			return MatchResult{}, err
		}
		r := c.Release
		media, dropped := matchMedia(*r, discs)
		if !r.Complete || !completeMedia(media) {
			continue
		}
		if r.Group.ID != group || !partialNames(e, *r) || !alignmentEditionAllowed(e, *r) {
			return m, nil
		}
		if markBlocked(e, m.Mode, m.Candidates[item.index:item.index+1]) > 0 {
			return m, nil
		}
		wrong, known := searchShape(counts, len(e.Tracks), *c)
		if known && !wrong {
			// 曲位可直接对应时，曲名相同也不能覆盖不同时长录音的反证。
			var tracks comparison
			tracks.compareTracks(e, "search", *r)
			if slices.Contains(tracks.conflicts, "duration_mismatch") {
				continue
			}
		}
		count := mediaTrackCount(media)
		aligned := alignedTrackCount(e, *r)
		if aligned < 4 || aligned*5 < 4*min(count, len(e.Tracks)) {
			continue
		}
		var differences comparison
		differences.compareRelease(e, "search", *r)
		if len(e.Tracks) != count || discs == len(media) && wrong {
			differences.conflict("track_count")
		}
		if discs != len(media) {
			differences.conflict("media_count_mismatch")
		}
		if dropped {
			differences.conflict("video_media_absent")
		}
		m = groupMatch(m, rows, "group_alignment")
		m.AcceptedDifferences, m.MultipleEditions = differences.conflicts, true
		m.Route, m.Conflicts, m.Release, m.Pairs, m.Verification = "", nil, nil, nil, nil
		m.TrackTitles, m.RepresentativeID = nil, ""
		return m, nil
	}
	return m, nil
}

func alignmentEditionAllowed(e catalog.CurationEvidence, r sources.Release) bool {
	var c comparison
	c.compareRelease(e, "search", r)
	return !slices.ContainsFunc(c.conflicts, func(code string) bool { return !editionDifference(code) })
}

// 每碟单独求放宽曲名的最长公共子序列，隐藏曲插入只影响所在碟。
func alignedTrackCount(e catalog.CurationEvidence, r sources.Release) int {
	discs := e.DiscPositions()
	media, _ := orderedMatchMedia(r, len(discs))
	local := make(map[int][]string, len(discs))
	for _, t := range e.SortedTracks() {
		if !t.TitlePlaceholder {
			local[t.Disc] = append(local[t.Disc], partialTitleKey(t.Title))
		}
	}
	total := 0
	for i, m := range media[:min(len(media), len(discs))] {
		tracks := slices.Clone(m.Tracks)
		slices.SortStableFunc(tracks, func(a, b sources.Track) int { return cmp.Compare(a.Position, b.Position) })
		remote := make([]string, len(tracks))
		for j, t := range tracks {
			remote[j] = partialTitleKey(cmp.Or(t.Title, t.RecordingTitle))
		}
		lengths := make([]int, len(remote)+1)
		for _, title := range local[discs[i]] {
			previous := 0
			for j, other := range remote {
				above := lengths[j+1]
				if title != "" && title == other {
					lengths[j+1] = previous + 1
				} else {
					lengths[j+1] = max(above, lengths[j])
				}
				previous = above
			}
		}
		total += lengths[len(remote)]
	}
	return total
}
