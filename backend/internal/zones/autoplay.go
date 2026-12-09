package zones

import (
	"context"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/zones/queue"
)

type WeightedTrack struct {
	ID     string
	Weight float64
}

// Autoplay 根据最近播放的曲目选曲，exclude 包含队列与队列历史中的曲目。
type Autoplay func(ctx context.Context, recent []WeightedTrack, exclude []string, count int) ([]string, error)

// SetAutoplay 在分析工作者取得播放区优先队列后接入选曲服务。
func (s *Service) SetAutoplay(selectTracks Autoplay) {
	if selectTracks == nil {
		s.autoplay.Store(nil)
		return
	}
	s.autoplay.Store(&selectTracks)
}

// 由播放区锁保护。取消后仍保留在途标记，直到选曲返回。
type autoplayState struct {
	entryID   string
	cancel    context.CancelFunc
	attempted map[string]bool
}

func (a *autoplayState) forgetRemoved(change *QueueChange, q queue.State) {
	if len(a.attempted) == 0 {
		return
	}
	switch change.Kind {
	case "clear":
		a.attempted = nil
	case "remove":
		delete(a.attempted, change.EntryID)
	case "replace", "reload":
		kept := make(map[string]bool)
		for _, e := range q.Entries {
			if a.attempted[e.EntryID] {
				kept[e.EntryID] = true
			}
		}
		a.attempted = kept
	}
}

func (z *zoneRuntime) autoplayTail() string {
	q := z.persisted.Queue
	if z.deleted || z.leaderZoneID != "" || z.intent != "play" || !z.online || !z.persisted.Settings.Autoplay || q.Mode != queue.ModeSequential || q.CurrentEntryID == "" {
		return ""
	}
	for _, entry := range slices.Backward(q.Entries) {
		if z.cursorTracks[entry.TrackID].Present && !failed(z, entry.EntryID) {
			if entry.EntryID == q.CurrentEntryID {
				return entry.EntryID
			}
			break
		}
	}
	return ""
}

func autoplaySeeds(q queue.State) ([]WeightedTrack, []string) {
	trackByEntry := make(map[string]string, len(q.Entries))
	exclude := make([]string, 0, len(q.Entries))
	seen := make(map[string]bool, len(q.Entries))
	for _, e := range q.Entries {
		trackByEntry[e.EntryID] = e.TrackID
		if !seen[e.TrackID] {
			seen[e.TrackID] = true
			exclude = append(exclude, e.TrackID)
		}
	}
	// 队列历史保存条目标识，移除条目时其历史也会同步删除。
	recent := []WeightedTrack{{ID: trackByEntry[q.CurrentEntryID], Weight: 5}}
	for _, entry := range slices.Backward(q.History) {
		if id := trackByEntry[entry]; id != "" {
			recent = append(recent, WeightedTrack{ID: id, Weight: float64(5 - len(recent))})
			if len(recent) == 5 {
				break
			}
		}
	}
	return recent, exclude
}

func (s *Service) updateAutoplay(userID string, z *zoneRuntime) {
	selectTracks := s.autoplay.Load()
	if selectTracks == nil || s.closed.Load() {
		return
	}
	tail := z.autoplayTail()
	a := &z.autoplay
	if a.cancel != nil {
		if tail != a.entryID {
			a.cancel()
		}
		return
	}
	if tail == "" || a.attempted[tail] {
		return
	}
	if a.attempted == nil {
		a.attempted = make(map[string]bool)
	}
	a.attempted[tail] = true
	ctx, cancel := context.WithCancel(s.ctx)
	a.entryID, a.cancel = tail, cancel
	q := z.persisted.Queue
	s.workers.Go(func() {
		defer cancel()
		recent, exclude := autoplaySeeds(q)
		ids, err := (*selectTracks)(ctx, recent, exclude, 10)
		s.finishAutoplay(ctx, userID, z, tail, ids, err)
	})
}

func (s *Service) finishAutoplay(ctx context.Context, userID string, z *zoneRuntime, tail string, ids []string, err error) {
	z.dispatch.Lock()
	defer z.dispatch.Unlock()
	z.mu.Lock()
	var result CommandResult
	zoneID := z.persisted.ZoneID
	if ctx.Err() == nil && z.autoplayTail() == tail && err == nil && len(ids) > 0 {
		// 选曲期间用户可能把结果中的曲目插在当前项之前，队尾仍然相同。
		queued := make(map[string]bool, len(z.persisted.Queue.Entries))
		for _, e := range z.persisted.Queue.Entries {
			queued[e.TrackID] = true
		}
		selected := make([]string, 0, len(ids))
		for _, id := range ids {
			if !queued[id] {
				selected = append(selected, id)
				queued[id] = true
			}
		}
		if len(selected) > 0 {
			result, err = s.commandLocked(ctx, userID, z, Command{Command: "enqueue", TrackIDs: selected})
		}
	}
	canceled := ctx.Err() != nil
	z.autoplay.cancel = nil
	s.updateAutoplay(userID, z)
	z.mu.Unlock()

	if err != nil && !canceled {
		s.options.Logger.Warn("自动续播失败", "event", "playback.autoplay.failed", "zone_id", zoneID, "error", err)
	}
	if result.QueueChange != nil {
		s.publishQueue(userID, zoneID, result.QueueChange)
		s.publishZone(userID, result.Zone)
		s.options.Logger.Info("已追加自动续播曲目", "event", "playback.autoplay.appended", "zone_id", zoneID, "count", result.AffectedEntries)
	}
}
