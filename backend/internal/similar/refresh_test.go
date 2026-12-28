package similar

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

var errFakeDatabase = errors.New("合成的数据库故障")

// 已有索引时查询不读库；没有后台任务时变化也不会偷偷生效。
func TestQueryUsesPublishedIndexWithoutReading(t *testing.T) {
	library := newFakeLibrary()
	fillLibrary(rand.New(rand.NewPCG(17, 18)), library, "track", 100)
	service, _ := newFakeService(library, "")
	start := Start{Kind: "track", ID: testID("track-00001")}
	want, err := service.Query(t.Context(), start, 10)
	if err != nil {
		t.Fatal(err)
	}
	published := service.index.Load()
	fillLibrary(rand.New(rand.NewPCG(19, 20)), library, "later", 100)
	library.reset()
	library.before = func(context.Context) error {
		t.Error("查询读取了数据库")
		return errFakeDatabase
	}
	for range 3 {
		if got, err := service.Query(t.Context(), start, 10); err != nil || !slices.Equal(got, want) {
			t.Fatalf("结果 %v，错误 %v，期望 %v", got, err, want)
		}
	}
	if _, err := service.TagCounts(t.Context(), 0.5); err != nil {
		t.Fatal(err)
	}
	if idx, err := service.current(t.Context()); err != nil || idx != published || library.snapshots != 0 {
		t.Fatalf("快照 %d 次，错误 %v", library.snapshots, err)
	}
}

// 只有分析结果变化时只核对变化的曲目，内容仍与从头装入一致。
func TestRefreshSonicOnlyChecksChangedTracks(t *testing.T) {
	for _, onDisk := range []bool{false, true} {
		t.Run(fmt.Sprintf("使用文件=%t", onDisk), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(21, 22))
			library, data := newFakeLibrary(), ""
			if onDisk {
				data = t.TempDir()
			}
			fillLibrary(rng, library, "track", 400)
			outsider := randomTrack(rng)
			outsider.member = false
			outside := library.put("outside", outsider)
			service, _ := newFakeService(library, data)
			previous := refresh(t, service)

			// 首次增量刷新会核对一次有向量的非成员，之后记住它的版本。
			added := library.put("added", randomTrack(rng))
			library.reset()
			next := refresh(t, service)
			if !slices.Equal(library.limited, sorted(added, outside)) || !slices.Equal(library.vectors, []string{added}) || library.fullReads != 0 {
				t.Fatalf("首次增量：核对 %v、读向量 %v、全量 %d 次", library.limited, library.vectors, library.fullReads)
			}
			if next.base != previous.base || onDisk != (next.base != nil) {
				t.Fatal("增量刷新换掉了文件")
			}
			for round := range 12 {
				library.reset()
				var changed, vectors []string
				for range 1 + rng.IntN(5) {
					track := randomTrack(rng)
					track.member = rng.IntN(4) > 0
					changed = append(changed, library.put(fmt.Sprintf("track-%05d", rng.IntN(500)), track))
				}
				gone := library.ids()[rng.IntN(len(library.tracks))]
				library.edit(func() { delete(library.tracks, gone); library.revision.Sonic++ })
				changed = slices.DeleteFunc(changed, func(id string) bool { return id == gone })
				changed = sorted(changed...)
				for _, id := range changed {
					if library.tracks[id].member {
						vectors = append(vectors, id)
					}
				}
				idx := refresh(t, service)
				if library.fullReads != 0 || !slices.Equal(library.limited, changed) || !slices.Equal(library.vectors, vectors) {
					t.Fatalf("第 %d 轮：全量 %d 次，核对 %v、读向量 %v，期望 %v、%v", round, library.fullReads, library.limited, library.vectors, changed, vectors)
				}
				sameIndex(t, idx, memoryIndex(t, library))
			}

			// 变化的都不是成员时不发布新索引，标签计数等缓存继续有效。
			library.put("outside", outsider)
			published := service.index.Load()
			library.reset()
			if refresh(t, service) != published || !slices.Equal(library.limited, []string{outside}) {
				t.Fatalf("只有非成员变化时核对了 %v 或换了索引", library.limited)
			}
			library.reset()
			if refresh(t, service) != published || library.snapshots != 1 || len(library.limited) != 0 {
				t.Fatal("版本没变时重新核对了曲目")
			}
		})
	}
}

