package program

import (
	"net/http"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLProgramDismissedConflictRecheck(t *testing.T) {
	f := newShelvedPendingFixture(t, "release_match")
	ctx := t.Context()
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	f.exec(t, `UPDATE releases SET curation_confirmed=true WHERE id=$1`, f.releaseID)
	f.exec(t, `UPDATE tracks SET duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.releaseID)
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	f.worker.opts.Now = func() time.Time { return now }
	run := func(t *testing.T) {
		t.Helper()
		requirePendingRefreshOK(t, f.worker.refreshQueueProjection(ctx))
		requirePendingRefreshOK(t, f.worker.walk(ctx, false, nil, false))
	}
	run(t)
	initial := testQueueWorkState(t, f.worker, "release", f.releaseID)
	if initial.Status != "unmatched" || initial.FileDigest == "" || f.finder.searches == 0 {
		t.Fatalf("合成发行应完成初次识别并保留文件摘要，实际状态 %s、摘要 %q、查询 %d 次",
			initial.Status, initial.FileDigest, f.finder.searches)
	}

	conflict := curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "conflict", Reason: "ambiguous_editions",
		CheckedAt: &now, SnapshotID: uuid.New(), Conflicts: []string{"ambiguous_editions"},
	}
	requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(ctx, f.db, f.releaseID, conflict))
	due := now.Add(90 * 24 * time.Hour)
	f.exec(t, `UPDATE curation_work_states SET status='conflict',next_attempt_at=$2
 WHERE subject='release' AND target_id=$1`, f.releaseID, due)
	pending := f.seedLegacyMatchItem(t, nil)
	_, err := f.writer.DismissMatchConflict(ctx, f.releaseID, f.adminID, uuid.New(), curation.MatchDismissal{
		Source: conflict.Source, SnapshotID: conflict.SnapshotID, Reason: "合成证据不足",
	}, uuid.New())
	requirePendingRefreshOK(t, err)
	before := testQueueWorkState(t, f.worker, "release", f.releaseID)
	searches := f.finder.searches
	assertProcessed := func(t *testing.T, want int64) {
		t.Helper()
		progress, err := f.writer.Progress(ctx, MatchRuleVersion, nil)
		requirePendingRefreshOK(t, err)
		if progress.Releases.Total != 1 || progress.Releases.Processed != want {
			t.Errorf("进度应为 %d/1 已处理，实际 %+v", want, progress.Releases)
		}
	}

	t.Run("迟到的模型判定", func(t *testing.T) {
		err := f.writer.SubmitJudge(ctx, pending, curation.JudgeAnswer{
			ItemID: pending.ID, Decision: "select", SelectedID: f.remote.ID,
		})
		if status, code, _ := operations.Problem(err); status != http.StatusConflict || code != "item_stale" {
			t.Fatalf("忽略后应拒绝原待定项的模型判定，实际 %d %s：%v", status, code, err)
		}
		item := f.load(t, pending.ID)
		if item.Status != "resolved" || item.Resolution == nil || *item.Resolution != "superseded" {
			t.Fatalf("原模型待定项应已结束，实际 %+v", item)
		}
	})

	assertSkipped := func(t *testing.T) {
		t.Helper()
		run(t)
		after := testQueueWorkState(t, f.worker, "release", f.releaseID)
		rows, err := f.writer.ReleaseMatchResults(ctx, f.releaseID)
		requirePendingRefreshOK(t, err)
		if f.finder.searches != searches || after.Status != "conflict" || after.Attempts != before.Attempts ||
			after.RequeryMatchVersion != 0 || after.DismissedFileDigest != initial.FileDigest ||
			len(rows) != 1 || rows[0].SnapshotID != conflict.SnapshotID {
			t.Errorf("忽略应继续生效并保留冲突快照：搜索 %d → %d，工作状态 %+v，结论 %+v", searches, f.finder.searches, after, rows)
		}
	}
	t.Run("规则升级", func(t *testing.T) {
		f.exec(t, `UPDATE curation_work_states SET match_rule_version=$2
 WHERE subject='release' AND target_id=$1`, f.releaseID, MatchRuleVersion-1)
		assertProcessed(t, 1)
		assertSkipped(t)
		assertProcessed(t, 1)
	})
	t.Run("识别输入变化", func(t *testing.T) {
		f.exec(t, `UPDATE curation_work_states SET match_rule_version=$2
 WHERE subject='release' AND target_id=$1`, f.releaseID, MatchRuleVersion)
		f.exec(t, `UPDATE tracks SET title='同一文件的新解析曲名'
 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.releaseID)
		f.refreshLayers(t, f.releaseID)
		rows, err := f.writer.LoadCurationEvidence(ctx, []string{f.releaseID})
		requirePendingRefreshOK(t, err)
		e := rows[f.releaseID]
		if e.FileDigest != initial.FileDigest || ReleaseDigest(e) == initial.InputDigest {
			t.Fatal("测试仅应改变识别输入摘要")
		}
		assertSkipped(t)
	})
	t.Run("定期重查到期", func(t *testing.T) {
		f.exec(t, `UPDATE tracks SET title='曲'||position
 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.releaseID)
		f.refreshLayers(t, f.releaseID)
		now = due
		assertSkipped(t)
	})
	t.Run("文件变化", func(t *testing.T) {
		f.exec(t, `UPDATE curation_work_states SET next_attempt_at=$2,match_rule_version=$3
 WHERE subject='release' AND target_id=$1`, f.releaseID, now.Add(24*time.Hour), MatchRuleVersion-1)
		assertProcessed(t, 1)
		f.exec(t, `UPDATE tracks SET source_size=coalesce(source_size,0)+1
 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.releaseID)
		assertProcessed(t, 0)
		run(t)
		after := testQueueWorkState(t, f.worker, "release", f.releaseID)
		rows, err := f.writer.ReleaseMatchResults(ctx, f.releaseID)
		requirePendingRefreshOK(t, err)
		if f.finder.searches <= searches || after.Status != "unmatched" || after.FileDigest == initial.FileDigest ||
			after.DismissedFileDigest != "" || len(rows) != 1 || rows[0].Status != "unmatched" || rows[0].SnapshotID == conflict.SnapshotID {
			t.Fatalf("文件变化应使忽略失效并重新识别：搜索 %d → %d，工作状态 %+v，结论 %+v", searches, f.finder.searches, after, rows)
		}
	})
}
