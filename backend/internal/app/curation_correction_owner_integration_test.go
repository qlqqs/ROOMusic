package app

import (
	"net/http"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func correctionScopeOperation(t *testing.T, f *curationFixture, item curation.FillItem) string {
	t.Helper()
	return programString(t, f.application, `SELECT coalesce(operation_id::text,'') FROM curation_correction_scopes
		WHERE directory_key=$1 AND status='done'`, item.ID)
}

func claimCorrectionAgain(t *testing.T, f *curationFixture, release string, previous curation.FillItem) (string, curation.FillItem) {
	t.Helper()
	count, err := f.writer.RetryCorrections(t.Context(), f.admin.id, uuid.New(), release)
	requireCurationOK(t, err)
	if count != 1 {
		t.Fatalf("应重排一个范围，实际 %d", count)
	}
	run, item := claimCorrection(t, f.writer)
	if item.ID != previous.ID || item.Digest != previous.Digest {
		t.Fatalf("重新修正应使用相同范围与出处摘要，首次 %s/%s，本次 %s/%s", previous.ID, previous.Digest, item.ID, item.Digest)
	}
	return run, item
}

func TestPostgreSQLCorrectionScopeCurrentMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, nextLabel string
		batchRevert     bool
	}{
		{name: "部分写入", nextLabel: "第二轮厂牌"},
		{name: "全部同值", nextLabel: "扫描厂牌"},
		{name: "按操作批次撤销", nextLabel: "第二轮厂牌", batchRevert: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCurationFixture(t)
			f.enable(t)
			app := f.application
			release, track := seedCorrectionRelease(t, app, f.rootID, "当前修正目录", "合成发行")
			mustExec(t, app, `UPDATE releases SET year=2024,label='扫描厂牌',genres=ARRAY['Rock'] WHERE id=$1`, release)
			mustExec(t, app, `INSERT INTO release_scan_values(release_id,field,value) VALUES($1,'release_date','"2024-02"')`, release)
			mustExec(t, app, `UPDATE tracks SET scan_tags='{"comments":[
				{"key":"COMMENT","value":"扫描厂牌"},{"key":"COMMENT","value":"第一轮厂牌"},{"key":"COMMENT","value":"第二轮厂牌"},
				{"key":"COMMENT","value":"2024-02"},{"key":"COMMENT","value":"2024-03-04"},{"key":"COMMENT","value":"Jazz; Soul"}]}' WHERE id=$1`, track)
			proposal := func(item curation.FillItem, field, value string) curation.FillField {
				file := item.Releases[0].Files[0].ID
				return curation.FillField{Target: release, Field: field, Value: value,
					Source: curation.FillCitation{File: file, Tag: "COMMENT", Quote: value}}
			}
			path := "/api/v1/releases/" + release
			checkDisplay := func(label, date string, genres ...string) {
				t.Helper()
				var detail catalog.ReleaseDetail
				getJSON(t, app, &f.ordinary, path, &detail)
				if detail.Label == nil || *detail.Label != label || detail.ReleaseDate == nil || *detail.ReleaseDate != date ||
					!slices.Equal(detail.Genres, genres) {
					t.Errorf("发行详情期望厂牌 %q、日期 %q、流派 %v，实际响应 %+v", label, date, genres, detail)
				}
			}
			checkHistory := func() {
				t.Helper()
				var evidence catalog.ReleaseEvidence
				getJSON(t, app, &f.admin, path+"/evidence", &evidence)
				oldValues := map[string]string{"release_date": `"2024-03-04"`, "genre": `["Jazz","Soul"]`}
				for _, row := range evidence.Fields {
					if row.Layer != "model" || row.TrackID != "" {
						continue
					}
					if row.Field == "label" && string(row.Value) == `"第一轮厂牌"` && (row.Valid || row.Shown) {
						t.Errorf("首轮厂牌仍出现在有效模型行中：%+v", row)
					}
					if oldValues[row.Field] != string(row.Value) {
						continue
					}
					if row.Valid || row.Shown {
						t.Errorf("旧轮次的取值来历应失效，实际 %+v", row)
					}
					delete(oldValues, row.Field)
				}
				if len(oldValues) != 0 {
					t.Errorf("取值来历缺少旧轮次记录 %v", oldValues)
				}
			}

			projectCorrections(t, app, release)
			run, item := claimCorrection(t, f.writer)
			batch := f.batch(t, "model")
			completeCorrection(t, f, run, batch, item, proposal(item, "label", "第一轮厂牌"),
				proposal(item, "release_date", "2024-03-04"), proposal(item, "genre", "Jazz"), proposal(item, "genre", "Soul"))
			first := correctionScopeOperation(t, f, item)
			if !uuid.Valid(first) {
				t.Fatalf("首轮完成的操作编号为 %q", first)
			}
			checkDisplay("第一轮厂牌", "2024-03-04", "Jazz", "Soul")

			run, item = claimCorrectionAgain(t, f, release, item)
			fields := []curation.FillField{proposal(item, "label", tc.nextLabel), proposal(item, "release_date", "2024-02")}
			checks := curation.CheckFillFields(item, fields)
			if !checks[0].Accepted || checks[0].Different != (tc.nextLabel != "扫描厂牌") || !checks[1].Accepted || checks[1].Different {
				t.Fatalf("第二轮厂牌与日期的核对结果为 %+v", checks)
			}
			completeCorrection(t, f, run, batch, item, fields...)
			next := correctionScopeOperation(t, f, item)
			checkDisplay(tc.nextLabel, "2024-02", "Rock")
			checkHistory()
			b3RequireCount(t, app, 4, `SELECT count(*) FROM curation_correction_values
				WHERE operation_id=$1 AND withdrawn_by IS NULL`, first)

			if tc.nextLabel == "扫描厂牌" {
				if next != "" {
					t.Errorf("同值轮次应没有操作编号，实际 %q", next)
				}
				b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND layer='model' AND valid`, release)
				var active struct {
					Items []struct {
						ReleaseID string `json:"release_id"`
					} `json:"items"`
					Pagination struct{ Total int }
				}
				getJSON(t, app, &f.admin, correctionAPI, &active)
				if len(active.Items) != 0 || active.Pagination.Total != 0 {
					t.Errorf("当前生效的修正列表应为空，实际 %+v", active)
				}
				return
			}
			if !uuid.Valid(next) || next == first {
				t.Fatalf("部分写入应生成新的操作编号，首轮 %q，第二轮 %q", first, next)
			}
			b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_values WHERE operation_id=$1`, next)
			var active []modelCorrectionListField
			for _, field := range modelCorrectionListFields(t, f, release, "active") {
				if field.Active {
					active = append(active, field)
				}
			}
			want := []modelCorrectionListField{{Field: "label", After: tc.nextLabel, Active: true}}
			if !slices.Equal(active, want) {
				t.Errorf("生效修正字段为 %+v，期望 %+v", active, want)
			}

			var operations struct {
				Items []struct {
					ID         string `json:"id"`
					Revertible bool   `json:"revertible"`
				} `json:"items"`
			}
			getJSON(t, app, &f.admin, "/api/v1/operations?release_id="+release, &operations)
			revertible := map[string]bool{}
			for _, op := range operations.Items {
				revertible[op.ID] = op.Revertible
			}
			if old, found := revertible[first]; !found || old || !revertible[next] {
				t.Errorf("首轮操作应保留且不可撤销，第二轮应可撤销，实际 %+v", revertible)
			}
			requireAPIError(t, f.revert(t, &f.admin, first, uuid.New()), http.StatusConflict, "revert_conflict")

			if tc.batchRevert {
				requireCurationOK(t, f.writer.CloseBatch(t.Context(), batch))
				result := f.scope(t, curation.Scope{Kind: "batch", ID: batch}, "", uuid.New(), uuid.New())
				if result.Reverted != 1 || len(result.Skipped) != 0 || result.NextCursor != nil {
					t.Errorf("按操作批次撤销应只处理第二轮操作，实际 %+v", result)
				}
			} else {
				result := correctionOK(t, correctionPost(t, f, correctionAPI+"/revert", uuid.New(), map[string]string{"scope": "all"}))
				if result["reverted"] != float64(1) || len(result["skipped"].([]any)) != 0 {
					t.Errorf("批量撤销修正应只处理第二轮操作，实际 %+v", result)
				}
			}
			b3RequireCount(t, app, 4, `SELECT count(*) FROM curation_correction_values WHERE operation_id=$1 AND withdrawn_by IS NULL`, first)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_values WHERE operation_id=$1 AND withdrawn_by IS NOT NULL`, next)
			checkDisplay("扫描厂牌", "2024-02", "Rock")
		})
	}
}

func TestPostgreSQLCorrectionScopeCurrentCreditParts(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	release, track := seedCorrectionRelease(t, app, f.rootID, "署名修正目录", "署名修正发行")
	const original = "青空 feat. 白云 & 青空"
	tagRun := uuid.New()
	mustExec(t, app, `INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, tagRun)
	mustExec(t, app, `UPDATE tracks SET artist=$2 WHERE id=$1`, track, original)
	mustExec(t, app, `INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
		VALUES($1,$2,'artist','tag',false,$3)`, track, tagRun, original)
	seedComposerCredit(t, f, track, modelComposerQuote, 0)
	refreshCorrectionArtists(t, f, release)
	assertComposerNames(t, f, track, programComposerNames)
	projectCorrections(t, app, release)

	run, item := claimCorrection(t, f.writer)
	file := item.Releases[0].Files[0].ID
	var artists []curation.FillField
	for _, artist := range []string{"青空", "白云", "青空"} {
		artists = append(artists, curation.FillField{Target: file, Field: "artist", Value: artist,
			Source: curation.FillCitation{File: file, Tag: "artist", Quote: artist}})
	}
	reply := composerReply{quote: modelComposerQuote, parts: []string{"合成甲 & 合成乙", "合成丙"}, join: " and "}
	checks := append(curation.CheckFillFields(item, artists), bindComposerReplies(t, item, reply)...)
	for _, check := range checks {
		if !check.Accepted {
			t.Fatalf("署名修正未通过核对：%+v", check)
		}
	}
	batch := f.batch(t, "model")
	requireCurationOK(t, f.writer.CompleteCorrection(t.Context(), run, batch, f.admin.id, "mock-model", item, checks))
	first := correctionScopeOperation(t, f, item)
	if !uuid.Valid(first) {
		t.Fatalf("署名首轮没有操作编号，实际 %q", first)
	}
	const modelCredits = `SELECT count(*) FROM catalog_field_layers
		WHERE track_id=$1 AND operation_id=$2 AND layer='model' AND valid AND field IN ('artist','role_credits')`
	b3RequireCount(t, app, 2, modelCredits, track, first)
	b3RequireCount(t, app, 2, `SELECT count(*) FROM artist_credits WHERE track_id=$1 AND role='track_artist' AND layer='auto'`, track)
	assertComposerNames(t, f, track, modelComposerNames)

	// 模拟旧库遗留的自动值。artist 有对应显示字段，title 没有。
	mustExec(t, app, `INSERT INTO track_unscoped_model_values(track_id,field,source,mode,value,operation_id,writer_level)
		VALUES($1,'artist','旧模型','set',to_jsonb($3::text),$2,1),($1,'title','旧模型','set','"旧曲名"',$2,1)`, track, first, original)
	const storedContext = `SELECT count(*) FROM catalog_layer_values WHERE track_id=$1 AND operation_id=$2
		AND layer='model' AND field=$3 AND valid_context @> jsonb_build_object('stored',true,'scope_valid',$4::boolean)`
	b3RequireCount(t, app, 1, storedContext, track, first, "artist", true)
	b3RequireCount(t, app, 1, storedContext, track, first, "title", false)

	run, item = claimCorrectionAgain(t, f, release, item)
	completeCorrection(t, f, run, batch, item, correctionPathAlbum(item.Releases[0]))
	next := correctionScopeOperation(t, f, item)
	if !uuid.Valid(next) || next == first {
		t.Fatalf("第二轮应写入不同操作，首轮 %q，第二轮 %q", first, next)
	}
	b3RequireCount(t, app, 1, storedContext, track, first, "artist", false)
	b3RequireCount(t, app, 0, modelCredits, track, first)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM artist_credits WHERE track_id=$1 AND role='track_artist' AND layer='auto'`, track)
	b3RequireCount(t, app, 2, `SELECT count(*) FROM local_credit_parts WHERE target_id=$1 AND operation_id=$2
		AND role IN ('track_artist','composer')`, track, first)
	assertComposerNames(t, f, track, programComposerNames)
}
