package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const scopedEdition = "Deluxe Edition"

func seedLayerEdition(t *testing.T, f *curationFixture, scanned string) string {
	t.Helper()
	release, track := seedCorrectionRelease(t, f.application, f.rootID, "合成版本目录", "合成发行")
	mustExec(t, f.application, `UPDATE releases SET edition=nullif($2,'') WHERE id=$1`, release, scanned)
	mustExec(t, f.application, `UPDATE tracks SET scan_tags='{"comments":[{"key":"COMMENT","value":"合成发行 (Deluxe Edition)"}]}' WHERE id=$1`, track)
	return release
}

func writeScopedEdition(t *testing.T, f *curationFixture, release string) {
	t.Helper()
	projectCorrections(t, f.application, release)
	run, item := claimCorrection(t, f.writer)
	field := curation.FillField{Target: release, Field: "edition", Value: scopedEdition,
		Source: curation.FillCitation{File: item.Releases[0].Files[0].ID, Tag: "COMMENT", Quote: "合成发行 (Deluxe Edition)"}}
	checks := curation.CheckFillFields(item, []curation.FillField{field})
	if len(checks) != 1 || !checks[0].Accepted || !checks[0].Different {
		t.Fatalf("版本修正样本未通过核对：%+v", checks)
	}
	completeCorrection(t, f, run, f.batch(t, "model"), item, field)
}

func requireShownEdition(t *testing.T, app *integrationTestApplication, release, want string) {
	t.Helper()
	got := programString(t, app, `SELECT coalesce(edition,'') FROM release_effective WHERE id=$1`, release)
	if got != want {
		t.Errorf("显示版本 = %q，期望 %q", got, want)
	}
}

func requireExternalEdition(t *testing.T, f *curationFixture, release, source, value, owner string) {
	t.Helper()
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_external_values
		WHERE release_id=$1 AND field='edition' AND source=$2 AND value=to_jsonb($3::text) AND operation_id=$4`,
		release, source, value, owner)
}

func requireHiddenExternalEdition(t *testing.T, f *curationFixture, release, source, value, owner string) {
	t.Helper()
	requireExternalEdition(t, f, release, source, value, owner)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM catalog_field_layers
		WHERE release_id=$1 AND track_id IS NULL AND field='edition' AND layer='external'
		AND source=$2 AND value=to_jsonb($3::text) AND operation_id=$4 AND valid AND NOT shown`,
		release, source, value, owner)
}

func TestPostgreSQLFieldLayersScopedModelAndMusicBrainz(t *testing.T) {
	for _, tc := range []struct {
		name, scan string
		modelFirst bool
	}{
		{"模型先写/扫描为空", "", true},
		{"外部先写/扫描为空", "", false},
		{"模型先写/已有扫描", "扫描版本", true},
		{"外部先写/已有扫描", "扫描版本", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCurationFixture(t)
			f.enable(t)
			release := seedLayerEdition(t, f, tc.scan)
			batch := f.batch(t, "program")
			if tc.modelFirst {
				writeScopedEdition(t, f, release)
			}
			external := f.apply(t, release, "musicbrainz", batch, map[string]any{"edition": "外部版本"})
			if !tc.modelFirst {
				writeScopedEdition(t, f, release)
			}

			requireExternalEdition(t, f, release, "musicbrainz", "外部版本", external)
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_values
				WHERE release_id=$1 AND field='edition' AND value=$2 AND sources @? '$[*].tag' AND withdrawn_by IS NULL`,
				release, scopedEdition)
			b3RequireCount(t, f.application, 0, `SELECT count(*) FROM release_unscoped_model_values WHERE release_id=$1`, release)
			requireShownEdition(t, f.application, release, scopedEdition)

			f.undo(t, external)
			b3RequireCount(t, f.application, 0, `SELECT count(*) FROM release_external_values WHERE release_id=$1`, release)
			requireShownEdition(t, f.application, release, scopedEdition)

			// 使用不同的外部版本，避开上一轮人工撤销生成的抑制。
			next := f.apply(t, release, "musicbrainz", batch, map[string]any{"edition": "另一外部版本"})
			result := correctionOK(t, correctionPost(t, f, correctionAPI+"/revert", uuid.New(),
				map[string]string{"scope": "all"}))
			if result["reverted"] != float64(1) || len(result["skipped"].([]any)) != 0 {
				t.Fatalf("期望撤回一个模型修正范围，实际 %v", result)
			}
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_values
				WHERE release_id=$1 AND field='edition' AND withdrawn_by IS NOT NULL`, release)
			requireHiddenExternalEdition(t, f, release, "musicbrainz", "另一外部版本", next)
			requireShownEdition(t, f.application, release, tc.scan)
		})
	}
}

