package program

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func wantSoftAlbumMatch(t *testing.T, got MatchResult, level, id string, differences ...string) {
	t.Helper()
	wantMatch(t, got, "matched")
	if got.Level != level || !slices.Equal(got.AcceptedDifferences, differences) {
		t.Fatalf("匹配级别 %s、接受差异 %v，期望 %s、%v", got.Level, got.AcceptedDifferences, level, differences)
	}
	switch level {
	case "release_group":
		if got.GroupID != id || got.Release != nil || len(got.Pairs) != 0 {
			t.Fatalf("只应建立到发行组 %s 的对应：%+v", id, got)
		}
	case "release":
		if got.Release == nil || got.Release.ID != id || len(got.Pairs) == 0 {
			t.Fatalf("应建立到发行 %s 和曲目录音的对应：%+v", id, got)
		}
	}
}

func requireAlbumBlockedBy(t *testing.T, got MatchResult, codes ...string) {
	t.Helper()
	if got.Status != "uncertain" || got.Release != nil || got.GroupID != "" || len(got.Pairs) != 0 || len(got.AcceptedDifferences) != 0 {
		t.Fatalf("不应建立对应或接受差异：%+v", got)
	}
	for _, code := range codes {
		if !slices.Contains(got.Conflicts, code) {
			t.Fatalf("实际冲突 %v 缺少 %s", got.Conflicts, code)
		}
	}
}

func TestAlbumEditionSoftDifferences(t *testing.T) {
	for _, code := range []string{"barcode_mismatch", "catalog_mismatch", "media_format_mismatch"} {
		t.Run(code, func(t *testing.T) {
			e, r := pairedAlbum(5)
			switch code {
			case "barcode_mismatch":
				r.Barcode = "4006381333931"
			case "catalog_mismatch":
				r.Labels[0].CatalogNumber = "CAT-2"
			case "media_format_mismatch":
				e.MediaType, r.Media[0].Format = "CD", "Vinyl"
			}
			wantSoftAlbumMatch(t, DecideAlbum(e, "search", []sources.Release{r}), "release_group", r.Group.ID, code)

			e.TitlePlaceholder, e.ArtistPlaceholder = true, true
			requireAlbumBlockedBy(t, DecideAlbum(e, "search", []sources.Release{r}), code)
		})
	}
}

func TestAlbumSoftDurationAndStrictCases(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		n, seconds                 int
		single, classical, missing bool
		code                       string
		matched                    bool
	}{
		{name: "严格线以内", n: 5, seconds: 105, matched: true},
		{name: "软时长硬线边界", n: 5, seconds: 110, code: "duration_soft", matched: true},
		{name: "软时长缺文字", n: 5, seconds: 110, missing: true, code: "duration_soft"},
		{name: "一首离群", n: 5, seconds: 111, code: "duration_outlier", matched: true},
		{name: "一首离群缺文字", n: 5, seconds: 111, missing: true, code: "duration_outlier"},
		{name: "四首拒绝软时长", n: 4, seconds: 106, code: "duration_mismatch"},
		{name: "四首拒绝离群", n: 4, seconds: 111, code: "duration_mismatch"},
		{name: "Single类型拒绝离群", n: 5, seconds: 111, single: true, code: "duration_mismatch"},
		{name: "古典拒绝离群", n: 5, seconds: 111, classical: true, code: "duration_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := pairedAlbum(tc.n)
			e.Tracks[0].DurationSeconds, e.Classical = tc.seconds, tc.classical
			e.TitlePlaceholder, e.ArtistPlaceholder = tc.missing, tc.missing
			if tc.single {
				r.Group.PrimaryType = "Single"
			}
			got := DecideAlbum(e, "search", []sources.Release{r})
			if !tc.matched {
				requireAlbumBlockedBy(t, got, tc.code)
			} else if tc.code == "" {
				wantSoftAlbumMatch(t, got, "release", r.ID)
			} else {
				wantSoftAlbumMatch(t, got, "release", r.ID, tc.code)
			}
		})
	}
	t.Run("长曲硬线封顶", func(t *testing.T) {
		e, r := pairedAlbum(5)
		long := int64(2000000)
		for i := range 2 {
			r.Media[0].Tracks[i].LengthMS = &long
			e.Tracks[i].DurationSeconds = 2030
		}
		wantSoftAlbumMatch(t, DecideAlbum(e, "search", []sources.Release{r}), "release", r.ID)
		e.Tracks[0].DurationSeconds++
		e.Tracks[1].DurationSeconds++
		requireAlbumBlockedBy(t, DecideAlbum(e, "search", []sources.Release{r}), "duration_mismatch")
	})
}

