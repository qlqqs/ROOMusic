package catalog

import (
	"crypto/md5"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
)

func TestPostgreSQLLibraryTrackSortingAndPagination(t *testing.T) {
	f := newPlacementFixture(t)
	original := f.release("Beta Album")
	remaster := f.release("Alpha Album")
	f.exec(`UPDATE releases SET group_id=$1::uuid,created_at='2026-02-01' WHERE id=$2::uuid`, original.groupID, remaster.releaseID)
	f.exec(`UPDATE releases SET created_at='2026-01-01' WHERE id=$1::uuid`, original.releaseID)

	first := f.track(original, "Echo", "present", 120)
	second := f.track(original, "Echo", "present", 120)
	version := f.track(remaster, "Echo", "present", 120)
	duet := f.track(remaster, "Verse", "present", 120)
	blank := f.track(original, "Outro", "present", 120)
	f.track(remaster, "Intro", "missing", 120)
	f.exec(`UPDATE tracks SET artist='Alpha',sort_position=2 WHERE id=ANY($1::uuid[])`, []string{first, second, version})
	f.exec(`UPDATE tracks SET artist='Zulu / Aaron',sort_position=1 WHERE id=$1::uuid`, duet)
	f.exec(`UPDATE tracks SET artist='',sort_position=1 WHERE id=$1::uuid`, blank)
	publishSearchFixture(t, f)

	// 新增的两条曲目保留有效字段，搜索投影还未生成。
	unprojected := f.track(original, "Aardvark", "present", 120)
	unprojectedSecond := f.track(original, "Another", "present", 120)
	f.exec(`UPDATE tracks SET artist='Beta',sort_position=3 WHERE id=ANY($1::uuid[])`, []string{unprojected, unprojectedSecond})
	testsupport.RefreshFieldLayers(t, f.database, original.releaseID)

	echoes := []string{first, second, version}
	slices.Sort(echoes)
	originalTies := []string{first, second}
	slices.Sort(originalTies)
	unprojectedTies := []string{unprojected, unprojectedSecond}
	slices.Sort(unprojectedTies)

	for _, tc := range []struct {
		sort string
		want []string
	}{
		{LibraryTrackSortTitle, append(append(echoes, blank, duet), unprojectedTies...)},
		{LibraryTrackSortAddedAtDesc, append(append([]string{duet, version, blank}, originalTies...), unprojectedTies...)},
		{LibraryTrackSortArtist, append(append(append([]string{blank, version}, originalTies...), unprojectedTies...), duet)},
	} {
		t.Run(tc.sort, func(t *testing.T) {
			const size = 2
			for page := 1; page <= 5; page++ {
				start := min((page-1)*size, len(tc.want))
				items := requireLibraryTrackPage(t, f, LibraryTrackParams{Sort: tc.sort, Page: page, PageSize: size},
					int64(len(tc.want)), tc.want[start:min(start+size, len(tc.want))])
				for _, item := range items {
					releaseID := original.releaseID
					if item.TrackID == version || item.TrackID == duet {
						releaseID = remaster.releaseID
					}
					if !item.Present || item.GroupID != original.groupID || item.Release.ID != releaseID {
						t.Errorf("曲目 %s 的在场状态或发行归属错误，实际为 %+v", item.TrackID, item)
					}
				}
			}
		})
	}
}

