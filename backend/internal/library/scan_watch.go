package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

const watchQuiet = 2 * time.Minute

type directoryBatch struct {
	removedTrees map[string]bool
	directories  map[string]bool
	cookies      map[uint32]bool
	due          time.Time
	whole        bool
	waiting      bool
	// 已交给扫描的批次不再改动，新事件带上它的内容另起一批，提交成功后按指针只移除旧批次。
	claimed bool
}

// watchShortage 记录一次放弃注册所依据的目录数和系统上限。
type watchShortage struct{ directories, limit int }

func (e watchShortage) Error() string {
	return fmt.Sprintf("监视 %d 个目录会超出系统上限 %d 的可用部分", e.directories, e.limit)
}

type watchedRoot struct {
	root    registeredRoot
	mode    string
	network bool
	cancel  context.CancelFunc
	pending []*directoryBatch
	// 已通过名额检查的目录数，改为定时扫描后归零。
	reserved int
	shortage watchShortage
}

// needsRegistration 判断是否要（重新）注册：首次、版本或排除变更，以及降级后又完成了整根扫描。
func (r *watchedRoot) needsRegistration(root registeredRoot) bool {
	if r == nil || r.cancel == nil || r.root.revision != root.revision || !slices.Equal(r.root.Exclusions, root.Exclusions) {
		return true
	}
	return r.mode == "scheduled" && !r.network && root.baseline.Time.After(r.root.baseline.Time)
}

type directoryWatcher struct {
	mu            sync.Mutex
	roots         map[string]*watchedRoot
	wake, refresh chan struct{}
	clock         ScanSchedulerClock
	system        watchSystem
	workers       sync.WaitGroup
}

func newDirectoryWatcher() directoryWatcher {
	return directoryWatcher{roots: map[string]*watchedRoot{}, wake: make(chan struct{}, 1), refresh: make(chan struct{}, 1), clock: scanSchedulerClock{}, system: defaultWatchSystem()}
}

// WithDirectoryWatchClock 在启动前注入局部调度时钟，每日整点计时器独立。
func (s *Service) WithDirectoryWatchClock(clock ScanSchedulerClock) *Service {
	s.watch.clock = clock
	return s
}

func wakeWatch(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (s *Service) directoryWriting(id, dir string) bool {
	w := &s.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	if root := w.roots[id]; root != nil {
		for _, batch := range root.pending {
			if (batch.whole || batch.directories[albumDirectory(dir)]) && w.clock.Now().Before(batch.due) {
				return true
			}
		}
	}
	return false
}

func (s *Service) watchMode(id string, revision int64) *string {
	w := &s.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	if r := w.roots[id]; r != nil && r.root.revision == revision && r.mode != "" {
		mode := r.mode
		return &mode
	}
	return nil
}

func (w *directoryWatcher) record(root *watchedRoot, event watchEvent) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.roots[root.root.ID] != root {
		return
	}
	w.recordLocked(root, event, w.clock.Now().Add(watchQuiet), false)
}

// 扫描发现的年轻文件与监听事件走同一个批次队列；首次基线完成前也可挂上补扫。
func (w *directoryWatcher) waitForFiles(root registeredRoot, dirs []string, due time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.roots == nil {
		w.roots = map[string]*watchedRoot{}
	}
	current := w.roots[root.ID]
	if current == nil {
		current = &watchedRoot{root: root}
		w.roots[root.ID] = current
	}
	if current.root.revision == root.revision {
		w.recordLocked(current, watchEvent{dirs: dirs}, due, true)
	}
}

