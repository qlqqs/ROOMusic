package program

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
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

func checkSelectedSubset(t *testing.T, e catalog.CurationEvidence, r sources.Release) (MatchResult, error) {
	t.Helper()
	f := &b3MatchFinder{releases: map[string]sources.Release{r.ID: r}}
	selected := Candidate{ExternalID: r.ID, Entity: "release", Method: "model", Source: "musicbrainz"}
	checked, err := checkHintCandidate(t.Context(), e, "album", &selected, selected.Method, curation.JudgeGroup{}, MatchSnapshot{}, f, nil, false)
	if err != nil || len(checked.Candidates) != 1 {
		t.Fatalf("应读取并核对点名的版本 %s，实际候选 %v，错误 %v", r.ID, checked.Candidates, err)
	}
	return selectedSubsetMatch(e, checked.Candidates[0], MatchSnapshot{}, checked)
}

func TestSelectedSubsetBoxSetTitle(t *testing.T) {
	e, r := selectedSubsetAlbum(3, 46)
	e.Title = `Grimgar, Ashes and Illusions "BEST"`
	r.Title = `CD‐BOX『Grimgar, Ashes and Illusions “BEST”』`
	r.Group.Title = r.Title
	tracks := r.Media[0].Tracks
	r.Media = []sources.Medium{
		{Position: 1, TrackCount: 16, Tracks: tracks[:16]},
		{Position: 2, TrackCount: 15, Tracks: tracks[16:31]},
		{Position: 3, TrackCount: 15, Tracks: tracks[31:]},
	}
	for _, disc := range r.Media {
		for i := range disc.Tracks {
			disc.Tracks[i].Position = i + 1
		}
	}
	got, err := checkSelectedSubset(t, e, r)
	if err != nil || got.Status != "matched" || got.Level != "release_group" || got.GroupID != r.Group.ID ||
		got.Rule != "partial_subset" || got.Release != nil || len(got.Pairs) != 0 {
		t.Fatalf("曲名与时长匹配的 3 首应只认到 46 轨盒装的发行组，实际 %s/%s/%s，组 %q，错误 %v",
			got.Status, got.Level, got.Rule, got.GroupID, err)
	}
}

func TestSelectedSubsetISRC(t *testing.T) {
	e, r := selectedSubsetAlbum(1, 4)
	e.Title, r.Title, r.Group.Title = "合成单曲 (Original Version) - Single", "合成单曲 EP", "合成单曲 EP"
	e.Tracks[0].Title = "本地轨名"
	e.Tracks[0].Identifiers["isrc"] = []string{"USABC2300001"}
	r.Media[0].Tracks[0].ISRCs = []string{"USABC2300001"}
	got, err := checkSelectedSubset(t, e, r)
	if err != nil || got.Status != "matched" || got.Level != "release_group" || got.GroupID != r.Group.ID || got.Rule != "partial_subset" {
		t.Fatalf("相同 ISRC 与归一后的专辑名应支持组级对应，实际 %s/%s/%s，组 %q，错误 %v",
			got.Status, got.Level, got.Rule, got.GroupID, err)
	}
}

func TestSelectedSubsetRejectsInsufficientEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, reason  string
		local, remote int
		change        func(*catalog.CurationEvidence, *sources.Release)
	}{
		{"More Than Us 同 ISRC 但专辑名不同", "title_mismatch", 1, 6, func(e *catalog.CurationEvidence, r *sources.Release) {
			e.Title, e.Tracks[0].Title = "More Than Us (Original Version) - Single", "More Than Us"
			r.Title, r.Group.Title = "Mother’s Day", "Mother’s Day"
			e.Tracks[0].Identifiers["isrc"] = []string{"USABC2300001"}
			r.Media[0].Tracks[0].ISRCs = []string{"USABC2300001"}
			r.Media[0].Tracks[0].Title = e.Tracks[0].Title
		}},
		{"Town of Windmill 误指精选集", "title_mismatch", 1, 6, func(e *catalog.CurationEvidence, r *sources.Release) {
			e.Title, e.Tracks[0].Title = "Town of Windmill", "Town of Windmill"
			r.Title, r.Group.Title = "Single Collection", "Single Collection"
			r.Media[0].Tracks[0].Title = e.Tracks[0].Title
		}},
		{"有一首时长超差", "track_count", 2, 4, func(e *catalog.CurationEvidence, _ *sources.Release) {
			e.Tracks[1].DurationSeconds = 140
		}},
		{"有一首曲名不同", "track_count", 2, 4, func(e *catalog.CurationEvidence, _ *sources.Release) {
			e.Tracks[1].Title = "另一首曲目"
		}},
		{"两首只能配到同一外部轨", "position_conflict", 2, 4, func(e *catalog.CurationEvidence, _ *sources.Release) {
			e.Tracks[0].PositionInferred, e.Tracks[1].PositionInferred = true, true
			e.Tracks[1].Title = e.Tracks[0].Title
		}},
		{"已知曲序与外部轨冲突", "position_conflict", 1, 4, func(e *catalog.CurationEvidence, _ *sources.Release) {
			e.Tracks[0].Position = 2
		}},
		{"艺人无交集", "artist_mismatch", 1, 4, func(_ *catalog.CurationEvidence, r *sources.Release) {
			r.Artists = []sources.Credit{{Name: "Shadowx", ArtistID: "other-artist"}, {Name: "另一位艺人", ArtistID: "third-artist"}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := selectedSubsetAlbum(tc.local, tc.remote)
			tc.change(&e, &r)
			got, err := checkSelectedSubset(t, e, r)
			status, code, message := operations.Problem(err)
			if status != http.StatusConflict || code != "insufficient_corroboration" || !strings.Contains(message, tc.reason) ||
				got.GroupID != "" || got.Level != "" {
				t.Fatalf("应拒绝组级对应并报告 %s，实际 %d %s %s，层级 %q，组 %q，错误 %v",
					tc.reason, status, code, message, got.Level, got.GroupID, err)
			}
		})
	}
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
