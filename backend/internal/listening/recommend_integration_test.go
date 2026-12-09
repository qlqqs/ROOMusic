package listening

import (
	"math"
	"testing"
	"time"
)

func TestPostgreSQLRecommendationWeights(t *testing.T) {
	f := newListeningFixture(t)
	u, other := f.user(t), f.user(t)
	release := f.release(t, "口味样本")
	track := f.track(t, release, "播放", 200)
	for _, days := range []int{366, 365, 30, 0, -1} {
		f.playAt(t, u, track, baseTime.AddDate(0, 0, -days))
	}
	f.playAt(t, other, track, baseTime)
	paused := f.track(t, release, "暂停", 200)
	for _, days := range []int{58, 45, 29} {
		f.exec(t, `INSERT INTO play_skips(user_id,track_id,played_seconds,skipped_at) VALUES($1,$2,2.5,$3)`, u, paused, baseTime.AddDate(0, 0, -days))
	}
	spread := f.track(t, release, "超出窗口", 200)
	for _, days := range []int{31, 25, 0} {
		f.exec(t, `INSERT INTO play_skips(user_id,track_id,played_seconds,skipped_at) VALUES($1,$2,2.5,$3)`, u, spread, baseTime.AddDate(0, 0, -days))
	}
	read := func(now time.Time) map[string]ListeningWeight {
		t.Helper()
		tx, err := f.database.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		weights, err := RecommendationWeights(t.Context(), tx, u, now)
		if err != nil {
			t.Fatal(err)
		}
		byID := map[string]ListeningWeight{}
		for _, w := range weights {
			byID[w.TrackID] = w
		}
		return byID
	}
	w := read(baseTime)
	want := 1.5 + math.Pow(0.5, 365.0/30)
	if p := w[track]; p.Plays != 4 || math.Abs(p.Weight-want) > 1e-9 || p.LastPlayed == nil || !p.LastPlayed.Equal(baseTime) {
		t.Fatalf("365 天窗口与半衰期：%+v，期望权重 %g", p, want)
	}
	if w[spread].Paused || !w[paused].Paused || read(baseTime.AddDate(0, 0, 1))[paused].Paused {
		t.Fatal("30 天暂停到期边界不符")
	}
	f.playAt(t, other, paused, baseTime)
	if !read(baseTime)[paused].Paused {
		t.Fatal("其他成员的播放解除了暂停")
	}
	f.playAt(t, u, paused, baseTime)
	if read(baseTime)[paused].Paused || f.count(t, "SELECT count(*) FROM play_skips WHERE track_id=$1", paused) != 3 {
		t.Fatal("计次恢复或原始跳过记录不符")
	}
}
