package library

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type directoryTestClock struct {
	mu    sync.Mutex
	now   time.Time
	timer *directoryTestTimer
}

type directoryTestTimer struct {
	ticks   chan time.Time
	due     time.Time
	stopped bool
	clock   *directoryTestClock
}

func newDirectoryTestClock() *directoryTestClock {
	return &directoryTestClock{now: time.Now().UTC().Truncate(time.Microsecond)}
}

func (c *directoryTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *directoryTestClock) NewTimer(delay time.Duration) ScanSchedulerTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &directoryTestTimer{ticks: make(chan time.Time, 1), due: c.now.Add(delay), clock: c}
	c.timer = timer
	return timer
}

func (timer *directoryTestTimer) C() <-chan time.Time { return timer.ticks }

func (timer *directoryTestTimer) Stop() bool {
	timer.clock.mu.Lock()
	defer timer.clock.mu.Unlock()
	timer.stopped = true
	return true
}

func (c *directoryTestClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	if c.timer != nil && !c.timer.stopped && !c.now.Before(c.timer.due) {
		select {
		case c.timer.ticks <- c.now:
		default:
		}
	}
}

func TestDirectoryWatchDebounce(t *testing.T) {
	clock := newDirectoryTestClock()
	w := newDirectoryWatcher()
	w.clock = clock
	root := &watchedRoot{root: registeredRoot{ID: "root"}, mode: "realtime"}
	w.roots[root.root.ID] = root
	record := func(dirs ...string) { w.record(root, watchEvent{dirs: dirs}) }
	due := func(want ...string) {
		t.Helper()
		got := map[string]bool{}
		for _, batch := range root.pending {
			if !clock.Now().Before(batch.due) {
				for dir := range batch.directories {
					got[dir] = true
				}
			}
		}
		if len(got) != len(want) {
			t.Fatalf("到期目录 %v，期望 %v", got, want)
		}
		for _, dir := range want {
			if !got[dir] {
				t.Fatalf("到期目录 %v 缺少 %q", got, dir)
			}
		}
	}

	record("Album")
	clock.advance(time.Second)
	record("Other")
	clock.advance(2*time.Minute - time.Second - time.Millisecond)
	due()
	clock.advance(time.Millisecond)
	due("Album")
	record("Album")
	due()
	clock.advance(time.Second)
	due("Other")
	clock.advance(2*time.Minute - time.Second)
	due("Album", "Other")

	root.pending = nil
	record("Box/CD1")
	clock.advance(time.Second)
	record("Box/CD2")
	if len(root.pending) != 1 {
		t.Fatalf("两张碟应共用一个安静窗口，现有 %d 个", len(root.pending))
	}
	clock.advance(2*time.Minute - time.Millisecond)
	due()
	clock.advance(time.Millisecond)
	due("Box", "Box/CD1", "Box/CD2")

	root.pending = nil
	w.record(root, watchEvent{dirs: []string{"Old"}, removedTree: "Old", move: 23})
	clock.advance(time.Second)
	w.record(root, watchEvent{dirs: []string{"New"}, move: 23})
	clock.advance(2 * time.Minute)
	due("Old", "New")
	if len(root.pending) != 1 || !root.pending[0].removedTrees["Old"] {
		t.Fatalf("同一 move cookie 的两端应在同批并保留移除子树：%+v", root.pending)
	}
}

