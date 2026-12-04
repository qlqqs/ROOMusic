package library

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/library/parser"
)

func TestBuildCueVirtualObservationUsesTrackTitleForFeaturedArtist(t *testing.T) {
	const title = "雲朵 (feat. 九維)"
	const originalCredit = "父轨艺人 feat. 父轨嘉宾"
	parent := parser.AudioObservation{
		Title: "整轨 (feat. 父轨嘉宾)", Artist: "父轨艺人", SourceKind: "flac_vorbis_comment",
		ScanTags: &metadata.ScanTags{TitleFeaturedArtist: originalCredit},
		ArtistTagEvidence: []metadata.ArtistTagEvidence{
			{Role: "track_artist", TagKey: "ARTIST", RawValue: "父轨艺人", SourceKind: "flac_vorbis_comment"},
		},
	}
	raw := []metadata.ArtistTagEvidence{{Role: "track_artist", TagKey: "PERFORMER", RawValue: "竇靖童", SourceKind: "cue_track"}}
	document := parser.CueDocument{Title: "合成专辑"}
	track := parser.CueTrack{
		Number: 1, Title: title, Artist: "竇靖童", PerformerPresent: true, ReferencedFile: "image.flac", ArtistTagEvidence: raw,
	}
	featured := buildCueVirtualObservation(parent, document, track, "Album/image.cue")
	if featured.Title != title || featured.Artist != "竇靖童" || featured.FieldSources["title"] != "cue_track" {
		t.Errorf("CUE 曲名、原艺人及曲名来源 = %q / %q / %q", featured.Title, featured.Artist, featured.FieldSources["title"])
	}
	if featured.ScanTags == nil || featured.ScanTags.TitleFeaturedArtist != "竇靖童 feat. 九維" {
		t.Errorf("CUE 曲名补全署名错误：%+v", featured.ScanTags)
	}
	if !slices.Equal(featured.ArtistTagEvidence, raw) {
		t.Errorf("CUE 原始艺人标签证据 = %+v，期望 %+v", featured.ArtistTagEvidence, raw)
	}
	second := buildCueVirtualObservation(parent, document, parser.CueTrack{Number: 2, Title: "无嘉宾曲目", ReferencedFile: "image.flac"}, "Album/image.cue")
	if second.ScanTags != nil && second.ScanTags.TitleFeaturedArtist != "" {
		t.Errorf("无嘉宾 CUE 曲目继承了父轨补全署名：%+v", second.ScanTags)
	}
	if parent.ScanTags.TitleFeaturedArtist != originalCredit {
		t.Errorf("父轨补全署名 = %q，期望 %q", parent.ScanTags.TitleFeaturedArtist, originalCredit)
	}
}
