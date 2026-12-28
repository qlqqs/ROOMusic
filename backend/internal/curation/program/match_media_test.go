package program

import (
	"fmt"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestLocalMediaFamily(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  mediaFamily
	}{
		{"web", mediaDigital},
		{" \tWEB-DL\n", mediaDigital},
		{"WebDL", mediaDigital},
		{"Download", mediaDigital},
		{"Digital", mediaDigital},
		{" Digital Media ", mediaDigital},
		{" cD ", mediaCD},
		{"Compact Disc", mediaCD},
		{" vINYL ", mediaVinyl},
		{"LP", mediaVinyl},
		{"sacd", mediaSACD},
		{" HYBRID SACD ", mediaSACD},
		{"SHM-SACD", mediaSACD},
		{"SACD Hybrid", mediaSACD},
		{"SACD/CD Hybrid", mediaSACD},
		{"SHM-CD", mediaCD},
		{"Cassette", "cassette"},
		{"CD-R", mediaCD},
		{" \t", ""},
	} {
		if got := localMediaFamily(tc.value); got != tc.want {
			t.Errorf("本地介质 %q 的家族为 %q，期望 %q", tc.value, got, tc.want)
		}
	}
}

func TestExternalMediaFamily(t *testing.T) {
	for _, tc := range []struct {
		format string
		want   mediaFamily
	}{
		{" \tDiGiTaL mEdIa\n", mediaDigital},
		{"CD", mediaCD},
		{" enhanced cd ", mediaCD},
		{"CD-R", mediaCD},
		{"SHM-CD", mediaCD},
		{"HDCD", mediaCD},
		{"Blu-spec CD", mediaCD},
		{"8cm CD", mediaCD},
		{`7" Vinyl`, mediaVinyl},
		{`10" Vinyl`, mediaVinyl},
		{` 12" vINYL `, mediaVinyl},
		{"SACD", mediaSACD},
		{" hybrid sacd ", mediaSACD},
		{"SHM-SACD", mediaSACD},
		{"Cassette", "cassette"},
		{"DVD", "dvd"},
		{"VCD", ""},
		{"SVCD", ""},
		{"CDV", ""},
		{"WEB", mediaDigital},
		{" \t", ""},
	} {
		if got := externalMediaFamily(tc.format); got != tc.want {
			t.Errorf("外部介质 %q 的家族为 %q，期望 %q", tc.format, got, tc.want)
		}
	}
}

func TestVideoMediumFormat(t *testing.T) {
	for _, tc := range []struct {
		video   bool
		formats []string
	}{
		{true, []string{" DVD-Video ", "DVD", "Blu-ray", "Blu-ray-R", "HD-DVD", "VHS", "Betamax", "LaserDisc", "VHD", "VCD", "SVCD", "CDV", "UMD", "DualDisc (DVD-Video side)"}},
		{false, []string{"DVD-Audio", "DualDisc (DVD-Audio side)", "SACD", "Hybrid SACD", "CD", "CD-R", "Vinyl", "Digital Media", ""}},
	} {
		for _, format := range tc.formats {
			if got := videoMediumFormat(format); got != tc.video {
				t.Errorf("介质 %q 的视频分类为 %t，期望 %t", format, got, tc.video)
			}
		}
	}
}

func TestReleaseHasMedia(t *testing.T) {
	for _, tc := range []struct {
		local, external string
		want            bool
	}{
		{" cassette ", "Cassette", true},
		{"Cassette", "DVD", false},
		{"CD-R", "CD-R", true},
		{"CD-R", "CD", true},
		{"cd", "Hybrid SACD", false},
		{"sacd", "Hybrid SACD", true},
	} {
		e := catalog.CurationEvidence{MediaType: tc.local}
		r := sources.Release{Media: []sources.Medium{{Format: "Blu-ray"}, {Format: tc.external}}}
		if got := releaseHasMedia(e, r); got != tc.want {
			t.Errorf("本地介质 %q 对外部介质 %q 得到 %t，期望 %t", tc.local, tc.external, got, tc.want)
		}
	}
}