func TestPostgreSQLFieldLayersScopeRerunReplacesOwnership(t *testing.T) {
	for _, mode := range []string{"真实重跑", "操作编号已换但只有旧值"} {
		t.Run(mode, func(t *testing.T) {
			f := newCurationFixture(t)
			f.enable(t)
			app := f.application
			release, track := seedCorrectionRelease(t, app, f.rootID, "合成重跑目录", "合成发行")
			mustExec(t, app, `UPDATE releases SET edition='扫描版本',media_type='web' WHERE id=$1`, release)
			mustExec(t, app, `UPDATE tracks SET scan_tags='{"comments":[
				{"key":"COMMENT","value":"合成发行 (Deluxe Edition)"},{"key":"COMMENT","value":"合成发行 [CD]"}]}' WHERE id=$1`, track)
			projectCorrections(t, app, release)

			edition := projectedField{release, "", "edition"}
			medium := projectedField{release, "", "media_type"}
			complete := func(run string, item curation.FillItem) {
				t.Helper()
				file := item.Releases[0].Files[0].ID
				completeCorrection(t, f, run, f.batch(t, "model"), item,
					curation.FillField{Target: release, Field: "edition", Value: scopedEdition,
						Source: curation.FillCitation{File: file, Tag: "COMMENT", Quote: "合成发行 (Deluxe Edition)"}},
					curation.FillField{Target: release, Field: "medium", Value: "CD",
						Source: curation.FillCitation{File: file, Tag: "COMMENT", Quote: "合成发行 [CD]"}})
			}
			requireAccepted := func(key string) {
				t.Helper()
				b3RequireCount(t, app, 2, `SELECT count(DISTINCT answer->>'field')
					FROM curation_correction_scopes s CROSS JOIN LATERAL jsonb_array_elements(s.result) answer
					WHERE s.directory_key=$1 AND s.status='done' AND answer->>'target'=$2
					AND answer->>'field' IN ('edition','medium') AND answer->'accepted'='true'`, key, release)
			}
			storedRows := func() string {
				t.Helper()
				return programString(t, app, `SELECT jsonb_agg(jsonb_build_array(id,operation_id,field) ORDER BY id)::text
					FROM curation_correction_values WHERE release_id=$1 AND field IN ('edition','medium')`, release)
			}

			run, item := claimCorrection(t, f.writer)
			complete(run, item)
			first := correctionScopeOperation(t, f, item)
			if !uuid.Valid(first) {
				t.Fatalf("首轮完成范围没有操作编号，实际 %q", first)
			}
			requireAccepted(item.ID)
			b3RequireCount(t, app, 2, `SELECT count(*) FROM curation_correction_values
				WHERE operation_id=$1 AND release_id=$2 AND field IN ('edition','medium') AND scan_basis IS NOT NULL`, first, release)
			edition.requireDisplay(t, app, "model", scopedEdition)
			medium.requireDisplay(t, app, "model", "cd")
			original := storedRows()

			if mode == "真实重跑" {
				nextRun, nextItem := claimCorrectionAgain(t, f, release, item)
				complete(nextRun, nextItem)
			} else {
				// 复刻第二次操作完成且结果保留两项 accepted、值行仍归第一次操作的存储形状。
				mustExec(t, app, `WITH rerun AS (
					INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
					 expected_revision,result_revision,before_state,after_state,response,request_id,origin)
					SELECT $2::uuid,actor_id,operation_type,target_type,target_id,gen_random_uuid(),fingerprint,
					 result_revision,result_revision+1,before_state,after_state,jsonb_build_object('operation_id',$2::uuid::text),request_id,origin
					FROM operations WHERE id=$1 RETURNING id
				)
				UPDATE curation_correction_scopes SET operation_id=rerun.id,attempts=attempts+1,finished_at=now()
				FROM rerun WHERE directory_key=$3`, first, uuid.New(), item.ID)
				refreshFixtureLayers(t, app, release)
			}
			next := correctionScopeOperation(t, f, item)
			if !uuid.Valid(next) || next == first {
				t.Errorf("重跑应完成一条新操作，首次 %q，重跑 %q", first, next)
			}
			requireAccepted(item.ID)
			const validModelRows = `SELECT count(*) FROM catalog_field_layers
				WHERE release_id=$1 AND track_id IS NULL AND layer='model' AND field IN ('edition','media_type')
				AND operation_id=$2 AND valid`

			if mode == "真实重跑" {
				edition.requireDisplay(t, app, "model", scopedEdition)
				medium.requireDisplay(t, app, "model", "cd")
				b3RequireCount(t, app, 2, validModelRows+` AND shown`, release, next)
				b3RequireCount(t, app, 2, `SELECT count(*) FROM catalog_layer_values
					WHERE release_id=$1 AND track_id IS NULL AND layer='model' AND field IN ('edition','media_type')
					AND operation_id=$2 AND valid_context @> '{"scope_valid":false,"withdrawn":false}'`, release, first)

				f.undo(t, next)
				b3RequireCount(t, app, 2, `SELECT count(*) FROM curation_correction_values
					WHERE release_id=$1 AND operation_id=$2 AND field IN ('edition','medium') AND withdrawn_by IS NOT NULL`, release, next)
				b3RequireCount(t, app, 0, validModelRows, release, first)
				edition.requireDisplay(t, app, "scan", "扫描版本")
				medium.requireDisplay(t, app, "scan", "web")
				return
			}
			if got := storedRows(); got != original {
				t.Errorf("历史值应保留首次写入的操作编号，首次为 %s，重跑后为 %s", original, got)
			}
			requireInvalid := func(t *testing.T) {
				t.Helper()
				edition.requireLayer(t, app, expectedFieldLayer{"model", scopedEdition, false, false})
				medium.requireLayer(t, app, expectedFieldLayer{"model", "cd", false, false})
				edition.requireDisplay(t, app, "scan", "扫描版本")
				medium.requireDisplay(t, app, "scan", "web")
			}
			requireInvalid(t)
			mustExec(t, app, `UPDATE curation_correction_scopes SET operation_id=$2 WHERE directory_key=$1`, item.ID, first)
			refreshFixtureLayers(t, app, release)
			edition.requireDisplay(t, app, "model", scopedEdition)
			medium.requireDisplay(t, app, "model", "cd")
			t.Run("文件摘要变化", func(t *testing.T) {
				mustExec(t, app, `UPDATE curation_correction_scopes SET source_digest=source_digest||'-changed' WHERE directory_key=$1`, item.ID)
				refreshFixtureLayers(t, app, release)
				requireInvalid(t)
			})
			mustExec(t, app, `UPDATE curation_correction_scopes SET source_digest=$2 WHERE directory_key=$1`, item.ID, item.Digest)
			t.Run("发行移出范围", func(t *testing.T) {
				mustExec(t, app, `UPDATE curation_correction_scopes SET release_ids=ARRAY[$2::uuid] WHERE directory_key=$1`, item.ID, f.a)
				refreshFixtureLayers(t, app, release)
				requireInvalid(t)
			})
			mustExec(t, app, `UPDATE curation_correction_scopes SET release_ids=ARRAY[$2::uuid] WHERE directory_key=$1`, item.ID, release)
			refreshFixtureLayers(t, app, release)
			t.Run("撤回原写入操作", func(t *testing.T) {
				edition.requireDisplay(t, app, "model", scopedEdition)
				result := correctionOK(t, correctionPost(t, f, correctionAPI+"/revert", uuid.New(), map[string]string{"scope": "all"}))
				if result["reverted"] != float64(1) {
					t.Errorf("应撤回一次旧写入操作，实际 %v", result)
				}
				b3RequireCount(t, app, 2, `SELECT count(*) FROM curation_correction_values
					WHERE release_id=$1 AND operation_id=$2 AND field IN ('edition','medium') AND withdrawn_by IS NOT NULL`, release, first)
				requireInvalid(t)
			})
		})
	}
}

