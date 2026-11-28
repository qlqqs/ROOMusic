package program

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestAlbumNameFallbackAfterISRC(t *testing.T) {
	for _, tc := range []struct {
		name string
		hit  bool
	}{
		{"未收录编号后按名字匹配", false},
		{"编号找到不同时长版本时停在冲突", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := b3Album(3)
			e.Tracks[0].CueISRC = "USABC2300001"
			r.Complete = true
			wrong := r
			wrong.ID = "different-edition"
			wrong.Media = slices.Clone(r.Media)
			wrong.Media[0].Tracks = slices.Clone(r.Media[0].Tracks)
			longer := int64(106000)
			wrong.Media[0].Tracks[0].LengthMS = &longer
			f := &programSearchProbe{
				releasesFor: func(curation.ReleaseSearch) []sources.Release { return []sources.Release{r} },
				recordingsFor: func(q curation.RecordingSearch) []sources.Recording {
					if !slices.Equal(q.ISRCs, []string{e.Tracks[0].CueISRC}) {
						t.Errorf("查询 ISRC %v，期望 %s", q.ISRCs, e.Tracks[0].CueISRC)
					}
					if tc.hit {
						return []sources.Recording{{ID: "rec1", ISRCs: q.ISRCs, Releases: []sources.Release{wrong}}}
					}
					return nil
				},
			}
			got, err := Match(t.Context(), e, f, f)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"isrc:USABC2300001"}
			if tc.hit {
				wantMatch(t, got, "uncertain", "duration_mismatch")
				if got.Method != "isrc" || got.Release != nil {
					t.Fatalf("编号冲突应保留 ISRC 方法，实际 %s / %v", got.Method, got.Release)
				}
			} else {
				want = append(want, "search:合成专辑/乐队//3///")
				wantMatch(t, got, "matched")
				if got.Method != "search" || got.Level != "release" || got.Release == nil || got.Release.ID != r.ID {
					t.Fatalf("名字查询应认到目标版本，实际 %+v", got)
				}
			}
			if !slices.Equal(f.calls, want) {
				t.Fatalf("查询顺序 %v，期望 %v", f.calls, want)
			}
		})
	}
}