func TestVersionCandidates(t *testing.T) {
	for _, tc := range []struct {
		name, media, edition string
		formats              [2]string
		want                 []int
	}{
		{"唯一数字版", "web", "", [2]string{"CD", "Digital Media"}, []int{1}},
		{"两个数字版", "web", "", [2]string{"Digital Media", "Digital Media"}, []int{0, 1}},
		{"无数字版时按版本词选版", "web", "周年纪念版", [2]string{"CD", "CD"}, []int{1}},
		{"有数字版时版本词指向CD", "web", "周年纪念版", [2]string{"Digital Media", "CD"}, nil},
		{"无数字版且无版本词", "web", "", [2]string{"CD", "CD"}, nil},
		{"按黑胶家族选版", "vinyl", "", [2]string{`12" Vinyl`, "CD"}, []int{0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := catalog.CurationEvidence{MediaType: tc.media, Edition: tc.edition}
			rows := []sources.Release{
				{Media: []sources.Medium{{Format: tc.formats[0]}}},
				{Disambiguation: "周年纪念版", Media: []sources.Medium{{Format: tc.formats[1]}}},
			}
			if got := versionCandidates(e, rows); !slices.Equal(got, tc.want) {
				t.Fatalf("候选下标为 %v，期望 %v", got, tc.want)
			}
		})
	}
}

func TestMediaFamilyAlbumMatches(t *testing.T) {
	for _, tc := range []struct {
		name, media, term, level, id string
		formats                      [2]string
	}{
		{"A1/唯一数字版", "web", "", "release", "second", [2]string{"CD", "Digital Media"}},
		{"A2/两个数字版", "web", "", "release_group", "group", [2]string{"Digital Media", "Digital Media"}},
		{"A3/无数字版时按版本词", "web", "周年纪念版", "release", "second", [2]string{"CD", "CD"}},
		{"A4/黑胶", "vinyl", "", "release", "second", [2]string{"CD", `12" Vinyl`}},
		{"A4/增强CD", "cd", "", "release", "second", [2]string{"Digital Media", "Enhanced CD"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, first := b3Album(5)
			e.MediaType = tc.media
			if tc.term != "" {
				e.ScanVersionTerms = []string{tc.term}
			}
			first.Complete = true
			first.Media[0].TrackCount = len(e.Tracks)
			second := first
			second.ID, second.Disambiguation = "second", "周年纪念版"
			second.Media = slices.Clone(first.Media)
			first.Media[0].Format, second.Media[0].Format = tc.formats[0], tc.formats[1]
			rows := []sources.Release{first, second}

			got := DecideAlbum(e, "search", rows)
			wantSoftAlbumMatch(t, got, tc.level, tc.id)
			if len(got.Candidates) != len(rows) {
				t.Fatalf("核对了 %d 版，期望 %d 版", len(got.Candidates), len(rows))
			}
			for _, candidate := range got.Candidates {
				if candidate.Verification == nil || !candidate.Verification.Direct {
					t.Fatalf("版本 %s 应通过核对，得到 %+v", candidate.ExternalID, candidate.Verification)
				}
			}

			finder := &b3MatchFinder{releases: map[string]sources.Release{first.ID: first, second.ID: second}}
			for i := range rows {
				rows[i].Complete = false
				rows[i].Media = []sources.Medium{{Position: 1, Format: tc.formats[i], TrackCount: len(e.Tracks)}}
			}
			page := albumPageResult(editionPage(rows...), false)
			got, err := decideSearchAlbum(t.Context(), e, page, &searchDetails{finder: finder, attempted: map[string]bool{}})
			if err != nil {
				t.Fatal(err)
			}
			wantSoftAlbumMatch(t, got, tc.level, tc.id)
		})
	}
}