func sorted(ids ...string) []string {
	slices.Sort(ids)
	return slices.Compact(ids)
}

// 目录版本或启用中的根目录变化时重读全部成员，没变过的向量不重读。
func TestRefreshReadsAllMembersWhenCatalogOrRootsChange(t *testing.T) {
	for name, change := range map[string]func(*fakeLibrary){
		"目录版本": func(l *fakeLibrary) { l.revision.Catalog++ },
		// 启停根目录只推进分析一侧的版本。
		"根目录": func(l *fakeLibrary) { l.revision.Sonic++; l.roots = "other" },
	} {
		for _, onDisk := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s，使用文件=%t", name, onDisk), func(t *testing.T) {
				data := ""
				if onDisk {
					data = t.TempDir()
				}
				rng := rand.New(rand.NewPCG(23, 24))
				library := newFakeLibrary()
				fillLibrary(rng, library, "track", 60)
				service, _ := newFakeService(library, data)
				refresh(t, service)
				added := library.put("track-00010b", randomTrack(rng))
				refresh(t, service)

				hidden, renamed := testID("track-00005"), testID("track-00006")
				library.edit(func() {
					library.tracks[hidden].member = false
					library.tracks[renamed].title, library.tracks[renamed].album = "改过的标题", "moved"
					change(library)
				})
				library.reset()
				idx := refresh(t, service)
				if library.fullReads != 1 || len(library.vectors) != 0 {
					t.Fatalf("全量 %d 次，重读向量 %v", library.fullReads, library.vectors)
				}
				if _, ok := idx.Find(hidden); ok {
					t.Fatal("停用的曲目还在索引内")
				}
				if _, ok := idx.Find(added); !ok {
					t.Fatal("进程内的曲目丢失")
				}
				sameIndex(t, idx, memoryIndex(t, library))

				// 恢复后文件里的向量可直接沿用。
				library.edit(func() { library.tracks[hidden].member = true; change(library); library.roots = "root" })
				library.reset()
				idx = refresh(t, service)
				if library.fullReads != 1 || onDisk && len(library.vectors) != 0 {
					t.Fatalf("恢复时全量 %d 次，重读向量 %v", library.fullReads, library.vectors)
				}
				sameIndex(t, idx, memoryIndex(t, library))
			})
		}
	}
}