func TestAlbumNameFallbackAfterISRCConflict(t *testing.T) {
	for _, tc := range []struct {
		name, searchResult                  string
		missingName, truncated              bool
		wantLevel, wantStatus, wantConflict string
	}{
		{name: "ISRC 分散后名字命中只认组", searchResult: "matched", wantLevel: "release_group"},
		{name: "ISRC 分散后名字查询无候选", wantStatus: "conflict", wantConflict: "isrc_spread"},
		{name: "ISRC 分散且缺少专辑名", missingName: true, wantStatus: "conflict", wantConflict: "isrc_spread"},
		{name: "ISRC 分散后名字候选核对未通过", searchResult: "track_count", wantStatus: "conflict", wantConflict: "isrc_spread"},
		{name: "ISRC 分散后采用名字查询的跨组冲突", searchResult: "different_release_groups", wantStatus: "conflict", wantConflict: "different_release_groups"},
		{name: "ISRC 截断后名字命中认到确切版本", truncated: true, searchResult: "matched", wantLevel: "release"},
		{name: "ISRC 截断后名字候选核对未通过", truncated: true, searchResult: "track_count", wantStatus: "unmatched"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, target := b3Album(2)
			target.Complete = true
			if tc.missingName {
				e.Title = ""
			}
			isrcs := []string{"USABC2300001", "USABC2300002"}
			recordings := []sources.Recording{
				{ID: "recording-a", ISRCs: isrcs[:1], Releases: []sources.Release{{ID: "edition-a"}}},
				{ID: "recording-b", ISRCs: isrcs[1:], Releases: []sources.Release{{ID: "edition-b"}}},
			}
			wantPrior := "isrc_spread"
			if tc.truncated {
				for i := range 24 {
					recordings[0].Releases = append(recordings[0].Releases, sources.Release{ID: fmt.Sprintf("other-edition-%d", i)})
				}
				wantPrior = "list_truncated"
			}
			for i, code := range isrcs {
				e.Tracks[i].CueISRC = code
			}
			target.Media[0].Tracks[1].ISRCs = isrcs[1:]
			nameQueried := false
			f := &programSearchProbe{
				recordingsFor: func(q curation.RecordingSearch) []sources.Recording {
					if !slices.Equal(q.ISRCs, isrcs) {
						t.Fatalf("查询 ISRC %v，期望 %v", q.ISRCs, isrcs)
					}
					return recordings
				},
				releasesFor: func(q curation.ReleaseSearch) []sources.Release {
					if q.Title != target.Title || q.Artist != e.Artist {
						t.Fatalf("名字查询应使用合成专辑名和艺人，实际 %+v", q)
					}
					nameQueried = true
					switch tc.searchResult {
					case "matched":
						return []sources.Release{target}
					case "track_count":
						short := target
						short.ID = "short-edition"
						short.Media = slices.Clone(target.Media)
						short.Media[0].Tracks = short.Media[0].Tracks[:1]
						return []sources.Release{short}
					case "different_release_groups":
						other := target
						other.ID, other.Group.ID = "other-edition", "other-group"
						return []sources.Release{target, other}
					}
					return nil
				},
			}

			u := &unit{}
			got, err := matchWithOptions(t.Context(), e, f, f, nil, MatchOptions{retry: &u.matchCursor})
			if err != nil {
				t.Fatal(err)
			}
			if nameQueried != !tc.missingName {
				t.Fatalf("名字查询=%t，缺少专辑名=%t，实际查询 %v", nameQueried, tc.missingName, f.calls)
			}
			prior := u.matchCursor.Truncated
			if nameQueried {
				if prior == nil {
					t.Fatal("名字转查前应保留 ISRC 冲突")
				}
				wantMatch(t, *prior, "uncertain", wantPrior)
			}
			if tc.wantLevel != "" {
				wantID := target.ID
				if tc.wantLevel == "release_group" {
					wantID = target.Group.ID
				}
				wantSoftAlbumMatch(t, got, tc.wantLevel, wantID)
				if got.Method != "search" || got.Rule != "structure" || got.MultipleEditions != (tc.wantLevel == "release_group") {
					t.Fatalf("名字查询应给出 %s 级结构核对结论，实际 %+v", tc.wantLevel, got)
				}
				if tc.wantLevel == "release" && len(got.Pairs) != len(e.Tracks) {
					t.Fatalf("确切版本应逐首对应，实际 %+v", got.Pairs)
				}
				return
			}

			if tc.searchResult != "" {
				wantMatch(t, got, "uncertain", tc.searchResult)
				if got.Method != "search" || len(got.Candidates) == 0 {
					t.Fatalf("结案前应有名字查询候选及核对结果，实际 %+v", got)
				}
			}
			out, err := (&Worker{}).concludeMatch(t.Context(), u, e, got)
			if err != nil {
				t.Fatal(err)
			}
			var wantConflicts []string
			if tc.wantConflict != "" {
				wantConflicts = []string{tc.wantConflict}
			}
			if out.status != tc.wantStatus || !slices.Equal(out.resultConflicts(), wantConflicts) {
				t.Fatalf("结案状态 %s、冲突 %v，期望 %s、%v", out.status, out.resultConflicts(), tc.wantStatus, wantConflicts)
			}
			if tc.wantConflict != "isrc_spread" {
				if out.match.Method != "search" || !reflect.DeepEqual(out.match.Candidates, got.Candidates) ||
					!reflect.DeepEqual(out.match.Snapshot, got.Snapshot) {
					t.Fatalf("应保留名字查询的候选和快照，实际 %+v", out.match)
				}
				return
			}

			got = out.match
			if got.Method != "isrc" || got.Release != nil {
				t.Fatalf("应保留 ISRC 判定且无选定版本，实际 %+v", got)
			}
			if prior != nil && (!reflect.DeepEqual(got.Candidates, prior.Candidates) || !reflect.DeepEqual(got.Snapshot, prior.Snapshot)) {
				t.Fatalf("应保留转查前的 ISRC 候选和快照，实际 %+v", got)
			}
			var candidateIDs []string
			for _, c := range got.Candidates {
				candidateIDs = append(candidateIDs, c.ExternalID)
			}
			if want := []string{"edition-a", "edition-b"}; !slices.Equal(candidateIDs, want) {
				t.Fatalf("候选 %v，期望保留 %v", candidateIDs, want)
			}
			snapshot := got.Snapshot
			wantRecordings := map[string]map[string]bool{
				e.Tracks[0].ID: {"recording-a": true},
				e.Tracks[1].ID: {"recording-b": true},
			}
			if snapshot.Method != "isrc" || !snapshot.CandidateSetComplete || !reflect.DeepEqual(snapshot.RecordingIDs, wantRecordings) {
				t.Fatalf("应保留 ISRC 快照和录音对应，实际 %+v", snapshot)
			}
			if len(snapshot.Pages) != 1 || snapshot.Pages[0].Kind != "isrc" ||
				!reflect.DeepEqual(snapshot.Pages[0].Query, isrcs) ||
				!slices.Equal(snapshot.Pages[0].IDs, []string{"recording-a", "recording-b"}) {
				t.Fatalf("应保留原 ISRC 查询页，实际 %+v", snapshot.Pages)
			}
		})
	}
}

