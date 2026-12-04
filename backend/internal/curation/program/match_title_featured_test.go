package program

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestMatchingTrackCredit(t *testing.T) {
	for _, tc := range []struct {
		name, title, artist, firstCredit, wantArtist string
		wantGuests                                   []string
	}{
		{"no_title_guest", "Signal", "North / Lumen", "North", "North / Lumen", nil},
		{"guest_added_from_title", "Signal feat. Lumen", "North / Lumen", "North", "North", []string{"Lumen"}},
		{"guest_in_comma_credit", "Signal feat. Lumen", "North / Lumen", "North, Lumen", "North / Lumen", nil},
		{"guest_in_multi_value_credit", "Signal feat. Lumen", "North / Lumen", "North\nLumen", "North / Lumen", nil},
		{"only_artist_is_title_guest", "Signal feat. Lumen", "Lumen", "", "Lumen", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := matchingTrackCredit(catalog.CurationTrack{
				ScanTitle: tc.title, Artist: tc.artist, FirstArtistCredit: tc.firstCredit,
			})
			if got.artist != tc.wantArtist || !slices.Equal(got.guests, tc.wantGuests) {
				t.Errorf("匹配艺人为 %q、移除的嘉宾为 %q，期望 %q 和 %q", got.artist, got.guests, tc.wantArtist, tc.wantGuests)
			}
		})
	}
}

func TestTrackMatchCreditExternal(t *testing.T) {
	credit := trackMatchCredit{artist: "North", guests: []string{"Lumen"}}
	north := sources.Credit{ArtistID: "north", Name: "North"}
	northWithJoin := north
	northWithJoin.JoinPhrase = " feat. "
	unrelated := []sources.Credit{northWithJoin, {ArtistID: "echo", Name: "Echo"}}
	for _, tc := range []struct {
		name          string
		artists, want []sources.Credit
	}{
		{"remove_guest_and_trailing_join", []sources.Credit{northWithJoin, {ArtistID: "lumen", Name: "Lumen"}}, []sources.Credit{north}},
		{"keep_unrelated_credit", unrelated, unrelated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := slices.Clone(tc.artists)
			if got := credit.external(tc.artists); !slices.Equal(got, tc.want) {
				t.Errorf("匹配用外部署名为 %+v，期望 %+v", got, tc.want)
			}
			if !slices.Equal(tc.artists, original) {
				t.Errorf("原外部署名变为 %+v，期望保留 %+v", tc.artists, original)
			}
		})
	}
}

func TestLocalNamesSingleWithTitleFeaturedArtist(t *testing.T) {
	const title = "Signal (feat. Lumen)"
	e := catalog.CurationEvidence{Tracks: []catalog.CurationTrack{{
		Title: title, ScanTitle: title, Artist: "North / Lumen", FirstArtistCredit: "North",
	}}}
	if got, want := localNames(e, "single"), (SearchNames{Title: title, Artist: "North"}); got != want {
		t.Errorf("单曲搜索名称为 %+v，期望 %+v", got, want)
	}
}

func TestDecideRecordingTextWithTitleFeaturedArtist(t *testing.T) {
	const title = "Signal (feat. Lumen)"
	e := catalog.CurationEvidence{Tracks: []catalog.CurationTrack{{
		ID: "track", Title: title, ScanTitle: title, Artist: "North / Lumen", FirstArtistCredit: "North", DurationSeconds: 100,
		Authenticity: map[string]metadata.Authenticity{"title": metadata.Real, "artist": metadata.Real},
	}}}
	ms := int64(100000)
	north := sources.Credit{ArtistID: "north", Name: "North"}
	solo := sources.Recording{ID: "recording-2", Title: title, LengthMS: &ms, Artists: []sources.Credit{north}}
	featured := solo
	featured.ID = "recording-1"
	featured.Artists = []sources.Credit{{ArtistID: "north", Name: "North", JoinPhrase: " feat. "}, {ArtistID: "lumen", Name: "Lumen"}}
	for _, recording := range []sources.Recording{solo, featured} {
		t.Run(recording.ID, func(t *testing.T) {
			got := DecideSingle(e, "search", []sources.Recording{recording})
			wantMatch(t, got, "matched")
			if got.Level != "recording" || got.Recording == nil || got.Recording.ID != recording.ID {
				t.Fatalf("期望匹配录音 %q，得到 %+v", recording.ID, got)
			}
			if !slices.Equal(got.Recording.Artists, recording.Artists) {
				t.Errorf("选中录音的原署名为 %+v，期望 %+v", got.Recording.Artists, recording.Artists)
			}
		})
	}
	t.Run("same_main_artist_across_recordings", func(t *testing.T) {
		got := DecideSingle(e, "search", []sources.Recording{solo, featured})
		wantMatch(t, got, "matched")
		if got.Level != "artist" || got.Rule != "common_credit" || got.Recording != nil || !slices.Equal(got.Credits, []sources.Credit{north}) {
			t.Errorf("期望只确认共同主艺人 %+v，得到 %+v", north, got)
		}
	})
}
