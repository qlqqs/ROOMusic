package app

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const correctionRedoAPI = correctionAPI + "/redo"

func requireCorrectionRedoCount(t *testing.T, f *curationFixture, key string, want int) {
	t.Helper()
	result := correctionOK(t, correctionPost(t, f, correctionRedoAPI, key, nil))
	if result["count"] != float64(want) {
		t.Fatalf("重新修正应返回 %d 个目录范围，实际 %v", want, result)
	}
}

func TestPostgreSQLCorrectionRedo(t *testing.T) {
	t.Run("管理员入口与领取顺序", testCorrectionRedoQueue)
	t.Run("保留旧结果并整轮替换", testCorrectionRedoReplacement)
	t.Run("失败退避与重启恢复", testCorrectionRedoFailure)
	t.Run("出处变化按新资料排队", testCorrectionRedoChangedSource)
}

func testCorrectionRedoQueue(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	done, _ := seedCorrectionRelease(t, app, f.rootID, "00-已完成", "扫描甲")
	sameDirectory, _ := seedCorrectionRelease(t, app, f.rootID, "00-已完成", "扫描乙")
	shelved, _ := seedCorrectionRelease(t, app, f.rootID, "01-已搁置", "扫描丙")
	waiting, _ := seedCorrectionRelease(t, app, f.rootID, "02-待修正", "扫描丁")
	running, _ := seedCorrectionRelease(t, app, f.rootID, "03-正在修正", "扫描戊")
	projectCorrections(t, app, done, sameDirectory, shelved, waiting, running)
	mustExec(t, app, `UPDATE curation_correction_scopes SET status='done',attempts=2,finished_at=now() WHERE release_ids @> ARRAY[$1::uuid]`, done)
	mustExec(t, app, `UPDATE curation_correction_scopes SET status='shelved',attempts=3,last_error='missing_row' WHERE release_ids @> ARRAY[$1::uuid]`, shelved)
	ordinaryRun := uuid.New()
	mustExec(t, app, `UPDATE curation_correction_scopes SET status='in_progress',attempts=1,run_id=$2,claimed_at=now() WHERE release_ids @> ARRAY[$1::uuid]`, running, ordinaryRun)
	mustExec(t, app, `UPDATE curation_model_state SET correction_pause='correction_rejections',correction_since='2000-01-01' WHERE id`)

	key := uuid.New()
	member := app.request(t, http.MethodPost, correctionRedoAPI, nil, &f.ordinary, idempotencyHeader(key))
	if member.Code != http.StatusForbidden {
		t.Fatalf("普通成员应收到 403，实际 %d：%s", member.Code, member.Body)
	}
	requireAPIError(t, app.request(t, http.MethodPost, correctionRedoAPI, nil, &f.admin, nil), http.StatusBadRequest, "invalid_input")
	requireAPIError(t, correctionPost(t, f, correctionRedoAPI, "无效键", nil), http.StatusBadRequest, "invalid_input")
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_recheck_receipts WHERE scope='correction/all'`)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_correction_scopes WHERE redo_requested_at IS NOT NULL`)

	count, err := f.writer.CorrectionRedoCount(t.Context())
	requireCurationOK(t, err)
	if count != 2 {
		t.Fatalf("目录数应包括一个两发行范围和一个搁置范围，实际 %d", count)
	}
	requireCorrectionRedoCount(t, f, key, count)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE release_ids @> ARRAY[$1::uuid,$2::uuid]
		AND status='done' AND run_id IS NULL AND redo_requested_at IS NOT NULL AND attempts=0`, done, sameDirectory)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE release_ids=ARRAY[$1::uuid]
		AND status='waiting' AND redo_requested_at IS NULL AND attempts=0 AND last_error IS NULL`, shelved)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE release_ids=ARRAY[$1::uuid]
		AND status='in_progress' AND redo_requested_at IS NULL AND attempts=1 AND run_id=$2`, running, ordinaryRun)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_model_state WHERE id AND correction_pause IS NULL AND correction_since>'2000-01-01'`)
	if p := correctionProgress(t, f); p.Waiting != 2 || p.RedoWaiting != 1 || p.InProgress != 1 || p.Shelved != 0 {
		t.Errorf("重排后的修正进度为 %+v", p)
	}

	claims, err := f.writer.ReadyCorrections(t.Context(), time.Now(), nil)
	requireCurationOK(t, err)
	if len(claims) != 3 || len(claims[0].Releases) != 1 || len(claims[1].Releases) != 1 || len(claims[2].Releases) != 2 {
		t.Fatalf("应先取两个普通待修正范围，再取包含两个发行的重做范围，实际 %+v", claims)
	}
	run := uuid.New()
	items, err := f.writer.ClaimCorrections(t.Context(), run, claims)
	requireCurationOK(t, err)
	if len(items) != 3 || items[0].ID != claims[0].Key || items[1].ID != claims[1].Key || items[2].ID != claims[2].Key {
		t.Fatalf("领取顺序与就绪顺序不同：%+v", items)
	}
	b3RequireCount(t, app, 2, `SELECT count(*) FROM curation_correction_scopes WHERE release_ids && ARRAY[$1::uuid,$2::uuid]
		AND status='in_progress' AND run_id=$3 AND redo_requested_at IS NULL`, waiting, shelved, run)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1
		AND status='done' AND run_id=$2 AND claimed_at IS NOT NULL AND redo_requested_at IS NOT NULL`, items[2].ID, run)
	requireProgressUpdate(t, func() error {
		if p := correctionProgress(t, f); p.Waiting != 0 || p.RedoWaiting != 0 || p.InProgress != 4 || p.Shelved != 0 {
			return fmt.Errorf("领取后应有四个进行中、零个等待或搁置的范围，实际 %+v", p)
		}
		return nil
	})
	count, err = f.writer.CorrectionRedoCount(t.Context())
	requireCurationOK(t, err)
	if count != 0 {
		t.Fatalf("在途范围应排除在目录统计外，实际 %d", count)
	}
	requireCorrectionRedoCount(t, f, key, 2)
	requireCorrectionRedoCount(t, f, uuid.New(), 0)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1
		AND status='done' AND run_id=$2 AND redo_requested_at IS NOT NULL`, items[2].ID, run)
}