func TestAlbumDurationMissingRequiresLocalCorroboration(t *testing.T) {
	for _, tc := range []struct {
		name, method string
		known        int
		auth         metadata.Authenticity
		pass         bool
	}{
		{"不足一半有真实条码", "barcode", 2, metadata.Real, true},
		{"不足一半只有推断条码", "barcode", 2, metadata.Inferred, false},
		{"不足一半即使有真实条码仍受名字方法限制", "search", 2, metadata.Real, false},
		{"超过一半无需独立佐证", "search", 3, metadata.Inferred, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := pairedAlbum(5)
			e.BarcodeAuthenticity = []metadata.Authenticity{tc.auth}
			for i := tc.known; i < len(e.Tracks); i++ {
				e.Tracks[i].DurationSeconds = 0
			}
			got := DecideAlbum(e, tc.method, []sources.Release{r})
			switch {
			case tc.pass && tc.known < 3:
				wantSoftAlbumMatch(t, got, "release", r.ID, "duration_missing")
			case tc.pass:
				wantSoftAlbumMatch(t, got, "release", r.ID)
			case tc.method == "search":
				requireAlbumBlockedBy(t, got)
			default:
				requireAlbumBlockedBy(t, got, "duration_missing")
			}
		})
	}
}

func TestAlbumCrossScriptSoundtrack(t *testing.T) {
	for _, tc := range []struct {
		name, title, artist string
		n                   int
		code                string
		pass                bool
	}{
		{"五首均无文字吻合", "月影電波オリジナルサウンドトラック", "星見楽団", 5, "title_artist_mismatch", true},
		{"四首均无文字吻合", "月影電波オリジナルサウンドトラック", "星見楽団", 4, "artist_mismatch", false},
		{"标题跨文字但拉丁艺人异名", "月影電波オリジナルサウンドトラック", "Lunar Ensemble", 5, "title_artist_mismatch", false},
		{"标题和艺人放宽后各自同名", "Moon Radio - Special Edition", "Starlight Orchestra - Special Edition", 5, "title_artist_mismatch", true},
		{"短专辑单项译名", "月影電波オリジナルサウンドトラック", "Starlight Orchestra", 4, "title_mismatch", true},
		{"短专辑同文字异标题", "Signal Lights", "Starlight Orchestra", 4, "title_mismatch", false},
		{"短专辑单项跨文字艺人", "Moon Radio", "星見楽団", 4, "artist_mismatch", true},
		{"短专辑同文字异艺人", "Moon Radio", "Lunar Ensemble", 4, "artist_mismatch", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := pairedAlbum(tc.n)
			e.Title, e.Artist = tc.title, tc.artist
			r.Title, r.Artists[0].Name = "Moon Radio", "Starlight Orchestra"
			r.Group.SecondaryTypes = []string{"Soundtrack"}
			method := "search"
			if tc.name == "标题和艺人放宽后各自同名" {
				method = "barcode"
			}
			got := DecideAlbum(e, method, []sources.Release{r})
			if tc.pass {
				wantSoftAlbumMatch(t, got, "release", r.ID, tc.code)
			} else {
				requireAlbumBlockedBy(t, got, tc.code)
			}
		})
	}
}