func TestPostgreSQLFieldLayersRevertBySource(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	for _, source := range []string{"musicbrainz", "fixture"} {
		t.Run("独立撤销/"+source, func(t *testing.T) {
			release, _ := seedCorrectionRelease(t, f.application, f.rootID, t.Name(), "合成发行")
			first := f.apply(t, release, "musicbrainz", "", map[string]any{"edition": "MB 版本"})
			second := f.apply(t, release, "fixture", "", map[string]any{"edition": "合成源版本"})
			requireExternalEdition(t, f, release, "musicbrainz", "MB 版本", first)
			requireExternalEdition(t, f, release, "fixture", "合成源版本", second)
			undo, keep, keptSource, value := first, second, "fixture", "合成源版本"
			if source == "fixture" {
				undo, keep, keptSource, value = second, first, "musicbrainz", "MB 版本"
			}
			f.undo(t, undo)
			b3RequireCount(t, f.application, 0, `SELECT count(*) FROM release_external_values
				WHERE release_id=$1 AND field='edition' AND source=$2`, release, source)
			b3RequireCount(t, f.application, 0, `SELECT count(*) FROM catalog_field_layers
				WHERE release_id=$1 AND track_id IS NULL AND field='edition' AND layer='external' AND source=$2`, release, source)
			requireHiddenExternalEdition(t, f, release, keptSource, value, keep)
			requireShownEdition(t, f.application, release, "")
			f.undo(t, keep)
			b3RequireCount(t, f.application, 0, `SELECT count(*) FROM release_external_values WHERE release_id=$1`, release)
		})
	}
	t.Run("同来源改写冲突", func(t *testing.T) {
		release, _ := seedCorrectionRelease(t, f.application, f.rootID, "同来源改写", "合成发行")
		first := f.apply(t, release, "musicbrainz", "", map[string]any{"edition": "旧 MB 版本"})
		other := f.apply(t, release, "fixture", "", map[string]any{"edition": "合成源版本"})
		last := f.apply(t, release, "musicbrainz", "", map[string]any{"edition": "新 MB 版本"})
		requireAPIError(t, f.revert(t, &f.admin, first, uuid.New()), 409, "revert_conflict")
		requireExternalEdition(t, f, release, "musicbrainz", "新 MB 版本", last)
		requireExternalEdition(t, f, release, "fixture", "合成源版本", other)
		f.undo(t, last)
		requireHiddenExternalEdition(t, f, release, "musicbrainz", "旧 MB 版本", first)
		requireHiddenExternalEdition(t, f, release, "fixture", "合成源版本", other)
		requireShownEdition(t, f.application, release, "")
	})
}