func TestAlbumRegionalBarcodeRequiresMatchingTracks(t *testing.T) {
	for _, name := range []string{"仅条码不同", "曲数不同", "曲序不同", "真实曲名不同", "ISRC 不同", "缺少本地曲目对应的 ISRC", "其中一首差 6 秒", "不足半数时长可比"} {
		t.Run(name, func(t *testing.T) {
			e, r := pairedAlbum(3)
			r.Barcode = "4006381333931"
			for i := range e.Tracks {
				isrc := fmt.Sprintf("USABC230000%d", i+1)
				e.Tracks[i].CueISRC = isrc
				e.Tracks[i].Authenticity = map[string]metadata.Authenticity{"title": metadata.Real}
				tr := &r.Media[0].Tracks[i]
				tr.Title, tr.ISRCs = e.Tracks[i].Title, []string{isrc}
			}
			tracks := r.Media[0].Tracks
			switch name {
			case "曲数不同":
				r.Media[0].Tracks = tracks[:2]
			case "曲序不同":
				tracks[2].Position = 4
			case "真实曲名不同":
				tracks[2].Title = "另一个版本的曲目"
			case "ISRC 不同":
				tracks[2].ISRCs = []string{"USABC2300009"}
			case "缺少本地曲目对应的 ISRC":
				tracks[2].ISRCs = nil
			case "其中一首差 6 秒":
				length := int64(106000)
				tracks[2].LengthMS = &length
			case "不足半数时长可比":
				tracks[1].LengthMS, tracks[2].LengthMS = nil, nil
			}

			got := DecideAlbum(e, "search", []sources.Release{r})
			if name == "仅条码不同" {
				wantSoftAlbumMatch(t, got, "release", r.ID, "barcode_mismatch")
				if len(got.Pairs) != len(e.Tracks) {
					t.Fatalf("应认到地区版并逐首对应，实际 %+v", got)
				}
				return
			}
			if name == "曲序不同" || name == "真实曲名不同" || name == "缺少本地曲目对应的 ISRC" {
				wantSoftAlbumMatch(t, got, "release_group", r.Group.ID, "barcode_mismatch")
				return
			}
			if got.Status != "uncertain" || !slices.Contains(got.Conflicts, "barcode_mismatch") || got.Release != nil || len(got.Pairs) != 0 {
				t.Fatalf("曲目有差异或缺少佐证时应保留条码冲突，实际 %+v", got)
			}
		})
	}
}

func TestAlbumNameSearchDurationTolerance(t *testing.T) {
	for _, tc := range []struct {
		name     string
		remote   int64
		local    int
		conflict string
	}{
		{"逐首相差四秒", 100000, 104, ""},
		{"恰好五秒", 100000, 105, ""},
		{"六秒超出短曲容差", 100000, 106, "duration_mismatch"},
		{"长曲恰好百分之二", 400000, 408, ""},
		{"长曲超过百分之二", 400000, 409, "duration_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := b3Album(3)
			r.Complete = true
			for i := range e.Tracks {
				e.Tracks[i].DurationSeconds = tc.local
				r.Media[0].Tracks[i].LengthMS = &tc.remote
			}
			f := &programSearchProbe{releasesFor: func(curation.ReleaseSearch) []sources.Release {
				return []sources.Release{r}
			}}
			got, err := Match(t.Context(), e, f, f)
			if err != nil || got.Method != "search" {
				t.Fatalf("名字查询结果 %s，错误 %v", got.Method, err)
			}
			if tc.conflict == "" {
				wantMatch(t, got, "matched")
				if got.Level != "release" || len(got.Pairs) != len(e.Tracks) {
					t.Fatalf("应完成逐轨版本核对，实际 %+v", got)
				}
			} else {
				wantMatch(t, got, "uncertain", tc.conflict)
			}
		})
	}
}