func TestAlbumTagTextDifferenceNeedsConfirmation(t *testing.T) {
	e, r := pairedAlbum(5)
	e.Title, e.Artist = "Moon Radio (Deluxe Edition)", "Starlight Orchestra (Deluxe Edition)"
	r.Title, r.Artists[0].Name = "Moon Radio", "Starlight Orchestra"
	e.Authenticity = map[string]metadata.Authenticity{"title": metadata.Real, "artist": metadata.Real}
	e.Tracks[0].Identifiers["mb_release"] = []string{r.ID}
	for i := range e.Tracks {
		e.Tracks[i].Authenticity = map[string]metadata.Authenticity{"title": metadata.Real}
		r.Media[0].Tracks[i].Title = fmt.Sprintf("别名 %d", i)
	}
	requireAlbumBlockedBy(t, DecideAlbum(e, "tag_id", []sources.Release{r}), "tag_text_mismatch")
	e.Tracks[0].CueISRC = r.Media[0].Tracks[0].ISRCs[0]
	wantSoftAlbumMatch(t, DecideAlbum(e, "tag_id", []sources.Release{r}), "release", r.ID, "tag_text_mismatch")
}

func TestAlbumDiscLayoutAndPositionEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, method string
		change       func(*catalog.CurationEvidence)
		code         string
	}{
		{"本地打平", "search", nil, ""},
		{"打平但曲号靠推断", "search", func(e *catalog.CurationEvidence) { e.Tracks[0].PositionInferred = true }, "media_count_mismatch"},
		{"打平但一首不在严格时长内", "search", func(e *catalog.CurationEvidence) { e.Tracks[0].DurationSeconds += 6 }, "track_count"},
		{"第二碟连续编号", "search", func(e *catalog.CurationEvidence) {
			e.Media = []int{1, 2}
			for i := 10; i < len(e.Tracks); i++ {
				e.Tracks[i].Disc = 2
			}
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := pairedAlbum(20)
			tracks := r.Media[0].Tracks
			for i := range tracks {
				e.Tracks[i].DurationSeconds += i * 7
				length := int64(e.Tracks[i].DurationSeconds) * 1000
				tracks[i].LengthMS = &length
			}
			r.Media[0].Tracks = tracks[:10]
			r.Media = append(r.Media, sources.Medium{Position: 2, Format: "CD", Tracks: tracks[10:]})
			for i := range r.Media[1].Tracks {
				r.Media[1].Tracks[i].Position = i + 1
			}
			// 颠倒外部碟片顺序，核对使用碟号而非响应顺序。
			r.Media[0], r.Media[1] = r.Media[1], r.Media[0]
			if tc.change != nil {
				tc.change(&e)
			}
			got := DecideAlbum(e, tc.method, []sources.Release{r})
			if tc.code != "" {
				requireAlbumBlockedBy(t, got, tc.code)
				return
			}
			var differences []string
			if len(e.Media) == 1 {
				differences = []string{"flattened_discs"}
			}
			wantSoftAlbumMatch(t, got, "release", r.ID, differences...)
			for i, pair := range got.Pairs {
				if want := (TrackPair{e.Tracks[i].ID, fmt.Sprintf("rec%d", i+1)}); pair != want {
					t.Fatalf("第 %d 轨对应 %+v，期望 %+v", i+1, pair, want)
				}
			}
		})
	}

	t.Run("发行标签和明确碟曲号核实残缺专辑", func(t *testing.T) {
		e, r := pairedAlbum(6)
		tracks := r.Media[0].Tracks
		r.Media[0].Tracks = tracks[:3]
		r.Media = append(r.Media, sources.Medium{Position: 2, Format: "CD", Tracks: tracks[3:]})
		for i := range r.Media[1].Tracks {
			r.Media[1].Tracks[i].Position = i + 1
		}
		e.Media, e.Tracks = []int{2}, e.Tracks[4:]
		for i := range e.Tracks {
			e.Tracks[i].Disc, e.Tracks[i].Position = 2, i+2
			e.Tracks[i].Identifiers["mb_release"] = []string{r.ID}
		}
		finder := &priorityFinder{release: r}
		got, err := Match(t.Context(), e, finder, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantSoftAlbumMatch(t, got, "release", r.ID)
		if got.Method != "tag_id" || !slices.Equal(got.Pairs, []TrackPair{{"local5", "rec5"}, {"local6", "rec6"}}) {
			t.Fatalf("按标签逐碟逐曲匹配的结果：%+v", got)
		}
	})
}

