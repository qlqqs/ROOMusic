package program

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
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