func TestAlbumRegionalBarcodeDifferentArtistAllowsGroupOnly(t *testing.T) {
	e, r := pairedAlbum(5)
	e.Authenticity = map[string]metadata.Authenticity{"title": metadata.Real, "artist": metadata.Real}
	r.Barcode = "4006381333931"
	r.Artists[0] = sources.Credit{Name: "另一支乐队", ArtistID: "other-artist"}
	r.Complete = true
	for i := range e.Tracks {
		isrc := fmt.Sprintf("USABC230000%d", i+1)
		e.Tracks[i].CueISRC = isrc
		e.Tracks[i].Authenticity = map[string]metadata.Authenticity{"title": metadata.Real}
		r.Media[0].Tracks[i].Title = e.Tracks[i].Title
		r.Media[0].Tracks[i].ISRCs = []string{isrc}
	}
	f := &programSearchProbe{
		recordingsFor: func(curation.RecordingSearch) []sources.Recording { return nil },
		releasesFor: func(q curation.ReleaseSearch) []sources.Release {
			if q.Title == e.Title {
				return []sources.Release{r}
			}
			return nil
		},
	}
	got, err := Match(t.Context(), e, f, f)
	if err != nil {
		t.Fatal(err)
	}
	wantSoftAlbumMatch(t, got, "release_group", r.Group.ID, "barcode_mismatch")
}

func TestAlbumNameSearchVariants(t *testing.T) {
	for _, tc := range []struct {
		name, artist, remoteArtist, suffix string
		terms                              []string
		artists                            []string
	}{
		{"英文名和原名", "Jay Chou (周杰倫)", "周杰倫", "", nil, []string{"Jay Chou (周杰倫)", "Jay Chou", "周杰倫"}},
		{"姓和名调换", "Vale, Ada", "Ada Vale", "", nil, []string{"Vale, Ada", "Ada Vale"}},
		{"动画版本", "合成艺人", "合成艺人", " (アニメver.)", nil, []string{"合成艺人", "合成艺人"}},
		{"扫描版本及常用后缀", "合成艺人", "合成艺人", " (纸带限量版) [Anniversary Edition]", []string{"纸带限量版"}, []string{"合成艺人", "合成艺人"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := b3Album(3)
			e.Artist, e.Title, e.ScanVersionTerms = tc.artist, r.Title+tc.suffix, tc.terms
			r.Artists[0].Name, r.Complete = tc.remoteArtist, true
			f := &programSearchProbe{releasesFor: func(q curation.ReleaseSearch) []sources.Release {
				if q.Title == r.Title && q.Artist == tc.remoteArtist {
					return []sources.Release{r}
				}
				return nil
			}}
			got, err := Match(t.Context(), e, f, f)
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			for i, artist := range tc.artists {
				title, count := e.Title, len(e.Tracks)
				if tc.suffix != "" && i == len(tc.artists)-1 {
					title, count = r.Title, 0
				}
				want = append(want, fmt.Sprintf("search:%s/%s//%d///", title, artist, count))
			}
			if !slices.Equal(f.calls, want) {
				t.Fatalf("查询顺序 %v，期望 %v", f.calls, want)
			}
			wantMatch(t, got, "matched")
			if got.Level != "release" || got.Release == nil || got.Release.ID != r.ID {
				t.Fatalf("变体查询应认到目标版本，实际 %+v", got)
			}
		})
	}
}