// 两次刷新至少相隔 max(30 秒, 上次耗时的 5 倍)，间隔内到来的变化到点后补刷，请求始终不等待。
func TestRunSpacesRefreshes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		library := newFakeLibrary()
		fillLibrary(rand.New(rand.NewPCG(25, 26)), library, "track", 20)
		service, _ := newFakeService(library, "")
		// started 与 cost 由后台刷新协程和测试协程共用，经 mu 读写。
		var (
			mu      sync.Mutex
			started []time.Time
			cost    = 2 * time.Second
		)
		refreshes := func() []time.Time {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(started)
		}
		setCost := func(d time.Duration) {
			mu.Lock()
			cost = d
			mu.Unlock()
		}
		library.before = func(context.Context) error {
			mu.Lock()
			started = append(started, time.Now())
			wait := cost
			mu.Unlock()
			time.Sleep(wait)
			return nil
		}
		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan struct{})
		go func() { defer close(stopped); service.Run(ctx) }()
		query := func() {
			t.Helper()
			before := time.Now()
			if _, err := service.Query(t.Context(), Start{Kind: "track", ID: testID("track-00001")}, 5); err != nil {
				t.Fatal(err)
			}
			if waited := time.Since(before); waited != 0 && len(refreshes()) > 1 {
				t.Fatalf("已有索引时查询等了 %v", waited)
			}
		}
		query()
		finished := time.Now()
		if n := len(refreshes()); n != 1 {
			t.Fatalf("首次装入 %d 次", n)
		}
		// expect 等到指定时刻，核对刷新恰好在此时开始。
		expect := func(at time.Time, want int) {
			t.Helper()
			time.Sleep(time.Until(at) - time.Nanosecond)
			synctest.Wait()
			if n := len(refreshes()); n != want-1 {
				t.Fatalf("间隔未到已刷新 %d 次", n)
			}
			query()
			time.Sleep(time.Nanosecond)
			synctest.Wait()
			if started := refreshes(); len(started) != want || !started[want-1].Equal(at) {
				t.Fatalf("刷新时刻 %v，期望第 %d 次在 %v", started, want, at)
			}
		}
		library.put("second", randomTrack(rand.New(rand.NewPCG(1, 1))))
		setCost(20 * time.Second)
		query()
		expect(finished.Add(30*time.Second), 2)
		// 刷新进行中的查询也不等待。
		query()
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if _, ok := service.index.Load().Find(testID("second")); !ok {
			t.Fatal("后台刷新没有换上新索引")
		}
		finished = time.Now()
		library.put("third", randomTrack(rand.New(rand.NewPCG(1, 2))))
		query()
		expect(finished.Add(100*time.Second), 3)
		time.Sleep(20 * time.Second)
		synctest.Wait()

		// 没有查询就不刷新。
		library.put("fourth", randomTrack(rand.New(rand.NewPCG(1, 3))))
		count := len(refreshes())
		time.Sleep(time.Hour)
		synctest.Wait()
		// 上面最后一次 expect 的查询可能留下一次只核对版本的提醒。
		if n := len(refreshes()); n > count+1 {
			t.Fatalf("没有查询时刷新了 %d 次", n-count)
		}
		cancel()
		<-stopped
	})
}

// 刷新失败时保留现有索引并告警，间隔之后的查询再次触发。
func TestRunKeepsIndexWhenRefreshFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		library := newFakeLibrary()
		fillLibrary(rand.New(rand.NewPCG(27, 28)), library, "track", 20)
		service, log := newFakeService(library, "")
		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan struct{})
		go func() { defer close(stopped); service.Run(ctx) }()
		start := Start{Kind: "track", ID: testID("track-00001")}
		want, err := service.Query(t.Context(), start, 5)
		if err != nil {
			t.Fatal(err)
		}
		published := service.index.Load()
		added := library.put("added", randomTrack(rand.New(rand.NewPCG(1, 1))))
		library.beforeVectors = func(context.Context) error { return errFakeDatabase }
		wake := func() {
			t.Helper()
			if got, err := service.Query(t.Context(), start, 5); err != nil || !slices.Equal(got, want) {
				t.Fatalf("结果 %v，错误 %v，期望 %v", got, err, want)
			}
			time.Sleep(refreshInterval)
			synctest.Wait()
		}
		wake()
		if service.index.Load() != published || log.count("similar.index.refresh_failed") != 1 {
			t.Fatalf("失败后换掉了索引或告警 %d 次", log.count("similar.index.refresh_failed"))
		}
		library.beforeVectors = nil
		wake()
		if _, ok := service.index.Load().Find(added); !ok || log.count("similar.index.refresh_failed") != 1 {
			t.Fatal("故障恢复后没有换上新索引")
		}
		cancel()
		<-stopped
	})
}