func testCorrectionRedoReplacement(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	release, track := seedCorrectionRelease(t, app, f.rootID, "首轮专辑", "扫描专辑")
	requireCurationOK(t, testsupport.BindArtwork(t.Context(), app.database, artwork.NewStore(app.dataDirectory), release, externalFixturePNG(t, 4, 4), "embedded"))
	mustExec(t, app, `UPDATE releases SET label='扫描厂牌',year=2020 WHERE id=$1`, release)
	mustExec(t, app, `UPDATE tracks SET scan_tags='{"comments":[
		{"key":"COMMENT","value":"扫描厂牌"},{"key":"COMMENT","value":"首轮厂牌"},{"key":"COMMENT","value":"新厂牌"},
		{"key":"COMMENT","value":"2021"},{"key":"COMMENT","value":"2022"}]}' WHERE id=$1`, track)
	mustExec(t, app, `UPDATE curation_settings SET model='mock-model' WHERE id=1`)
	projectCorrections(t, app, release)
	comment := func(item curation.FillItem, field, value string) curation.FillField {
		return curation.FillField{Target: release, Field: field, Value: value,
			Source: curation.FillCitation{File: item.Releases[0].Files[0].ID, Tag: "COMMENT", Quote: value}}
	}
	detail := func(title, label string, attention int64) {
		t.Helper()
		var got catalog.ReleaseDetail
		getJSON(t, app, &f.ordinary, "/api/v1/releases/"+release, &got)
		if got.Title != title || got.Label == nil || *got.Label != label || got.Year == nil || *got.Year != 2025 || got.AttentionCount != attention ||
			got.FieldLayers["year"].Layer != "manual" {
			t.Fatalf("期望专辑 %q、厂牌 %q、人工年份 2025、关注数 %d，实际 %+v", title, label, attention, got.ReleaseSummary)
		}
	}
	requireListedForAttention := func() {
		t.Helper()
		var list struct {
			Items []catalog.ReleaseSummary `json:"items"`
		}
		getJSON(t, app, &f.ordinary, "/api/v1/releases?attention=required", &list)
		if len(list.Items) != 1 || list.Items[0].ID != release || list.Items[0].AttentionCount != 1 {
			t.Fatalf("需要关注列表应保留该发行的一项问题，实际 %+v", list.Items)
		}
	}
	run, item := claimCorrection(t, f.writer)
	batch := f.batch(t, "model")
	const unverifiedBarcode = "1234567890123"
	completeCorrection(t, f, run, batch, item, correctionPathAlbum(item.Releases[0]),
		comment(item, "label", "首轮厂牌"), comment(item, "year", "2021"), comment(item, "barcode", unverifiedBarcode))
	first := correctionScopeOperation(t, f, item)
	if !uuid.Valid(first) {
		t.Fatalf("首轮缺少操作编号，实际 %q", first)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1
		AND operation_id=$2 AND field='barcode' AND value=$3 AND unverified`, release, first, unverifiedBarcode)
	var beforeManual catalog.ReleaseDetail
	getJSON(t, app, &f.admin, "/api/v1/releases/"+release, &beforeManual)
	manual, _ := f.correct(t, release, int(beforeManual.Revision), map[string]any{"year": autoIntent(2025)})
	mustExec(t, app, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,needs_work)
		VALUES('release',$1,1,'合成识别摘要','unmatched',false)
		ON CONFLICT(subject,target_id) DO UPDATE SET status='unmatched',needs_work=false`, release)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_attention_items WHERE release_id=$1 AND kind='model_unverified' AND field='barcode'`, release)
	detail("首轮专辑", "首轮厂牌", 1)

	requireCorrectionRedoCount(t, f, uuid.New(), 1)
	detail("首轮专辑", "首轮厂牌", 1)
	requireListedForAttention()
	run, item = claimCorrection(t, f.writer)
	detail("首轮专辑", "首轮厂牌", 1)
	requireListedForAttention()
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1
		AND status='done' AND run_id=$2 AND operation_id=$3`, item.ID, run, first)

	completeCorrection(t, f, run, batch, item, comment(item, "label", "新厂牌"), comment(item, "year", "2022"))
	next := correctionScopeOperation(t, f, item)
	if !uuid.Valid(next) || next == first {
		t.Fatalf("新一轮应切换当前操作，首轮 %q，本轮 %q", first, next)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1 AND status='done'
		AND redo_requested_at IS NULL AND run_id IS NULL AND claimed_at IS NULL AND jsonb_array_length(result)=2
		AND result @> '[{"field":"label","value":"新厂牌","accepted":true},{"field":"year","value":"2022","accepted":true}]'`, item.ID)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND operation_id=$2 AND valid`, release, first)
	b3RequireCount(t, app, 2, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND operation_id=$2 AND valid`, release, next)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM release_corrections WHERE release_id=$1 AND field='year' AND operation_id=$2`, release, manual)
	detail("扫描专辑", "新厂牌", 0)
	var autoRevision int64
	requireCurationOK(t, app.database.QueryRowContext(t.Context(), `SELECT auto_revision FROM releases WHERE id=$1`, release).Scan(&autoRevision))

	requireCorrectionRedoCount(t, f, uuid.New(), 1)
	run, item = claimCorrection(t, f.writer)
	completeCorrection(t, f, run, batch, item, comment(item, "label", "新厂牌"), comment(item, "year", "2022"))
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1 AND status='done'
		AND operation_id=$2 AND redo_requested_at IS NULL AND run_id IS NULL`, item.ID, next)
	b3RequireCount(t, app, 2, `SELECT count(*) FROM operations WHERE target_id=$1 AND operation_type='model_correction'`, release)
	b3RequireCount(t, app, 6, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1`, release)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM releases WHERE id=$1 AND auto_revision=$2`, release, autoRevision)
	detail("扫描专辑", "新厂牌", 0)

	requireCorrectionRedoCount(t, f, uuid.New(), 1)
	run, item = claimCorrection(t, f.writer)
	completeCorrection(t, f, run, batch, item, comment(item, "label", "扫描厂牌"))
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1 AND status='done'
		AND operation_id IS NULL AND redo_requested_at IS NULL
		AND result @> '[{"field":"label","accepted":true,"different":false}]'`, item.ID)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND layer='model' AND valid`, release)
	detail("扫描专辑", "扫描厂牌", 0)
}

func testCorrectionRedoFailure(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	release, _ := seedCorrectionRelease(t, app, f.rootID, "旧修正专辑", "扫描标题")
	projectCorrections(t, app, release)
	run, item := claimCorrection(t, f.writer)
	completeCorrection(t, f, run, f.batch(t, "model"), item, correctionPathAlbum(item.Releases[0]))
	owner := correctionScopeOperation(t, f, item)
	requireCorrectionRedoCount(t, f, uuid.New(), 1)
	run, item = claimCorrection(t, f.writer)
	restartCorrectionScheduler(t, f)
	schedulerWait(t, "重启释放重做领取且保留完成状态", func() bool {
		return countRows(t, app, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1
			AND status='done' AND run_id IS NULL AND claimed_at IS NULL AND redo_requested_at IS NOT NULL AND attempts=0
			AND operation_id=$2`, item.ID, owner) == 1
	})
	requireCurationOK(t, f.writer.FailCorrection(t.Context(), run, item.ID, "stale_run", time.Now()))

	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	for attempt, reason := range []string{"missing_row", "digest_mismatch", "invalid_row"} {
		claims, err := f.writer.ReadyCorrections(t.Context(), now, nil)
		requireCurationOK(t, err)
		if len(claims) != 1 || claims[0].Key != item.ID {
			t.Fatalf("第 %d 次尝试应可领取原范围，实际 %+v", attempt+1, claims)
		}
		run := uuid.New()
		items, err := f.writer.ClaimCorrections(t.Context(), run, claims)
		requireCurationOK(t, err)
		if len(items) != 1 || items[0].ID != item.ID {
			t.Fatalf("第 %d 次尝试未领取原范围，实际 %+v", attempt+1, items)
		}
		requireCurationOK(t, f.writer.FailCorrection(t.Context(), run, item.ID, reason, now))
		b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1 AND status='done'
			AND operation_id=$2 AND run_id IS NULL AND claimed_at IS NULL AND attempts=$3 AND last_error=$4
			AND result @> '[{"field":"album","value":"旧修正专辑","accepted":true}]'`, item.ID, owner, attempt+1, reason)
		b3RequireCount(t, app, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title='旧修正专辑'`, release)
		if attempt < 2 {
			now = now.Add(time.Duration(attempt+1) * 5 * time.Second)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1
				AND redo_requested_at IS NOT NULL AND next_attempt_at=$2`, item.ID, now)
			early, err := f.writer.ReadyCorrections(t.Context(), now.Add(-time.Microsecond), nil)
			requireCurationOK(t, err)
			if len(early) != 0 {
				t.Fatalf("退避到期前不应可领取，实际 %+v", early)
			}
		}
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1
		AND redo_requested_at IS NULL AND next_attempt_at IS NULL`, item.ID)
	ready, err := f.writer.ReadyCorrections(t.Context(), now.Add(time.Hour), nil)
	requireCurationOK(t, err)
	if len(ready) != 0 {
		t.Fatalf("第三次失败后不应自动重试，实际 %+v", ready)
	}
}

