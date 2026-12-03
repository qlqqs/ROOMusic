package app

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
)

func TestPostgreSQLCorrectionSlotReverifyMissingArtist(t *testing.T) {
	for _, withdrawn := range []bool{false, true} {
		name := "旧操作仍有值"
		if withdrawn {
			name = "旧值已撤销"
		}
		t.Run(name, func(t *testing.T) {
			f := newSchedulerFixture(t, WithCurationModel(false, model.Options{}))
			f.enable(t)
			release, track := seedSlotArtists(t, f.curationFixture)
			run, item := claimCorrection(t, f.writer)
			fields := slotArtistFields(item.Releases[0].Files[0].ID, "A", "B", "C", "D")
			completeCorrection(t, f.curationFixture, run, f.batch(t, "model"), item, fields...)
			oldOwner := correctionScopeOperation(t, f.curationFixture, item)
			requireSlotArtistNames(t, f.curationFixture, track, "A | B | C | D")
			run, item = claimCorrectionAgain(t, f.curationFixture, release, item)
			// 旧版整轮替换时，新操作有发行字段，曲目艺人格在结果中缺席。
			completeCorrection(t, f.curationFixture, run, f.batch(t, "model"), item, correctionPathAlbum(item.Releases[0]))
			current := correctionScopeOperation(t, f.curationFixture, item)
			if current == "" || current == oldOwner {
				t.Fatalf("旧操作 %q，缺艺人的当前操作 %q", oldOwner, current)
			}
			mustExec(t, f.application, `UPDATE curation_correction_scopes SET verify_version=6 WHERE directory_key=$1`, item.ID)
			if withdrawn {
				mustExec(t, f.application, `UPDATE curation_correction_values SET withdrawn_by=$2 WHERE operation_id=$1 AND field='artist'`, oldOwner, current)
			}
			requireSlotArtistNames(t, f.curationFixture, track, "A | B, C & D")
			requireCurationOK(t, f.writer.ReverifyCorrections(t.Context()))
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1 AND verify_version=7 AND status='done'`, item.ID)
			if withdrawn {
				requireSlotArtistNames(t, f.curationFixture, track, "A | B, C & D")
				b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_correction_scopes s,jsonb_array_elements(s.result) c WHERE s.directory_key=$1 AND c->>'field'='artist'`, item.ID)
			} else {
				requireSlotArtistNames(t, f.curationFixture, track, "A | B | C | D")
				b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes s JOIN local_credit_parts p ON p.operation_id=s.operation_id
					WHERE s.directory_key=$1 AND s.operation_id NOT IN ($2,$3) AND p.target_id=$4 AND p.parts='["A","B","C","D"]'`, item.ID, current, oldOwner, track)
				b3RequireCount(t, f.application, 4, `SELECT count(*) FROM curation_correction_scopes s,jsonb_array_elements(s.result) c WHERE s.directory_key=$1 AND c->>'field'='artist' AND (c->>'carried')::boolean AND (c->>'accepted')::boolean`, item.ID)
			}
			requireCurationRuleRequestCount(t, f, 0)
		})
	}
}

func TestPostgreSQLCorrectionReverifySavedAnswers(t *testing.T) {
	clock := newProgramClock()
	f := newSchedulerFixture(t, WithCurationProgram(true, clock.options()))
	clock.wait(t)
	app := f.application
	mustExec(t, app, `UPDATE tracks SET source_status='missing'`)
	const label = "合成音像"
	const directory = "夜潮 {合成音像, SYN-8740, 2CD}"
	release, _ := seedCorrectionRelease(t, app, f.rootID, directory, "夜潮")
	mustExec(t, app, `UPDATE releases SET media_type='cd' WHERE id=$1`, release)
	projectCorrections(t, app, release)
	f.enable(t)
	run, item := claimCorrection(t, f.writer)
	location := correctionPathAlbum(item.Releases[0]).Source
	// 先建立可生效的范围归属，再还原旧核对器曾写入的建议与介质值。
	edition := curation.FillField{Target: release, Field: "edition", Value: "夜潮", Source: location}
	completeCorrection(t, f.curationFixture, run, f.batch(t, "model"), item, edition)
	oldOwner := correctionScopeOperation(t, f.curationFixture, item)
	labelField := curation.FillField{Target: release, Field: "label", Value: label, Source: location}
	mediumField := curation.FillField{Target: release, Field: "medium", Value: "2CD", Source: location}
	unverifiedEdition := curation.FillField{Target: release, Field: "edition", Value: "合成限量版", Source: location}
	raw, err := json.Marshal([]curation.FillCheck{
		{FillField: labelField, Reason: "unsupported_transformation"},
		{FillField: curation.FillField{Target: directory, Field: "group", Value: "夜潮", Source: location}, Accepted: true},
		{FillField: mediumField, Accepted: true, Different: true, Scan: "cd"},
		{FillField: unverifiedEdition, Reason: "value_not_in_quote"},
	})
	requireCurationOK(t, err)
	mustExec(t, app, `UPDATE curation_correction_values
		SET field='medium',display_field='media_type',value='2cd',before_value='cd',scan_basis='"cd"'
		WHERE operation_id=$1`, oldOwner)
	mustExec(t, app, `UPDATE curation_correction_scopes SET verify_version=1,result=$2,attempts=2,
		finished_at='2026-01-01T00:00:00Z' WHERE directory_key=$1`, item.ID, raw)
	mustExec(t, app, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,needs_work)
		VALUES('release',$1,1,'synthetic-reverify','unmatched',false)
		ON CONFLICT(subject,target_id) DO UPDATE SET status='unmatched',needs_work=false`, release)
	refreshFixtureLayers(t, app, release)

	detail := func() catalog.ReleaseDetail {
		t.Helper()
		var got catalog.ReleaseDetail
		getJSON(t, app, &f.ordinary, "/api/v1/releases/"+release, &got)
		return got
	}
	before := detail()
	if before.Label != nil || before.MediaType == nil || *before.MediaType != "2cd" || before.AttentionCount != 2 {
		t.Fatalf("旧范围应保留被拒厂牌与已生效 2cd，实际 %+v", before.ReleaseSummary)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_attention_items WHERE release_id=$1 AND kind='model_rejected' AND field='label'`, release)

	clock.advance(t, time.Minute)
	after := detail()
	if after.Label == nil || *after.Label != label || after.MediaType == nil || *after.MediaType != "cd" || after.AttentionCount != 1 {
		t.Fatalf("重核对后应生效合成厂牌和扫描 CD，实际 %+v", after.ReleaseSummary)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes
		WHERE directory_key=$1 AND status='done' AND verify_version=$2 AND attempts=2 AND operation_id<>$3
		AND run_id IS NULL AND redo_requested_at IS NULL AND finished_at='2026-01-01T00:00:00Z'
		AND jsonb_array_length(result)=3
		AND result @> '[{"field":"label","accepted":true,"different":true},{"field":"medium","accepted":true,"different":false},
			{"field":"edition","accepted":false,"unverified":true,"reason":"value_not_in_quote"}]'`,
		item.ID, curation.FillVerifyVersion, oldOwner)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_field_layers
		WHERE release_id=$1 AND field='media_type' AND layer='model' AND valid`, release)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_values
		WHERE release_id=$1 AND field='edition' AND unverified AND value=$2`, release, unverifiedEdition.Value)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_attention_items
		WHERE release_id=$1 AND field='edition' AND kind='model_unverified'`, release)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_attention_items
		WHERE release_id=$1 AND kind='model_rejected'`, release)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_suppressions`)
	requireCurationRuleRequestCount(t, f, 0)
}

func TestPostgreSQLCorrectionReverifyHybridSACD(t *testing.T) {
	clock := newProgramClock()
	f := newSchedulerFixture(t, WithCurationProgram(true, clock.options()))
	clock.wait(t)
	app := f.application
	mustExec(t, app, `UPDATE tracks SET source_status='missing'`)
	release, _ := seedCorrectionRelease(t, app, f.rootID, "合成奏鸣曲 (SACD Hybrid)", "合成奏鸣曲")
	projectCorrections(t, app, release)
	f.enable(t)
	run, item := claimCorrection(t, f.writer)
	completeCorrection(t, f.curationFixture, run, f.batch(t, "model"), item)
	medium := curation.FillField{
		Target: release, Field: "medium", Value: "SACD Hybrid",
		Source: correctionPathAlbum(item.Releases[0]).Source,
	}
	raw, err := json.Marshal([]curation.FillCheck{{FillField: medium, Reason: "invalid_value"}})
	requireCurationOK(t, err)
	mustExec(t, app, `UPDATE curation_correction_scopes SET verify_version=3,result=$2,attempts=1 WHERE directory_key=$1`, item.ID, raw)
	mustExec(t, app, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,needs_work)
		VALUES('release',$1,1,'synthetic-reverify','unmatched',false)
		ON CONFLICT(subject,target_id) DO UPDATE SET status='unmatched',needs_work=false`, release)
	refreshFixtureLayers(t, app, release)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_attention_items WHERE release_id=$1 AND kind='model_rejected' AND field='media_type'`, release)

	clock.advance(t, time.Minute)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes
		WHERE directory_key=$1 AND status='done' AND verify_version=$2 AND attempts=1 AND run_id IS NULL
		AND result @> '[{"field":"medium","accepted":true,"different":true}]'`, item.ID, curation.FillVerifyVersion)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_attention_items WHERE release_id=$1 AND kind='model_rejected' AND field='media_type'`, release)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_field_layers
		WHERE release_id=$1 AND field='media_type' AND layer='model' AND valid`, release)
	requireCurationRuleRequestCount(t, f, 0)
}

