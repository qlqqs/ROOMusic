package app

import (
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
)

func TestPostgreSQLCorrectionFormatRetry(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	const directory = "合成格式重试专辑"
	release, track := seedCorrectionRelease(t, app, f.rootID, directory, "扫描专辑")
	projectCorrections(t, app, release)
	mustExec(t, app, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,needs_work)
		VALUES('release',$1,1,'合成识别摘要','unmatched',false)
		ON CONFLICT(subject,target_id) DO UPDATE SET status='unmatched',needs_work=false`, release)

	batch := f.batch(t, "model")
	completeWithFormatError := func(run string, item curation.FillItem) {
		t.Helper()
		completeCorrection(t, f, run, batch, item, correctionPathAlbum(item.Releases[0]), curation.FillField{
			Target: release, Field: "label", Value: "无效厂牌",
			Source: curation.FillCitation{DecodeError: "invalid_source"},
		})
	}
	assertDone := func(item curation.FillItem, redo bool, attempts int) {
		t.Helper()
		b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1 AND source_digest=$2
			AND status='done' AND run_id IS NULL AND format_retried AND (redo_requested_at IS NOT NULL)=$3
			AND attempts=$4 AND verify_version=3 AND operation_id IS NOT NULL AND jsonb_array_length(result)=2
			AND result @> '[{"field":"album","accepted":true,"different":true},{"field":"label","accepted":true,"different":false,"reason":"invalid_source"}]'`,
			item.ID, item.Digest, redo, attempts)
		var detail catalog.ReleaseDetail
		getJSON(t, app, &f.ordinary, "/api/v1/releases/"+release, &detail)
		if detail.Title != directory || detail.Label != nil || detail.AttentionCount != 0 {
			t.Fatalf("合法专辑名应生效，格式错误的厂牌应静默丢弃，实际 %+v", detail.ReleaseSummary)
		}
		b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_attention_items WHERE release_id=$1 AND kind='model_rejected'`, release)
		b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1 AND field='label'`, release)
	}

	run, item := claimCorrection(t, f.writer)
	completeWithFormatError(run, item)
	assertDone(item, true, 1)
	first := item
	run, item = claimCorrection(t, f.writer)
	if item.ID != first.ID || item.Digest != first.Digest {
		t.Fatalf("应按同一来源重做原范围 %q，实际 %q", first.ID, item.ID)
	}
	completeWithFormatError(run, item)
	assertDone(item, false, 2)
	ready, err := f.writer.ReadyCorrections(t.Context(), time.Now(), nil)
	requireCurationOK(t, err)
	if len(ready) != 0 {
		t.Fatalf("第二次格式错误后重做队列应为空，实际 %+v", ready)
	}

	mustExec(t, app, `UPDATE tracks SET relative_path=$2 WHERE id=$1`, track, directory+"/新文件.flac")
	projectCorrections(t, app, release)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1
		AND source_digest<>$2 AND status='waiting' AND attempts=0 AND NOT format_retried
		AND redo_requested_at IS NULL AND operation_id IS NULL AND result='[]'`, item.ID, item.Digest)
	run, item = claimCorrection(t, f.writer)
	completeWithFormatError(run, item)
	assertDone(item, true, 1)
}