// 首次装入由同时到达的请求共用，不随某个请求取消；失败时等待的请求得到错误，之后可以重试。
func TestFirstLoadSharedAndDetachedFromRequest(t *testing.T) {
	library := newFakeLibrary()
	fillLibrary(rand.New(rand.NewPCG(29, 30)), library, "track", 20)
	service, _ := newFakeService(library, "")
	library.before = func(context.Context) error { return errFakeDatabase }
	start := Start{Kind: "track", ID: testID("track-00001")}
	if _, err := service.Query(t.Context(), start, 5); !errors.Is(err, errFakeDatabase) {
		t.Fatalf("首次装入失败时的错误为 %v", err)
	}
	library.reset()
	entered, release := make(chan struct{}), make(chan struct{})
	enter := sync.OnceFunc(func() { close(entered) })
	library.before = func(ctx context.Context) error {
		enter()
		<-release
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(t.Context())
	results := make(chan error, 2)
	go func() { _, err := service.Query(ctx, start, 5); results <- err }()
	<-entered
	cancel()
	if err := <-results; !errors.Is(err, context.Canceled) {
		t.Fatalf("取消的请求返回 %v", err)
	}
	go func() { _, err := service.Query(t.Context(), start, 5); results <- err }()
	close(release)
	if err := <-results; err != nil || library.snapshots != 1 {
		t.Fatalf("后到的请求错误 %v，装入 %d 次，期望共用 1 次", err, library.snapshots)
	}
}

// 停机时 Run 等仍在进行的装入结束后才返回。
func TestRunWaitsForLoadOnShutdown(t *testing.T) {
	library := newFakeLibrary()
	fillLibrary(rand.New(rand.NewPCG(31, 32)), library, "track", 20)
	lifecycle, cancel := context.WithCancel(t.Context())
	service, _ := newFakeService(library, "")
	service.lifecycle = lifecycle
	entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	library.before = func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-release
		return ctx.Err()
	}
	loaded := make(chan error, 1)
	go func() {
		_, err := service.Query(t.Context(), Start{Kind: "track", ID: testID("track-00001")}, 5)
		loaded <- err
	}()
	<-entered
	stopped := make(chan struct{})
	go func() { defer close(stopped); service.Run(lifecycle) }()
	cancel()
	<-canceled
	select {
	case <-stopped:
		t.Fatal("装入还没有结束，Run 已经返回")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-stopped
	if err := <-loaded; !errors.Is(err, context.Canceled) || service.index.Load() != nil {
		t.Fatalf("停机中断的装入返回 %v", err)
	}
}

// 换上新索引后标签计数重算，同一索引内沿用。
func TestTagCountsFollowIndex(t *testing.T) {
	library := newFakeLibrary()
	fillLibrary(rand.New(rand.NewPCG(33, 34)), library, "track", 50)
	service, _ := newFakeService(library, "")
	before, err := service.TagCounts(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	cached := service.index.Load()
	again, err := service.TagCounts(t.Context(), 0)
	if err != nil || !maps.Equal(before, again) || len(cached.counts) != 1 {
		t.Fatalf("同一索引的计数变化，缓存 %d 份，错误 %v", len(cached.counts), err)
	}
	// 不同阈值各算各的。
	strict, err := service.TagCounts(t.Context(), 1)
	if err != nil || maps.Equal(before, strict) || len(cached.counts) != 2 {
		t.Fatalf("两个阈值缓存了 %d 份，错误 %v", len(cached.counts), err)
	}
	// 改掉缓存里的数，确认再次查询没有重新扫描。
	marked := cached.counts[0]
	marked[0] = -1
	cached.counts[0] = marked
	if again, err = service.TagCounts(t.Context(), 0); err != nil || again[tagKeys[0]] != -1 {
		t.Fatalf("再次查询重新扫描了标签，错误 %v", err)
	}
	track := randomTrack(rand.New(rand.NewPCG(1, 1)))
	track.tags = new(sonic.Tags)
	library.put("tagged", track)
	refresh(t, service)
	after, err := service.TagCounts(t.Context(), 0)
	if err != nil || after[tagKeys[0]] != before[tagKeys[0]]+1 {
		t.Fatalf("新索引的计数 %d，期望 %d，错误 %v", after[tagKeys[0]], before[tagKeys[0]]+1, err)
	}
}
