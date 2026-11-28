package app

import (
	"maps"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestMusicBrainzTrackIDs(t *testing.T) {
	release := &sources.Release{Media: []sources.Medium{
		{Position: 2, Tracks: []sources.Track{
			{ID: "release-c", Position: 1, RecordingID: "recording-repeat"},
		}},
		{Position: 1, Tracks: []sources.Track{
			{ID: "release-b", Position: 2, RecordingID: "recording-b"},
			{ID: "release-a", Position: 1, RecordingID: "recording-repeat"},
		}},
	}}

	for _, tc := range []struct {
		name   string
		tracks []catalog.CurationTrack
		pairs  []program.TrackPair
		want   map[string]string
	}{
		{
			name: "complete_verified_order",
			tracks: []catalog.CurationTrack{
				{ID: "local-c", Disc: 1, Position: 3},
				{ID: "local-a", Disc: 1, Position: 1},
				{ID: "local-b", Disc: 1, Position: 2},
			},
			pairs: []program.TrackPair{
				{TrackID: "local-a", RecordingID: "recording-repeat"},
				{TrackID: "local-b", RecordingID: "recording-b"},
				{TrackID: "local-c", RecordingID: "recording-repeat"},
			},
			want: map[string]string{"release-a": "local-a", "release-b": "local-b", "release-c": "local-c"},
		},
		{
			name: "partial_repeated_recording_by_disc_and_position",
			tracks: []catalog.CurationTrack{
				{ID: "local-c", Disc: 2, Position: 1},
				{ID: "local-a", Disc: 1, Position: 1},
			},
			pairs: []program.TrackPair{
				{TrackID: "local-c", RecordingID: "recording-repeat"},
				{TrackID: "local-a", RecordingID: "recording-repeat"},
			},
			want: map[string]string{"release-c": "local-c", "release-a": "local-a"},
		},
		{
			name: "partial_unique_recording",
			tracks: []catalog.CurationTrack{
				{ID: "local-b", Disc: 3, Position: 4},
			},
			pairs: []program.TrackPair{{TrackID: "local-b", RecordingID: "recording-b"}},
			want:  map[string]string{"release-b": "local-b"},
		},
		{
			name: "partial_repeated_recording_at_unverified_position",
			tracks: []catalog.CurationTrack{
				{ID: "local-b", Disc: 1, Position: 2},
			},
			pairs: []program.TrackPair{{TrackID: "local-b", RecordingID: "recording-repeat"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evidence := catalog.CurationEvidence{Tracks: tc.tracks}
			match := program.MatchResult{Release: release, Pairs: tc.pairs}
			if got := program.MusicBrainzTrackIDs(evidence, match); !maps.Equal(got, tc.want) {
				t.Errorf("发行曲目对应期望 %v，实际 %v", tc.want, got)
			}
		})
	}
}