func TestPostgreSQLCorrectionReverifyFormatRetry(t *testing.T) {
	clock := newProgramClock()
	// 核对周期仍运行，暂停独立的模型工作者以便检查已登记的重做。
	f := newSchedulerFixture(t, WithCurationProgram(true, clock.options()), WithCurationModel(false, model.Options{}))
	clock.wait(t)
	f.configure(t, &f.admin)
	app := f.application
	mustExec(t, app, `UPDATE tracks SET source_status='missing'`)
	release, _ := seedCorrectionRelease(t, app, f.rootID, "合成旧格式错误", "扫描专辑")
	projectCorrections(t, app, release)
	f.enable(t)
	run, item := claimCorrection(t, f.writer)
	completeCorrection(t, f.curationFixture, run, f.batch(t, "model"), item)
	// 仿照版本 2 的完成行，保留格式错误答复中的引文。
	raw, err := json.Marshal([]curation.FillCheck{{
		FillField: curation.FillField{Target: release, Field: "label", Source: curation.FillCitation{Quote: "合成厂牌"}},
		Reason:    "invalid_source",
	}})
	requireCurationOK(t, err)
	mustExec(t, app, `UPDATE curation_correction_scopes SET verify_version=2,result=$2,attempts=1,
		finished_at='2026-01-01T00:00:00Z' WHERE directory_key=$1`, item.ID, raw)
	mustExec(t, app, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,needs_work)
		VALUES('release',$1,1,'合成识别摘要','unmatched',false)
		ON CONFLICT(subject,target_id) DO UPDATE SET status='unmatched',needs_work=false`, release)
	refreshFixtureLayers(t, app, release)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_attention_items WHERE release_id=$1 AND kind='model_rejected' AND field='label'`, release)

	clock.advance(t, time.Minute)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1 AND source_digest=$2
		AND status='done' AND verify_version=$3 AND attempts=1 AND run_id IS NULL
		AND redo_requested_at IS NOT NULL AND operation_id IS NULL AND finished_at='2026-01-01T00:00:00Z'
		AND result @> '[{"field":"label","accepted":false,"different":false,"reason":"invalid_source","source":{"quote":"合成厂牌"}}]'`,
		item.ID, item.Digest, curation.FillVerifyVersion)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_attention_items WHERE release_id=$1 AND kind='model_rejected'`, release)
	requireCurationRuleRequestCount(t, f, 0)

	redoAt := func() string {
		return programString(t, app, `SELECT redo_requested_at::text FROM curation_correction_scopes WHERE directory_key=$1`, item.ID)
	}
	first := redoAt()
	clock.advance(t, time.Minute)
	if next := redoAt(); next != first {
		t.Fatalf("再次重核对改写了重做请求时间，%s → %s", first, next)
	}
	ready, err := f.writer.ReadyCorrections(t.Context(), time.Now(), nil)
	requireCurationOK(t, err)
	if len(ready) != 1 || ready[0].Key != item.ID {
		t.Fatalf("应只登记一次原范围的重做，实际 %+v", ready)
	}
	requireCurationRuleRequestCount(t, f, 0)
}

