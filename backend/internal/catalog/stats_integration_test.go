package catalog

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	statsStatement         = "visible_releases AS MATERIALIZED"
	presentCountStatement  = "count(*) FROM tracks WHERE source_status='present'"
	cachedPresentStatement = "FROM catalog_read_versions WHERE id)," + presentCountStatement
)

// catalogCounts 把两份计数缓存与歌曲页总数放在一起读取和比较。
type catalogCounts struct{ albums, tracks, artists, composers, present, listed int64 }

func readCatalogCounts(t *testing.T, s *Store) catalogCounts {
	t.Helper()
	stats, err := s.CatalogStats(t.Context())
	if err != nil || stats.Artists == nil || stats.Composers == nil {
		t.Fatalf("读取统计 %+v：%v", stats, err)
	}
	present, err := s.PresentTrackCount(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.ListLibraryTracks(t.Context(), LibraryTrackParams{Page: 1, PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	return catalogCounts{stats.Albums, stats.Tracks, *stats.Artists, *stats.Composers, present, page.Total}
}

func newCatalogCountFixture(t *testing.T) (*placementFixture, placementRelease) {
	t.Helper()
	f := newPlacementFixture(t)
	first, second := f.release("第一张"), f.release("第二张")
	for i := range 3 {
		f.track(first, fmt.Sprintf("曲目 %d", i), "present", 180)
	}
	composed := f.track(second, "作品", "present", 180)
	f.track(second, "缺失", "missing", 180)
	f.exec(`INSERT INTO track_credits(track_id,role,name,position) VALUES($1,'composer','作曲甲',1),($1,'composer','作曲乙',2)`, composed)
	publishArtistReadFixture(t, f)
	return f, first
}

func TestPostgreSQLCatalogCountsCachedByRevision(t *testing.T) {
	f, release := newCatalogCountFixture(t)
	s, trace := newTracedStore(t, f)
	expect := func(name string, want catalogCounts, stats, present int) {
		t.Helper()
		trace.reset()
		for range 3 {
			if got := readCatalogCounts(t, s); got != want {
				t.Fatalf("%s：得到 %+v，期望 %+v", name, got, want)
			}
		}
		if got := len(trace.matching(statsStatement)); got != stats {
			t.Errorf("%s：三轮读取执行了 %d 次统计，期望 %d 次", name, got, stats)
		}
		if got := len(trace.matching(presentCountStatement)); got != present {
			t.Errorf("%s：三轮读取执行了 %d 次曲目计数，期望 %d 次", name, got, present)
		}
	}
	// 夹具默认的“艺术家”“专辑艺术家”加两位作曲。
	want := catalogCounts{albums: 2, tracks: 4, artists: 4, composers: 2, present: 4, listed: 4}
	expect("首次读取", want, 1, 1)
	expect("修订号未变", want, 0, 0)

	f.track(release, "新曲目", "present", 180)
	want.tracks, want.present, want.listed = 5, 5, 5
	expect("目录写入后", want, 1, 1)

	revision := func() int64 {
		t.Helper()
		value, err := f.store.catalogRevision(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := revision()
	f.exec(`INSERT INTO artist_overrides(artist_id,redirect_artist_id) VALUES($1,$2)`,
		findArtistReadFixture(t, f, "作曲乙"), findArtistReadFixture(t, f, "作曲甲"))
	if after := revision(); after != before {
		t.Fatalf("艺人重定向改变了 catalog 修订号 %d → %d，不能证明统计也看 indexes", before, after)
	}
	want.artists, want.composers = 3, 1
	expect("艺人重定向后", want, 1, 0)
}

func TestPostgreSQLCatalogCountsShareConcurrentRebuild(t *testing.T) {
	const requests = 8
	f, release := newCatalogCountFixture(t)
	for _, tc := range []struct {
		name, count, revision string
		revisions             int
		read                  func(*Store) (int64, error)
	}{
		// 统计的重建在自己的快照里另读一次修订号。
		{"统计", statsStatement, "SELECT catalog+indexes FROM catalog_read_versions WHERE id", requests + 1, func(s *Store) (int64, error) {
			stats, err := s.CatalogStats(t.Context())
			return stats.Tracks, err
		}},
		{"曲目数", presentCountStatement, "SELECT catalog FROM catalog_read_versions WHERE id", requests, func(s *Store) (int64, error) {
			return s.PresentTrackCount(t.Context())
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, trace := newTracedStore(t, f)
			together := func(name string) {
				t.Helper()
				var want int64
				if err := f.database.QueryRow(`SELECT count(*) FROM tracks WHERE source_status='present'`).Scan(&want); err != nil {
					t.Fatal(err)
				}
				trace.reset()
				release := make(chan struct{})
				trace.setIntercept(func(ctx context.Context, statement string) context.Context {
					if strings.Contains(statement, tc.count) {
						<-release
					}
					return ctx
				})
				defer trace.setIntercept(nil)
				var wg sync.WaitGroup
				for range requests {
					wg.Go(func() {
						if got, err := tc.read(s); err != nil || got != want {
							t.Errorf("%s：得到 %d，期望 %d，错误 %v", name, got, want, err)
						}
					})
				}
				// 计数停住，直到每个请求都读过修订号，确实同时等着。
				for deadline := time.Now().Add(10 * time.Second); len(trace.matching(tc.revision)) < tc.revisions && time.Now().Before(deadline); {
					time.Sleep(time.Millisecond)
				}
				close(release)
				wg.Wait()
				if got := len(trace.matching(tc.count)); got != 1 {
					t.Errorf("%s：%d 个并发请求执行了 %d 次计数，期望 1 次", name, requests, got)
				}
			}
			together("首次构建")
			f.track(release, "又一首", "present", 180)
			together("写入之后")
		})
	}
}

func TestPostgreSQLCatalogCountsKeepValueWhenRebuildFails(t *testing.T) {
	f, release := newCatalogCountFixture(t)
	s, trace := newTracedStore(t, f)
	for _, tc := range []struct {
		name, statement string
		read            func() (int64, error)
	}{
		{"统计", statsStatement, func() (int64, error) {
			stats, err := s.CatalogStats(t.Context())
			return stats.Tracks, err
		}},
		{"曲目数", presentCountStatement, func() (int64, error) { return s.PresentTrackCount(t.Context()) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trace.failOn(tc.statement)
			if got, err := tc.read(); err == nil {
				t.Fatalf("首次计数失败时返回了 %d", got)
			}
			trace.setIntercept(nil)
			old, err := tc.read()
			if err != nil {
				t.Fatal(err)
			}
			trace.failOn(tc.statement)
			f.track(release, "新曲目", "present", 180)
			if got, err := tc.read(); err != nil || got != old {
				t.Errorf("重建失败时得到 %d，%v，期望沿用 %d", got, err, old)
			}
			trace.setIntercept(nil)
			if got, err := tc.read(); err != nil || got != old+1 {
				t.Errorf("恢复之后得到 %d，%v，期望 %d", got, err, old+1)
			}
		})
	}
}

// 缓存停在旧值时，歌曲页沿用旧总数；播放队列按总数判断是否截断，必须取自自己的快照。
func TestPostgreSQLLibraryQueueCountsInSnapshot(t *testing.T) {
	f, release := newCatalogCountFixture(t)
	s, trace := newTracedStore(t, f)
	listTotal := func(want int64) {
		t.Helper()
		page, err := s.ListLibraryTracks(t.Context(), LibraryTrackParams{Page: 1, PageSize: 50})
		if err != nil || page.Total != want {
			t.Fatalf("歌曲页总数 %d，期望 %d，错误 %v", page.Total, want, err)
		}
	}
	queue := func(want int) {
		t.Helper()
		got, err := s.LoadLibraryQueue(t.Context(), LibraryQueueParams{})
		if err != nil || got.Total != int64(want) || got.Returned != want || len(got.Items) != want || got.Truncated {
			t.Errorf("队列 total=%d returned=%d truncated=%t，期望 %d 首且未截断，错误 %v", got.Total, got.Returned, got.Truncated, want, err)
		}
	}
	listTotal(4)
	trace.failOn(cachedPresentStatement)
	f.exec(`UPDATE tracks SET source_status='missing' WHERE title IN ('曲目 0','曲目 1')`)
	listTotal(4)
	queue(2)
	for i := range 4 {
		f.track(release, fmt.Sprintf("补入 %d", i), "present", 180)
	}
	queue(6)
}
