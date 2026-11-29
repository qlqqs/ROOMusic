package program

import (
	"maps"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestSelectedPairs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*catalog.CurationEvidence, *sources.Release)
		pairs  []TrackPair
		tracks map[string]string
	}{
		{
			name: "等长按碟序和曲序配对",
			change: func(e *catalog.CurationEvidence, r *sources.Release) {
				albumOnDiscs(e, r, 2, 2)
				e.Tracks[0].TitlePlaceholder = true
				e.Tracks[1].Title = "另一首"
				slices.Reverse(e.Tracks)
				slices.Reverse(r.Media)
				slices.Reverse(r.Media[1].Tracks)
			},
			pairs:  []TrackPair{{"local1", "rec1"}, {"local2", "rec2"}, {"local3", "rec3"}, {"local4", "rec4"}},
			tracks: map[string]string{"track1": "local1", "track2": "local2", "track3": "local3", "track4": "local4"},
		},
		{
			name: "只对曲数不同的碟按放宽曲名求最长公共子序列",
			change: func(e *catalog.CurationEvidence, r *sources.Release) {
				albumOnDiscs(e, r, 3, 1)
				e.Tracks[0].Title, e.Tracks[1].LocalTitle = "结束曲", "開場曲"
				r.Media[0].Tracks[0].Title, r.Media[0].Tracks[1].Title, r.Media[0].Tracks[2].Title = "开场曲", "曲3", "结束曲"
				r.Media[0].Tracks = append(r.Media[0].Tracks[:3:3], sources.Track{Position: 4, Title: "外部加曲", RecordingID: "extra"})
				r.Media[0].TrackCount = len(r.Media[0].Tracks)
				e.Tracks[3].Title = "同曲数仍按位置"
			},
			pairs:  []TrackPair{{"local2", "rec1"}, {"local3", "rec2"}, {"local4", "rec4"}},
			tracks: map[string]string{"track1": "local2", "track2": "local3", "track4": "local4"},
		},
		{
			name: "碟数不同先拉平再按曲名配对",
			change: func(e *catalog.CurationEvidence, r *sources.Release) {
				_, twoDiscs := selectedSubsetAlbum(4, 4)
				albumOnDiscs(e, &twoDiscs, 2, 2)
				e.Tracks[1].Title = "本地加曲"
				r.Media[0].Tracks[1].Title = "外部独有曲"
			},
			pairs:  []TrackPair{{"local1", "rec1"}, {"local3", "rec3"}, {"local4", "rec4"}},
			tracks: map[string]string{"track1": "local1", "track3": "local3", "track4": "local4"},
		},
		{
			name: "占位曲名和缺录音编号都不能参加曲名配对",
			change: func(e *catalog.CurationEvidence, r *sources.Release) {
				e.Tracks = e.Tracks[:3]
				e.Tracks[0].TitlePlaceholder = true
				r.Media[0].Tracks[1].RecordingID = ""
				r.Media[0].Tracks[2].RecordingID = "rec4"
			},
			pairs:  []TrackPair{{"local3", "rec4"}},
			tracks: map[string]string{"track3": "local3"},
		},
		{
			name: "位置配对跳过缺录音编号的曲位",
			change: func(_ *catalog.CurationEvidence, r *sources.Release) {
				r.Media[0].Tracks[1].RecordingID = ""
			},
			pairs:  []TrackPair{{"local1", "rec1"}, {"local3", "rec3"}, {"local4", "rec4"}},
			tracks: map[string]string{"track1": "local1", "track3": "local3", "track4": "local4"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := selectedSubsetAlbum(4, 4)
			tc.change(&e, &r)
			pairs, tracks := selectedPairs(e, r)
			if !slices.Equal(pairs, tc.pairs) || !maps.Equal(tracks, tc.tracks) {
				t.Fatalf("配对实际 %v，期望 %v，发行曲目映射实际 %v，期望 %v", pairs, tc.pairs, tracks, tc.tracks)
			}
		})
	}
}
