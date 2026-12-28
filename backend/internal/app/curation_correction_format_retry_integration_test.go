package app

import (
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
)

func TestPostgreSQLCorrectionFormatErrorDoesNotQueueRedo(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	const directory = "合成格式重试专辑"
	release, track := seedCorrectionRelease(t, app, f.rootID, directory, "扫描专辑")
	projectCorrections(t, app, release)

	batch := f.batch(t, "model")
	completeWithFormatError := func(run string, item curation.FillItem) {
		t.Helper()
		completeCorrection(t, f, run, batch, item, correctionPathAlbum(item.Releases[0]), curation.FillField{
			Target: release, Field: "label",
			Source: curation.FillCitation{Quote: "合成厂牌", DecodeError: "invalid_source"},
		})
	}
	assertDone := func(item curation.FillItem) {
		t.Helper()
		b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1 AND source_digest=$2
			AND status='done' AND run_id IS NULL AND redo_requested_at IS NULL
			AND attempts=1 AND verify_version=$3 AND operation_id IS NOT NULL AND jsonb_array_length(result)=2
			AND result @> '[{"field":"album","accepted":true,"different":true},{"field":"label","accepted":false,"different":false,"reason":"invalid_source"}]'`,
			item.ID, item.Digest, curation.FillVerifyVersion)
		testsupport.PendingArtworkFixture(t, app.database, release)
		testsupport.CompleteAttentionFixture(t, app.database, release)
		var detail catalog.ReleaseDetail
		getJSON(t, app, &f.ordinary, "/api/v1/releases/"+release, &detail)
		if detail.Title != directory || detail.Label != nil || detail.AttentionCount != 1 {
			t.Fatalf("合法专辑名应生效，缺值的厂牌应进入模型被拒，实际 %+v", detail.ReleaseSummary)
		}
		b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_attention_items WHERE release_id=$1 AND kind='model_rejected'`, release)
		b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1 AND field='label'`, release)
	}

	run, item := claimCorrection(t, f.writer)
	completeWithFormatError(run, item)
	assertDone(item)
	ready, err := f.writer.ReadyCorrections(t.Context(), time.Now(), nil)
	requireCurationOK(t, err)
	if len(ready) != 0 {
		t.Fatalf("格式错误后重做队列应为空，实际 %+v", ready)
	}

	// 换了文件名，引用旧文件的专辑名作废；厂牌原来就没通过、现在仍没通过，留着原来的记录。
	mustExec(t, app, `UPDATE tracks SET relative_path=$2 WHERE id=$1`, track, directory+"/新文件.flac")
	projectCorrections(t, app, release)
	requireCurationOK(t, f.writer.ReverifyCorrections(t.Context()))
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1
		AND source_digest<>$2 AND status='waiting' AND attempts=0
		AND redo_requested_at IS NULL AND operation_id IS NULL AND jsonb_array_length(result)=1
		AND result @> '[{"field":"label","accepted":false,"reason":"invalid_source"}]'`, item.ID, item.Digest)
	run, item = claimCorrection(t, f.writer)
	completeWithFormatError(run, item)
	assertDone(item)
}
