package app

import (
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
)

// 只改变关联发行，待办目标本身始终有稳定的在库曲目。
func setRelatedReleaseState(t *testing.T, f *curationFixture, state string) {
	t.Helper()
	status, tags := "present", "{}"
	switch state {
	case "无在库曲目":
		status = "missing"
	case "播客":
		tags = `{"podcast":true}`
	case "有声书":
		tags = `{"audiobook":true}`
	}
	mustExec(t, f.application, `UPDATE tracks t SET source_status=$2,scan_tags=$3::jsonb FROM media m
		WHERE t.medium_id=m.id AND m.release_id=$1`, f.b, status, tags)
	mustExec(t, f.application, `UPDATE releases SET curation_confirmed=$2,curation_changed_at=NULL WHERE id=$1`, f.b, state != "未稳定")
}

func checkRelatedReleaseQueue(t *testing.T, f *curationFixture, item curation.PendingItem, kind string, want bool) {
	t.Helper()
	ctx := t.Context()
	kinds, err := f.writer.ReadyModelKinds(ctx, time.Now(), []string{"release", "artist"}, []string{})
	requireCurationOK(t, err)
	if kinds[kind] != want {
		t.Errorf("ReadyModelKinds[%s]=%t，期望 %t", kind, kinds[kind], want)
	}
	p, err := f.writer.PeekModelKind(ctx, time.Now(), 1, kind, []string{})
	requireCurationOK(t, err)
	if want && (len(p) != 1 || p[0].ID != item.ID) || !want && len(p) != 0 {
		t.Errorf("PeekModelKind(%s) 返回 %d 项，期望选中目标=%t", kind, len(p), want)
	}
}

func TestPostgreSQLLocalCleanupRelatedReleaseEligibility(t *testing.T) {
	f := newCurationFixture(t)
	item := modelPending(t, f, f.a, "local_cleanup", "local-members")
	mustExec(t, f.application, `UPDATE curation_pending_items SET evidence=jsonb_build_object('directory_key','目录','release_ids',jsonb_build_array($2::uuid,$3::uuid)) WHERE id=$1`, item.ID, f.a, f.b)
	for _, state := range []string{"播客", "有声书", "无在库曲目", "未稳定", "可整理"} {
		t.Run(state, func(t *testing.T) {
			setRelatedReleaseState(t, f, state)
			checkRelatedReleaseQueue(t, f, item, "local", state == "可整理")
			p, err := f.writer.Progress(t.Context(), program.StoredRuleVersion, nil)
			requireCurationOK(t, err)
			var count int64
			if state == "可整理" || state == "未稳定" {
				count = 1
			}
			if p.Pending.WaitingModel != count {
				t.Errorf("Progress.WaitingModel=%d，期望 %d", p.Pending.WaitingModel, count)
			}
		})
	}
}

// 发行合并的候选只要求可整理，候选尚未稳定时也可进入队列并通过认领后的复核。
func TestPostgreSQLReleaseMergeCandidateEligibility(t *testing.T) {
	f := newCurationFixture(t)
	item := modelPending(t, f, f.a, "release_merge", "merge-candidate")
	mustExec(t, f.application, `UPDATE curation_pending_items SET candidates=jsonb_build_array(jsonb_build_object('release_id',$2::uuid)) WHERE id=$1`, item.ID, f.b)
	conversation := modelConversation(t, f)
	for _, state := range []string{"播客", "有声书", "无在库曲目", "未稳定", "可整理"} {
		t.Run(state, func(t *testing.T) {
			setRelatedReleaseState(t, f, state)
			eligible := state == "可整理" || state == "未稳定"
			checkRelatedReleaseQueue(t, f, item, "verify", eligible)
			tx, err := f.application.database.BeginTx(t.Context(), nil)
			requireCurationOK(t, err)
			defer tx.Rollback()
			_, err = tx.ExecContext(t.Context(), `UPDATE curation_pending_items SET status='in_progress',conversation_id=$2,claimed_at=now() WHERE id=$1`, item.ID, conversation)
			requireCurationOK(t, err)
			err = curation.CheckMatchItem(t.Context(), tx, item, conversation, false)
			if eligible {
				requireCurationOK(t, err)
			} else {
				requireCurationProblem(t, err, "item_stale", "待定项已变更")
			}
		})
	}
}