// 待处理批次的目录互不相交，新事件只可能把它碰到的几个批次连起来。
// 合并时留下目录最多的一个，其余并入，复制量不随已积累的目录数增长。
func (w *directoryWatcher) recordLocked(root *watchedRoot, event watchEvent, due time.Time, waiting bool) {
	dirs := make([]string, 0, 2*len(event.dirs))
	for _, dir := range event.dirs {
		dirs = append(dirs, dir, dependentAlbumDirectory(dir))
	}
	var batch *directoryBatch
	var merged []*directoryBatch
	keep := root.pending[:0]
	for _, old := range root.pending {
		if !event.overflow && !old.whole && !old.cookies[event.move] && !slices.ContainsFunc(dirs, func(dir string) bool { return old.directories[dir] }) {
			keep = append(keep, old)
			continue
		}
		merged = append(merged, old)
		if !old.claimed && (batch == nil || len(old.directories) > len(batch.directories)) {
			batch = old
		}
	}
	if batch == nil {
		batch = &directoryBatch{removedTrees: map[string]bool{}, directories: map[string]bool{}, cookies: map[uint32]bool{}, due: due}
	}
	for _, old := range merged {
		if old == batch {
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
	if due.After(batch.due) {
		batch.due = due
	}
	batch.waiting = batch.waiting || waiting
	batch.whole = batch.whole || event.overflow
	for _, dir := range dirs {
		batch.directories[dir] = true
	}
	if event.removedTree != "" {
		batch.removedTrees[event.removedTree] = true
	}
	if event.move != 0 {
		batch.cookies[event.move] = true
	}
	root.pending = append(keep, batch)
	wakeWatch(w.wake)
}

// watchCapacity 给同一用户的其他程序留出 10% 且不少于 8192 个监视，上限本身很小时最多留一半。
func watchCapacity(limit int) int {
	return limit - max(limit/10, min(8192, limit/2))
}

// reserve 在注册前核对名额。上限按用户计，本进程其他根已占的目录数一并算入。
func (w *directoryWatcher) reserve(root *watchedRoot, directories int) error {
	limit, ok := w.system.maxWatches()
	if !ok {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	total := directories
	for _, other := range w.roots {
		if other != root {
			total += other.reserved
		}
	}
	if total > watchCapacity(limit) {
		return watchShortage{directories: total, limit: limit}
	}
	root.reserved = directories
	return nil
}

// 各读循环只拥有自己的 fd。根被停用、改址或重建时，旧回调因不再对应当前登记而失效。
func (s *Service) attachWatch(ctx context.Context, r *watchedRoot, directories int, opened []string) {
	w := &s.watch
	watchCtx, cancel := context.WithCancel(ctx)
	r.cancel = cancel
	root := r.root
	system := w.system
	system.reserve = func() error { return w.reserve(r, directories) }
	w.workers.Add(1)
	go func() {
		defer w.workers.Done()
		ready := func() {
			w.mu.Lock()
			if w.roots[root.ID] == r {
				r.mode = "realtime"
			}
			w.mu.Unlock()
			wakeWatch(w.wake)
		}
		err := system.watch(watchCtx, root, ready, func(event watchEvent) { w.record(r, event) }, opened)
		if watchCtx.Err() != nil {
			return
		}
		var shortage watchShortage
		short := errors.As(err, &shortage)
		w.mu.Lock()
		// 目录数和上限都没变时结论照旧，不必每次整根扫描后重复记录。
		repeated := short && r.shortage == shortage
		if w.roots[root.ID] == r {
			r.mode = "scheduled"
			r.reserved = 0
			r.shortage = shortage
			r.network = errors.Is(err, errNetworkMount)
			r.pending = slices.DeleteFunc(r.pending, func(b *directoryBatch) bool { return !b.waiting })
		}
		w.mu.Unlock()
		if s.logger != nil && !repeated {
			reason := "registration_failed"
			if errors.Is(err, errNetworkMount) {
				reason = "network_mount"
			}
			fields := []any{"event", "library.scan.watch_fallback", "root_id", root.ID, "reason", reason}
			if short {
				fields = append(fields, "directories", shortage.directories, "max_user_watches", shortage.limit)
			}
			s.logger.Info("曲库目录切换至定时扫描", fields...)
		}
		wakeWatch(w.refresh)
	}()
}

func (s *Service) refreshWatches(ctx context.Context) error {
	roots, err := s.loadRegisteredRoots(ctx, s.database)
	if err != nil {
		return err
	}
	w := &s.watch
	var joining []string
	w.mu.Lock()
	for _, root := range roots {
		if root.baseline.Valid && w.roots[root.ID].needsRegistration(root) {
			joining = append(joining, root.ID)
		}
	}
	w.mu.Unlock()
	directories, err := s.countDirectories(ctx, joining)
	if err != nil {
		return err
	}
	active := map[string]bool{}
	w.mu.Lock()
	for _, root := range roots {
		prev := w.roots[root.ID]
		if !root.baseline.Valid {
			active[root.ID] = prev != nil && prev.root.revision == root.revision && len(prev.pending) > 0
			continue
		}
		active[root.ID] = true
		if !slices.Contains(joining, root.ID) {
			prev.root = root
			continue
		}
		var opened []string
		if prev != nil {
			for _, path := range prev.root.Exclusions {
				if !slices.Contains(root.Exclusions, path) {
					opened = append(opened, path)
				}
			}
			if prev.cancel != nil {
				prev.cancel()
			}
		}
		current := &watchedRoot{root: root}
		if prev != nil && root.Path == prev.root.Path {
			current.pending = prev.pending
			// 上次因名额不足改为定时扫描的，重新核对期间仍按定时扫描显示和运行。
			if prev.shortage != (watchShortage{}) {
				current.mode, current.shortage = prev.mode, prev.shortage
			}
		}
		w.roots[root.ID] = current
		s.attachWatch(ctx, current, directories[root.ID], opened)
	}
	for id, r := range w.roots {
		if !active[id] {
			if r.cancel != nil {
				r.cancel()
			}
			delete(w.roots, id)
		}
	}
	w.mu.Unlock()
	return nil
}

// countDirectories 用上次整根扫描登记的目录状态估计监视数，免得为了比较上限再遍历一次整棵树。
func (s *Service) countDirectories(ctx context.Context, rootIDs []string) (map[string]int, error) {
	counts := map[string]int{}
	if len(rootIDs) == 0 {
		return counts, nil
	}
	rows, err := s.database.QueryContext(ctx, `SELECT root_id::text,count(*) FROM library_directory_states WHERE root_id=ANY($1::uuid[]) GROUP BY root_id`, rootIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var count int
		if err := rows.Scan(&id, &count); err != nil {
			return nil, err
		}
		counts[id] = count
	}
	return counts, rows.Err()
}

func (s *Service) startRootPoll(ctx context.Context, r registeredRoot, now time.Time) (StartResult, error) {
	return s.StartScan(ctx, StartOptions{Mode: ScanModeIncremental, Trigger: ScanTriggerScheduled, prepare: func(ctx context.Context, tx *sql.Tx) (scanTargets, error) {
		result, err := tx.ExecContext(ctx, `UPDATE library_roots SET last_poll_started_at=$3 WHERE id=$1 AND revision=$2 AND status='active'
		AND watch_baseline_at IS NOT NULL AND last_poll_started_at+poll_interval_minutes*interval '1 minute'<=$3`, r.ID, r.revision, now)
		if err != nil {
			return nil, err
		}
		n, err := result.RowsAffected()
		if err != nil || n == 0 {
			return nil, err
		}
		return scanTargets{r.ID: {revision: r.revision}}, nil
	}})
}

func (s *Service) startWatchBatches(ctx context.Context, r registeredRoot, batches []*directoryBatch) (StartResult, error) {
	w := &s.watch
	return s.StartScan(ctx, StartOptions{Mode: ScanModeIncremental, Trigger: ScanTriggerScheduled, prepare: func(ctx context.Context, tx *sql.Tx) (scanTargets, error) {
		var active bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM library_roots WHERE id=$1 AND revision=$2 AND status='active')`, r.ID, r.revision).Scan(&active); err != nil || !active {
			return nil, err
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		current := w.roots[r.ID]
		if current == nil || current.root.revision != r.revision {
			return nil, nil
		}
		dirs := map[string]bool{}
		trees := map[string]bool{}
		for _, batch := range batches {
			if (current.mode != "realtime" && !batch.waiting) || !slices.Contains(current.pending, batch) || w.clock.Now().Before(batch.due) {
				return nil, nil
			}
			if batch.whole {
				return scanTargets{r.ID: {revision: r.revision}}, nil
			}
			maps.Copy(dirs, batch.directories)
			maps.Copy(trees, batch.removedTrees)
		}
		return scanTargets{r.ID: {revision: r.revision, directories: slices.Sorted(maps.Keys(dirs)), removedTrees: slices.Sorted(maps.Keys(trees))}}, nil
	}})
}

func (s *Service) handleWatchedRoot(ctx context.Context, id string, now time.Time) time.Duration {
	w := &s.watch
	delay := scanSchedulePollInterval
	w.mu.Lock()
	current := w.roots[id]
	if current == nil {
		w.mu.Unlock()
		return delay
	}
	root, mode := current.root, current.mode
	var due []*directoryBatch
	for _, batch := range current.pending {
		if mode != "realtime" && !batch.waiting {
			continue
		}
		if !batch.due.After(now) {
			batch.claimed = true
			due = append(due, batch)
		} else {
			delay = min(delay, batch.due.Sub(now))
		}
	}
	w.mu.Unlock()
	if len(due) > 0 {
		result, err := s.startWatchBatches(ctx, root, due)
		if err != nil || !result.Started {
			return min(delay, time.Second)
		}
		w.mu.Lock()
		current.pending = slices.DeleteFunc(current.pending, func(batch *directoryBatch) bool { return slices.Contains(due, batch) })
		w.mu.Unlock()

		return 0
	}
	if mode == "scheduled" {
		if !root.lastPoll.Valid {
			var anchor time.Time
			err := s.database.QueryRowContext(ctx, `UPDATE library_roots SET last_poll_started_at=coalesce(last_poll_started_at,$3)
			 WHERE id=$1 AND revision=$2 AND status='active' RETURNING last_poll_started_at`, id, root.revision, now).Scan(&anchor)
			if err != nil {
				return delay
			}
			root.lastPoll = sql.NullTime{Time: anchor, Valid: true}
			w.mu.Lock()
			current.root.lastPoll = root.lastPoll
			w.mu.Unlock()
		}
		next := root.lastPoll.Time.Add(time.Duration(root.interval) * time.Minute)
		if next.After(now) {
			return min(delay, next.Sub(now))
		}
		result, err := s.startRootPoll(ctx, root, now)
		if err == nil && (result.Started || result.Scan.ID == "") {
			wakeWatch(w.refresh)
		}
		return time.Second
	}
	return delay
}

// RunDirectoryWatcher 与每日调度共用读库间隔。文件事件只唤醒内存队列，
// 根设置或扫描终态另行唤醒刷新，避免持续拷贝触发持续查询。
func (s *Service) RunDirectoryWatcher(ctx context.Context) {
	w := &s.watch
	defer func() {
		w.mu.Lock()
		for _, root := range w.roots {
			if root.cancel != nil {
				root.cancel()
			}
		}
		clear(w.roots)
		w.mu.Unlock()
		w.workers.Wait()
	}()
	var refreshAt time.Time
	for ctx.Err() == nil {
		now := w.clock.Now()
		if !refreshAt.After(now) {
			if err := s.refreshWatches(ctx); err != nil && ctx.Err() == nil && s.logger != nil {
				s.logger.Warn("无法刷新曲库目录监听配置")
			}
			refreshAt = now.Add(scanSchedulePollInterval)
		}
		w.mu.Lock()
		ids := slices.Sorted(maps.Keys(w.roots))
		w.mu.Unlock()
		delay := refreshAt.Sub(now)
		for _, id := range ids {
			delay = min(delay, s.handleWatchedRoot(ctx, id, now))
		}
		timer := w.clock.NewTimer(max(0, delay))
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-w.refresh:
			timer.Stop()
			refreshAt = time.Time{}
		case <-w.wake:
			timer.Stop()
		case <-timer.C():
		}
	}
}

// SavePollInterval 保存根自己的间隔，独立于每日全库扫描设置和目录操作版本。
func (s *Service) SavePollInterval(ctx context.Context, id string, minutes int) error {
	switch minutes {
	case 15, 60, 240, 720, 1440:
	default:
		return &RootOperationError{Code: "invalid_input", Message: i18n.T("定时扫描间隔无效。", "The scheduled scan interval is invalid.")}
	}
	result, err := s.database.ExecContext(ctx, `UPDATE library_roots SET poll_interval_minutes=$2 WHERE id=$1`, id, minutes)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return &RootOperationError{Code: "not_found", Message: i18n.T("目录不存在。", "Music folder not found.")}
	}
	wakeWatch(s.watch.refresh)
	return nil
}
