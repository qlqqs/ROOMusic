package model

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
)

var errSyntheticProbe = errors.New("合成探测中止")

// probeObserverLauncher 在探测时记下调度器是否仍在冷却，然后中止探测。
type probeObserverLauncher struct {
	correctionUsageLauncher
	s       **Scheduler
	cooling *bool
}

func (l probeObserverLauncher) Probe(context.Context, string, string, bool) (int64, int64, *curation.ModelFailure, error) {
	s := *l.s
	s.mu.RLock()
	*l.cooling = s.options.Now().Before(s.providerUntil) || s.providerBackoff != 0 || s.activeBackoff != 0
	s.mu.RUnlock()
	return 0, 0, nil, errSyntheticProbe
}

func providerBackoffScheduler(t *testing.T, now *atomic.Int64, launcher Launcher) *Scheduler {
	t.Helper()
	db := sql.OpenDB(correctionUsageDB{})
	t.Cleanup(func() { _ = db.Close() })
	return NewScheduler(db, curation.NewWriter(db, "", nil), curation.NewSources(db), launcher, nil,
		Options{Now: func() time.Time { return time.Unix(0, now.Load()).UTC() }})
}

// 没有 Retry-After 时进程内冷却从 5 秒翻倍，最长 3 分钟（ADR 0009 第 6.1 节）。
func TestProviderBackoffCapsAtThreeMinutes(t *testing.T) {
	var now atomic.Int64
	now.Store(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC).UnixNano())
	s := providerBackoffScheduler(t, &now, correctionUsageLauncher{})
	want := []time.Duration{5, 10, 20, 40, 80, 160, 180, 180}
	for i, seconds := range want {
		s.pauseProvider(-1)
		s.mu.RLock()
		got := s.providerUntil.Sub(s.options.Now())
		s.mu.RUnlock()
		if got != seconds*time.Second {
			t.Fatalf("第 %d 次冷却 %v，期望 %v", i+1, got, seconds*time.Second)
		}
		// 冷却到期后的下一次失败才翻倍。
		now.Add(int64(got))
	}
}

// 手动重试在探测前清除进程内的冷却与退避，探测成功后立即可以领取，下一次失败重新从 5 秒开始。
func TestRetryModelClearsProviderCooldown(t *testing.T) {
	var now atomic.Int64
	now.Store(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC).UnixNano())
	var s *Scheduler
	cooling := true
	s = providerBackoffScheduler(t, &now, probeObserverLauncher{s: &s, cooling: &cooling})
	for range 6 {
		s.pauseProvider(-1)
		s.mu.RLock()
		until := s.providerUntil
		s.mu.RUnlock()
		now.Store(until.UnixNano())
	}
	s.pauseProvider(-1)
	if _, err := s.RetryModel(t.Context()); !errors.Is(err, errSyntheticProbe) {
		t.Fatalf("手动重试应发出探测，实际错误 %v", err)
	}
	if cooling {
		t.Fatal("手动重试探测时仍保留进程内冷却")
	}
}
