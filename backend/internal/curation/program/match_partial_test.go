package program

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

func TestProgramPartialStructureWithMissingPluginTrackPositions(t *testing.T) {
	for _, tc := range []struct {
		name             string
		incompletePlugin bool
		changeTrack      func(*catalog.CurationTrack)
		wantRule         string
		wantCount        int
	}{
		{name: "renumbered", incompletePlugin: true, wantRule: "partial_subset", wantCount: 4},
		{name: "title_mismatch", incompletePlugin: true, changeTrack: func(track *catalog.CurationTrack) { track.Title = "未收录曲目" }},
		{name: "duration_mismatch", incompletePlugin: true, changeTrack: func(track *catalog.CurationTrack) { track.DurationSeconds += 6 }},
		{name: "musicbrainz_equal_count"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := selectedSubsetAlbum(4, 4)
			r.Complete, r.TotalTracks, r.Media[0].TrackCount = false, 6, 6
			for i, position := range []int{1, 2, 4, 5} {
				seconds := 120 + 15*i
				e.Tracks[i].DurationSeconds = seconds
				remote := &r.Media[0].Tracks[i]
				remote.Position = position
				lengthMS := int64(seconds) * 1000
				remote.LengthMS = &lengthMS
			}
			if tc.changeTrack != nil {
				tc.changeTrack(&e.Tracks[2])
			}
			if rule, count := partialStructureRule(e, r, MatchSnapshot{Method: "search"}, tc.incompletePlugin); rule != tc.wantRule || count != tc.wantCount {
				t.Errorf("部分覆盖规则为 %q、%d 曲，期望 %q、%d 曲", rule, count, tc.wantRule, tc.wantCount)
			}
		})
	}
}
