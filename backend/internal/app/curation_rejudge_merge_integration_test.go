package app

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func testRejudgeReleaseMerge(t *testing.T) {
	for _, scenario := range []string{"还原双方并保留新增收藏评分", "来源修订变化", "嵌套并入"} {
		t.Run(scenario, func(t *testing.T) {
			f := newCurationFixture(t)
			app := f.application
			left, _ := externalTrack(t, app, f.a)
			right, _ := externalTrack(t, app, f.b)
			op := applyModelReleaseMerge(t, f)
			item := programString(t, app, `SELECT id FROM curation_pending_items WHERE decision_operation_id=$1`, op)
			mustExec(t, app, `UPDATE curation_pending_items SET evidence=evidence-'decision_snapshot' WHERE id=$1`, item)
			if scenario == "嵌套并入" {
				third, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: "后续并入的目标", artist: "合成艺人", tracks: []string{"present"}})
				// 现行接口禁止建立链；还原旧数据中再次搬碟覆盖来源的状态。
				mustExec(t, app, `UPDATE media SET origin_release_id=NULL,origin_position=NULL WHERE origin_release_id=$1`, f.b)
				mustExec(t, app, `DELETE FROM release_merges WHERE operation_id=$1`, op)
				manualReleaseMerge(t, f, third, f.a)
				mustExec(t, app, `INSERT INTO release_merges(source_release_id,target_release_id,operation_id) VALUES($1,$2,$3)`, f.b, f.a, op)
				_, err := f.writer.ReadMergedReleaseEvidence(t.Context(), op)
				curationCRequireProblem(t, err, 409, "merge_chain")
				run := uuid.New()
				postRejudge(t, f, run, 0, 1)
				shadow := rejudgeShadow(t, f, run, op)
				b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='resolved' AND resolution='rejudge_failed'
				AND evidence->>'outcome'='rejudge_failed:merge_chain' AND NOT evidence ? 'verdict'`, shadow)
				requireReleaseMergeResolution(t, f, item, "model_merged")
				return
			}
			if scenario == "来源修订变化" {
				mustExec(t, app, `UPDATE releases SET edit_revision=edit_revision+1 WHERE id=$1`, f.b)
				shadow := submitShadow(t, f, op, "keep", "rejudge_failed")
				b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND evidence->>'outcome'='rejudge_failed:source_revision_changed'
				AND evidence->>'error_code'='source_revision_changed' AND evidence->>'error_detail'<>''`, shadow)
				requireReleaseMergeResolution(t, f, item, "model_merged")
				b3RequireCount(t, app, 1, `SELECT count(*) FROM release_merges WHERE source_release_id=$1 AND operation_id=$2`, f.b, op)
				b3RequireCount(t, app, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, op)
				return
			}
			pair, err := f.writer.ReadMergedReleaseEvidence(t.Context(), op)
			requireCurationOK(t, err)
			if pair.Target.ReleaseID != f.a || pair.Source.ReleaseID != f.b || pair.Target.Title != "Album A" || pair.Source.Title != "Album B" ||
				pair.Target.TrackCount != 1 || pair.Source.TrackCount != 1 || pair.Target.DiscCount != 1 || pair.Source.DiscCount != 1 ||
				pair.Target.ExternalID == "" || pair.Target.ExternalID != pair.Source.ExternalID || pair.RecordingsOverlap || len(pair.Layout) != 2 || pair.LayoutTrackTotal != 2 {
				t.Fatalf("并入历史双方未还原：%+v，布局 %+v", pair, pair.Layout)
			}
			for i, track := range []string{left, right} {
				want := programString(t, app, `SELECT external_id FROM external_links WHERE source='musicbrainz' AND object_id=$1`, track)
				part := pair.Layout[i]
				if part.FromReleaseID != []string{f.a, f.b}[i] || len(part.Tracks) != 1 || part.Tracks[0].ExternalID != want {
					t.Fatalf("第 %d 碟归属或录音不符：%+v，期望录音 %s", i+1, part, want)
				}
			}
			_, group := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: "并入后的分组", artist: "合成艺人", tracks: []string{"present"}})
			f.join(t, f.a, 1, group)
			mustExec(t, app, `INSERT INTO personal_favorite_state(user_id,revision) VALUES($1,1) ON CONFLICT DO NOTHING`, f.ordinary.id)
			mustExec(t, app, `INSERT INTO favorite_albums(user_id,group_id,saved_title,saved_artist) VALUES($1,$2,'后来收藏','合成艺人')`, f.ordinary.id, f.groupB)
			mustExec(t, app, `INSERT INTO rating_albums(user_id,group_id,saved_title,rating) VALUES($1,$2,'后来评分',5)`, f.ordinary.id, f.groupB)
			shadow := submitShadow(t, f, op, "keep", "rejudge_replaced_forced")
			raw := programString(t, app, `SELECT evidence#>'{snapshot,evidence}' FROM curation_pending_items WHERE id=$1`, shadow)
			requireExternalJSON(t, json.RawMessage(raw), pair)
			requireReleaseMergeResolution(t, f, item, "kept")
			b3RequireCount(t, app, 0, `SELECT count(*) FROM release_merges WHERE operation_id=$1`, op)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=$1 AND m.release_id=$2 AND m.origin_release_id IS NULL`, right, f.b)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM favorite_albums f JOIN rating_albums r USING(user_id,group_id)
			WHERE f.user_id=$1 AND f.group_id=$2 AND f.saved_title='后来收藏' AND r.saved_title='后来评分' AND r.rating=5`, f.ordinary.id, f.groupB)
		})
	}
}