func TestPostgreSQLLibraryTrackAddedAtUsesSourceCreatedAt(t *testing.T) {
	f := newPlacementFixture(t)
	olderRelease := f.release("First Album")
	newerRelease := f.release("Second Album")
	f.exec(`UPDATE releases SET created_at='2026-01-01T00:00:00Z' WHERE id=$1::uuid`, olderRelease.releaseID)
	f.exec(`UPDATE releases SET created_at='2026-02-01T00:00:00Z' WHERE id=$1::uuid`, newerRelease.releaseID)

	second := f.track(olderRelease, "Echo Alpha", "present", 120)
	first := f.track(olderRelease, "Echo Zulu", "present", 120)
	fallback := f.track(newerRelease, "Echo Beta", "present", 120)
	oldest := f.track(newerRelease, "Echo Gamma", "present", 120)
	unmatched := f.track(newerRelease, "Unmatched", "present", 120)
	f.exec(`UPDATE tracks SET source_created_at='2026-03-01T00:00:00Z',sort_position=2 WHERE id=$1::uuid`, second)
	f.exec(`UPDATE tracks SET source_created_at='2026-03-01T00:00:00Z',sort_position=1 WHERE id=$1::uuid`, first)
	f.exec(`UPDATE tracks SET source_created_at='2026-01-01T00:00:00Z' WHERE id=$1::uuid`, oldest)
	f.exec(`UPDATE tracks SET source_created_at='2026-04-01T00:00:00Z' WHERE id=$1::uuid`, unmatched)
	publishSearchFixture(t, f)

	for _, tc := range []struct {
		name, query string
		want        []string
	}{
		{"列表", "", []string{unmatched, first, second, fallback, oldest}},
		{"关键词", "Echo", []string{first, second, fallback, oldest}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const sort = LibraryTrackSortAddedAtDesc
			items := requireLibraryTrackPage(t, f, LibraryTrackParams{Query: tc.query, Sort: sort, Page: 1, PageSize: 50}, int64(len(tc.want)), tc.want)
			queue, err := f.store.LoadLibraryQueue(t.Context(), LibraryQueueParams{Query: tc.query, Sort: sort, Order: "list"})
			if err != nil {
				t.Fatal(err)
			}
			if got, list := libraryTrackSummaryIDs(queue.Items), libraryTrackSummaryIDs(items); !slices.Equal(got, list) {
				t.Errorf("播放全部队列为 %v，列表顺序为 %v", got, list)
			}
		})
	}
}

func TestPostgreSQLLibraryTrackSearch(t *testing.T) {
	f := newPlacementFixture(t)
	original := f.release("Original Pressing")
	f.track(original, "Original Anthem", "present", 120)
	remaster := f.release("Night Edition")
	f.exec(`UPDATE releases SET group_id=$1::uuid WHERE id=$2::uuid`, original.groupID, remaster.releaseID)
	f.exec(`UPDATE release_groups SET default_release_id=$1::uuid WHERE id=$2::uuid`, original.releaseID, original.groupID)
	multiHit := f.track(remaster, "Jay Chou", "present", 120)
	sibling := f.track(remaster, "Hidden River", "present", 120)
	f.track(remaster, "Jay Chou Absent", "missing", 120)
	f.exec(`UPDATE tracks SET artist='周杰倫 / Jay Chou Quartet' WHERE id=$1::uuid`, multiHit)
	testsupport.RefreshFieldLayers(t, f.database)

	for _, mode := range []string{"legacy", "normalized"} {
		if mode == "normalized" {
			publishArtistReadFixture(t, f)
			// 核实同一首曲目确实同时拥有可传播的别名、标题和艺人原文命中。
			var aliasHit bool
			if err := f.database.QueryRowContext(t.Context(), `SELECT EXISTS(
 SELECT FROM artist_search_names n JOIN artist_effective_credits e ON e.artist_id=n.artist_id
 WHERE e.track_id=$1::uuid AND n.original_value='Jay Chou')`, multiHit).Scan(&aliasHit); err != nil || !aliasHit {
				t.Fatalf("多重命中夹具缺少别名署名，存在 %t，错误 %v", aliasHit, err)
			}
		}
		state, err := f.store.LoadCatalogState(t.Context())
		if err != nil || state.SearchMode != mode {
			t.Fatalf("搜索模式为 %q，期望 %q，错误 %v", state.SearchMode, mode, err)
		}
		t.Run(mode, func(t *testing.T) {
			for _, sort := range []string{LibraryTrackSortTitle, LibraryTrackSortAddedAtDesc, LibraryTrackSortArtist} {
				for _, tc := range []struct {
					query string
					want  []string
				}{
					{"Night Edition", []string{multiHit, sibling}},
					{"Hidden River", []string{sibling}},
					{"Jay Chou", []string{multiHit}},
					{"Absent", []string{}},
				} {
					t.Run(sort+"/"+tc.query, func(t *testing.T) {
						items := requireLibraryTrackPage(t, f, LibraryTrackParams{Query: tc.query, Sort: sort, Page: 1, PageSize: 50}, int64(len(tc.want)), nil)
						got := libraryTrackSummaryIDs(items)
						want := slices.Clone(tc.want)
						slices.Sort(got)
						slices.Sort(want)
						if !slices.Equal(got, want) {
							t.Errorf("命中曲目为 %v，期望 %v", got, want)
						}
					})
				}
			}
		})
	}
}