func TestAlbumSmallSubsetWithLocalNames(t *testing.T) {
	for _, tc := range []struct {
		name                               string
		n                                  int
		otherGroup, compilation, classical bool
	}{
		{"一首", 1, false, false, false},
		{"两首", 2, false, false, false},
		{"三首", 3, false, false, false},
		{"异名合集", 3, false, true, false},
		{"两个发行组都覆盖", 3, true, false, false},
		{"古典", 3, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := pairedAlbum(8)
			e.Title += " (Special Edition)"
			e.Classical = tc.classical
			for i := range e.Tracks {
				r.Media[0].Tracks[i].Title = e.Tracks[i].Title
				e.Tracks[i].Authenticity = map[string]metadata.Authenticity{"title": metadata.Real}
			}
			e.Tracks = e.Tracks[2 : 2+tc.n]
			r.Complete = true
			if tc.compilation {
				r.Title = "八首合成名曲精选"
				r.Group.SecondaryTypes = []string{"Compilation"}
			}
			rows := []sources.Release{r}
			if tc.otherGroup {
				other := r
				other.ID, other.Group.ID = "other-edition", "other-group"
				rows = append(rows, other)
			}
			f := &programSearchProbe{releasesFor: func(curation.ReleaseSearch) []sources.Release { return rows }}
			got, err := Match(t.Context(), e, f, f)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case tc.otherGroup:
				requireAlbumBlockedBy(t, got, "different_release_groups")
			case tc.compilation || tc.classical:
				requireAlbumBlockedBy(t, got, "track_count")
			default:
				wantSoftAlbumMatch(t, got, "release_group", r.Group.ID)
				if got.Rule != "partial_subset" {
					t.Fatalf("期望部分覆盖规则：%+v", got)
				}
			}
		})
	}
}

func TestAlbumNameMatchingSpaces(t *testing.T) {
	for _, tc := range []struct {
		name, local, external string
		pass                  bool
	}{
		{"日文词间空格和全半角", "ミライミュージック 旅路８８ オリジナル･サウンドトラック", "ミライ ミュージック 旅路88オリジナル・サウンドトラック", true},
		{"中文空格和简繁", "紙島 夜航 之歌", "纸岛夜航之歌", true},
		{"西文词间空格", "Hounds of Love", "Houndsof Love", false},
		{"纯数字之间空格", "Volume 88 99", "Volume 8899", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := pairedAlbum(1)
			e.Title, r.Title = tc.local, tc.external
			e.Artist, r.Artists[0].Name = "紙 島", "纸岛"
			got := DecideAlbum(e, "search", []sources.Release{r})
			if tc.pass {
				wantSoftAlbumMatch(t, got, "release", r.ID)
			} else {
				requireAlbumBlockedBy(t, got, "title_mismatch")
			}
		})
	}
}

