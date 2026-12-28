package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// 全部重新修正中，回复截断与单项被拒都不重试：已完成范围保持完成与旧值，立即清掉重做标记；
// 之后调高输出上限，只有因截断放弃的范围重新打上重做标记。
func TestPostgreSQLCorrectionRedoKeepsDoneOnOutputLimitAndRejection(t *testing.T) {
	f := newSchedulerFixture(t)
	f.enable(t)
	app := f.application
	type scope struct{ release, key, digest, owner, album string }
	var scopes []scope
	for i := range 2 {
		release, _ := seedCorrectionRelease(t, app, f.rootID, fmt.Sprintf("合成重做目录 %d", i+1), fmt.Sprintf("扫描专辑 %d", i+1))
		projectCorrections(t, app, release)
		run, item := claimCorrection(t, f.writer)
		album := correctionPathAlbum(item.Releases[0])
		completeCorrection(t, f.curationFixture, run, f.batch(t, "model"), item, album)
		scopes = append(scopes, scope{release, item.ID, item.Digest, correctionScopeOperation(t, f.curationFixture, item), album.Value})
		b3RequireCount(t, app, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title=$2`, release, album.Value)
	}
	count, err := f.writer.RetryCorrections(t.Context(), f.admin.id, uuid.New(), apicontract.CorrectionRetryAll)
	requireCurationOK(t, err)
	if count != 2 {
		t.Fatalf("全部重新修正应标记两个范围，实际 %d", count)
	}
	b3RequireCount(t, app, 2, `SELECT count(*) FROM curation_correction_scopes WHERE status='done' AND redo_requested_at IS NOT NULL`)

	// 首轮结果保存后才接通模型，调度器只领取两个重做范围。
	correctionSchedulerModel(t, f, "mock-model")
	f.enableWithSettings(t, map[string]any{"judgement_enabled": false, "model_concurrency": 1, "max_output_tokens": 4096})
	batch := f.nextModel(t, "mock-model", false)
	correctionRequestItems(t, batch, 2)
	batch.reply <- batch.frame(t, map[string]string{"content": `{"items":{`}, "length")
	outcomes := map[string]string{}
	for range 2 {
		req := f.nextModel(t, "mock-model", false)
		digest := correctionRequestItems(t, req, 1)[0].Digest
		if len(outcomes) == 0 {
			outcomes[digest] = "output_limit"
			req.reply <- req.frame(t, map[string]string{"content": `{"items":{`}, "length")
		} else {
			outcomes[digest] = "request_rejected"
			req.fail <- correctionRejection
		}
	}
	schedulerWait(t, "两个重做范围都已结束", func() bool {
		return countRows(t, app, `SELECT count(*) FROM curation_correction_scopes WHERE run_id IS NULL AND last_error IS NOT NULL`) == 2
	})
	byReason := map[string]scope{}
	for _, s := range scopes {
		reason := outcomes[s.digest]
		if reason == "" {
			t.Fatalf("范围 %s 没有被单项重发", s.key)
		}
		byReason[reason] = s
		b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes
			WHERE directory_key=$1 AND status='done' AND last_error=$2 AND operation_id=$3
			AND redo_requested_at IS NULL AND next_attempt_at IS NULL AND run_id IS NULL`, s.key, reason, s.owner)
		b3RequireCount(t, app, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title=$2`, s.release, s.album)
	}
	ready, err := f.writer.ReadyCorrections(t.Context(), f.clock.options().Now().Add(time.Hour), nil)
	requireCurationOK(t, err)
	if len(ready) != 0 {
		t.Errorf("截断与被拒后不应再领取：%+v", ready)
	}

	f.enableWithSettings(t, map[string]any{"judgement_enabled": false, "model_concurrency": 1, "max_output_tokens": 8192})
	truncated, rejected := byReason["output_limit"], byReason["request_rejected"]
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes
		WHERE directory_key=$1 AND status='done' AND operation_id=$2 AND redo_requested_at IS NOT NULL
		AND last_error IS NULL AND attempts=0`, truncated.key, truncated.owner)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes
		WHERE directory_key=$1 AND status='done' AND last_error='request_rejected' AND redo_requested_at IS NULL`, rejected.key)
	req := f.nextModel(t, "mock-model", false)
	if got := correctionRequestItems(t, req, 1)[0].Digest; got != truncated.digest {
		t.Fatalf("调高输出上限后应重做截断的范围 %s，实际 %s", truncated.digest, got)
	}
	req.reply <- req.frame(t, map[string]string{"content": `{"items":{`}, "length")
	schedulerWait(t, "重新领取的范围结束", func() bool {
		return countRows(t, app, `SELECT count(*) FROM curation_correction_scopes
			WHERE directory_key=$1 AND run_id IS NULL AND last_error='output_limit' AND redo_requested_at IS NULL AND status='done'`, truncated.key) == 1
	})
}

// 第 3 次才答成的范围，重做时再失败一次：次数停在上限，同批其他范围照常落库。
func TestPostgreSQLCorrectionRedoFailureAtAttemptLimit(t *testing.T) {
	const scopes = 3
	f := newSchedulerFixture(t)
	f.enable(t)
	app := f.application
	var releases []string
	for i := range scopes {
		release, _ := seedCorrectionRelease(t, app, f.rootID, fmt.Sprintf("合成重做目录 %d", i+1), "扫描专辑")
		releases = append(releases, release)
	}
	projectCorrections(t, app, releases...)
	answerCorrections(t, f.curationFixture, answerPathAlbum)
	mustExec(t, app, `UPDATE curation_correction_scopes SET attempts=3`)
	count, err := f.writer.RetryCorrections(t.Context(), f.admin.id, uuid.New(), apicontract.CorrectionRetryAll)
	requireCurationOK(t, err)
	if count != scopes {
		t.Fatalf("应重做 %d 个范围，实际 %d", scopes, count)
	}
	mustExec(t, app, `UPDATE curation_correction_scopes SET attempts=3`)
	correctionSchedulerModel(t, f, "mock-model")
	enableCorrectionScheduler(t, f)
	req := f.nextModel(t, "mock-model", false)
	items := correctionRequestItems(t, req, scopes)
	rows := map[string]any{}
	for _, item := range items[1:] {
		// 与原答案相同，不会再追问保留哪一个。
		rows[item.ID] = fillTestRow(item, correctionPathAlbum(item.Releases[0]))
	}
	req.reply <- req.frame(t, map[string]string{"content": string(answerJSON(t, map[string]any{"items": rows}))}, "stop")
	schedulerWait(t, "整批处理结束", func() bool {
		return countRows(t, app, `SELECT count(*) FROM curation_correction_scopes WHERE run_id IS NULL AND redo_requested_at IS NULL`) == scopes
	})
	b3RequireCount(t, app, scopes, `SELECT count(*) FROM curation_correction_scopes WHERE status='done' AND attempts=3`)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE source_digest=$1 AND last_error='missing_row'`, items[0].Digest)
	b3RequireCount(t, app, scopes-1, `SELECT count(*) FROM curation_correction_scopes WHERE last_error IS NULL`)
	for i, release := range releases {
		requireCorrectionTitle(t, app, release, fmt.Sprintf("合成重做目录 %d", i+1))
	}
}
