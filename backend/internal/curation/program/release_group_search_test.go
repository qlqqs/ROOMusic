package program

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type groupSearchProbe struct {
	round2PageFinder
	groups       []sources.ReleaseGroupSummary
	editions     map[string]curation.ReleaseGroupDetails
	groupPage    func(curation.ReleaseGroupSearch) curation.ReleaseGroupPage
	groupQueries []curation.ReleaseGroupSearch
	groupReads   []string
}

func (f *groupSearchProbe) SearchReleaseGroupPage(_ context.Context, q curation.ReleaseGroupSearch) (curation.ReleaseGroupPage, error) {
	f.groupQueries = append(f.groupQueries, q)
	if f.groupPage != nil {
		return f.groupPage(q), nil
	}
	return curation.ReleaseGroupPage{Items: f.groups, PageInfo: curation.PageInfo{Complete: true}}, nil
}

func (f *groupSearchProbe) ReleaseGroupDetails(_ context.Context, id string) (curation.ReleaseGroupDetails, error) {
	f.groupReads = append(f.groupReads, id)
	return f.editions[id], nil
}

func (f *groupSearchProbe) addGroup(id, title string, r sources.Release, editions, tracks int) {
	f.groups = append(f.groups, sources.ReleaseGroupSummary{ID: id, Title: title, Artists: r.Artists})
	group := curation.ReleaseGroupDetails{ID: id, Complete: true}
	for i := range editions {
		detail := r
		detail.ID, detail.Group.ID, detail.Group.Title, detail.Complete = fmt.Sprintf("%s-%03d", id, i+1), id, title, true
		f.releases[detail.ID] = detail
		summary := detail
		summary.Media = []sources.Medium{{Position: 1, TrackCount: tracks, Format: "CD"}}
		summary.Complete = false
		group.Editions = append(group.Editions, summary)
	}
	f.editions[id] = group
}

func newGroupSearchProbe() *groupSearchProbe {
	f := &groupSearchProbe{editions: map[string]curation.ReleaseGroupDetails{}}
	f.releases = map[string]sources.Release{}
	f.page = func(q curation.ReleaseSearch) curation.ReleasePage {
		if q.Title == "" || q.TrackCount == 0 {
			return curation.ReleasePage{PageInfo: curation.PageInfo{Complete: true}}
		}
		total, offset := 301, q.Offset
		rows := make([]sources.Release, 100)
		for i := range rows {
			rows[i].ID = fmt.Sprintf("name-%03d", offset+i)
		}
		return curation.ReleasePage{Items: rows, PageInfo: curation.PageInfo{Count: &total, Offset: &offset, Limit: 100, Returned: len(rows)}}
	}
	return f
}