func TestRelaxedTitlePreservesUnrecognizedSubtitleAndNumbers(t *testing.T) {
	for _, tc := range []struct {
		title, want string
		terms       []string
	}{
		{"合成专辑 (真实副标题) [FLAC]", "合成专辑 (真实副标题)", nil},
		{"合成专辑 (2026)", "合成专辑 (2026)", []string{"2026"}},
		{"合成专辑 Special Edition 前传", "合成专辑 Special Edition 前传", nil},
		{"合成专辑 - Special Edition", "合成专辑", nil},
		{"合成专辑 [Instrumental Edition]", "合成专辑", nil},
		{"合成专辑 （Clean Version）", "合成专辑", nil},
	} {
		t.Run(tc.title, func(t *testing.T) {
			if got := relaxedTitle(tc.title, tc.terms...); got != tc.want {
				t.Fatalf("放宽后标题 %q，期望 %q", got, tc.want)
			}
		})
	}
}

type round2PageFinder struct {
	programSearchProbe
	queries []curation.ReleaseSearch
	page    func(curation.ReleaseSearch) curation.ReleasePage
}

func (f *round2PageFinder) SearchReleasePage(_ context.Context, q curation.ReleaseSearch) (curation.ReleasePage, error) {
	f.queries = append(f.queries, q)
	return f.page(q), nil
}

func TestAlbumNameSearchNarrowsAndPaginates(t *testing.T) {
	for _, tc := range []struct {
		name      string
		total     int
		offsets   []int
		badPage   string
		truncated bool
	}{
		{"收窄到一页", 1, []int{0}, "", false},
		{"162 条且目标在第二页", 162, []int{0, 100}, "", false},
		{"目标在第三页", 230, []int{0, 100, 200}, "", false},
		{"到达三页上限", 301, []int{0, 100, 200}, "", true},
		{"候选跨页重复", 162, []int{0, 100}, "duplicate", true},
		{"响应偏移不连续", 162, []int{0, 100}, "offset", true},
		{"响应总数变化", 162, []int{0, 100}, "count", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := b3Album(3)
			e.Year, r.Complete = 1998, true
			f := &round2PageFinder{page: func(q curation.ReleaseSearch) curation.ReleasePage {
				total, offset := tc.total, q.Offset
				if q.Year == 0 {
					total = 162
				}
				n := min(100, total-offset)
				rows := make([]sources.Release, n)
				counts := make(map[string]curation.ReleaseCounts, n)
				differentCount := 4
				for i := range rows {
					rows[i] = sources.Release{ID: fmt.Sprintf("candidate-%03d", offset+i)}
					counts[rows[i].ID] = curation.ReleaseCounts{Total: &differentCount}
				}
				if q.Year != 0 && offset+n == total {
					rows[n-1] = r
				}
				if offset == 100 {
					switch tc.badPage {
					case "duplicate":
						rows[0].ID = "candidate-000"
					case "offset":
						offset++
					case "count":
						total++
					}
				}
				return curation.ReleasePage{Items: rows, Counts: counts, PageInfo: curation.PageInfo{
					Count: &total, Offset: &offset, Limit: 100, Returned: n, Complete: offset == 0 && total == n,
				}}
			}}
			got, err := Match(t.Context(), e, f, f)
			if err != nil {
				t.Fatal(err)
			}
			strict := curation.ReleaseSearch{Title: e.Title, Artist: e.Artist, TrackCount: len(e.Tracks)}
			want := []curation.ReleaseSearch{strict}
			for _, offset := range tc.offsets {
				q := strict
				q.Year, q.Offset = e.Year, offset
				want = append(want, q)
			}
			if !reflect.DeepEqual(f.queries, want) {
				t.Fatalf("分页查询 %+v，期望 %+v", f.queries, want)
			}
			if tc.truncated {
				wantMatch(t, got, "uncertain", "list_truncated")
				if got.Release != nil || len(f.calls) != 0 {
					t.Fatalf("截断时应停止在候选页，实际发行 %v、详情请求 %v", got.Release, f.calls)
				}
				return
			}
			wantMatch(t, got, "matched")
			if got.Level != "release" || got.Release == nil || got.Release.ID != r.ID || len(got.Candidates) != tc.total {
				t.Fatalf("应从完整的 %d 条候选中认到目标版本，实际版本 %v，候选数 %d", tc.total, got.Release, len(got.Candidates))
			}
			if len(got.Snapshot.Pages) != 2 || !got.Snapshot.Pages[1].Complete || got.Snapshot.Pages[1].Returned != tc.total {
				t.Fatalf("快照应保存收窄前查询和收窄后的完整候选，实际页数 %d", len(got.Snapshot.Pages))
			}
		})
	}
}