func TestDirectoryWatchFallback(t *testing.T) {
	root := registeredRoot{Path: t.TempDir()}
	child := filepath.Join(root.Path, "album")
	if err := os.Mkdir(child, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"NFS", "CIFS", "SMB", "SMB2"} {
		t.Run(name, func(t *testing.T) {
			system := watchSystem{
				network: func(string) (bool, error) { return true, nil },
				add: func(int, string, uint32) (int, error) {
					t.Fatal("网络挂载尝试注册了 watch")
					return 0, nil
				},
			}
			err := system.watch(t.Context(), root, func() { t.Fatal("网络挂载报告实时") }, nil, nil)
			if !errors.Is(err, errNetworkMount) {
				t.Fatalf("网络挂载误判：%v", err)
			}
		})
	}
	t.Run("子目录 AddWatch 失败关闭整个根", func(t *testing.T) {
		var paths []string
		fd := -1
		system := watchSystem{
			network: func(string) (bool, error) { return false, nil },
			add: func(descriptor int, path string, _ uint32) (int, error) {
				paths = append(paths, path)
				fd = descriptor
				if path == child {
					return 0, unix.ENOSPC
				}
				return 1, nil
			},
		}
		err := system.watch(t.Context(), root, func() { t.Fatal("部分注册报告实时") }, nil, nil)
		if !errors.Is(err, unix.ENOSPC) || len(paths) != 2 || paths[0] != root.Path || paths[1] != child {
			t.Fatalf("注册 %v，错误 %v，期望根成功、子目录 ENOSPC", paths, err)
		}
		requireClosedWatchFD(t, fd)
	})
	t.Run("其他本地根仍可完成注册", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		count := 0
		system := watchSystem{
			network: func(string) (bool, error) { return false, nil },
			add: func(int, string, uint32) (int, error) {
				count++
				return count, nil
			},
		}
		if err := system.watch(ctx, root, cancel, nil, nil); !errors.Is(err, context.Canceled) || count != 2 {
			t.Fatalf("本地监听注册 %d 个目录，退出 %v", count, err)
		}
	})

	t.Run("五档轮询间隔", func(t *testing.T) {
		clock := newDirectoryTestClock()
		s := NewService(t.Context(), nil, "", nil).WithDirectoryWatchClock(clock)
		for _, minutes := range []int{15, 60, 240, 720, 1440} {
			t.Run(strconv.Itoa(minutes), func(t *testing.T) {
				id := "scheduled"
				s.watch.roots[id] = &watchedRoot{mode: "scheduled", root: registeredRoot{
					ID: id, interval: minutes, lastPoll: sql.NullTime{Time: clock.Now(), Valid: true},
				}}
				beforeDue := clock.Now().Add(time.Duration(minutes)*time.Minute - time.Millisecond)
				if delay := s.handleWatchedRoot(t.Context(), id, beforeDue); delay != time.Millisecond {
					t.Errorf("%d 分钟的到期前 1 毫秒，返回等待 %v", minutes, delay)
				}
			})
		}
	})
	t.Run("溢出平息后重新注册并继续读取事件", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		watch := newSyntheticWatch(t, root)
		watch.system.overflowQuiet = 20 * time.Millisecond
		var events []watchEvent
		err := watch.system.watch(ctx, root, func() {
			watch.write(t, watchOverflow, albumWritten)
		}, func(event watchEvent) {
			events = append(events, event)
			if event.overflow {
				watch.write(t, albumWritten)
			}
			if len(events) == 3 {
				cancel()
			}
		}, nil)
		if !errors.Is(err, context.Canceled) || watch.added != 4 || len(events) != 3 ||
			!isAlbumEvent(events[0]) || !events[1].overflow || !isAlbumEvent(events[2]) {
			t.Fatalf("应先记录同一缓冲区的后续事件，平息后核对两处注册并继续读取：注册 %d 次，事件 %+v，错误 %v", watch.added, events, err)
		}
	})
}

// syntheticWatch 用管道代替 inotify 队列，提供真实内核难以稳定复现的溢出记录。
type syntheticWatch struct {
	system watchSystem
	writer int
	added  int
}

type syntheticRecord struct {
	wd    int32
	flags uint32
	name  string
}

var (
	watchOverflow = syntheticRecord{wd: -1, flags: unix.IN_Q_OVERFLOW}
	albumWritten  = syntheticRecord{wd: 2, flags: unix.IN_CLOSE_WRITE, name: "01.flac"}
)

