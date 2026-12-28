package zones

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/zones/queue"
)

func (c Command) allowedOnDevice(kind string) bool {
	if c.clientQueue {
		return kind == "subsonic"
	}
	return kind != "subsonic" || c.Command == "set_settings"
}

// sameTracks 判断曲目序列与现有条目的长度、次序是否完全相同，ID 不区分大小写。
func sameTracks(entries []queue.Entry, trackIDs []string) bool {
	return slices.EqualFunc(entries, trackIDs, func(e queue.Entry, id string) bool { return strings.EqualFold(e.TrackID, id) })
}

// SaveClientQueue 将客户端的队列、游标和位置一次提交，播放仍由客户端负责。
// 曲目序列与现有队列相同时保留条目，只更新当前项、位置和保存时间。
func (s *Service) SaveClientQueue(ctx context.Context, userID, zoneID string, ids []string, index int, seconds float64) error {
	if !validSeconds(seconds) {
		return ErrInvalidInput
	}
	c := Command{Command: "clear_queue", clientQueue: true}
	if len(ids) > 0 {
		if index < 0 || index >= len(ids) {
			return ErrInvalidInput
		}
		c.Command, c.TrackIDs, c.StartIndex, c.PositionSeconds = "replace_queue", ids, index, seconds
	}
	_, err := s.Command(ctx, userID, zoneID, c)
	return err
}

type SavedQueue struct {
	Entries         []QueueEntry
	Index           int
	PositionSeconds float64
	Changed         time.Time
	ChangedBy       string
}

func (s *Service) LatestQueue(ctx context.Context, userID string) (*SavedQueue, error) {
	u, err := s.user(ctx, userID)
	if err != nil {
		return nil, err
	}
	if err = s.syncManaged(ctx, userID, u); err != nil {
		return nil, err
	}
	u.mu.RLock()
	defer u.mu.RUnlock()
	unlock := lockUserZones(u)
	defer unlock()
	var latest *zoneRuntime
	var changed time.Time
	for _, z := range u.order {
		if !z.visible() || len(z.persisted.Queue.Entries) == 0 {
			continue
		}
		at := z.persisted.PositionSavedAt
		if played := z.persisted.LastPlayedAt; played != nil && played.After(at) {
			at = *played
		}
		if latest == nil || at.After(changed) {
			latest, changed = z, at
		}
	}
	if latest == nil {
		return nil, nil
	}
	q := latest.persisted.Queue
	tracks, err := s.loadSummaries(ctx, q.Entries)
	if err != nil {
		return nil, err
	}
	entries, err := queueProjection(q.Entries, tracks)
	if err != nil {
		return nil, err
	}
	return &SavedQueue{Entries: entries, Index: max(0, entryIndex(q.Entries, q.CurrentEntryID)), PositionSeconds: positionAt(latest, s.options.Now(), tracks), Changed: changed, ChangedBy: latest.device.Name}, nil
}