func TestLooseRecordingWithoutTrackNumber(t *testing.T) {
	for _, method := range []string{"search", "isrc", "acoustid"} {
		t.Run(method, func(t *testing.T) {
			e, r := b3Album(1)
			e.CandidateKind = "loose_unknown"
			tr := &e.Tracks[0]
			tr.Artist, tr.PositionInferred = e.Artist, true
			rec := sources.Recording{
				ID: "recording", Title: tr.Title, Artists: r.Artists,
				LengthMS: r.Media[0].Tracks[0].LengthMS, ISRCs: []string{"USABC2300001"},
			}
			finder := &programSearchProbe{
				b3MatchFinder: b3MatchFinder{recordings: map[string]sources.Recording{rec.ID: rec}},
				recordingsFor: func(q curation.RecordingSearch) []sources.Recording {
					switch method {
					case "isrc":
						if slices.Equal(q.ISRCs, rec.ISRCs) {
							return []sources.Recording{rec}
						}
					case "search":
						if q.Title == rec.Title && q.Artist == tr.Artist {
							return []sources.Recording{rec}
						}
					}
					t.Fatalf("非预期录音查询：%+v", q)
					return nil
				},
			}
			var fingerprint *FingerprintStep
			switch method {
			case "isrc":
				tr.CueISRC = rec.ISRCs[0]
			case "acoustid":
				fingerprint = &FingerprintStep{
					Prints: b3Prints(func(string) FingerprintStatus { return FingerprintOK }),
					Finder: b3FingerprintFinder(func(string) ([]sources.FingerprintMatch, error) {
						return []sources.FingerprintMatch{{Score: .99, Recordings: []sources.FingerprintRecording{{ID: rec.ID, LengthMS: rec.LengthMS}}}}, nil
					}),
				}
			}
			got, err := MatchWithFingerprint(t.Context(), e, finder, finder, fingerprint)
			if err != nil {
				t.Fatal(err)
			}
			wantMatch(t, got, "matched")
			if got.Method != method || got.Level != "recording" || got.Recording == nil || got.Recording.ID != rec.ID ||
				!slices.Equal(got.Pairs, []TrackPair{{tr.ID, rec.ID}}) {
				t.Fatalf("散曲应按 %s 核实录音：%+v", method, got)
			}
		})
	}
}

func TestAlbumInferredPositionsNeedEveryDurationStrict(t *testing.T) {
	e, r := pairedAlbum(5)
	e.Tracks[0].PositionInferred = true
	wantSoftAlbumMatch(t, DecideAlbum(e, "search", []sources.Release{r}), "release", r.ID)
	e.Tracks[0].DurationSeconds += 6
	requireAlbumBlockedBy(t, DecideAlbum(e, "search", []sources.Release{r}), "inferred_positions")
}

func TestAlbumSameGroupEditionsUseExactLocalEdition(t *testing.T) {
	for _, evidence := range []string{"没有版本依据", "真实条码", "真实目录号", "本地版本词"} {
		t.Run(evidence, func(t *testing.T) {
			e, first := b3Album(5)
			first.Disambiguation = "Anniversary"
			second := first
			second.ID, second.Barcode, second.Disambiguation = "second", "4006381333931", "Original"
			second.Labels = []sources.Label{{Name: e.Label, CatalogNumber: "CAT-2"}}
			switch evidence {
			case "真实条码":
				e.Barcodes, e.BarcodeAuthenticity = []string{first.Barcode}, []metadata.Authenticity{metadata.Real}
			case "真实目录号":
				e.CatalogNumber = first.Labels[0].CatalogNumber
				e.Authenticity = map[string]metadata.Authenticity{"catalog_number": metadata.Real}
			case "本地版本词":
				e.ScanVersionTerms = []string{"Anniversary"}
			}
			got := DecideAlbum(e, "search", []sources.Release{first, second})
			if evidence == "没有版本依据" {
				wantSoftAlbumMatch(t, got, "release_group", first.Group.ID)
			} else {
				wantSoftAlbumMatch(t, got, "release", first.ID)
			}
		})
	}
}