// 不带筛选词的总数和播放全部的总数越过 1,000 仍精确；带筛选词的列表只给下界，按多取的一行判断下一页。
func TestPostgreSQLLibraryTrackExactSearchTotal(t *testing.T) {
	f := newPlacementFixture(t)
	release := f.release("Common Edition")
	insertLibraryTrackSeries(f, release, 1002)
	f.track(release, "Missing", "missing", 120)
	publishSearchFixture(t, f)

	for _, tc := range []struct {
		query, relation string
		total           int64
	}{{"", "eq", 1002}, {"Common Edition", "gte", 1000}} {
		t.Run("query="+tc.query, func(t *testing.T) {
			for _, page := range []struct {
				number, items int
				more          bool
			}{{10, 100, true}, {11, 2, false}, {12, 0, false}} {
				got, err := f.store.ListLibraryTracks(t.Context(), LibraryTrackParams{Query: tc.query, Page: page.number, PageSize: 100})
				want := SearchPagination{Page: page.number, PageSize: 100, Total: tc.total, TotalRelation: tc.relation, HasMore: page.more}
				if err != nil || got.SearchPagination != want || got.Items == nil || len(got.Items) != page.items {
					t.Errorf("第 %d 页分页 %+v、%d 项，期望 %+v、%d 项，错误 %v", page.number, got.SearchPagination, len(got.Items), want, page.items, err)
				}
			}
			queue, err := f.store.LoadLibraryQueue(t.Context(), LibraryQueueParams{Query: tc.query})
			if err != nil || queue.Total != 1002 || queue.Returned != 1002 || queue.Truncated {
				t.Errorf("播放全部总数 %d、返回 %d、截断 %v，期望精确的 1,002，错误 %v", queue.Total, queue.Returned, queue.Truncated, err)
			}
		})
	}
}

