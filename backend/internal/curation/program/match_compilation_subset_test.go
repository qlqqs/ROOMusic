package program

import (
	"net/http"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func compilationSubsetSoundtrack(localCount int) (catalog.CurationEvidence, sources.Release) {
	e, r := selectedSubsetAlbum(localCount, 18)
	e.Title, e.Artist, e.Compilation = "13 Reasons Why (Season 3)", "5 Seconds of Summer", false
	r.Title = "13 Reasons Why, Season 3: A Netflix Original Series Soundtrack"
	r.Group.Title = r.Title
	r.Artists = []sources.Credit{{Name: "Various Artists", ArtistID: "89ad4ac3-39f7-470e-963a-56509c546377"}}
	e.Tracks[0].Title, e.Tracks[0].Artist, e.Tracks[0].DurationSeconds = "Teeth", e.Artist, 205
	tracks := r.Media[0].Tracks
	lengthMS := int64(204887)
	tracks[0].Title, tracks[0].LengthMS = "Teeth", &lengthMS
	tracks[0].Artists = []sources.Credit{{Name: e.Artist}}
	if localCount > 1 {
		e.Tracks[1].Artist = "合成乐队"
		tracks[1].Artists = []sources.Credit{{Name: e.Tracks[1].Artist}}
	}
	return e, r
}

func TestSelectedCompilationSubsetSoundtrack(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       func(*catalog.CurationEvidence, *sources.Release)
	}{
		{name: "首曲署名相符"},
		{"外部首曲艺人不同", "artist_mismatch", func(_ *catalog.CurationEvidence, r *sources.Release) {
			r.Media[0].Tracks[0].Artists[0].Name = "其他艺人"
		}},
		{"外部首曲缺少署名", "artist_mismatch", func(_ *catalog.CurationEvidence, r *sources.Release) {
			r.Media[0].Tracks[0].Artists = nil
		}},
		{"本地首曲艺人为占位值", "artist_mismatch", func(e *catalog.CurationEvidence, _ *sources.Release) {
			e.Tracks[0].ArtistPlaceholder = true
		}},
		{"发行署名文字相同但编号不同", "artist_mismatch", func(_ *catalog.CurationEvidence, r *sources.Release) {
			r.Artists[0].ArtistID = "10000000-0000-4000-8000-000000000001"
		}},
		{"本地明确曲序不符", "position_conflict", func(e *catalog.CurationEvidence, _ *sources.Release) {
			e.Tracks[0].Position = 2
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := compilationSubsetSoundtrack(1)
			if tc.change != nil {
				tc.change(&e, &r)
			}
			got, err := checkSelectedSubset(t, e, r)
			if tc.reason != "" {
				status, code, message := operations.Problem(err)
				if status != http.StatusConflict || code != "insufficient_corroboration" || !strings.Contains(message, tc.reason) ||
					got.GroupID != "" || got.Level != "" {
					t.Fatalf("应拒绝组级对应并报告 %s，实际 %d %s %s，结果 %+v", tc.reason, status, code, message, got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			wantSoftAlbumMatch(t, got, "release_group", r.Group.ID, "track_count")
			if got.Rule != "partial_subset" {
				t.Fatalf("规则为 %q，期望 partial_subset", got.Rule)
			}
		})
	}
}

func TestSelectedCompilationSubsetDistinctTracks(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		sameTitle, sharedArtist bool
	}{
		{"两首各自对应", false, false},
		{"同名同长按艺人找到不同曲目", true, false},
		{"两首只对应同一外部曲目", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := compilationSubsetSoundtrack(2)
			if tc.sameTitle {
				e.Tracks[0].PositionInferred, e.Tracks[1].PositionInferred = true, true
				e.Tracks[1].Title, e.Tracks[1].DurationSeconds = e.Tracks[0].Title, e.Tracks[0].DurationSeconds
				tracks := r.Media[0].Tracks
				tracks[1].Title, tracks[1].LengthMS = tracks[0].Title, tracks[0].LengthMS
				tracks[0].Artists, tracks[1].Artists = tracks[1].Artists, tracks[0].Artists
			}
			if tc.sharedArtist {
				e.Tracks[1].Artist = e.Tracks[0].Artist
			}
			got, err := checkSelectedSubset(t, e, r)
			if tc.sharedArtist {
				status, code, message := operations.Problem(err)
				if status != http.StatusConflict || code != "insufficient_corroboration" || !strings.Contains(message, "position_conflict") || got.GroupID != "" {
					t.Fatalf("同一外部轨只能配对一次，实际 %d %s %s，结果 %+v", status, code, message, got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			differences := []string{"track_count"}
			if tc.sameTitle {
				differences = append(differences, "inferred_positions")
			}
			wantSoftAlbumMatch(t, got, "release_group", r.Group.ID, differences...)
			if got.Rule != "partial_subset" {
				t.Fatalf("规则为 %q，期望 partial_subset", got.Rule)
			}
		})
	}
}

func TestProgramCompilationSubsetRule(t *testing.T) {
	e, r := compilationSubsetSoundtrack(2)
	e.Title = r.Title
	snapshot := MatchSnapshot{}
	if rule, count := partialAlbumRule(e, r, snapshot); rule != "partial_subset" || count != 18 {
		t.Fatalf("同名群星发行逐曲署名相符时应得到 18 曲的组级规则，实际 %q、%d 曲", rule, count)
	}
	got := partialAlbumMatch(e, MatchResult{Method: "search", Candidates: []Candidate{releaseCandidate("search", r)}})
	wantSoftAlbumMatch(t, got, "release_group", r.Group.ID)
	if got.Rule != "partial_subset" {
		t.Fatalf("规则为 %q，期望 partial_subset", got.Rule)
	}
	r.Media[0].Tracks[1].Artists[0].Name = "其他艺人"
	if rule, count := partialAlbumRule(e, r, snapshot); rule != "" || count != 0 {
		t.Fatalf("第二首艺人不符时应拒绝部分覆盖，实际 %q、%d 曲", rule, count)
	}
}

func TestProgramCompilationSubsetNeedsPartialDetail(t *testing.T) {
	e, r := compilationSubsetSoundtrack(1)
	e.Title = r.Title
	r.Complete, r.Media[0].Tracks = false, nil
	candidate := releaseCandidate("search", r)
	if !(MatchSnapshot{}).needsPartialDetail(e, candidate) {
		t.Fatalf("摘要的发行署名 %q 与本地专辑艺人 %q 不同，仍应读取群星发行详情", candidate.Artist, e.Artist)
	}
}