func TestAlbumSameGroupEditionsUseModelVersionClues(t *testing.T) {
	for _, tc := range []struct {
		name, scanMedium, exact, want string
		clues                         catalog.VersionClues
		third                         bool
	}{
		{name: "版本说明唯一", clues: catalog.VersionClues{Edition: "Deluxe Edition"}, want: "deluxe"},
		{name: "版本说明命中多版", clues: catalog.VersionClues{Edition: "Deluxe Edition"}, third: true},
		{name: "版本说明无命中", clues: catalog.VersionClues{Edition: "Anniversary Edition"}},
		{name: "扫描未填介质", clues: catalog.VersionClues{Medium: "Vinyl"}, want: "deluxe"},
		{name: "模型介质优先于扫描CD", clues: catalog.VersionClues{Medium: "Vinyl"}, scanMedium: "CD", want: "deluxe"},
		{name: "介质无命中", clues: catalog.VersionClues{Medium: "Cassette"}},
		{name: "模型CD不制造介质冲突", clues: catalog.VersionClues{Medium: "CD"}, want: "standard"},
		{name: "地区按国家规范化比对", clues: catalog.VersionClues{Region: " jp "}, want: "deluxe"},
		{name: "地区不匹配时不使用消歧说明", clues: catalog.VersionClues{Region: "Japan"}},
		{name: "各线索均命中多版但交集唯一", clues: catalog.VersionClues{Edition: "Deluxe Edition", Medium: "CD", Region: "US"}, third: true, want: "deluxe-cd"},
		{name: "线索命中不同版本", clues: catalog.VersionClues{Edition: "Deluxe Edition", Medium: "Vinyl", Region: "US"}},
		{name: "未命中的线索不阻止其他线索选版", clues: catalog.VersionClues{Edition: "Anniversary Edition", Medium: "Cassette", Region: "JP"}, want: "deluxe"},
		{name: "真实条码优先", clues: catalog.VersionClues{Edition: "Deluxe Edition", Medium: "Vinyl", Region: "JP"}, exact: "barcode", want: "standard"},
		{name: "真实目录号优先", clues: catalog.VersionClues{Edition: "Deluxe Edition", Medium: "Vinyl", Region: "JP"}, exact: "catalog_number", want: "standard"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, standard := b3Album(5)
			e.MediaType, e.ModelVersionClues = tc.scanMedium, tc.clues
			standard.ID, standard.Country, standard.Disambiguation, standard.Complete = "standard", "US", "Standard Edition", true
			deluxe := standard
			deluxe.ID, deluxe.Country, deluxe.Disambiguation = "deluxe", "JP", "Deluxe Edition, Japan"
			deluxe.Barcode = "4006381333931"
			deluxe.Labels = []sources.Label{{Name: e.Label, CatalogNumber: "CAT-2"}}
			deluxe.Media = slices.Clone(standard.Media)
			deluxe.Media[0].Format = "12\" Vinyl"
			rows := []sources.Release{standard, deluxe}
			if tc.third {
				third := standard
				third.ID, third.Disambiguation = "deluxe-cd", "Deluxe Edition"
				rows = append(rows, third)
			}
			switch tc.exact {
			case "barcode":
				e.Barcodes = []string{standard.Barcode}
				e.BarcodeAuthenticity = []metadata.Authenticity{metadata.Real}
			case "catalog_number":
				e.CatalogNumber = standard.Labels[0].CatalogNumber
				e.Authenticity = map[string]metadata.Authenticity{"catalog_number": metadata.Real}
			}

			assertMatch := func(t *testing.T, got MatchResult) {
				t.Helper()
				if tc.want == "" {
					wantSoftAlbumMatch(t, got, "release_group", standard.Group.ID)
					if !got.MultipleEditions {
						t.Fatalf("应保留同组多版结论：%+v", got)
					}
					return
				}
				wantSoftAlbumMatch(t, got, "release", tc.want)
				if got.MultipleEditions || len(got.Pairs) != len(e.Tracks) {
					t.Fatalf("应认到唯一版并逐首对应：%+v", got)
				}
			}
			t.Run("详情", func(t *testing.T) {
				assertMatch(t, DecideAlbum(e, "search", rows))
			})
			t.Run("搜索摘要", func(t *testing.T) {
				finder := &b3MatchFinder{releases: make(map[string]sources.Release, len(rows))}
				summaries := make([]sources.Release, 0, len(rows))
				for _, row := range rows {
					finder.releases[row.ID] = row
					row.Complete = false
					row.Media = []sources.Medium{{Position: 1, TrackCount: len(e.Tracks), Format: row.Media[0].Format}}
					summaries = append(summaries, row)
				}
				got, err := decideSearchAlbum(t.Context(), e, albumPageResult(editionPage(summaries...), false), &searchDetails{finder: finder, attempted: map[string]bool{}})
				if err != nil {
					t.Fatal(err)
				}
				assertMatch(t, got)
			})
		})
	}
}