func isAlbumEvent(event watchEvent) bool {
	return !event.overflow && slices.Equal(event.dirs, []string{"album"})
}

func newSyntheticWatch(t *testing.T, root registeredRoot) *syntheticWatch {
	t.Helper()
	var pipe [2]int
	if err := unix.Pipe2(pipe[:], unix.O_NONBLOCK|unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = unix.Close(pipe[0])
		_ = unix.Close(pipe[1])
	})
	watch := &syntheticWatch{writer: pipe[1]}
	watch.system = watchSystem{
		network: func(string) (bool, error) { return false, nil },
		add: func(fd int, path string, _ uint32) (int, error) {
			watch.added++
			if watch.added == 1 {
				if err := unix.Dup3(pipe[0], fd, unix.O_CLOEXEC); err != nil {
					return 0, err
				}
			}
			if path == root.Path {
				return 1, nil
			}
			return 2, nil
		},
	}
	return watch
}

// 只在读循环的回调里写入：管道不在轮询器中登记，下一次读取前必须已有数据。
func (watch *syntheticWatch) write(t *testing.T, records ...syntheticRecord) {
	t.Helper()
	var data []byte
	for _, record := range records {
		name := make([]byte, (len(record.name)+7)/8*8)
		copy(name, record.name)
		data = binary.NativeEndian.AppendUint32(data, uint32(record.wd))
		data = binary.NativeEndian.AppendUint32(data, record.flags)
		data = binary.NativeEndian.AppendUint32(data, 0)
		data = binary.NativeEndian.AppendUint32(data, uint32(len(name)))
		data = append(data, name...)
	}
	if _, err := unix.Write(watch.writer, data); err != nil {
		t.Error(err)
	}
}

