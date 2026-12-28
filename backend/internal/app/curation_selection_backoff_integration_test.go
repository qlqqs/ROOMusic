package app

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
)

func TestPostgreSQL整理第一档连续限流只推迟缺详情的项(t *testing.T) {
	s := liveGapsEditions(5)
	s.External.Releases = s.External.Releases[:1]
	remote := s.External.Releases[0].ID
	source := liveGapsSource(t, s)
	var reads atomic.Int32
	f, clock := newClockedProgramFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mb/release/"+remote {
			n := reads.Add(1)
			if n <= 2 {
				w.Header().Set("Retry-After", fmt.Sprint(12*n))
				http.Error(w, "来源正在限流", http.StatusServiceUnavailable)
				return
			}
		}
		source.ServeHTTP(w, r)
	}))
	target, tracks := liveGapsLocal(t, f, s, s.Local.Album)
	tagFixtureRelease(t, f, target, tracks, remote)
	answerCorrection := func() {
		request := f.next(t, false)
		items := correctionRequestItems(t, request, 1)
		request.answerFill(t, items[0])
	}
	// 第二次限流由新来的那张试探时碰上，原来那张还在等来源恢复。
	probe := target
	var waiting curation.WorkState
	clock.advance(t, 0)
	for i, d := range []time.Duration{12 * time.Second, 24 * time.Second} {
		deadline := clock.options().Now().Add(d)
		got := b3WorkState(t, f.application, "release", probe)
		if got.Status != "try_later" || got.NextAttemptAt == nil || !got.NextAttemptAt.Equal(deadline) || got.RetryCount != 0 || reads.Load() != int32(i+1) {
			t.Fatalf("第 %d 次来源恢复时间，实际 %+v，出站 %d 次", i+1, got, reads.Load())
		}
		if i == 0 {
			waiting = got
			f.pause(t)
			other, _ := liveGapsLocal(t, f, s, "同批独立的发行")
			probe = other
			f.configure(t, &f.admin)
			peer := f.verification(t, other)
			f.update(t, "PUT", curationBase+"/settings", map[string]any{"paused": false, "model_concurrency": 1})
			request := f.next(t, false)
			requireCurationRuleItems(t, request, peer.ID)
			request.keepName(t, peer.ID, "本地证据不足")
			modelWaitResolution(t, f, peer.ID, "kept")
			answerCorrection()
		} else if kept := b3WorkState(t, f.application, "release", target); kept.Status != "try_later" || kept.RetryCount != 0 ||
			kept.Generation != waiting.Generation || !kept.NextAttemptAt.Equal(*waiting.NextAttemptAt) || !kept.UpdatedAt.Equal(waiting.UpdatedAt) {
			t.Fatalf("没有试探的那张不应变化：%+v → %+v", waiting, kept)
		}
		clock.advance(t, d)
		if i == 0 {
			answerCorrection()
		}
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM external_links WHERE object_id=$1 AND external_id=$2`, target, remote)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id IN ($1,$2)
		AND (needs_work OR status IN ('pending','try_later','query_error') OR result ? 'retry')`, target, probe)
	if reads.Load() != 3 {
		t.Fatalf("两次 503 与一次成功共三次，实际 %d", reads.Load())
	}
	schedulerWait(t, "两个独立修正范围完成", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='done'`) == 2
	})
	requireCurationRuleRequestCount(t, f, 3)
}