// 发行已经确定时，文件里其余编号不同只是 MusicBrainz 合并或换号留下的旧编号，照常匹配并记为差异。
func TestSettledReleaseAcceptsOldIdentifiers(t *testing.T) {
	setTag := func(e *catalog.CurationEvidence, kind, value string) {
		for i := range e.Tracks {
			id := value
			if kind == "mb_recording" || kind == "mb_track" {
				id = fmt.Sprintf("%s-%d", value, i+1)
			}
			e.Tracks[i].Identifiers[kind] = []string{id}
		}
	}
	codes := map[string]string{"mb_release_group": "group_tag_mismatch", "mb_album_artist": "artist_tag_mismatch",
		"mb_disc": "disc_tag_mismatch", "mb_recording": "recording_tag_mismatch", "mb_track": "track_tag_mismatch"}
	settle := map[string]func(*catalog.CurationEvidence, sources.Release){
		"文件里的发行编号": func(e *catalog.CurationEvidence, r sources.Release) { setTag(e, "mb_release", r.ID) },
		"已有对应":     func(e *catalog.CurationEvidence, r sources.Release) { e.ExternalID = r.ID },
	}
	for name, apply := range settle {
		for kind, code := range codes {
			for _, count := range []int{2, 8} {
				t.Run(fmt.Sprintf("%s/%s/%d首", name, code, count), func(t *testing.T) {
					e, r := pairedAlbum(count)
					apply(&e, r)
					setTag(&e, kind, "old")
					wantSoftAlbumMatch(t, DecideAlbum(e, "tag_id", []sources.Release{r}), "release", r.ID, code)
				})
			}
			t.Run(fmt.Sprintf("%s/%s/只有部分曲目", name, code), func(t *testing.T) {
				e, r := pairedAlbum(12)
				e.Tracks = e.Tracks[2:10]
				apply(&e, r)
				setTag(&e, kind, "old")
				wantSoftAlbumMatch(t, DecideAlbum(e, "tag_id", []sources.Release{r}), "release", r.ID, code)
				// 部分曲目只放宽编号，条码等其他反证照旧拦住。
				r.Barcode = "4006381333931"
				requireAlbumBlockedBy(t, DecideAlbum(e, "tag_id", []sources.Release{r}), code, "barcode_mismatch")
			})
		}
	}
	for _, tc := range []struct {
		name   string
		change func(*catalog.CurationEvidence, *sources.Release)
		codes  []string
	}{
		{"发行没有确定", func(e *catalog.CurationEvidence, _ *sources.Release) {
			for i := range e.Tracks {
				delete(e.Tracks[i].Identifiers, "mb_release")
			}
			setTag(e, "mb_recording", "old")
		}, []string{"recording_tag_mismatch"}},
		{"录音编号指向另一首", func(e *catalog.CurationEvidence, _ *sources.Release) {
			e.Tracks[0].Identifiers["mb_recording"] = []string{"rec2"}
		}, []string{"position_conflict"}},
		{"曲目编号指向另一首", func(e *catalog.CurationEvidence, _ *sources.Release) {
			e.Tracks[0].Identifiers["mb_track"] = []string{"track2"}
		}, []string{"position_conflict"}},
		{"部分曲目里录音编号指向另一首", func(e *catalog.CurationEvidence, _ *sources.Release) {
			e.Tracks = e.Tracks[:5]
			setTag(e, "mb_recording", "old")
			e.Tracks[0].Identifiers["mb_recording"] = []string{"rec2"}
		}, []string{"position_conflict", "recording_tag_mismatch"}},
		{"时长也对不上", func(e *catalog.CurationEvidence, _ *sources.Release) {
			setTag(e, "mb_recording", "old")
			e.Tracks[0].DurationSeconds, e.Tracks[1].DurationSeconds = 200, 200
		}, []string{"recording_tag_mismatch", "duration_mismatch"}},
		{"名字都对不上", func(e *catalog.CurationEvidence, r *sources.Release) {
			setTag(e, "mb_recording", "old")
			r.Title, r.Artists[0].Name = "另一张", "另一人"
		}, []string{"recording_tag_mismatch"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := pairedAlbum(8)
			setTag(&e, "mb_release", r.ID)
			tc.change(&e, &r)
			requireAlbumBlockedBy(t, DecideAlbum(e, "tag_id", []sources.Release{r}), tc.codes...)
		})
	}
}