func TestPostgreSQLFieldLayersWriteLayerValue(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	track, _ := externalTrack(t, f.application, f.a)
	owner := f.apply(t, f.a, "musicbrainz", "", map[string]any{"label": "人工拒绝的厂牌"})
	f.undo(t, owner)
	repeatOwner := f.apply(t, f.a, "musicbrainz", "", map[string]any{"barcode": "123456789012"})

	tx, err := f.application.database.BeginTx(t.Context(), nil)
	requireCurationOK(t, err)
	defer tx.Rollback()

	blockedChange := governance.LayerChange{
		LayerField: governance.LayerField{Target: "release", ID: f.a, Layer: "external", Field: "label", Source: "musicbrainz"},
		Next:       &governance.LayerValue{Mode: "set", Value: json.RawMessage(`"人工拒绝的厂牌"`), OperationID: owner, WriterLevel: catalog.LevelProgramExternal},
	}
	prior, blocked, err := governance.WriteLayerValue(t.Context(), tx, blockedChange)
	requireCurationOK(t, err)
	if prior != nil || !blocked {
		t.Errorf("撤销产生的抑制应阻止写入，实际前态 %+v、抑制 %t", prior, blocked)
	}

	for _, tc := range []struct {
		name, target, layer, message string
	}{
		{"未知层", "release", "unknown", "未知写入层"},
		{"未知对象类型", "unknown", "external", "未知字段对象"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			change := blockedChange
			change.LayerField.Target, change.LayerField.Layer = tc.target, tc.layer
			_, _, err := governance.WriteLayerValue(t.Context(), tx, change)
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Errorf("期望错误含 %q，实际 %v", tc.message, err)
			}
		})
	}

	snapshot := uuid.New()
	_, err = tx.ExecContext(t.Context(), `INSERT INTO external_snapshots(id,source,entity_type,entity_id,request,body,fetched_at)
	 VALUES($1,'musicbrainz','release','synthetic','fixture','{}',now())`, snapshot)
	requireCurationOK(t, err)
	for _, tc := range []struct {
		target, id, field, value string
	}{
		{"track", track, "role_credits", `[{"role":"composer","name":"合成作曲者"}]`},
		{"track", track, "works", `[{"title":"合成作品","credits":[{"role":"lyricist","name":"合成作词者"}]}]`},
		{"release", f.a, "media_formats", `["CD","Vinyl"]`},
	} {
		t.Run(tc.field, func(t *testing.T) {
			values := json.RawMessage(tc.value)
			external := governance.LayerField{Target: tc.target, ID: tc.id, Layer: "external", Field: tc.field, Source: "musicbrainz"}
			model := external
			model.Layer = "model"
			for _, change := range []governance.LayerChange{
				{LayerField: model, Next: &governance.LayerValue{
					Mode: "set", Value: json.RawMessage(`[]`), OperationID: owner, WriterLevel: catalog.LevelModelLocal}},
				{LayerField: external, Next: &governance.LayerValue{
					Mode: "set", Value: values, OperationID: owner, WriterLevel: catalog.LevelProgramExternal,
					ScanBasis: json.RawMessage(`null`), SnapshotID: snapshot}},
			} {
				prior, blocked, err := governance.WriteLayerValue(t.Context(), tx, change)
				requireCurationOK(t, err)
				if prior != nil || blocked {
					t.Fatalf("%s 初写已有前态或受抑制：%+v、%t", change.Layer, prior, blocked)
				}
			}

			// 撤销返回原位置的完整值，同时对同来源模型行保持独立。
			prior, blocked, err := governance.WriteLayerValue(t.Context(), tx, governance.LayerChange{LayerField: external, UndoOwner: owner})
			requireCurationOK(t, err)
			if prior == nil || blocked || prior.Mode != "set" || prior.OperationID != owner ||
				prior.WriterLevel != catalog.LevelProgramExternal || prior.SnapshotID != snapshot || string(prior.ScanBasis) != "null" {
				t.Fatalf("外部行往返的元数据错误：%+v、抑制 %t", prior, blocked)
			}
			var want any
			requireCurationOK(t, json.Unmarshal(values, &want))
			requireExternalJSON(t, prior.Value, want)
			prior, blocked, err = governance.WriteLayerValue(t.Context(), tx, governance.LayerChange{LayerField: model, UndoOwner: owner})
			requireCurationOK(t, err)
			if prior == nil || blocked || string(prior.Value) != "[]" || prior.WriterLevel != catalog.LevelModelLocal {
				t.Errorf("撤销外部行后模型行应保留：%+v、抑制 %t", prior, blocked)
			}
		})
	}
	t.Run("同意图同依据保留原写入者", func(t *testing.T) {
		change := governance.LayerChange{
			LayerField: governance.LayerField{Target: "release", ID: f.a, Layer: "external", Field: "edition", Source: "musicbrainz"},
			Next: &governance.LayerValue{Mode: "set", Value: json.RawMessage(`"合成外部版"`),
				OperationID: owner, WriterLevel: catalog.LevelProgramExternal, ScanBasis: json.RawMessage(`null`)},
		}
		_, _, err := governance.WriteLayerValue(t.Context(), tx, change)
		requireCurationOK(t, err)
		change.Next.OperationID = repeatOwner
		_, _, err = governance.WriteLayerValue(t.Context(), tx, change)
		requireCurationOK(t, err)
		var storedOwner string
		requireCurationOK(t, tx.QueryRowContext(t.Context(), `SELECT operation_id FROM release_external_values
			WHERE release_id=$1 AND field='edition' AND source='musicbrainz'`, f.a).Scan(&storedOwner))
		if storedOwner != owner {
			t.Errorf("同意图同依据应保留原写入者 %s，实际 %s（本次操作 %s）", owner, storedOwner, repeatOwner)
		}
	})
	requireCurationOK(t, tx.Commit())
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND field='label'`, f.a)
}

func TestPostgreSQLFieldLayersUnchangedIntentAndBasis(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	values := map[string]any{"edition": "合成外部版"}
	first := f.apply(t, f.a, "musicbrainz", "", values)

	again, err := f.writer.Apply(t.Context(), autoRequest(f.a, "musicbrainz", "", values))
	requireCurationProblem(t, err, "nothing_to_apply", "字段值相同")
	if again.OperationID != "" || len(again.Written) != 0 || again.Skipped["edition"] != "unchanged" {
		t.Errorf("同意图同扫描依据应标记 unchanged，实际 %+v", again)
	}
	requireExternalEdition(t, f, f.a, "musicbrainz", "合成外部版", first)

	mustExec(t, f.application, `UPDATE releases SET edition='扫描版本' WHERE id=$1`, f.a)
	next := f.apply(t, f.a, "musicbrainz", "", values)
	requireExternalEdition(t, f, f.a, "musicbrainz", "合成外部版", next)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_external_values
		WHERE release_id=$1 AND operation_id=$2 AND scan_basis='"扫描版本"'`, f.a, next)
	requireShownEdition(t, f.application, f.a, "扫描版本")
}

