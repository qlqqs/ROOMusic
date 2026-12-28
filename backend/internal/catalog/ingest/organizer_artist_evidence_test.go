package ingest

import (
	"context"
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

func cueMergeArtistInputs() (SourceObservation, SourceObservation) {
	physical := SourceObservation{
		RelativePath: "album/image.flac", Directory: "album", Album: "Album", Artist: "Physical Artist", AlbumArtist: "Physical Album Artist",
		SourceKind: "flac_vorbis_comment", TrackNumber: 1, DiscNumber: 1,
		ArtistTagEvidence: []metadata.ArtistTagEvidence{
			{Role: "track_artist", TagKey: "ARTIST", RawValue: "Physical Artist", SourceKind: "flac_vorbis_comment"},
			{Role: "album_artist", TagKey: "ALBUMARTIST", RawValue: "Physical Album Artist", SourceKind: "flac_vorbis_comment"},
			{Role: "composer", TagKey: "COMPOSER", RawValue: "Physical Composer", SourceKind: "flac_vorbis_comment"},
		},
	}
	cue := SourceObservation{
		RelativePath: "album/disc.cue#track-1", Directory: "album", Album: "Album", Artist: "Cue Artist", AlbumArtist: "Cue Album Artist",
		SourceKind: "cue_virtual", CueParentRelativePath: physical.RelativePath,
		FieldSources: map[string]string{"artist": "cue_track", "album_artist": "cue_sheet"},
		ArtistTagEvidence: []metadata.ArtistTagEvidence{
			{Role: "track_artist", TagKey: "PERFORMER", RawValue: " Cue Artist ", SourceKind: "cue_track"},
			{Role: "track_artist", TagKey: "PERFORMER", RawValue: " Cue Artist ", SourceKind: "cue_track", OccurrenceIndex: 1},
			{Role: "album_artist", TagKey: "PERFORMER", RawValue: " Cue Album Artist ", SourceKind: "cue_sheet"},
			{Role: "track_artist", TagKey: "PERFORMER", RawValue: "Unselected Sheet Artist", SourceKind: "cue_sheet"},
			{Role: "composer", TagKey: "COMPOSER", RawValue: "Unselected Cue Composer", SourceKind: "cue_track"},
		},
	}
	return physical, cue
}

func TestSingleCueArtistEvidenceFollowsAdoptedFieldSources(t *testing.T) {
	for _, tc := range []struct {
		name                string
		artist, albumArtist bool
	}{
		{"保留物理署名", false, false}, {"只采用曲目艺人", true, false},
		{"只采用专辑艺人", false, true}, {"采用两个字段", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			physical, cue := cueMergeArtistInputs()
			physical.InferredFields = map[string]bool{"artist": tc.artist, "album_artist": tc.albumArtist}
			original := append([]metadata.ArtistTagEvidence(nil), physical.ArtistTagEvidence...)
			got := mergeSingleCueEvidence(physical, []SourceObservation{cue})
			var want []metadata.ArtistTagEvidence
			if !tc.artist {
				want = append(want, original[0])
			}
			if !tc.albumArtist {
				want = append(want, original[1])
			}
			want = append(want, original[2])
			if tc.artist {
				want = append(want, cue.ArtistTagEvidence[:2]...)
			}
			if tc.albumArtist {
				want = append(want, cue.ArtistTagEvidence[2])
			}
			if !reflect.DeepEqual(got.ArtistTagEvidence, want) {
				t.Fatalf("证据没有跟随实际采用来源：got=%+v want=%+v", got.ArtistTagEvidence, want)
			}

			// 去掉新证据的同一输入必须得到完全相同的字段、身份、候选与分组决定。
			withoutPhysical, withoutCue := physical, cue
			withoutPhysical.ArtistTagEvidence, withoutCue.ArtistTagEvidence = nil, nil
			baseline := OrganizeObservations([]SourceObservation{withoutPhysical, withoutCue})
			candidates := OrganizeObservations([]SourceObservation{physical, cue})
			for i := range candidates {
				for disc, tracks := range candidates[i].Mediums {
					for j := range tracks {
						tracks[j].Observation.ArtistTagEvidence = nil
					}
					candidates[i].Mediums[disc] = tracks
				}
			}
			if !reflect.DeepEqual(candidates, baseline) {
				t.Fatal("新证据改变了组织/归组结果")
			}
			if tc.artist || tc.albumArtist {
				got.ArtistTagEvidence[0].RawValue = "changed"
				if !reflect.DeepEqual(physical.ArtistTagEvidence, original) {
					t.Fatal("合并修改了输入证据切片")
				}
			}
		})
	}
}