func testCorrectionRedoChangedSource(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	release, track := seedCorrectionRelease(t, app, f.rootID, "重做目录", "扫描标题")
	projectCorrections(t, app, release)
	run, item := claimCorrection(t, f.writer)
	batch := f.batch(t, "model")
	completeCorrection(t, f, run, batch, item, correctionPathAlbum(item.Releases[0]))
	previous := correctionScopeOperation(t, f, item)
	requireCorrectionRedoCount(t, f, uuid.New(), 1)
	run, item = claimCorrection(t, f.writer)
	mustExec(t, app, `UPDATE tracks SET relative_path='重做目录/新文件.flac' WHERE id=$1`, track)
	completeCorrection(t, f, run, batch, item, correctionPathAlbum(item.Releases[0]))
	requireCurationOK(t, f.writer.ReverifyCorrections(t.Context()))
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1
		AND source_digest<>$2 AND status='waiting' AND attempts=0 AND run_id IS NULL AND claimed_at IS NULL
		AND redo_requested_at IS NULL AND operation_id IS NULL AND result='[]'`, item.ID, item.Digest)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM operations WHERE target_id=$1 AND operation_type='model_correction'`, release)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND operation_id=$2 AND valid`, release, previous)
	_, fresh := claimCorrection(t, f.writer)
	if fresh.ID != item.ID || fresh.Digest == item.Digest || fresh.Releases[0].Files[0].Path != "重做目录/新文件.flac" {
		t.Fatalf("应按新出处领取原范围，实际 %+v", fresh)
	}
}