func TestAlbumGroupFallback341StopsAfterTwoEditions(t *testing.T) {
	for _, preferCatalog := range []bool{false, true} {
		name := "150版按来源顺序读两版"
		if preferCatalog {
			name = "本地目录号和厂牌命中第120版先读_仍只认组"
		}
		t.Run(name, func(t *testing.T) {
			e, r := b3Album(12)
			e.Year = 2002
			f := newGroupSearchProbe()
			f.addGroup("album", e.Title, r, 150, 12)
			wantReads := []string{"release:album-001", "release:album-002"}
			if preferCatalog {
				e.CatalogNumber, e.Label = "H.0/11", "雨林"
				e.Authenticity = map[string]metadata.Authenticity{"catalog_number": metadata.Real, "label": metadata.Real}
				preferred := f.editions["album"].Editions[119]
				preferred.Labels = []sources.Label{{Name: "雨林音乐制作有限公司", CatalogNumber: "H-011"}}
				f.editions["album"].Editions[119] = preferred
				detail := f.releases[preferred.ID]
				detail.Labels = preferred.Labels
				f.releases[preferred.ID] = detail
				// 另一版没有目录号，足以核实形态和曲目，也没有反证。
				other := f.releases["album-001"]
				other.Labels = nil
				f.releases[other.ID] = other
				wantReads = []string{"release:album-120", "release:album-001"}
			}
			got, err := Match(t.Context(), e, f, f)
			if err != nil {
				t.Fatal(err)
			}
			wantMatch(t, got, "matched")
			if got.Level != "release_group" || got.GroupID != "album" || !got.MultipleEditions || !got.reviewEdition() ||
				got.Release != nil || got.Method != "search" || got.FoundViaHint || got.Snapshot.CandidateSetComplete {
				t.Fatalf("设计 3.4.1：两版通过应认组、保留版本存疑及程序来源，得到 %+v", got)
			}
			if !slices.Equal(f.calls, wantReads) || !slices.Equal(f.groupReads, []string{"album"}) ||
				!slices.Equal(f.groupQueries, []curation.ReleaseGroupSearch{{Title: e.Title, Artist: e.Artist}}) {
				t.Fatalf("逐版读取 = %v，期望 %v；组查询 = %v，组清单 = %v", f.calls, wantReads, f.groupQueries, f.groupReads)
			}
			var names []curation.ReleaseSearch
			for _, q := range f.queries {
				if q.Title != "" {
					names = append(names, q)
				}
			}
			wantQueries := []curation.ReleaseSearch{
				{Title: e.Title, Artist: e.Artist, TrackCount: 12},
				{Title: e.Title, Artist: e.Artist, TrackCount: 12, Year: 2002},
				{Title: e.Title, Artist: e.Artist, TrackCount: 12, Year: 2002, Offset: 100},
				{Title: e.Title, Artist: e.Artist, TrackCount: 12, Year: 2002, Offset: 200},
			}
			if !reflect.DeepEqual(names, wantQueries) {
				t.Fatalf("应先收窄发行名字查询并翻满三页，查询 = %+v", names)
			}
			var kinds []string
			for _, page := range got.Snapshot.Pages {
				kinds = append(kinds, page.Kind)
				switch page.Kind {
				case "release_truncated":
					if page.Complete || len(page.Parts) != 3 || len(page.IDs) != 300 {
						t.Fatalf("快照应保留未读全的三个发行分页：%+v", page.PageInfo)
					}
				case "release_group":
					if !page.Complete || !slices.Equal(page.IDs, []string{"album"}) {
						t.Fatalf("快照应保留完整的发行组查询：%+v", page)
					}
				case "release_group_editions":
					if !page.Complete || page.Query != "album" || len(page.IDs) != 150 {
						t.Fatalf("快照应保留 150 版完整清单，组 %v，版本 %d", page.Query, len(page.IDs))
					}
				}
			}
			if !slices.Equal(kinds[len(kinds)-4:], []string{"release_broad", "release_truncated", "release_group", "release_group_editions"}) {
				t.Fatalf("快照页 = %v", kinds)
			}
		})
	}
}

// 版本上百的专辑，本地年份没有对应版本：收窄后没有结果时仍按发行组继续查。
func TestAlbumNarrowedToNothingStillSearchesGroup(t *testing.T) {
	for _, year := range []int{2001, 1979} {
		t.Run(fmt.Sprint(year), func(t *testing.T) {
			e, r := b3Album(12)
			e.Year = year
			f := newGroupSearchProbe()
			f.addGroup("album", e.Title, r, 150, 12)
			f.page = func(q curation.ReleaseSearch) curation.ReleasePage {
				total, offset := 130, q.Offset
				if q.Title == "" || q.TrackCount == 0 || q.Year == 1979 {
					total = 0
				}
				rows := make([]sources.Release, min(100, max(0, total-offset)))
				for i := range rows {
					rows[i].ID = fmt.Sprintf("name-%03d", offset+i)
				}
				return curation.ReleasePage{Items: rows, PageInfo: curation.PageInfo{Count: &total, Offset: &offset, Limit: 100, Returned: len(rows), Complete: total == len(rows)}}
			}
			got, err := Match(t.Context(), e, f, f)
			if err != nil {
				t.Fatal(err)
			}
			if year == 2001 {
				// 对照：年份有对应版本时翻页读全，行为不变。
				if len(f.groupQueries) != 0 {
					t.Fatalf("收窄后读全了就不查发行组：%+v", f.groupQueries)
				}
				return
			}
			wantMatch(t, got, "matched")
			if got.Level != "release_group" || got.GroupID != "album" || len(f.groupQueries) != 1 {
				t.Fatalf("应改查发行组并认到组，得到 %s/%s，组查询 %+v", got.Level, got.GroupID, f.groupQueries)
			}
			var kinds []string
			for _, page := range got.Snapshot.Pages {
				kinds = append(kinds, page.Kind)
			}
			if !slices.Contains(kinds, "release_narrowed") {
				t.Fatalf("快照应留下收窄后的空页：%v", kinds)
			}
		})
	}
}

