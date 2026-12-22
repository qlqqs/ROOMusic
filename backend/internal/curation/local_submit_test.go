package curation

import (
	"strconv"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

func TestLocalGroupingChecks(t *testing.T) {
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	t.Run("归组", func(t *testing.T) {
		a := localAlbum{Group: true, Releases: []localRelease{{ID: "album", Tracks: []localTrack{
			{ID: "a", FileID: "first", Path: "left/01.flac", LocalFile: catalog.LocalFile{SourcePath: "left/01.flac"}},
			{ID: "b", FileID: "second", Path: "right/01.flac", LocalFile: catalog.LocalFile{SourcePath: "right/01.flac"}},
		}}}}
		f := func(id string, disc, track int) LocalGroupFile {
			return LocalGroupFile{FileID: id, LocalPosition: LocalPosition{Disc: disc, Track: track}}
		}
		first := f("first", 1, 1)
		for _, tc := range []struct {
			name  string
			files []LocalGroupFile
			want  int
		}{
			{"跨碟同号", []LocalGroupFile{first, f("second", 2, 1)}, 2},
			{"缺文件", []LocalGroupFile{first}, 0},
			{"越界文件", []LocalGroupFile{first, f("unknown", 2, 1)}, 0},
			{"重复文件", []LocalGroupFile{first, f("first", 1, 2), f("second", 2, 1)}, 0},
			{"同碟重号", []LocalGroupFile{first, f("second", 1, 1)}, 0},
			{"缺位次", []LocalGroupFile{first, f("second", 0, 1)}, 0},
		} {
			t.Run(tc.name, func(t *testing.T) {
				in := &LocalGroup{}
				in.Albums = append(in.Albums, struct {
					Files []LocalGroupFile `json:"files"`
				}{Files: tc.files})
				if got := a.checkGrouping(in); len(got) != tc.want {
					t.Fatalf("通过 %d 条位次，期望 %d，实际 %+v", len(got), tc.want, got)
				}
			})
		}
	})
}

func TestLocalGroupingPositionSources(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		discSource, trackSource string
		disc, track             int
		rejectedPosition        string
	}{
		{"修改文件名推断碟号", "filename_fallback", "flac", 1, 2, ""},
		{"保护标签碟号", "flac", "flac", 1, 2, "真实碟号"},
		{"修改文件名推断曲号", "flac", "filename_fallback", 2, 3, ""},
		{"保护标签曲号", "flac", "flac", 2, 3, "真实曲号"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const path = "合成专辑/2. 2 合成曲目.flac"
			const disc, track = 2, 2
			a := localAlbum{Group: true, Releases: []localRelease{{ID: "album", Tracks: []localTrack{{
				ID: "track", FileID: "file", Path: path, Disc: disc, Track: track,
				LocalFile: catalog.LocalFile{SourcePath: path, Observations: map[string]catalog.LocalObservation{
					"disc_number":  {Value: strconv.Itoa(disc), Source: tc.discSource, Inferred: tc.discSource == "filename_fallback"},
					"track_number": {Value: strconv.Itoa(track), Source: tc.trackSource, Inferred: tc.trackSource == "filename_fallback"},
				}},
			}}}}}
			in := &LocalGroup{}
			in.Albums = append(in.Albums, struct {
				Files []LocalGroupFile `json:"files"`
			}{Files: []LocalGroupFile{{FileID: "file", LocalPosition: LocalPosition{Disc: tc.disc, Track: tc.track}}}})

			got, err := a.checkedGrouping(in, nil)
			if tc.rejectedPosition != "" {
				_, code, message := operations.Problem(err)
				if len(got) != 0 || code != "invalid_grouping" || !strings.Contains(message.Zh, tc.rejectedPosition) {
					t.Fatalf("应拒绝修改%s，实际位次 %+v，错误 %v", tc.rejectedPosition, got, err)
				}
				return
			}
			if err != nil || len(got) != 1 || got[0].Disc != tc.disc || got[0].Track != tc.track {
				t.Fatalf("应采用提交的碟 %d 曲 %d，实际 %+v，错误 %v", tc.disc, tc.track, got, err)
			}
		})
	}
}
