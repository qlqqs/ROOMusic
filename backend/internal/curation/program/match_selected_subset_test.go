package program

import (
	"fmt"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func selectedSubsetAlbum(localCount, remoteCount int) (catalog.CurationEvidence, sources.Release) {
	e, r := b3Album(remoteCount)
	r.Complete, r.Group.Title, r.Media[0].TrackCount = true, r.Title, remoteCount
	for i := range r.Media[0].Tracks {
		r.Media[0].Tracks[i].Title = e.Tracks[i].Title
		r.Media[0].Tracks[i].ISRCs = nil
	}
	e.Tracks = e.Tracks[:localCount]
	return e, r
}

func TestProgramParagonPartialFingerprintConflict(t *testing.T) {
	e, r := paragonPartialAlbum()
	e.Tracks = e.Tracks[1:2]
	recording := r.Media[0].Tracks[1].RecordingID
	f := &b3MatchFinder{releases: map[string]sources.Release{r.ID: r}}
	step := &FingerprintStep{
		Prints: b3Prints(func(string) FingerprintStatus { return FingerprintOK }),
		Finder: b3FingerprintFinder(func(id string) ([]sources.FingerprintMatch, error) {
			if id != e.Tracks[0].ID {
				return nil, fmt.Errorf("应查询本地第 2 轨的声纹，实际 %s", id)
			}
			return paragonFingerprintHit(r), nil
		}),
	}
	got, err := MatchWithFingerprint(t.Context(), e, f, f, step)
	if err != nil || got.Method != "acoustid" || !got.Snapshot.RecordingIDs[e.Tracks[0].ID][recording] ||
		!slices.Equal(f.releaseReads, []string{r.ID}) {
		t.Fatalf("应核对此版本的第 2 轨声纹，实际查询 %v，证据 %+v，错误 %v", f.releaseReads, got.Snapshot, err)
	}
	for _, result := range []MatchResult{got, replayMatch(e, got.Candidates, got.Conflicts, got.Snapshot)} {
		if result.Status != "uncertain" || result.Level != "" || result.GroupID != "" || len(result.Conflicts) == 0 {
			t.Errorf("程序自动匹配应保留冲突，离线=%t，实际 %s/%s，组 %q，冲突 %v", result.Offline,
				result.Status, result.Level, result.GroupID, result.Conflicts)
		}
	}
}

func paragonPartialAlbum() (catalog.CurationEvidence, sources.Release) {
	e, r := selectedSubsetAlbum(4, 4)
	e.Title, e.Artist = "Paragon", "A.N.O."
	r.Title, r.Group.Title, r.Group.FirstReleaseDate = "Paragon EP", "Paragon EP", "2021-02-03"
	r.Artists[0].Name = "A.N.O. vs. Shadowx"
	r.Media[0].Tracks[1].Title = "外部第 2 轨名称"
	return e, r
}

func paragonFingerprintHit(r sources.Release) []sources.FingerprintMatch {
	return []sources.FingerprintMatch{{Score: 0.97, Recordings: []sources.FingerprintRecording{{
		ID: r.Media[0].Tracks[1].RecordingID, Releases: []sources.FingerprintRelease{
			{ID: r.ID, Title: r.Title, TrackCount: 4, MediumCount: 1},
		},
	}}}}
}