func TestAlbumGroupFallback341ShapeAndCompleteness(t *testing.T) {
	for _, tc := range []struct {
		name, status, conflict string
		editionsByGroup        []int
		shapeByGroup           []int
		wantGroups, wantReads  int
	}{
		{"三版读完且只有一版通过", "matched", "", []int{3}, []int{5}, 1, 3},
		{"同名单曲按曲数排除", "matched", "", []int{1, 1}, []int{1, 5}, 2, 1},
		{"两个组形态相符直接冲突", "uncertain", "ambiguous_editions", []int{60, 55}, []int{5, 5}, 2, 0},
		{"放宽后恰好三组", "matched", "", []int{1, 1, 1}, []int{1, 1, 5}, 3, 1},
		{"放宽后四组不读清单", "uncertain", "list_truncated", []int{1, 1, 1, 1}, []int{1, 1, 1, 5}, 0, 0},
		{"组查询未读全", "uncertain", "list_truncated", []int{1}, []int{5}, 0, 0},
		{"首组相符_后组清单未读全", "uncertain", "list_truncated", []int{1, 1}, []int{5, 5}, 2, 0},
		{"没有形态相符版_继续放宽查询", "no_match", "", []int{1, 1}, []int{1, 1}, 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := b3Album(5)
			for i := range r.Media[0].Tracks {
				r.Media[0].Tracks[i].Title = e.Tracks[i].Title
			}
			f := newGroupSearchProbe()
			for i, n := range tc.editionsByGroup {
				f.addGroup(fmt.Sprintf("group-%d", i+1), e.Title+" (Deluxe)", r, n, tc.shapeByGroup[i])
			}
			f.groups = append(f.groups, sources.ReleaseGroupSummary{ID: "different", Title: "异名专辑", Artists: r.Artists})
			switch tc.name {
			case "三版读完且只有一版通过":
				for _, id := range []string{"group-1-002", "group-1-003"} {
					bad := f.releases[id]
					bad.Media = slices.Clone(bad.Media)
					bad.Media[0].Tracks = slices.Clone(bad.Media[0].Tracks)
					length := int64(300000)
					for i := range bad.Media[0].Tracks {
						bad.Media[0].Tracks[i].LengthMS = &length
					}
					f.releases[id] = bad
				}
			case "组查询未读全":
				f.groupPage = func(curation.ReleaseGroupSearch) curation.ReleaseGroupPage {
					total, offset := 200, 0
					return curation.ReleaseGroupPage{Items: f.groups, PageInfo: curation.PageInfo{Count: &total, Offset: &offset, Limit: 100, Returned: len(f.groups)}}
				}
			case "首组相符_后组清单未读全":
				incomplete := f.editions["group-2"]
				incomplete.Complete = false
				f.editions["group-2"] = incomplete
			}
			got, err := Match(t.Context(), e, f, f)
			if err != nil {
				t.Fatal(err)
			}
			if tc.conflict != "" {
				wantMatch(t, got, tc.status, tc.conflict)
			} else {
				wantMatch(t, got, tc.status)
			}
			if len(f.groupReads) != tc.wantGroups || len(f.calls) != tc.wantReads {
				t.Fatalf("按形态过滤后的组清单请求 = %v，详情 = %v", f.groupReads, f.calls)
			}
			switch tc.status {
			case "matched":
				want := fmt.Sprintf("group-%d-001", len(tc.editionsByGroup))
				if got.Level != "release" || got.Release == nil || got.Release.ID != want || got.MultipleEditions || got.Method != "search" {
					t.Fatalf("只有一个版本通过，应认到 %s：%+v", want, got)
				}
			case "no_match":
				if len(f.queries) != 4 || f.queries[3].TrackCount != 0 {
					t.Fatalf("没有相符形态应继续放宽的发行名字查询，结论 %s，查询 = %+v", got.Status, f.queries)
				}
			}
			if tc.conflict == "ambiguous_editions" {
				if len(got.Candidates) != 115 {
					t.Fatalf("完整候选数 = %d，期望 115", len(got.Candidates))
				}
				display := conflictDisplayCandidates(got.Candidates)
				if len(display) != 50 {
					t.Fatalf("结论中的展示候选 = %d，期望 50", len(display))
				}
				for i, row := range display {
					want := fmt.Sprintf("group-%d-%03d", i%2+1, i/2+1)
					if row.ExternalID != want {
						t.Fatalf("候选 %d = %s，期望按组轮流取 %s", i, row.ExternalID, want)
					}
				}
			}
		})
	}
}