func testRejudgeRecovery(t *testing.T) {
	f := newProgramFixture(t)
	f.enable(t)
	f.scan.Store(true)
	mustExec(t, f.application, `UPDATE tracks SET source_status='present' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.b)
	item, op := historicalName(t, f.curationFixture, f.a)
	_, other := historicalName(t, f.curationFixture, f.b)
	run := uuid.New()
	postRejudge(t, f.curationFixture, run, 0, 2)
	answered := rejudgeShadow(t, f.curationFixture, run, op)
	unanswered := rejudgeShadow(t, f.curationFixture, run, other)
	f.undo(t, other)
	claimed, err := f.writer.ClaimModelKind(t.Context(), modelConversation(t, f.curationFixture), time.Now(), 2, []string{"release"}, "rejudge", "")
	requireCurationOK(t, err)
	if len(claimed) != 1 || claimed[0].ID != answered {
		t.Fatalf("应只领取原操作有效的项，得到 %+v", claimed)
	}
	// 撤销已提交，结清结果的事务被中断。
	mustExec(t, f.application, `CREATE FUNCTION interrupt_rejudge() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN RAISE EXCEPTION '模拟撤销之后暂停'; END $$`)
	mustExec(t, f.application, `CREATE TRIGGER interrupt_rejudge BEFORE UPDATE ON curation_pending_items
	FOR EACH ROW WHEN (NEW.kind='rejudge' AND NEW.resolution='rejudge_replaced') EXECUTE FUNCTION interrupt_rejudge()`)
	f.writer.WithReverter(forcedReverter(f.curationFixture))
	_, err = f.writer.SubmitRejudge(t.Context(), claimed[0], "keep", "重新核对标题", "test-main")
	if err == nil {
		t.Fatal("预期在写入影子结论时中断")
	}
	f.assertCount(t, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND evidence->>'verdict'='keep' AND NOT evidence ? 'outcome' AND resolution IS NULL`, answered)
	undo := programString(t, f.application, `SELECT id FROM operations WHERE reverts_operation_id=$1 AND idempotency_key=$2`, op, curation.DerivedKey(answered, "revert"))
	mustExec(t, f.application, `DROP TRIGGER interrupt_rejudge ON curation_pending_items`)
	f.writer = curation.NewWriter(f.application.database, f.application.dataDirectory, nil)
	f.writer.WithReverter(forcedReverter(f.curationFixture))
	f.run(t)
	f.assertCount(t, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='resolved' AND resolution='rejudge_replaced'
	AND evidence->>'revert_operation_id'=$2`, answered, undo)
	f.assertCount(t, 1, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, op)
	requireReleaseMergeResolution(t, f.curationFixture, item, "kept")
	f.assertCount(t, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='resolved' AND resolution='rejudge_failed'
	AND NOT evidence ? 'verdict' AND evidence->>'outcome'='rejudge_failed:already_reverted'`, unanswered)
}
