package program

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestAlignCredits(t *testing.T) {
	local := []catalog.CurationArtistCredit{{Position: 1, Name: "Alpha", ArtistID: "a"}, {Position: 2, Name: "Beta", ArtistID: "b"}}
	alpha := sources.Credit{Name: "ALPHA", ArtistID: "x"}
	beta := sources.Credit{Name: "Beta", ArtistID: "y"}
	alias := sources.Credit{Name: "别名", ArtistID: "y"}
	want := []curation.LinkIntent{{ObjectType: "artist", ObjectID: "a", ExternalID: "x"}, {ObjectType: "artist", ObjectID: "b", ExternalID: "y"}}
	for _, tc := range []struct {
		name     string
		external []sources.Credit
		tags     []string
		want     []curation.LinkIntent
	}{
		{"按位松比较", []sources.Credit{alpha, beta}, nil, want},
		{"数量不等", []sources.Credit{alpha}, nil, nil},
		{"异名同标签", []sources.Credit{alpha, alias}, []string{"x", "y"}, want},
		{"异名异标签保留已核实位", []sources.Credit{alpha, alias}, []string{"x", "z"}, want[:1]},
		{"标签数量不等", []sources.Credit{alpha, alias}, []string{"y"}, want[:1]},
		{"仅有标签没有外部署名", nil, []string{"x", "y"}, nil},
		{"位置颠倒", []sources.Credit{beta, alpha}, nil, nil},
		{"Various Artists", []sources.Credit{alpha, {Name: "Beta", ArtistID: "89ad4ac3-39f7-470e-963a-56509c546377"}}, nil, nil},
		{"[unknown]", []sources.Credit{alpha, {Name: "Beta", ArtistID: "125ec42a-7229-4250-afc5-e057484327fe"}}, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := alignCredits(local, tc.external, tc.tags); !slices.Equal(got, tc.want) {
				t.Fatalf("对应 %+v，期望 %+v", got, tc.want)
			}
		})
	}
}

func TestAlignCreditsConflictingArtist(t *testing.T) {
	a := []catalog.CurationArtistCredit{{Position: 1, Name: "甲", ArtistID: "a"}}
	b := []catalog.CurationArtistCredit{{Position: 1, Name: "乙", ArtistID: "b"}}
	local := catalog.CurationArtistCredits{ReleaseArtists: b, Tracks: map[string][]catalog.CurationArtistCredit{"t1": a, "t2": a}}
	e := catalog.CurationEvidence{Tracks: []catalog.CurationTrack{{ID: "t1"}, {ID: "t2"}}}
	match := MatchResult{Release: &sources.Release{Artists: []sources.Credit{{Name: "乙", ArtistID: "y"}}, Media: []sources.Medium{{Tracks: []sources.Track{
		{RecordingID: "r1", Artists: []sources.Credit{{Name: "甲", ArtistID: "x"}}},
		{RecordingID: "r2", Artists: []sources.Credit{{Name: "甲", ArtistID: "z"}}},
	}}}}, Pairs: []TrackPair{{"t1", "r1"}, {"t2", "r2"}}}
	want := []curation.LinkIntent{{ObjectType: "artist", ObjectID: "b", ExternalID: "y"}}
	if got := planArtistLinks(local, e, match); !slices.Equal(got, want) {
		t.Fatalf("同人对应两个编号时应只保留乙，得到 %+v", got)
	}
}

func TestAlignCreditsTrackLayers(t *testing.T) {
	for _, tc := range []struct {
		name, eligible, effective, remote string
		write                             bool
	}{
		{"自动名字相同仍跳过", "扫描署名", "自动署名", "自动署名", false},
		{"自动名字不同仍按扫描署名写", "扫描署名", "自动署名", "扫描署名", true},
		{"人工修正替代扫描", "修正署名", "修正署名", "修正署名", true},
		{"人工修正后扫描不能佐证", "修正署名", "修正署名", "扫描署名", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// catalog 提供取证署名，曲目的扫描值和用于展示的有效值也会随证据传入。
			local := catalog.CurationArtistCredits{Tracks: map[string][]catalog.CurationArtistCredit{
				"track": {{Position: 1, Name: tc.eligible, ArtistID: "local"}},
			}}
			evidence := catalog.CurationEvidence{Tracks: []catalog.CurationTrack{{ID: "track", Artist: "扫描署名", EffectiveArtist: tc.effective}}}
			match := MatchResult{Recording: &sources.Recording{ID: "recording", Artists: []sources.Credit{{Name: tc.remote, ArtistID: "external"}}}, Pairs: []TrackPair{{"track", "recording"}}}
			var want []curation.LinkIntent
			if tc.write {
				want = []curation.LinkIntent{{ObjectType: "artist", ObjectID: "local", ExternalID: "external"}}
			}
			if got := planArtistLinks(local, evidence, match); !slices.Equal(got, want) {
				t.Fatalf("取证署名 %q、有效署名 %q，得到 %+v，期望 %+v", tc.eligible, tc.effective, got, want)
			}
		})
	}
}

func TestIdentifyArtistsCompoundCreditProposals(t *testing.T) {
	const artistID = "external-artist"
	for _, tc := range []struct {
		name, local, credit, primary string
		aliases                      []sources.Alias
		wantProposal                 bool
	}{
		{"部分命中署名", "Artist A & Artist B", "Artist A", "Primary Name", nil, false},
		{"部分命中主名", "Artist A & Artist B", "Credited Name", "ARTIST A", nil, false},
		{"部分命中别名", "Artist A & Artist B", "Credited Name", "Primary Name", []sources.Alias{{Name: "artist a"}}, false},
		{"二人组写法不同", "Duo & Name", "Duo and Name", "Duo and Name", nil, true},
		{"单人异名", "Local Name", "Credited Name", "Primary Name", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := catalog.CurationArtistCredits{ReleaseArtists: []catalog.CurationArtistCredit{
				{ArtistID: "local-artist", Name: tc.local, Position: 1},
			}}
			match := MatchResult{
				Level:   "release_group",
				GroupID: "group",
				Rule:    "partial_subset",
				Credits: []sources.Credit{{ArtistID: artistID, Name: tc.credit}},
				ArtistEvidence: map[string]sources.Artist{
					artistID: {ID: artistID, Name: tc.primary, Aliases: tc.aliases},
				},
			}
			w := &Worker{}
			links, proposals, err := w.identifyArtists(t.Context(), local, catalog.CurationEvidence{}, match, true)
			if err != nil || len(links) != 0 {
				t.Fatalf("同位异名的直接对应 %+v，错误 %v", links, err)
			}
			if !tc.wantProposal {
				if len(proposals) != 0 {
					t.Fatalf("本地多名署名部分命中外部艺人，出现多余提案 %+v", proposals)
				}
				return
			}
			if len(proposals) != 1 {
				t.Fatalf("应有一条同位异名提案，实际 %+v", proposals)
			}
			p := proposals[0]
			if p.Local.ArtistID != "local-artist" || p.Local.Name != tc.local || p.Local.Position != 1 || p.Local.Role != "release_artist" ||
				p.External.ArtistID != artistID || p.External.CreditName != tc.credit || p.External.PrimaryName != tc.primary ||
				p.Basis.Level != "release_group" || p.Basis.ExternalID != match.GroupID {
				t.Fatalf("同位异名提案丢失署名或对应依据 %+v", p)
			}
		})
	}
}