func TestPostgreSQLFieldLayersProgramStoresCoveredValues(t *testing.T) {
	f := newProgramFixture(t)
	f.enable(t)
	_, remote := f.tagged(t)
	mustExec(t, f.application, `UPDATE releases SET label='扫描厂牌',edition='扫描版本' WHERE id=$1`, f.a)
	remote.Disambiguation = "外部版本"
	f.source.releases[remote.ID] = remote
	// 这个内存来源只返回解析结果，补上发行详情请求对应的合成快照。
	mustExec(t, f.application, `INSERT INTO external_snapshots(source,entity_type,entity_id,request,body,fetched_at)
		VALUES('musicbrainz','release',$1,'/synthetic',jsonb_build_object('id',$1::text,'disambiguation',$2::text,
			'label-info',jsonb_build_array(jsonb_build_object('label',jsonb_build_object('name',$3::text)))),now())`,
		remote.ID, remote.Disambiguation, remote.Labels[0].Name)

	f.run(t)
	f.assertRelease(t, f.a, "matched", "tag_id")
	f.assertCount(t, 1, `SELECT count(*) FROM release_external_values
		WHERE release_id=$1 AND field='label' AND source='musicbrainz' AND value=to_jsonb($2::text)`, f.a, remote.Labels[0].Name)
	f.assertCount(t, 1, `SELECT count(*) FROM release_external_values
		WHERE release_id=$1 AND field='edition' AND source='musicbrainz' AND value=to_jsonb($2::text)`, f.a, remote.Disambiguation)
	f.assertCount(t, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND label='扫描厂牌' AND edition='扫描版本'`, f.a)
}

// 直接用 SQL 模拟扫描写入的夹具，和 ingest 一样在发布新扫描结果前刷新投影。
func refreshFixtureLayers(t *testing.T, app *integrationTestApplication, ids ...string) {
	t.Helper()
	tx, err := app.database.BeginTx(t.Context(), nil)
	requireCurationOK(t, err)
	defer tx.Rollback()
	requireCurationOK(t, governance.RefreshFieldLayers(t.Context(), tx, ids))
	requireCurationOK(t, tx.Commit())
}

func TestPostgreSQLFieldLayersExpireBeforeEvidenceRead(t *testing.T) {
	t.Run("无范围模型与外部", func(t *testing.T) {
		f := newCurationFixture(t)
		f.enable(t)
		mustExec(t, f.application, `UPDATE releases SET edition='旧扫描版本' WHERE id=$1`, f.a)
		model := autoRequest(f.a, "library_evidence", "", map[string]any{"edition": "模型版本"})
		model.Source.Kind, model.Source.WriterLevel = "model", catalog.LevelModelReference
		_, err := f.writer.Apply(t.Context(), model)
		requireCurationOK(t, err)
		f.apply(t, f.a, "musicbrainz", "", map[string]any{"edition": "外部版本"})
		requireShownEdition(t, f.application, f.a, "模型版本")

		mustExec(t, f.application, `UPDATE releases SET edition='新扫描版本' WHERE id=$1`, f.a)
		refreshFixtureLayers(t, f.application, f.a)
		requireShownEdition(t, f.application, f.a, "新扫描版本")
		entries, err := f.writer.LoadCurationEvidence(t.Context(), []string{f.a})
		requireCurationOK(t, err)
		if got := entries[f.a].Edition; got != "新扫描版本" {
			t.Errorf("识别证据版本 = %q，期望新扫描版本", got)
		}
		b3RequireCount(t, f.application, 0, `SELECT count(*) FROM catalog_owned_field_values WHERE track_id IS NULL AND release_id=$1 AND field='edition'`, f.a)
		b3RequireCount(t, f.application, 2, `SELECT count(*) FROM operations WHERE target_id=$1 AND origin->>'provider'='scan'`, f.a)
	})
	t.Run("扫描变成空缺时旧外部值仍作废", func(t *testing.T) {
		f := newCurationFixture(t)
		f.enable(t)
		mustExec(t, f.application, `UPDATE releases SET edition='旧扫描版本' WHERE id=$1`, f.a)
		f.apply(t, f.a, "musicbrainz", "", map[string]any{"edition": "旧外部版本"})
		requireShownEdition(t, f.application, f.a, "旧扫描版本")
		mustExec(t, f.application, `UPDATE releases SET edition=NULL WHERE id=$1`, f.a)
		refreshFixtureLayers(t, f.application, f.a)
		requireShownEdition(t, f.application, f.a, "")
	})
	t.Run("范围模型依据变化", func(t *testing.T) {
		f := newCurationFixture(t)
		f.enable(t)
		release := seedLayerEdition(t, f, "旧扫描版本")
		writeScopedEdition(t, f, release)
		f.apply(t, release, "musicbrainz", "", map[string]any{"edition": "外部版本"})
		requireShownEdition(t, f.application, release, scopedEdition)
		mustExec(t, f.application, `UPDATE releases SET edition='新扫描版本' WHERE id=$1`, release)
		refreshFixtureLayers(t, f.application, release)
		requireShownEdition(t, f.application, release, "新扫描版本")
	})
}

func TestPostgreSQLFieldLayersInvalidationRevertGuards(t *testing.T) {
	for _, tc := range []struct {
		name, laterSource string
		changeScan        bool
		conflict          bool
	}{
		{name: "同位置后来写入", laterSource: "musicbrainz", conflict: true},
		{name: "扫描再次变化", changeScan: true, conflict: true},
		{name: "其他来源不占位置", laterSource: "fixture"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCurationFixture(t)
			f.enable(t)
			mustExec(t, f.application, `UPDATE releases SET edition='旧扫描版本' WHERE id=$1`, f.a)
			old := f.apply(t, f.a, "musicbrainz", "", map[string]any{"edition": "旧外部版本"})
			mustExec(t, f.application, `UPDATE releases SET edition='新扫描版本' WHERE id=$1`, f.a)
			refreshFixtureLayers(t, f.application, f.a)
			_, err := f.writer.LoadCurationEvidence(t.Context(), []string{f.a})
			requireCurationOK(t, err)
			b3RequireCount(t, f.application, 0, `SELECT count(*) FROM release_external_values WHERE release_id=$1`, f.a)
			invalidation := programString(t, f.application, `SELECT id FROM operations
				WHERE target_id=$1 AND origin->>'provider'='scan' AND before_state->'fields'->'edition'->'auto'->>'operation_id'=$2`, f.a, old)
			var later string
			if tc.laterSource != "" {
				later = f.apply(t, f.a, tc.laterSource, "", map[string]any{"edition": "后来外部版本"})
			}
			if tc.changeScan {
				mustExec(t, f.application, `UPDATE releases SET edition='再扫描版本' WHERE id=$1`, f.a)
			}

			if tc.conflict {
				requireAPIError(t, f.revert(t, &f.admin, invalidation, uuid.New()), 409, "revert_conflict")
				b3RequireCount(t, f.application, 0, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND operation_id=$2`, f.a, old)
			} else {
				f.undo(t, invalidation)
				requireExternalEdition(t, f, f.a, "musicbrainz", "旧外部版本", old)
				b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_external_values
					WHERE release_id=$1 AND operation_id=$2 AND scan_basis='"新扫描版本"'`, f.a, old)
			}
			if later != "" {
				requireExternalEdition(t, f, f.a, tc.laterSource, "后来外部版本", later)
			}
		})
	}
}
