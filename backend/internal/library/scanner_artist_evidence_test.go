package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/library/parser"
)

type artistEvidenceStageExecutor struct {
	failingScanExecutor
	payload []byte
}

func (e *artistEvidenceStageExecutor) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	if !strings.HasPrefix(query, "INSERT INTO scan_observations") {
		return nil, errors.New("非预期写入")
	}
	e.payload = append([]byte(nil), args[4].([]string)[0]...)
	return nil, nil
}

func TestArtistEvidencePhysicalObservationAndStagingJSONRoundTrip(t *testing.T) {
	evidence := []metadata.ArtistTagEvidence{
		{Role: "track_artist", TagKey: "ARTIST", RawValue: " Jay Chou ", SourceKind: "flac_vorbis_comment", OccurrenceIndex: 0},
		{Role: "track_artist", TagKey: "ARTIST", RawValue: "周杰倫", SourceKind: "flac_vorbis_comment", OccurrenceIndex: 1},
	}
	parsed := parser.AudioObservation{Artist: "Jay Chou / 周杰倫", ArtistTagEvidence: evidence, SourceKind: "flac_vorbis_comment"}
	observation := buildPhysicalSourceObservation(parsed, "Album/01.flac")
	executor := &artistEvidenceStageExecutor{}
	if err := stageObservation(context.Background(), executor, "scan", "root", observation); err != nil {
		t.Fatal(err)
	}
	var staged ingest.SourceObservation
	if err := json.Unmarshal(executor.payload, &staged); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(staged.ArtistTagEvidence, evidence) || staged.Artist != parsed.Artist {
		t.Fatalf("暂存JSON丢失：%s", executor.payload)
	}
	observation.ArtistTagEvidence[0].RawValue = "changed"
	if parsed.ArtistTagEvidence[0].RawValue != " Jay Chou " {
		t.Fatal("扫描转换共享了可变证据slice")
	}
}

func TestCueArtistEvidenceUsesEffectiveSourcesAndIsolatesTracks(t *testing.T) {
	parent := parser.AudioObservation{Artist: "Parent", AlbumArtist: "Parent Album", SourceKind: "flac_vorbis_comment", ArtistTagEvidence: []metadata.ArtistTagEvidence{
		{Role: "track_artist", TagKey: "ARTIST", RawValue: "Parent", SourceKind: "flac_vorbis_comment"},
		{Role: "album_artist", TagKey: "ALBUMARTIST", RawValue: "Parent Album", SourceKind: "flac_vorbis_comment"},
	}}
	document := parser.CueDocument{Artist: "Sheet", ArtistTagEvidence: []metadata.ArtistTagEvidence{{Role: "album_artist", TagKey: "PERFORMER", RawValue: " Sheet ", SourceKind: "cue_sheet"}}}
	cue := parser.CueTrack{Artist: "Track", Number: 1, PerformerPresent: true, ReferencedFile: "image.flac", ArtistTagEvidence: []metadata.ArtistTagEvidence{{Role: "track_artist", TagKey: "PERFORMER", RawValue: " Track ", SourceKind: "cue_track"}}}
	first := buildCueVirtualObservation(parent, document, cue, "Album/album.cue")
	second := buildCueVirtualObservation(parent, document, parser.CueTrack{Number: 2, ReferencedFile: "image.flac"}, "Album/album.cue")
	if len(first.ArtistTagEvidence) != 2 || first.ArtistTagEvidence[1].SourceKind != "cue_track" {
		t.Fatalf("CUE有效来源错误：%+v", first.ArtistTagEvidence)
	}
	if len(second.ArtistTagEvidence) != 2 || second.ArtistTagEvidence[1].Role != "track_artist" || second.ArtistTagEvidence[1].SourceKind != "cue_sheet" {
		t.Fatalf("继承sheet署名错误：%+v", second.ArtistTagEvidence)
	}
	first.ArtistTagEvidence[0].RawValue = "changed"
	if document.ArtistTagEvidence[0].RawValue != " Sheet " || second.ArtistTagEvidence[0].RawValue != " Sheet " {
		t.Fatal("逐轨证据共享内存")
	}
}

// sheet 与分轨的署名合起来超过上限时，每轨仍各自保住主艺人，互不影响。
func TestCueArtistEvidenceMergesWithinItemLimit(t *testing.T) {
	performers := func(role, source string, count int) []metadata.ArtistTagEvidence {
		values := make([]metadata.ArtistTagEvidence, count)
		for i := range values {
			values[i] = metadata.ArtistTagEvidence{Role: role, TagKey: "PERFORMER", RawValue: "Name", SourceKind: source, OccurrenceIndex: i}
		}
		return values
	}
	document := parser.CueDocument{Artist: "Sheet", ArtistTagEvidence: performers("album_artist", "cue_sheet", 60)}
	first := buildCueVirtualObservation(parser.AudioObservation{}, document, parser.CueTrack{
		Artist: "Track", Number: 1, PerformerPresent: true, ReferencedFile: "image.flac", ArtistTagEvidence: performers("track_artist", "cue_track", 60),
	}, "Album/album.cue")
	second := buildCueVirtualObservation(parser.AudioObservation{}, document, parser.CueTrack{Number: 2, ReferencedFile: "image.flac"}, "Album/album.cue")
	for name, tc := range map[string]struct {
		got    []metadata.ArtistTagEvidence
		source string
	}{"分轨自带署名": {first.ArtistTagEvidence, "cue_track"}, "继承sheet署名": {second.ArtistTagEvidence, "cue_sheet"}} {
		want := append(performers("album_artist", "cue_sheet", 60), performers("track_artist", tc.source, 40)...)
		if !reflect.DeepEqual(tc.got, want) {
			t.Errorf("%s：合并为 %d 条，期望 sheet 60 条、曲目艺人 40 条", name, len(tc.got))
		}
	}
	if !reflect.DeepEqual(document.ArtistTagEvidence, performers("album_artist", "cue_sheet", 60)) {
		t.Fatal("逐轨合并改动了 sheet 的署名")
	}
}