type truncatedISRCGroupProbe struct {
	*groupSearchProbe
	recording sources.Recording
}

func (f *truncatedISRCGroupProbe) SearchRecordingPage(context.Context, curation.RecordingSearch) (curation.RecordingPage, error) {
	if f.recording.ID == "" {
		return curation.RecordingPage{}, nil
	}
	return curation.RecordingPage{Items: []sources.Recording{f.recording}}, nil
}

func TestAlbumGroupFallback341OnlyForNameTruncation(t *testing.T) {
	for _, method := range []string{"barcode", "catalog_number", "isrc", "acoustid"} {
		t.Run(method, func(t *testing.T) {
			e, r := b3Album(1)
			f := newGroupSearchProbe()
			var nameQueries int
			f.page = func(q curation.ReleaseSearch) curation.ReleasePage {
				if q.Title != "" {
					nameQueries++
				}
				return curation.ReleasePage{Items: []sources.Release{r}}
			}
			var rf sources.RecordingFinder = f
			var fp *FingerprintStep
			switch method {
			case "barcode":
				e.Barcodes = []string{r.Barcode}
				e.BarcodeAuthenticity = []metadata.Authenticity{metadata.Real}
			case "catalog_number":
				e.CatalogNumber = r.Labels[0].CatalogNumber
			case "isrc":
				const isrc = "USABC2300001"
				e.Tracks[0].Identifiers["isrc"] = []string{isrc}
				rf = &truncatedISRCGroupProbe{f, sources.Recording{ID: "recording", Releases: []sources.Release{r}, ISRCs: []string{isrc}}}
			case "acoustid":
				var releases []sources.FingerprintRelease
				for i := range 101 {
					r.ID = fmt.Sprintf("fingerprint-%03d", i+1)
					releases = append(releases, sources.FingerprintRelease{ID: r.ID})
				}
				fp = &FingerprintStep{
					Prints: b3Prints(func(string) FingerprintStatus { return FingerprintOK }),
					Finder: b3FingerprintFinder(func(string) ([]sources.FingerprintMatch, error) {
						return []sources.FingerprintMatch{{Score: 1, Recordings: []sources.FingerprintRecording{{ID: "acoustid-rec", Releases: releases}}}}, nil
					}),
				}
			}
			got, err := matchWithOptions(t.Context(), e, f, rf, fp, MatchOptions{})
			if err != nil {
				t.Fatal(err)
			}
			wantMatch(t, got, "uncertain", "list_truncated")
			if method == "isrc" || method == "acoustid" {
				if got.Method != method || nameQueries == 0 || len(f.groupQueries) == 0 || len(f.groupReads) != 0 {
					t.Fatalf("名字查询未找到发行组后应恢复 %s 截断：结论 %s，名字查询 %d，组查询 %v/%v", method, got.Method, nameQueries, f.groupQueries, f.groupReads)
				}
			} else if got.Method != method || nameQueries != 0 || len(f.groupQueries) != 0 || len(f.groupReads) != 0 {
				t.Fatalf("设计 3.4.1：%s 截断应停在原步骤，得到 %s，组查询 %v/%v", method, got.Method, f.groupQueries, f.groupReads)
			}
		})
	}
}

