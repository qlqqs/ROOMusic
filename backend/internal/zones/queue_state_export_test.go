package zones

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/zones/queue"
)

// QueueStateProbe 返回内存中队列状态的副本，供集成用例与库里的行对照。
func QueueStateProbe(t *testing.T, s *Service, userID, zoneID string) queue.State {
	t.Helper()
	u, err := s.user(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	u.mu.RLock()
	z := u.zones[zoneID]
	u.mu.RUnlock()
	if z == nil {
		t.Fatalf("播放区 %s 缺少运行时", zoneID)
	}
	z.mu.Lock()
	defer z.mu.Unlock()
	q := z.persisted.Queue
	q.Entries, q.History, q.Bag = slices.Clone(q.Entries), slices.Clone(q.History), slices.Clone(q.Bag)
	return q
}