func TestPostgreSQLLibraryQueue(t *testing.T) {
	f := newPlacementFixture(t)
	release := f.release("Queue Album")
	insertLibraryTrackSeries(f, release, 10001)
	f.track(release, "Missing", "missing", 120)
	testsupport.RefreshFieldLayers(t, f.database)
	ctx := t.Context()

	const sort = LibraryTrackSortAddedAtDesc
	list, err := f.store.LoadLibraryQueue(ctx, LibraryQueueParams{Sort: sort})
	if err != nil {
		t.Fatal(err)
	}
	requireLibraryQueueLimit(t, list, "list", nil)
	listIDs := libraryTrackSummaryIDs(list.Items)
	for page := 1; page <= 3; page++ {
		const size = 50
		start := (page - 1) * size
		requireLibraryTrackPage(t, f, LibraryTrackParams{Sort: sort, Page: page, PageSize: size}, 10001, listIDs[start:start+size])
	}
	wantList := make([]string, 10001)
	for i := range wantList {
		wantList[i] = fmt.Sprintf("f0000000-0000-4000-8000-%012d", i+1)
	}
	if !slices.Equal(listIDs, wantList[:10000]) {
		t.Fatal("顺序队列未按添加时间与曲序取前 10,000 首")
	}

	loadRandom := func(seed string) []string {
		t.Helper()
		queue, err := f.store.LoadLibraryQueue(ctx, LibraryQueueParams{Sort: sort, Order: "random", Seed: &seed})
		if err != nil {
			t.Fatal(err)
		}
		requireLibraryQueueLimit(t, queue, "random", &seed)
		return libraryTrackSummaryIDs(queue.Items)
	}
	firstSeed := "b0000000-0000-4000-8000-000000000001"
	secondSeed := "b0000000-0000-4000-8000-000000000002"
	first, again, other := loadRandom(firstSeed), loadRandom(firstSeed), loadRandom(secondSeed)
	if !slices.Equal(first, again) || slices.Equal(first, other) {
		t.Error("同 seed 应稳定复现，异 seed 应产生不同顺序")
	}

	for _, trial := range []struct {
		seed string
		got  []string
	}{{firstSeed, first}, {secondSeed, other}} {
		want := slices.Clone(wantList)
		digests := make(map[string][md5.Size]byte, len(want))
		for _, id := range want {
			digests[id] = md5.Sum([]byte(trial.seed + ":" + id))
		}
		slices.SortFunc(want, func(a, b string) int {
			left, right := digests[a], digests[b]
			if cmp := slices.Compare(left[:], right[:]); cmp != 0 {
				return cmp
			}
			return strings.Compare(a, b)
		})
		tail := wantList[len(wantList)-1]
		if want[10000] == tail {
			t.Fatalf("种子 %s 未覆盖顺序队列截断位置之后的曲目", trial.seed)
		}
		if !slices.Equal(trial.got, want[:10000]) {
			t.Errorf("种子 %s 的结果未在全部 10,001 个候选中按散列排序后截断", trial.seed)
		}
	}
}

func insertLibraryTrackSeries(f *placementFixture, release placementRelease, count int) {
	f.t.Helper()
	f.exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,duration_seconds)
 SELECT ('f0000000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid,$1::uuid,n,'Track '||lpad(n::text,5,'0'),'Artist',1,$2::uuid,
 'library-track/'||n||'.flac','present',now(),'physical',120 FROM generate_series(1,$3::int) n`, release.mediumID, f.rootID, count)
}

func requireLibraryTrackPage(t *testing.T, f *placementFixture, params LibraryTrackParams, total int64, wantIDs []string) []TrackSummary {
	t.Helper()
	got, err := f.store.ListLibraryTracks(t.Context(), params)
	if err != nil {
		t.Fatalf("读取排序 %q、搜索 %q、第 %d 页失败：%v", params.Sort, params.Query, params.Page, err)
	}
	if got.Total != total || got.Items == nil {
		t.Fatalf("total 为 %d，期望 %d，items == nil 为 %t", got.Total, total, got.Items == nil)
	}
	if wantIDs != nil {
		if ids := libraryTrackSummaryIDs(got.Items); !slices.Equal(ids, wantIDs) {
			t.Errorf("第 %d 页曲目为 %v，期望 %v", params.Page, ids, wantIDs)
		}
	}
	return got.Items
}

func libraryTrackSummaryIDs(items []TrackSummary) []string {
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.TrackID
	}
	return ids
}

func requireLibraryQueueLimit(t *testing.T, queue LibraryQueue, order string, seed *string) {
	t.Helper()
	if queue.Order != order || queue.Total != 10001 || queue.Returned != 10000 || queue.Limit != 10000 || !queue.Truncated || len(queue.Items) != 10000 {
		t.Fatalf("队列元数据错误，order=%q total=%d returned=%d limit=%d truncated=%t len=%d",
			queue.Order, queue.Total, queue.Returned, queue.Limit, queue.Truncated, len(queue.Items))
	}
	if (queue.Seed == nil) != (seed == nil) || (seed != nil && *queue.Seed != *seed) {
		t.Errorf("队列 seed 错误，实际 %v，期望 %v", queue.Seed, seed)
	}
}