// 已对应的发行在 MusicBrainz 换了组或换了录音，不是本地的冲突；曲目换了位置、撤销过的组仍然拦住。
func TestExistingLinkAfterUpstreamChange(t *testing.T) {
	linked := func() (catalog.CurationEvidence, sources.Release) {
		e, r := pairedAlbum(5)
		e.ExternalID, e.ExternalGroupID, e.ReleaseGroupMatchID = r.ID, r.Group.ID, r.Group.ID
		for i := range e.Tracks {
			e.Tracks[i].ExternalID = r.Media[0].Tracks[i].RecordingID
		}
		return e, r
	}
	t.Run("换组和换录音", func(t *testing.T) {
		e, r := linked()
		r.Group.ID, r.Media[0].Tracks[0].RecordingID = "merged-group", "merged-recording"
		wantSoftAlbumMatch(t, DecideAlbum(e, "tag_id", []sources.Release{r}), "release", r.ID)
	})
	t.Run("曲目换了位置", func(t *testing.T) {
		e, r := linked()
		e.Tracks[0].ExternalID, e.Tracks[1].ExternalID = e.Tracks[1].ExternalID, e.Tracks[0].ExternalID
		wantMatch(t, DecideAlbum(e, "tag_id", []sources.Release{r}), "no_usable_candidates", "existing_link")
	})
	t.Run("另一张发行", func(t *testing.T) {
		e, r := linked()
		r.ID = "other"
		wantMatch(t, DecideAlbum(e, "tag_id", []sources.Release{r}), "no_usable_candidates", "existing_link")
	})
	t.Run("新组撤销过", func(t *testing.T) {
		e, r := linked()
		r.Group.ID = "merged-group"
		e.Suppressions = []catalog.CurationSuppression{{TargetType: "release_group_match", TargetID: e.ID, Subject: "external_link",
			ValueHash: fmt.Sprintf("%x", sha256.Sum256([]byte("musicbrainz\x00"+r.Group.ID)))}}
		wantMatch(t, DecideAlbum(e, "tag_id", []sources.Release{r}), "no_usable_candidates", "suppressed")
	})
}

// MusicBrainz 用 [none]、none 等写法表示没有目录号，不构成反证；真实目录号照常比较。
func TestPlaceholderCatalogNumberIsNotEvidence(t *testing.T) {
	for _, number := range []string{"[none]", "none", "N/A", "[no label]"} {
		e, r := pairedAlbum(5)
		r.Labels[0].CatalogNumber = number
		wantSoftAlbumMatch(t, DecideAlbum(e, "search", []sources.Release{r}), "release", r.ID)
	}
}