func TestPostgreSQLCorrectionReverifyOmitsNoCorrections(t *testing.T) {
	clock := newProgramClock()
	f := newSchedulerFixture(t, WithCurationProgram(true, clock.options()))
	clock.wait(t)
	app := f.application
	mustExec(t, app, `UPDATE tracks SET source_status='missing'`)
	const credit = "合成作曲者"
	release, track := seedCorrectionRelease(t, app, f.rootID, "合成旧无修正答复", "扫描专辑")
	seedComposerCredit(t, f.curationFixture, track, credit, 0)
	projectCorrections(t, app, release)
	f.enable(t)
	run, item := claimCorrection(t, f.writer)

	rows := []fillRow{newFillRow(item, 1)}
	raw, err := json.Marshal(map[string]any{"item_id": "i1", "digest": item.Digest, "status": fillTestStatus(rows[0].modelInput, "f1.role_credits.0", "r1.label"), "fields": []json.RawMessage{
		json.RawMessage(`{"target":"f1","field":"composer","parts":["合成作曲者"],"joins":[],
			"source":{"file_id":"f1","tag":"COMPOSER","occurrence_index":0,"quote":"合成作曲者"}}`),
		json.RawMessage(`{"target":"r1","field":"label","value":"","source":{"quote":""}}`),
	}})
	requireCurationOK(t, err)
	bindFillAnswers(rows, []json.RawMessage{raw})
	if row := rows[0]; row.Error != "" || len(row.Checks) != 2 {
		t.Fatalf("模型回包解析失败，错误 %q，核对项 %+v", row.Error, row.Checks)
	}
	plans, feedback := fillRepairs(rows)
	if len(plans[0]) != 0 || feedback != "" {
		t.Fatalf("原样署名和空答复应跳过修复轮，计划 %+v，反馈 %q", plans[0], feedback)
	}

	saved := rows[0].Checks
	saved[0].Accepted, saved[0].Unverified, saved[0].Reason, saved[0].Scan = false, true, "split_mismatch", credit
	saved[1].Accepted, saved[1].Reason = false, "invalid_source"
	// 先写入同值的待核实署名，再把出处和结果还原为 v5 对原样署名的判定。
	mismatched := saved[0]
	mismatched.Source.Quote = "合成错引"
	requireCurationOK(t, f.writer.CompleteCorrection(t.Context(), run, f.batch(t, "model"), f.admin.id, "mock-model",
		item, []curation.FillCheck{mismatched}))
	owner := correctionScopeOperation(t, f.curationFixture, item)
	raw, err = json.Marshal(saved)
	requireCurationOK(t, err)
	reviewBasis, err := json.Marshal(saved[:1])
	requireCurationOK(t, err)
	mustExec(t, app, `UPDATE curation_correction_values SET before_value=$2,review_basis=$3,
		sources=jsonb_set(sources,'{0,quote}',to_jsonb($2::text)) WHERE operation_id=$1 AND field='composer'`, owner, credit, reviewBasis)
	mustExec(t, app, `UPDATE curation_correction_scopes SET verify_version=5,result=$2,
		finished_at='2026-01-01T00:00:00Z' WHERE directory_key=$1`, item.ID, raw)
	mustExec(t, app, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,needs_work)
		VALUES('release',$1,1,'合成无修正答复','unmatched',false)
		ON CONFLICT(subject,target_id) DO UPDATE SET status='unmatched',needs_work=false`, release)
	refreshFixtureLayers(t, app, release)

	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_review_values WHERE release_id=$1 AND field='composer' AND unverified AND value=$2`, release, credit)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_attention_items WHERE release_id=$1 AND track_id=$2
		AND kind='model_unverified' AND field='role_credits'`, release, track)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_attention_items WHERE release_id=$1 AND kind='model_rejected' AND field='label'`, release)

	f.configure(t, &f.admin)
	clock.advance(t, time.Minute)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1 AND source_digest=$2
		AND status='done' AND verify_version=$3 AND attempts=1 AND run_id IS NULL AND redo_requested_at IS NULL
		AND operation_id IS NULL AND finished_at='2026-01-01T00:00:00Z' AND result='[]'`,
		item.ID, item.Digest, curation.FillVerifyVersion)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_review_values WHERE release_id=$1`, release)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_attention_items WHERE release_id=$1 AND kind IN ('model_unverified','model_rejected')`, release)
	requireCurationRuleRequestCount(t, f, 0)
}

func TestPostgreSQLCorrectionReverifyMemberChangeWithSameDigest(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	const directory = "合成同摘要目录"
	first, _ := seedCorrectionRelease(t, app, f.rootID, directory, "第一首")
	second, secondTrack := seedCorrectionRelease(t, app, f.rootID, directory, "第二首")
	medium := programString(t, app, `SELECT medium_id::text FROM tracks WHERE id=$1`, secondTrack)
	mustExec(t, app, `UPDATE media SET release_id=$1,position=2 WHERE id=$2`, first, medium)
	projectCorrections(t, app, first)
	run, item := claimCorrection(t, f.writer)
	if len(item.Releases) != 1 || len(item.Releases[0].Files) != 2 {
		t.Fatalf("初始范围应包含一个发行的两首曲目：%+v", item.Releases)
	}
	completeCorrection(t, f, run, f.batch(t, "model"), item)
	mustExec(t, app, `UPDATE curation_correction_scopes SET verify_version=1 WHERE directory_key=$1`, item.ID)
	// 保留两首曲目的物理路径和原始标签，将第二碟另列为同目录发行。
	mustExec(t, app, `UPDATE media SET release_id=$1 WHERE id=$2`, second, medium)

	requireCurationOK(t, f.writer.ReverifyCorrections(t.Context()))
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes
		WHERE directory_key=$1 AND source_digest=$2 AND status='done' AND verify_version=$3
		AND cardinality(release_ids)=2 AND release_ids @> ARRAY[$4::uuid,$5::uuid]`,
		item.ID, item.Digest, curation.FillVerifyVersion, first, second)
	revision := func() string {
		t.Helper()
		return programString(t, app, `SELECT xmin::text FROM curation_correction_scopes WHERE directory_key=$1`, item.ID)
	}
	before := revision()
	requireCurationOK(t, f.writer.ReverifyCorrections(t.Context()))
	if after := revision(); after != before {
		t.Errorf("下次重核对又更新了同一范围，事务版本 %s → %s", before, after)
	}
}
