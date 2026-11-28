package app

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLJudgeNameKeep(t *testing.T) {
	t.Run("名字核对", func(t *testing.T) {
		f := newSchedulerFixture(t)
		f.configure(t, &f.admin)
		item := f.verification(t, f.a)
		f.enable(t)
		request := f.next(t, false)
		requireCurationRuleItems(t, request, item.ID)
		const reason = "保留合成原名"
		request.keepName(t, item.ID, reason)
		modelWaitResolution(t, f, item.ID, "kept")
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND attempts=1 AND evidence->>'decision_reason'=$2`, item.ID, reason)
	})

	for _, tc := range []struct{ verdict, resolution string }{
		{"keep", "kept"},
		{"undetermined", "undetermined"},
	} {
		t.Run("专辑并入/"+tc.verdict, func(t *testing.T) {
			f := newSchedulerFixture(t)
			external, item := startReleaseMergeModel(t, f)
			request := f.next(t, false)
			requireCurationRuleItems(t, request, item.ID)
			request.answerItems(t, map[string]string{
				"item_id": item.ID, "verdict": tc.verdict, "reason": "合成并入核对",
			})
			modelWaitResolution(t, f, item.ID, tc.resolution)
			b3RequireCount(t, f.application, 0, `SELECT count(*) FROM release_merges`)

			discoverReleaseMerge(t, f.curationFixture, external)
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE kind='release_merge' AND target_id=$1`, f.a)
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='resolved' AND resolution=$2`, item.ID, tc.resolution)
		})
		t.Run("本地辅助/"+tc.resolution, func(t *testing.T) {
			first := assistAlbum("first", "Box/First", "Box First", "Two Voices", assistSong("take.flac", "Solo", "1"))
			second := assistAlbum("second", "Box/Second", "Box Second", "Two Voices", assistSong("take.flac", "Duet", "1"))
			app, _ := assistScanFixture(t, first, second)
			release := assistReleaseAt(t, app, "Box/First/take.flac")
			projectAssist(t, app, release)
			item := assistItem(t, app, release)

			// 使用不同历史项 ID，让测试经过文件摘要匹配，避免同一主键挡住新项。
			prior := uuid.New()
			mustExec(t, app, `UPDATE curation_pending_items SET id=$2,status='resolved',resolution=$3,resolved_at=now() WHERE id=$1`,
				item.ID, prior, tc.resolution)
			projectAssist(t, app, release)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE kind='local_cleanup'`)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='resolved' AND resolution=$2`, prior, tc.resolution)

			mustExec(t, app, `UPDATE curation_pending_items SET resolution='inputs_changed' WHERE id=$1`, prior)
			projectAssist(t, app, release)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='waiting_model'`, item.ID)
		})
	}
}