func TestAlbumGroupFallback111AfterRecordingTruncation(t *testing.T) {
	for _, method := range []string{"isrc", "acoustid"} {
		t.Run(method, func(t *testing.T) {
			e, remote := b3Album(12)
			e.Year = 2002
			f := newGroupSearchProbe()
			f.addGroup("album", e.Title, remote, 150, 12)
			editions := f.editions["album"].Editions
			var rf sources.RecordingFinder = f
			var fp *FingerprintStep
			wantFingerprint := "not_reached"
			var lookups []string
			if method == "isrc" {
				const isrc = "USABC2300001"
				e.Tracks[0].Identifiers["isrc"] = []string{isrc}
				rf = &truncatedISRCGroupProbe{f, sources.Recording{ID: remote.Media[0].Tracks[0].RecordingID, Releases: editions[:25], ISRCs: []string{isrc}}}
			} else {
				wantFingerprint = "used"
				releases := make([]sources.FingerprintRelease, len(editions))
				for i, r := range editions {
					releases[i] = sources.FingerprintRelease{ID: r.ID, TrackCount: 12}
				}
				recordings := map[string]string{}
				for i, track := range e.Tracks {
					recordings[track.ID] = remote.Media[0].Tracks[i].RecordingID
				}
				fp = &FingerprintStep{
					Prints: b3Prints(func(string) FingerprintStatus { return FingerprintOK }),
					Finder: b3FingerprintFinder(func(id string) ([]sources.FingerprintMatch, error) {
						lookups = append(lookups, id)
						return []sources.FingerprintMatch{{Score: 1, Recordings: []sources.FingerprintRecording{{ID: recordings[id], Releases: releases}}}}, nil
					}),
				}
			}
			got, err := matchWithOptions(t.Context(), e, f, rf, fp, MatchOptions{})
			if err != nil {
				t.Fatal(err)
			}
			wantMatch(t, got, "matched")
			if got.Level != "release_group" || got.GroupID != "album" || !got.MultipleEditions || !got.reviewEdition() ||
				got.Method != "search" || got.FoundViaHint || got.Fingerprint != wantFingerprint ||
				!slices.Equal(f.calls, []string{"release:album-001", "release:album-002"}) ||
				!slices.Equal(f.groupReads, []string{"album"}) || len(f.queries) != 4 ||
				!slices.ContainsFunc(got.Snapshot.Pages, func(p SearchPage) bool { return p.Kind == "release_truncated" }) {
				t.Fatalf("%s 截断后应经名字查询认到组并只读取两版：结论 %s/%s，声纹 %s，查询 %v，详情 %v", method, got.Method, got.Level, got.Fingerprint, f.queries, f.calls)
			}
			if method == "acoustid" && len(lookups) != 4 {
				t.Fatalf("声纹查询 = %v，期望抽样查询四次", lookups)
			}
		})
	}
}

type nameFailureGroupProbe struct {
	*groupSearchProbe
	fail bool
}

func (f *nameFailureGroupProbe) SearchReleasePage(ctx context.Context, q curation.ReleaseSearch) (curation.ReleasePage, error) {
	if f.fail && q.Title != "" {
		return curation.ReleasePage{}, sources.ErrUnavailable
	}
	return f.groupSearchProbe.SearchReleasePage(ctx, q)
}