func TestSingleCueArtistEvidenceUsesExistingDefaultProvenance(t *testing.T) {
	physical, cue := cueMergeArtistInputs()
	physical.Artist, physical.AlbumArtist = "", ""
	cue.FieldSources = nil
	got := mergeSingleCueEvidence(physical, []SourceObservation{cue})
	want := []metadata.ArtistTagEvidence{physical.ArtistTagEvidence[2], cue.ArtistTagEvidence[2], cue.ArtistTagEvidence[3]}
	if !reflect.DeepEqual(got.ArtistTagEvidence, want) || got.FieldSources["artist"] != "cue_sheet" {
		t.Fatalf("未沿用默认来源：%+v", got)
	}
}

func repeatedComposerEvidence(count int) []metadata.ArtistTagEvidence {
	result := make([]metadata.ArtistTagEvidence, count)
	for i := range result {
		result[i] = metadata.ArtistTagEvidence{Role: "composer", TagKey: "COMPOSER", RawValue: "Repeated Composer", SourceKind: "flac_vorbis_comment", OccurrenceIndex: i}
	}
	return result
}

// 物理轨的署名已满时，采用的 CUE 主艺人仍要留下。
func TestSingleCueArtistEvidenceKeepsAdoptedArtistAtItemLimit(t *testing.T) {
	for _, tc := range []struct{ physical, composers int }{{99, 99}, {100, 99}} {
		physical, cue := cueMergeArtistInputs()
		physical.Artist = ""
		physical.ArtistTagEvidence = repeatedComposerEvidence(tc.physical)
		cue.ArtistTagEvidence = cue.ArtistTagEvidence[:1]
		got := mergeSingleCueEvidence(physical, []SourceObservation{cue})
		want := append(repeatedComposerEvidence(tc.composers), cue.ArtistTagEvidence[0])
		if !reflect.DeepEqual(got.ArtistTagEvidence, want) {
			t.Fatalf("物理轨有 %d 条署名时合并为 %d 条，最后一条 %+v", tc.physical, len(got.ArtistTagEvidence), got.ArtistTagEvidence[len(got.ArtistTagEvidence)-1])
		}
		if !reflect.DeepEqual(physical.ArtistTagEvidence, repeatedComposerEvidence(tc.physical)) {
			t.Fatal("合并改动了物理轨的证据")
		}
	}
}

func TestPostgreSQLSingleCueArtistEvidenceAtItemLimitPersists(t *testing.T) {
	db := feedbackDB(t)
	root := feedbackRoot(t, db)
	physical, cue := cueMergeArtistInputs()
	initial := NewScanFeedback(feedbackRun(t, db))
	release := feedbackPersist(t, db, initial, root, feedbackCandidate(t, db, initial.scanID, root, "", nil, physical))
	track := feedbackTracks(t, db, release)[0]

	physical.Artist = ""
	physical.ArtistTagEvidence = repeatedComposerEvidence(100)
	cue.ArtistTagEvidence = cue.ArtistTagEvidence[:1]
	scanID := feedbackRun(t, db)
	candidate := feedbackCandidate(t, db, scanID, root, release, []string{track}, physical, cue)
	if _, err := persistFeedbackFixture(context.Background(), db, scanID, root, candidate, nil); err != nil {
		t.Fatalf("署名已满的曲目没有存进去：%v", err)
	}
	if got := searchFeedbackCount(t, db, `SELECT count(*) FROM artist_tag_evidence WHERE track_id=$1::uuid`, track); got != 100 {
		t.Fatalf("保存了 %d 条署名证据，期望 100", got)
	}
	if got := searchFeedbackCount(t, db, `SELECT count(*) FROM artist_tag_evidence WHERE track_id=$1::uuid AND role='track_artist' AND source_kind='cue_track'`, track); got != 1 {
		t.Fatalf("采用的 CUE 主艺人有 %d 条证据，期望 1", got)
	}
}
