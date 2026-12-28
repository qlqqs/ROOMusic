package parser

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCueArtistEvidencePreservesSheetSelectionAndTrackValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "album.cue")
	content := `PERFORMER " First Album "
PERFORMER "Last Album"
FILE "image.wav" WAVE
 TRACK 01 AUDIO
  PERFORMER " Jay Chou "
  PERFORMER "周杰倫"
  PERFORMER "Jay Chou"
  INDEX 01 00:00:00
 TRACK 02 AUDIO
  INDEX 01 00:01:00
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	document, err := ParseCueDocument(path, AudioDuration)
	if err != nil {
		t.Fatal(err)
	}
	if document.Artist != "Last Album" || document.Tracks[0].Artist != "Jay Chou / 周杰倫" || document.Tracks[1].Artist != "First Album / Last Album" {
		t.Fatalf("CUE选择或多值集合改变：%+v", document)
	}
	if len(document.ArtistTagEvidence) != 2 || document.ArtistTagEvidence[0].RawValue != " First Album " || document.ArtistTagEvidence[1].OccurrenceIndex != 1 {
		t.Fatalf("sheet原文丢失：%+v", document.ArtistTagEvidence)
	}
	first := document.Tracks[0].ArtistTagEvidence
	if len(first) != 3 || first[0].RawValue != " Jay Chou " || first[2].OccurrenceIndex != 2 || first[0].SourceKind != "cue_track" {
		t.Fatalf("track原文丢失：%+v", first)
	}
	if len(document.Tracks[1].ArtistTagEvidence) != 0 {
		t.Fatal("前轨证据污染后轨")
	}
}

// 署名过多或过长时 CUE 照常可用，每一级各自收到上限为止。
func TestCueArtistEvidenceBoundsKeepSheetUsable(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		sheet, track, size            int
		wantSheet, wantTrack, wantLen int
	}{
		{"轨上限", 0, 100, 4, 0, 100, 4}, {"轨溢出", 0, 101, 4, 0, 100, 4}, {"sheet溢出", 101, 1, 4, 100, 1, 4},
		{"sheet加track超过一百项", 50, 51, 4, 50, 51, 4}, {"原文上限", 1, 1, 4096, 1, 1, 4096}, {"原文溢出", 1, 1, 4097, 1, 1, 4096},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cue strings.Builder
			value := strings.Repeat("x", tc.size)
			for range tc.sheet {
				fmt.Fprintf(&cue, "PERFORMER %q\n", value)
			}
			cue.WriteString("FILE \"image.wav\" WAVE\n TRACK 01 AUDIO\n")
			for range tc.track {
				fmt.Fprintf(&cue, "PERFORMER %q\n", value)
			}
			cue.WriteString(" INDEX 01 00:00:00\n")
			path := filepath.Join(t.TempDir(), "album.cue")
			if err := os.WriteFile(path, []byte(cue.String()), 0o600); err != nil {
				t.Fatal(err)
			}
			document, err := ParseCueDocument(path, AudioDuration)
			if err != nil {
				t.Fatalf("署名超限不应让 CUE 读不了：%v", err)
			}
			if len(document.Tracks) != 1 || len(document.ArtistTagEvidence) != tc.wantSheet || len(document.Tracks[0].ArtistTagEvidence) != tc.wantTrack {
				t.Fatalf("CUE 有 %d 轨、sheet 署名 %d 条，期望 1 轨、%d 条", len(document.Tracks), len(document.ArtistTagEvidence), tc.wantSheet)
			}
			for _, entry := range slices.Concat(document.ArtistTagEvidence, document.Tracks[0].ArtistTagEvidence) {
				if len(entry.RawValue) != tc.wantLen {
					t.Fatalf("署名原文 %d 字节，期望 %d", len(entry.RawValue), tc.wantLen)
				}
			}
		})
	}
}
