package program

import (
	"context"
	"fmt"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

const minISRCMajorityTracks = 4

// 录音搜索中的发行摘要可能只列出命中录音所在的碟。已知曲数超过本地才足以排除。
func readISRCSpread(ctx context.Context, f sources.ReleaseFinder, e catalog.CurationEvidence, candidates []Candidate) error {
	for i := range candidates {
		c := &candidates[i]
		if c.Release.Complete || c.TrackCount > len(e.Tracks) || len(releaseBlocks(e, c.ExternalID, c.ReleaseGroupID)) > 0 {
			continue
		}
		detail, err := queryResult(f.ReleaseByID(ctx, c.ExternalID))
		if err != nil {
			return err
		}
		if detail.ID == "" {
			// 已查无此发行，保留录音命中的摘要供名字回退使用。
			c.Release = nil
			continue
		}
		if detail.ID != c.ExternalID {
			return sources.ErrInvalidResponse
		}
		*c = releaseCandidate(c.Method, detail)
	}
	return nil
}

// 后台核对全部候选，手动点名核对选中的候选。两处使用同一曲序、门槛和组级结论。
func majorityISRCGroup(e catalog.CurationEvidence, m MatchResult, snapshot MatchSnapshot) (MatchResult, bool) {
	local := e.SortedTracks()
	if len(local) < minISRCMajorityTracks {
		return m, false
	}
	for i := 1; i < len(local); i++ {
		if local[i].Disc == local[i-1].Disc && local[i].Position == local[i-1].Position {
			return m, false
		}
	}
	var rows []sources.Release
	var best []string
	var unknownGroups []string
	for _, c := range m.Candidates {
		r := c.Release
		if r == nil || blockedCodes(c.Conflicts) || c.TrackCount > len(local) {
			continue
		}
		if !r.Complete || !completeRelease(r, c.ExternalID) {
			unknownGroups = append(unknownGroups, r.Group.ID)
			continue
		}
		differences, ok := majorityISRCDifferences(e, local, *r, snapshot)
		if !ok {
			continue
		}
		if len(rows) == 0 || len(differences) < len(best) {
			best = differences
		}
		rows = append(rows, *r)
	}
	group := sharedGroup(rows)
	if group == "" || slices.ContainsFunc(unknownGroups, func(id string) bool { return id != group }) {
		return m, false
	}
	if slices.ContainsFunc(tags(local, "mb_release_group"), func(id string) bool { return id != group }) ||
		len(linkConflicts(e, "release_group", e.GroupID, e.GroupExternalID, group)) > 0 {
		return m, false
	}
	m = groupMatch(m, rows, "isrc_majority")
	m.MultipleEditions, m.AcceptedDifferences = true, best
	m.Route, m.Conflicts, m.Release, m.Pairs, m.Verification = "", nil, nil, nil, nil
	return m, true
}

func majorityISRCDifferences(e catalog.CurationEvidence, local []catalog.CurationTrack, r sources.Release, snapshot MatchSnapshot) ([]string, bool) {
	remote := make(map[trackPosition]sources.Track)
	for _, disc := range r.Media {
		for _, track := range disc.Tracks {
			pos := trackPosition{disc.Position, track.Position}
			if _, exists := remote[pos]; exists {
				return nil, false
			}
			remote[pos] = track
		}
	}
	if len(remote) != len(local) {
		return nil, false
	}
	var differences []string
	for _, t := range local {
		if rt, ok := remote[trackPosition{t.Disc, t.Position}]; ok {
			identified, conflicts := partialTrackRecording(e, t, rt, snapshot.RecordingIDs[t.ID], snapshot.Method)
			if blockedCodes(conflicts) {
				return nil, false
			}
			if identified || rt.RecordingID != "" && t.ExternalID == rt.RecordingID {
				continue
			}
		}
		differences = append(differences, fmt.Sprintf("第 %d 碟第 %d 首录音码不同", t.Disc, t.Position))
		// 最多五分之一的位置有差异，等价于命中数至少为 80% 向上取整。
		if len(differences) > len(local)/5 {
			return nil, false
		}
	}
	return differences, true
}
