package zones

import (
	"maps"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/zones/queue"
)

// UpcomingTrackIDs 按用户和播放区顺序返回正在播放及即将播放的曲目，每首仅保留首次出现的位置。
func (s *Service) UpcomingTrackIDs(perZone int) []string {
	if perZone < 1 {
		return nil
	}
	s.mu.Lock()
	users := make([]*userRuntime, 0, len(s.users))
	for _, id := range slices.Sorted(maps.Keys(s.users)) {
		users = append(users, s.users[id])
	}
	s.mu.Unlock()

	var ids []string
	seen := make(map[string]bool)
	for _, u := range users {
		u.mu.RLock()
		for _, z := range u.order {
			for _, entry := range z.upcomingEntries(perZone) {
				if !seen[entry.TrackID] {
					ids = append(ids, entry.TrackID)
					seen[entry.TrackID] = true
				}
			}
		}
		u.mu.RUnlock()
	}
	return ids
}

func (z *zoneRuntime) upcomingEntries(limit int) []queue.Entry {
	z.mu.Lock()
	defer z.mu.Unlock()
	q := z.persisted.Queue
	if z.intent != "play" || q.CurrentEntryID == "" {
		return nil
	}
	current, ok := queue.CurrentEntry(q)
	if !ok {
		return nil
	}
	entries := []queue.Entry{current}
	limit = min(limit, len(q.Entries))
	if q.Mode == queue.ModeRepeatOne || limit == 1 {
		return entries
	}
	entries = append(entries, queue.UpNext(q, limit-1)...)
	if q.Mode == queue.ModeRepeatAll && len(entries) < limit {
		entries = append(entries, q.Entries[:limit-len(entries)]...)
	}
	return entries
}
