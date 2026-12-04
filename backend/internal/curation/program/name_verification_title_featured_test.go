package program

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestMatchTrackArtistNameWithTitleFeaturedArtist(t *testing.T) {
	const original = "North Habor"
	const corrected = "North Harbor"
	const guest = "Lumen"
	const suffix = " feat. " + guest
	for _, tc := range []struct {
		name          string
		artists       []sources.Credit
		after         string
		externalValue string
		suffix        string
	}{
		{name: "original_credit_matches", artists: []sources.Credit{{Name: original}}},
		{name: "enriched_credit_matches", artists: []sources.Credit{{Name: original, JoinPhrase: " feat. "}, {Name: guest}}},
		{
			name: "typo_keeps_guest", artists: []sources.Credit{{Name: corrected}},
			after: corrected + suffix, externalValue: corrected, suffix: suffix,
		},
		{
			name: "typo_with_guest_in_external_credit", artists: []sources.Credit{{Name: corrected, JoinPhrase: " feat. "}, {Name: guest}},
			after: corrected + suffix, externalValue: corrected + suffix,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, release := pairedAlbum(2)
			e.ExternalID = release.ID
			track, external := &e.Tracks[0], &release.Media[0].Tracks[0]
			track.Title += " (feat. " + guest + ")"
			track.ScanTitle = track.Title
			track.Artist, track.ExternalID = original+suffix, external.RecordingID
			track.Authenticity = map[string]metadata.Authenticity{"artist": metadata.Real}
			external.Title, external.Artists = track.Title, tc.artists
			featured := map[string]featuredNameEvidence{track.ID: {original: original, credit: track.Artist}}

			got := matchNameValues(e, MatchResult{Status: "matched", Level: "release", Release: &release}, false, featured)
			if tc.after == "" {
				if len(got) != 0 {
					t.Fatalf("等价署名产生了核对候选：%+v", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("期望一个曲目艺人核对候选，得到 %+v", got)
			}
			v := got[0]
			if v.TrackID != track.ID || v.Field != apicontract.MatchedNameArtist || v.Before != track.Artist ||
				v.After != tc.after || v.ExternalID != external.RecordingID || v.ExternalValue != tc.externalValue ||
				v.TitleFeaturedSuffix != tc.suffix || !v.Structure {
				t.Errorf("候选为 %+v，期望改后 %q、外部原署名 %q、曲名嘉宾后缀 %q", v, tc.after, tc.externalValue, tc.suffix)
			}
		})
	}
}

func TestMatchRecordingArtistNameWithTitleFeaturedArtist(t *testing.T) {
	const original = "North Habor"
	const corrected = "North Harbor"
	const suffix = " feat. Lumen"
	e, release := pairedAlbum(1)
	track := &e.Tracks[0]
	external := release.Media[0].Tracks[0]
	track.Title = "Signal (feat. Lumen)"
	track.ScanTitle = track.Title
	track.Artist, track.ExternalID = original+suffix, external.RecordingID
	track.Authenticity = map[string]metadata.Authenticity{"artist": metadata.Real}
	recording := sources.Recording{ID: external.RecordingID, Title: track.Title, LengthMS: external.LengthMS,
		Artists: []sources.Credit{{Name: corrected}}}
	featured := map[string]featuredNameEvidence{track.ID: {original: original, credit: track.Artist}}

	got := matchNameValues(e, MatchResult{Status: "matched", Level: "recording", Recording: &recording}, false, featured)
	if len(got) != 1 || got[0].Field != apicontract.MatchedNameArtist || got[0].After != corrected+suffix ||
		got[0].ExternalValue != corrected || got[0].TitleFeaturedSuffix != suffix {
		t.Fatalf("本地曲目已对应外部录音，期望改后 %q、外部原署名 %q、曲名嘉宾后缀 %q，得到 %+v", corrected+suffix, corrected, suffix, got)
	}
}