func TestMediaFamilyFormatMismatch(t *testing.T) {
	for _, tc := range []struct {
		name, media, format, level, id string
		differences                    []string
	}{
		{"web对CD", "web", "CD", "release", "remote", nil},
		{"CD对数字版", "cd", "Digital Media", "release_group", "group", []string{"media_format_mismatch"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := b3Album(5)
			e.MediaType, r.Media[0].Format = tc.media, tc.format
			wantSoftAlbumMatch(t, DecideAlbum(e, "search", []sources.Release{r}), tc.level, tc.id, tc.differences...)
		})
	}
}

// 下载卡等空介质声明 0 首，不参与碟数核对；版本在摘要里带着它时，要读详情后才能判断，不能按碟数排除。
func TestEmptyMediumDoesNotBlockEdition(t *testing.T) {
	for _, discs := range []int{1, 2} {
		for _, format := range []string{"DVD-Video", "Digital Media"} {
			for _, method := range []string{"tag_id", "barcode", "search", "search_group"} {
				t.Run(fmt.Sprintf("%d碟/%s/%s", discs, format, method), func(t *testing.T) {
					e, r := b3Album(8)
					r.Complete = true
					if discs == 2 {
						e.Media = []int{1, 2}
						second := sources.Medium{Position: 2, Format: "CD", Tracks: slices.Clone(r.Media[0].Tracks[4:])}
						r.Media[0].Tracks = r.Media[0].Tracks[:4]
						for i := range second.Tracks {
							second.Tracks[i].Position = i + 1
							e.Tracks[i+4].Disc, e.Tracks[i+4].Position = 2, i+1
						}
						r.Media = append(r.Media, second)
					}
					for i := range r.Media {
						r.Media[i].TrackCount = len(r.Media[i].Tracks)
					}
					r.Media = append(r.Media, sources.Medium{Position: discs + 1, Format: format})
					summary := r
					summary.Complete, summary.Media = false, slices.Clone(r.Media)
					counts := curation.ReleaseCounts{Total: new(int)}
					*counts.Total = 8
					for i := range summary.Media {
						summary.Media[i].Tracks = nil
						n := summary.Media[i].TrackCount
						counts.Media = append(counts.Media, &n)
					}
					f := newGroupSearchProbe()
					f.releases[r.ID] = r
					switch method {
					case "tag_id":
						for i := range e.Tracks {
							e.Tracks[i].Identifiers["mb_release"] = []string{r.ID}
						}
					case "barcode":
						// 古典专辑没有名字上的部分匹配兜底，按碟数排除后就再也不读详情。
						e.Classical = true
						e.Barcodes, e.BarcodeAuthenticity = []string{r.Barcode}, []metadata.Authenticity{metadata.Real}
					case "search_group":
						f.groups = []sources.ReleaseGroupSummary{{ID: r.Group.ID, Title: e.Title, Artists: r.Artists}}
						f.editions[r.Group.ID] = curation.ReleaseGroupDetails{ID: r.Group.ID, Complete: true, Editions: []sources.Release{summary}}
					}
					if method != "search_group" {
						f.page = func(curation.ReleaseSearch) curation.ReleasePage {
							return curation.ReleasePage{Items: []sources.Release{summary}, PageInfo: curation.PageInfo{Complete: true},
								Counts: map[string]curation.ReleaseCounts{r.ID: counts}}
						}
					}
					got, err := Match(t.Context(), e, f, f)
					if err != nil {
						t.Fatal(err)
					}
					wantSoftAlbumMatch(t, got, "release", r.ID, "video_media_absent")
					if len(got.Pairs) != len(e.Tracks) {
						t.Fatalf("只对应了 %d 首，期望 %d 首", len(got.Pairs), len(e.Tracks))
					}
				})
			}
		}
	}
	t.Run("摘要缺曲数的碟不当成空介质", func(t *testing.T) {
		e, r := b3Album(8)
		r.Complete, r.Media = false, []sources.Medium{{Position: 1, TrackCount: 8}, {Position: 2}}
		if media, dropped := matchMedia(r, len(e.DiscPositions())); dropped || len(media) != 2 {
			t.Fatalf("没有读到详情前不应丢掉第二张碟：%+v", media)
		}
	})
}