func TestAlbumNameSearch111AfterFingerprintTruncation(t *testing.T) {
	for _, name := range []string{"命中", "明确冲突", "无候选", "恢复后无候选", "名字不完整", "混合冲突"} {
		t.Run(name, func(t *testing.T) {
			e, r := b3Album(2)
			r.Complete = true
			f := &nameFailureGroupProbe{groupSearchProbe: newGroupSearchProbe()}
			f.page = func(curation.ReleaseSearch) curation.ReleasePage { return editionPage() }
			if name == "命中" || name == "明确冲突" {
				if name == "明确冲突" {
					length := int64(200000)
					for i := range r.Media[0].Tracks {
						r.Media[0].Tracks[i].LengthMS = &length
					}
				}
				f.page = func(curation.ReleaseSearch) curation.ReleasePage { return editionPage(r) }
			}
			var lookups int
			fp := &FingerprintStep{
				Prints: b3Prints(func(string) FingerprintStatus { return FingerprintOK }),
				Finder: b3FingerprintFinder(func(id string) ([]sources.FingerprintMatch, error) {
					lookups++
					offset := 0
					if name == "混合冲突" && id == e.Tracks[1].ID {
						offset = 101
					}
					releases := make([]sources.FingerprintRelease, 101)
					for i := range releases {
						releases[i].ID = fmt.Sprintf("fingerprint-%03d", offset+i)
					}
					return []sources.FingerprintMatch{{Score: 1, Recordings: []sources.FingerprintRecording{{ID: id + "-recording", Releases: releases}}}}, nil
				}),
			}
			if name == "名字不完整" {
				e.ArtistPlaceholder = true
				// 保留识别准入所需的编号，ISRC 查无结果后照常查询声纹。
				const isrc = "USABC2300001"
				e.Tracks[0].Identifiers["isrc"] = []string{isrc}
			}
			cursor := &matchRetry{}
			f.fail = name == "恢复后无候选"
			rf := &truncatedISRCGroupProbe{groupSearchProbe: f.groupSearchProbe}
			got, err := matchWithOptions(t.Context(), e, f, rf, fp, MatchOptions{retry: cursor})
			if f.fail {
				if !errors.Is(err, sources.ErrUnavailable) || cursor.Step != "name" || cursor.Truncated == nil || lookups != 2 {
					t.Fatalf("名字查询失败应记录断点：错误 %v，断点 %+v，声纹查询 %d", err, cursor, lookups)
				}
				data, marshalErr := json.Marshal(cursor)
				if marshalErr != nil {
					t.Fatal(marshalErr)
				}
				cursor = &matchRetry{}
				if err := json.Unmarshal(data, cursor); err != nil {
					t.Fatal(err)
				}
				cursor.resume = cursor.Step
				f.fail = false
				got, err = matchWithOptions(t.Context(), e, f, rf, fp, MatchOptions{retry: cursor})
			}
			if err != nil {
				t.Fatal(err)
			}
			if lookups != 2 || got.Fingerprint != "used" {
				t.Fatalf("应只查询两首声纹并保留其状态：次数 %d，状态 %s", lookups, got.Fingerprint)
			}
			switch name {
			case "命中", "明确冲突":
				if name == "命中" {
					wantMatch(t, got, "matched")
				} else {
					wantMatch(t, got, "uncertain", "duration_mismatch")
				}
				if got.Method != "search" || len(got.Candidates) != 1 || got.Candidates[0].ExternalID != r.ID {
					t.Fatalf("应采用名字查询结论，得到 %+v", got)
				}
			case "无候选", "恢复后无候选":
				wantMatch(t, got, "uncertain", "list_truncated")
				if got.Method != "acoustid" || len(got.Candidates) != 100 || len(f.queries) == 0 ||
					!reflect.DeepEqual(got, *cursor.Truncated) ||
					slices.ContainsFunc(got.Snapshot.Pages, func(p SearchPage) bool { return p.Kind == "release" }) {
					t.Fatalf("应恢复步骤原候选和快照：方法 %s，候选 %d，快照 %+v", got.Method, len(got.Candidates), got.Snapshot)
				}
			default:
				codes := []string{"list_truncated"}
				if name == "混合冲突" {
					codes = append([]string{"acoustid_spread"}, codes...)
				}
				wantMatch(t, got, "uncertain", codes...)
				if got.Method != "acoustid" || len(f.queries) != 0 || cursor.Truncated != nil {
					t.Fatalf("应停在声纹步骤：结论 %s，名字查询 %v", got.Method, f.queries)
				}
			}
		})
	}
}
