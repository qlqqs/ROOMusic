package zones

import "testing"

// 保留运行时引用，以便删除播放区后也能等待在途选曲完成写回复核。
func AutoplayIdleProbe(t *testing.T, s *Service, userID, zoneID string) func() bool {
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
	return func() bool {
		if !z.dispatch.TryLock() {
			return false
		}
		defer z.dispatch.Unlock()
		z.mu.Lock()
		defer z.mu.Unlock()
		return z.autoplay.cancel == nil
	}
}
