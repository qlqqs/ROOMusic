package program

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestPostgreSQLQueueProjectionRoundReadsSettingsOnce(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	for range pageSize + 1 {
		f.release(t, "合成投影发行", "合成艺人")
	}
	db := traceQueueDatabase(t, f.db)
	gate := curation.NewSources(db)
	scanChecks := 0
	w := NewWorker(db, f.writer, gate, func(context.Context) (bool, error) {
		scanChecks++
		return false, nil
	}, nil, Options{})

	var calls []*scaleSQL
	requirePendingRefreshOK(t, w.refreshChanged(context.WithValue(ctx, scaleTraceKey{}, &calls)))
	var projected int
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM curation_work_states WHERE subject='release'`).Scan(&projected))
	if projected != pageSize+1 {
		t.Errorf("完成投影的发行有 %d 张，期望 %d 张", projected, pageSize+1)
	}
	if scanChecks != 1 {
		t.Errorf("本轮就绪扫描检查 %d 次，期望 1 次", scanChecks)
	}
	if got := countIdentificationOrderReads(calls); got != 1 {
		t.Errorf("本轮读取识别来源顺序 %d 次，期望 1 次", got)
	}
}

func countIdentificationOrderReads(calls []*scaleSQL) int {
	reads := 0
	for _, call := range calls {
		if strings.Contains(call.query, "FROM curation_source_order_versions v") &&
			(slices.Contains(call.args, any(sources.Identification)) || slices.Contains(call.args, any(string(sources.Identification)))) {
			reads++
		}
	}
	return reads
}

func TestPostgreSQLQueueProjectionRefreshesIdentificationOrder(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	f.exec(t, `INSERT INTO source_plugins(id,manifest,capabilities,sha256,wasm_hash,manifest_hash)
 SELECT id,jsonb_build_object('name',id),'["album_search"]',id,id,id
 FROM unnest(ARRAY['synthetic-first','synthetic-second']) id`)
	first, second := "plugin:synthetic-first", "plugin:synthetic-second"
	db := traceQueueDatabase(t, f.db)
	gate := curation.NewSources(db)
	gate.ReplacePlugins([]curation.SourceRegistration{
		{Declaration: sources.Declaration{ID: first, DefaultEnabled: true, Capabilities: []sources.Capability{sources.AlbumSearch}}},
		{Declaration: sources.Declaration{ID: second, DefaultEnabled: true, Capabilities: []sources.Capability{sources.AlbumSearch}}},
	})
	w := NewWorker(db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil, Options{})
	orders, err := gate.ListOrders(ctx)
	requirePendingRefreshOK(t, err)
	var version int64
	for _, order := range orders {
		if order.Capability == sources.Identification {
			version = order.Version
		}
	}
	selected, err := gate.SetOrder(ctx, string(sources.Identification), version, []string{first, second})
	requirePendingRefreshOK(t, err)
	var calls []*scaleSQL
	traced := context.WithValue(ctx, scaleTraceKey{}, &calls)
	requirePendingRefreshOK(t, w.drainQueues(traced, nil))

	_, err = gate.SetOrder(ctx, string(sources.Identification), selected.Version, []string{second, first})
	requirePendingRefreshOK(t, err)
	calls = nil
	requirePendingRefreshOK(t, w.drainQueues(traced, nil))
	if got := countIdentificationOrderReads(calls); got != 1 {
		t.Errorf("改序后下一轮读取识别来源顺序 %d 次，期望 1 次", got)
	}
}

func TestPostgreSQLQueueMediaRecoverySkipsUnchangedDone(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	unchangedRelease, unchanged := f.release(t, "摘要未变", "合成艺人")
	changedRelease, changed := f.release(t, "摘要变化", "合成艺人")
	db := traceQueueDatabase(t, f.db)
	w := NewWorker(db, f.writer, curation.NewSources(f.db), nil, nil, Options{})
	batch, err := f.writer.OpenBatch(ctx, "program")
	requirePendingRefreshOK(t, err)
	const oldDigest, newDigest = "old-digest", "new-digest"
	items := []mediaRecovery{
		{Subject: "lyrics", ID: unchanged, Release: unchangedRelease, input: oldDigest},
		{Subject: "lyrics", ID: changed, Release: changedRelease, input: newDigest},
	}
	for i := range items {
		item := &items[i]
		// 模拟歌词已写入下一代，而进程尚未保存这一代的工作结论。
		next := unit{subject: item.Subject, id: item.ID, ruleVersion: LyricsRuleVersion, generation: 2}
		result, err := f.writer.ApplyLyrics(ctx, curation.LyricsRequest{
			TrackID: item.ID, Text: "合成歌词", Source: curation.Source{Kind: "source", Provider: "lrclib", Basis: "合成来源"},
			ExternalID: item.ID, BatchID: batch.ID, Key: next.key("lyrics"),
		})
		requirePendingRefreshOK(t, err)
		if result.OperationID == "" {
			t.Fatal("夹具未保存歌词操作")
		}
		item.state = curation.WorkState{Subject: item.Subject, TargetID: item.ID, Status: "done",
			InputDigest: oldDigest, RuleVersion: LyricsRuleVersion, Attempts: 1, Generation: 1}
		requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, item.state))
	}

	var calls []*scaleSQL
	traced := context.WithValue(ctx, scaleTraceKey{}, &calls)
	tx, err := db.BeginTx(traced, nil)
	requirePendingRefreshOK(t, err)
	defer tx.Rollback()
	projected := []queueProjection{
		{Subject: "lyrics", ID: unchanged, Release: unchangedRelease},
		{Subject: "lyrics", ID: changed, Release: changedRelease, Need: true},
	}
	requirePendingRefreshOK(t, w.saveMediaProjection(traced, tx, projected, items, releaseMediaBindings))
	requirePendingRefreshOK(t, tx.Commit())
	var submitted []mediaRecovery
	for _, call := range calls {
		if !strings.Contains(call.query, "WHERE o.origin->>'source'='curation'") {
			continue
		}
		for _, arg := range call.args {
			if data, ok := arg.(json.RawMessage); ok {
				requirePendingRefreshOK(t, json.Unmarshal(data, &submitted))
			}
		}
	}
	if len(submitted) != 1 || submitted[0].ID != changed {
		t.Errorf("恢复绑定收到 %+v，期望仅收到摘要变化的歌词", submitted)
	}
	for _, want := range []struct {
		id, digest string
		generation int
	}{
		{unchanged, oldDigest, 1},
		{changed, newDigest, 2},
	} {
		state := testQueueWorkState(t, w, "lyrics", want.id)
		var needsWork bool
		requirePendingRefreshOK(t, db.QueryRowContext(ctx, `SELECT needs_work FROM curation_work_states WHERE subject='lyrics' AND target_id=$1`, want.id).Scan(&needsWork))
		if state.Status != "done" || state.Generation != want.generation || state.Attempts != want.generation ||
			state.InputDigest != want.digest || needsWork {
			t.Errorf("歌词 %s 恢复后为 %+v、需要处理=%t，期望 done、代次和次数均为 %d、摘要 %q、无需处理",
				want.id, state, needsWork, want.generation, want.digest)
		}
	}
}