func TestDirectoryWatchOverflow(t *testing.T) {
	root := registeredRoot{Path: t.TempDir()}
	if err := os.Mkdir(filepath.Join(root.Path, "album"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Run("连续溢出只重新注册和通知一次", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		watch := newSyntheticWatch(t, root)
		watch.system.overflowQuiet = time.Second
		var last time.Time
		overflow := func() {
			last = time.Now()
			watch.write(t, watchOverflow, albumWritten)
		}
		var events []watchEvent
		var waited time.Duration
		err := watch.system.watch(ctx, root, overflow, func(event watchEvent) {
			events = append(events, event)
			if event.overflow {
				waited = time.Since(last)
				// 再观察一段超过安静期的时间，确认没有第二次。
				time.AfterFunc(watch.system.overflowQuiet+200*time.Millisecond, cancel)
			} else if len(events) < 5 {
				// 五次溢出合计跨过一个安静期，截止时间须从最后一次算起。
				time.Sleep(300 * time.Millisecond)
				overflow()
			}
		}, nil)
		if !errors.Is(ctx.Err(), context.Canceled) || watch.added != 4 || len(events) != 6 || !events[5].overflow {
			t.Fatalf("五次溢出应记录五个普通事件后只核对一次两处注册：注册 %d 次，事件 %+v，错误 %v", watch.added, events, err)
		}
		for _, event := range events[:5] {
			if !isAlbumEvent(event) {
				t.Errorf("安静期内的普通事件没有照常记录：%+v", event)
			}
		}
		if waited < watch.system.overflowQuiet {
			t.Errorf("最后一次溢出后只等了 %v", waited)
		}
	})
	for name, stop := range map[string]func(cancel func()){
		"等待读取时停机": func(cancel func()) { time.AfterFunc(50*time.Millisecond, cancel) },
		// 停机信号先到，随后处理的溢出又改了读期限，仍须退出。
		"处理溢出前停机": func(cancel func()) { cancel(); time.Sleep(50 * time.Millisecond) },
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			watch := newSyntheticWatch(t, root)
			watch.system.overflowQuiet = time.Hour
			done := make(chan error, 1)
			var events []watchEvent
			go func() {
				done <- watch.system.watch(ctx, root, func() { watch.write(t, albumWritten, watchOverflow) }, func(event watchEvent) {
					events = append(events, event)
					stop(cancel)
				}, nil)
			}()
			select {
			case err := <-done:
				if ctx.Err() == nil || watch.added != 2 || len(events) != 1 || !isAlbumEvent(events[0]) {
					t.Fatalf("停机时不应再重新注册：注册 %d 次，事件 %+v，错误 %v", watch.added, events, err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("安静期内停机没有及时退出")
			}
		})
	}
}

func TestDirectoryWatchEvents(t *testing.T) {
	root := registeredRoot{ID: "root", Path: t.TempDir()}
	file := func(name string) string { return filepath.Join(root.Path, name) }
	for _, dir := range []string{"Album", "Marker"} {
		if err := os.Mkdir(file(dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file(dir+"/01.flac"), []byte("a"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w := newDirectoryWatcher()
	w.clock = newDirectoryTestClock()
	watched := &watchedRoot{root: root, mode: "realtime"}
	w.roots[root.ID] = watched
	ctx, cancel := context.WithCancel(t.Context())
	ready := make(chan struct{})
	events := make(chan watchEvent, 64)
	done := make(chan error, 1)
	go func() {
		done <- w.system.watch(ctx, root, func() { close(ready) }, func(event watchEvent) {
			w.record(watched, event)
			events <- event
		}, nil)
	}()
	defer func() {
		cancel()
		<-done
	}()
	select {
	case <-ready:
	case err := <-done:
		done <- err
		t.Fatalf("注册失败：%v", err)
	}
	// 同一个 fd 内事件按发生次序到达，标记目录的属性事件之前没有出现的事件就是没有产生。
	observe := func(action func() error) (count, batches int) {
		t.Helper()
		if err := action(); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		if err := os.Chtimes(file("Marker/01.flac"), now, now); err != nil {
			t.Fatal(err)
		}
		timeout := time.After(10 * time.Second)
		for {
			select {
			case event := <-events:
				if slices.Equal(event.dirs, []string{"Album"}) {
					count++
					continue
				}
				if !slices.Equal(event.dirs, []string{"Marker"}) {
					t.Fatalf("意外事件 %+v", event)
				}
				w.mu.Lock()
				defer w.mu.Unlock()
				for _, batch := range watched.pending {
					if batch.directories["Album"] {
						batches++
					}
				}
				watched.pending = nil
				return count, batches
			case <-timeout:
				t.Fatal("没有等到标记事件")
			}
		}
	}
	writer, err := os.OpenFile(file("Album/01.flac"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	var created *os.File
	defer func() { _ = created.Close() }()
	for _, step := range []struct {
		name   string
		action func() error
		events int
	}{
		{"写入但不关闭", func() error {
			for range 3 {
				if _, err := writer.Write([]byte("b")); err != nil {
					return err
				}
			}
			return nil
		}, 0},
		{"写完关闭", writer.Close, 1},
		{"新建但不关闭", func() (err error) { created, err = os.Create(file("Album/02.flac")); return err }, 1},
		{"属性变化", func() error { return os.Chmod(file("Album/01.flac"), 0o640) }, 1},
		{"改名", func() error { return os.Rename(file("Album/01.flac"), file("Album/03.flac")) }, 2},
		{"删除", func() error { return os.Remove(file("Album/03.flac")) }, 1},
	} {
		count, batches := observe(step.action)
		if count != step.events || batches != min(step.events, 1) {
			t.Errorf("%s：产生 %d 个事件、%d 个待处理批次，期望 %d 个事件", step.name, count, batches, step.events)
		}
	}
}

// referenceRecord 是每次新建批次并复制全部可合并批次的写法，作为原地合并的对照。
func referenceRecord(pending []*directoryBatch, event watchEvent, due time.Time, waiting bool) []*directoryBatch {
	batch := &directoryBatch{removedTrees: map[string]bool{}, directories: map[string]bool{}, cookies: map[uint32]bool{}, due: due, waiting: waiting, whole: event.overflow}
	for _, dir := range event.dirs {
		batch.directories[dir] = true
		batch.directories[dependentAlbumDirectory(dir)] = true
	}
	if event.removedTree != "" {
		batch.removedTrees[event.removedTree] = true
	}
	if event.move != 0 {
		batch.cookies[event.move] = true
	}
	var keep []*directoryBatch
	for _, old := range pending {
		merge := old.whole || batch.whole || old.cookies[event.move]
		for dir := range batch.directories {
			merge = merge || old.directories[dir]
		}
		if !merge {
			keep = append(keep, old)
			continue
		}
		if old.due.After(batch.due) {
			batch.due = old.due
		}
		batch.waiting = batch.waiting || old.waiting
		batch.whole = batch.whole || old.whole
		maps.Copy(batch.removedTrees, old.removedTrees)
		maps.Copy(batch.directories, old.directories)
		maps.Copy(batch.cookies, old.cookies)
	}
	return append(keep, batch)
}

func copyBatch(batch *directoryBatch) directoryBatch {
	result := *batch
	result.claimed = false
	result.removedTrees = maps.Clone(batch.removedTrees)
	result.directories = maps.Clone(batch.directories)
	result.cookies = maps.Clone(batch.cookies)
	return result
}

func requireSameBatches(t *testing.T, step string, got, want []*directoryBatch) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s：%d 个批次，对照 %d 个", step, len(got), len(want))
	}
	for i := range want {
		if g, w := copyBatch(got[i]), copyBatch(want[i]); !reflect.DeepEqual(g, w) {
			t.Fatalf("%s：第 %d 个批次 %+v，对照 %+v", step, i, g, w)
		}
	}
}

func TestDirectoryWatchMerge(t *testing.T) {
	start := newDirectoryTestClock().Now()
	setup := func() (*directoryWatcher, *watchedRoot) {
		w := newDirectoryWatcher()
		return &w, &watchedRoot{}
	}
	t.Run("随机序列与逐次复制的写法一致", func(t *testing.T) {
		random := rand.New(rand.NewPCG(20261228, 4))
		dirs := []string{""}
		for i := range 12 {
			album := fmt.Sprintf("Album%d", i)
			dirs = append(dirs, album, album+"/CD1", album+"/CD2", album+"/scans")
		}
		for sequence := range 100 {
			w, root := setup()
			var reference []*directoryBatch
			claimed := map[*directoryBatch]directoryBatch{}
			for step := range 200 {
				event := watchEvent{overflow: random.IntN(60) == 0}
				if !event.overflow {
					for range 1 + random.IntN(3) {
						event.dirs = append(event.dirs, dirs[random.IntN(len(dirs))])
					}
					if random.IntN(6) == 0 {
						event.removedTree = event.dirs[0]
					}
					if random.IntN(4) == 0 {
						event.move = uint32(1 + random.IntN(8))
					}
				}
				// 年轻文件的截止时间可早可晚，不随事件次序递增。
				due, waiting := start.Add(time.Duration(random.IntN(1000))*time.Second), random.IntN(5) == 0
				w.recordLocked(root, event, due, waiting)
				reference = referenceRecord(reference, event, due, waiting)
				requireSameBatches(t, fmt.Sprintf("第 %d 组第 %d 步", sequence, step), root.pending, reference)
				// 随机交给扫描，再随机当作扫描已提交而移除。
				if i := random.IntN(len(root.pending)); random.IntN(4) == 0 && !root.pending[i].claimed {
					root.pending[i].claimed = true
					claimed[root.pending[i]] = copyBatch(root.pending[i])
				}
				if i := random.IntN(len(root.pending)); random.IntN(5) == 0 {
					root.pending = slices.Delete(root.pending, i, i+1)
					reference = slices.Delete(reference, i, i+1)
				}
			}
			for batch, before := range claimed {
				if after := copyBatch(batch); !reflect.DeepEqual(after, before) {
					t.Fatalf("第 %d 组：已交给扫描的批次被改动：%+v，原为 %+v", sequence, after, before)
				}
			}
		}
	})
	t.Run("大批次持续收事件只原地合并", func(t *testing.T) {
		w, root := setup()
		var reference []*directoryBatch
		var batch *directoryBatch
		for i := range 1000 {
			event := watchEvent{dirs: []string{"Box", fmt.Sprintf("Album%d", i)}}
			due := start.Add(time.Duration(i) * time.Second)
			w.recordLocked(root, event, due, false)
			reference = referenceRecord(reference, event, due, false)
			if i == 0 {
				batch = root.pending[0]
			}
			if len(root.pending) != 1 || root.pending[0] != batch {
				t.Fatalf("第 %d 个事件换了批次，应并入已有批次", i)
			}
		}
		requireSameBatches(t, "一千个目录", root.pending, reference)
		if len(batch.directories) != 1001 {
			t.Fatalf("批次有 %d 个目录，期望一千个目录和共同的 Box", len(batch.directories))
		}
		// 与另一批次连起来时，留下目录多的一个，只搬少的。
		w.recordLocked(root, watchEvent{dirs: []string{"Single"}}, start, false)
		w.recordLocked(root, watchEvent{dirs: []string{"Single", "Album1"}}, start, false)
		if len(root.pending) != 1 || root.pending[0] != batch || len(batch.directories) != 1002 {
			t.Fatalf("小批次应并入大批次：%d 个批次，大批次 %d 个目录", len(root.pending), len(batch.directories))
		}
	})
	t.Run("已交给扫描的批次另起一批", func(t *testing.T) {
		w, root := setup()
		w.recordLocked(root, watchEvent{dirs: []string{"Album"}, removedTree: "Album/Old", move: 7}, start, true)
		handed := root.pending[0]
		handed.claimed = true
		before := copyBatch(handed)
		w.recordLocked(root, watchEvent{dirs: []string{"Album"}}, start.Add(time.Second), false)
		if !reflect.DeepEqual(copyBatch(handed), before) {
			t.Errorf("已交给扫描的批次被改动：%+v", handed)
		}
		if len(root.pending) != 1 || root.pending[0] == handed || root.pending[0].claimed {
			t.Fatalf("新事件应另起一个可继续合并的批次：%+v", root.pending)
		}
		next := root.pending[0]
		if !next.directories["Album"] || !next.removedTrees["Album/Old"] || !next.cookies[7] || !next.waiting || !next.due.Equal(start.Add(time.Second)) {
			t.Errorf("新批次没有带上原批次的内容：%+v", next)
		}
	})
	t.Run("移动 cookie 跨批合并", func(t *testing.T) {
		w, root := setup()
		w.recordLocked(root, watchEvent{dirs: []string{"Old"}, removedTree: "Old", move: 23}, start, false)
		w.recordLocked(root, watchEvent{dirs: []string{"Other"}}, start, false)
		w.recordLocked(root, watchEvent{dirs: []string{"New"}, move: 23}, start, false)
		if len(root.pending) != 2 || !root.pending[0].directories["Other"] ||
			!reflect.DeepEqual(root.pending[1].directories, map[string]bool{"Old": true, "New": true}) || !root.pending[1].removedTrees["Old"] {
			t.Fatalf("移动两端应同批，无关专辑保持独立：%+v", root.pending)
		}
	})
	t.Run("溢出的整根批次吞并全部批次", func(t *testing.T) {
		w, root := setup()
		for i, dir := range []string{"A", "B", "C"} {
			w.recordLocked(root, watchEvent{dirs: []string{dir}}, start.Add(time.Duration(i)*time.Second), false)
		}
		if len(root.pending) != 3 {
			t.Fatalf("无关专辑应各自成批，现有 %d 个", len(root.pending))
		}
		w.recordLocked(root, watchEvent{overflow: true}, start.Add(time.Minute), false)
		w.recordLocked(root, watchEvent{dirs: []string{"D"}}, start.Add(time.Second), false)
		want := map[string]bool{"A": true, "B": true, "C": true, "D": true}
		if len(root.pending) != 1 || !root.pending[0].whole || !maps.Equal(root.pending[0].directories, want) || !root.pending[0].due.Equal(start.Add(time.Minute)) {
			t.Fatalf("整根批次应吞并先后全部批次：%+v", root.pending)
		}
	})
}

func TestDirectoryWatchCapacity(t *testing.T) {
	// 余量：上限的一成与 8192 取较大者，小上限最多留一半。
	for limit, want := range map[int]int{100: 50, 8192: 4096, 16384: 8192, 65536: 57344, 81920: 73728, 200000: 180000} {
		if got := watchCapacity(limit); got != want {
			t.Errorf("上限 %d 可用 %d，期望 %d", limit, got, want)
		}
	}

	limitFile := filepath.Join(t.TempDir(), "max_user_watches")
	if err := os.WriteFile(limitFile, []byte("20\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := newDirectoryWatcher()
	w.system.limitFile = limitFile
	first, second := &watchedRoot{}, &watchedRoot{}
	w.roots["first"], w.roots["second"] = first, second
	if err := w.reserve(first, 6); err != nil {
		t.Fatalf("6 个目录在可用的 10 个以内：%v", err)
	}
	if err := w.reserve(second, 5); !errors.Is(err, watchShortage{directories: 11, limit: 20}) || second.reserved != 0 {
		t.Fatalf("合计 11 个目录应超限且不占名额：%v，占 %d", err, second.reserved)
	}
	if err := w.reserve(first, 10); err != nil {
		t.Fatalf("同一根重新核对不应重复计入自己：%v", err)
	}
	delete(w.roots, "first")
	if err := w.reserve(second, 10); err != nil {
		t.Fatalf("另一根移除后名额应释放：%v", err)
	}
	w.system.limitFile += ".missing"
	if err := w.reserve(second, 1<<30); err != nil {
		t.Fatalf("读不到上限时应直接注册：%v", err)
	}

	t.Run("名额不足不创建监听", func(t *testing.T) {
		root := registeredRoot{Path: t.TempDir()}
		if err := os.Mkdir(filepath.Join(root.Path, "Album"), 0o755); err != nil {
			t.Fatal(err)
		}
		before, checked := inotifyDescriptors(t), 0
		var probed []string
		system := watchSystem{
			network: func(path string) (bool, error) { probed = append(probed, path); return false, nil },
			add:     func(int, string, uint32) (int, error) { t.Error("名额不足仍注册了目录"); return 1, nil },
			reserve: func() error {
				checked++
				if now := inotifyDescriptors(t); now != before {
					t.Errorf("核对名额前已创建 inotify：%d 个，原有 %d 个", now, before)
				}
				return watchShortage{directories: 2, limit: 2}
			},
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		err := system.watch(ctx, root, func() {
			t.Error("名额不足报告实时")
			cancel()
		}, nil, nil)
		if !errors.Is(err, watchShortage{directories: 2, limit: 2}) || checked != 1 || !slices.Equal(probed, []string{root.Path}) {
			t.Fatalf("应在遍历目录树前退出：核对 %d 次，探测 %v，错误 %v", checked, probed, err)
		}
	})
}

func inotifyDescriptors(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range entries {
		// 列目录本身的 fd 此时已关闭，读不到链接即跳过。
		if target, err := os.Readlink(filepath.Join("/proc/self/fd", entry.Name())); err == nil && target == "anon_inode:inotify" {
			count++
		}
	}
	return count
}

func requireClosedWatchFD(t *testing.T, fd int) {
	t.Helper()
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); !errors.Is(err, unix.EBADF) {
		t.Fatalf("监听 fd %d 应已关闭，Fstat 返回 %v", fd, err)
	}
}
