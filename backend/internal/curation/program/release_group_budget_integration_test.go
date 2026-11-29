package program

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func TestPostgreSQLAlbumGroupBudget341RestoresPersistedCursor(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	release, _ := f.release(t, "合成可恢复专辑", "合成乐队")
	f.exec(t, `UPDATE releases SET curation_confirmed=true WHERE id=$1`, release)
	f.exec(t, `UPDATE tracks SET duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, release)
	e, err := f.writer.LoadCurationEvidence(ctx, []string{release})
	requirePendingRefreshOK(t, err)
	var interrupted atomic.Bool
	upstream := newGroupBudgetHTTP(t, e[release], 12, func(w http.ResponseWriter, _ *http.Request, detail int) bool {
		if detail == 6 && !interrupted.Swap(true) {
			w.WriteHeader(http.StatusBadRequest)
			return true
		}
		return false
	})
	gate := curation.NewSources(f.db, curation.SourceRegistration{
		Declaration: musicbrainz.Declaration(), Releases: upstream.client, Recordings: upstream.client,
	})
	now := time.Now()
	worker := func() *Worker {
		return NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil,
			Options{Now: func() time.Time { return now }})
	}
	w := worker()
	requirePendingRefreshOK(t, w.refreshQueueProjection(ctx))
	item := requireQueueItem(t, w, "release")
	if err := w.processQueueItem(ctx, item); !errors.Is(err, errAlbumWaiting) {
		t.Fatalf("第六版查询出错应写入发行重试，得到 %v", err)
	}
	waiting := testQueueWorkState(t, w, "release", release)
	review, err := previousReview(waiting)
	requirePendingRefreshOK(t, err)
	if waiting.Status != "try_later" || waiting.NextAttemptAt == nil || review.Retry == nil ||
		review.Retry.Step != "name" || review.Retry.RequestsUsed != 9 {
		t.Fatalf("发行组查询已计九次首发，持久化游标 = %s，状态 = %s", waiting.Result, waiting.Status)
	}

	now = *waiting.NextAttemptAt
	w = worker()
	requirePendingRefreshOK(t, w.drainQueues(ctx, []string{"release"}))
	done := testQueueWorkState(t, w, "release", release)
	var result struct {
		Snapshot  MatchSnapshot `json:"match_snapshot"`
		Conflicts []string      `json:"conflicts"`
		Retry     *matchRetry   `json:"retry"`
	}
	requirePendingRefreshOK(t, json.Unmarshal(done.Result, &result))
	_, detailCalls := upstream.calls()
	if done.Status != "conflict" || result.Retry != nil || result.Snapshot.GroupRequestsUsed != 15 ||
		!slices.Equal(result.Conflicts, []string{"request_limit"}) ||
		!slices.Equal(detailCalls, []int{1, 2, 3, 4, 5, 6, 6, 7, 8, 9, 10, 11}) {
		t.Fatalf("设计 3.4.1：应恢复剩余六次，状态 %s、计数 %d、冲突 %v、详情顺序 %v",
			done.Status, result.Snapshot.GroupRequestsUsed, result.Conflicts, detailCalls)
	}
}
