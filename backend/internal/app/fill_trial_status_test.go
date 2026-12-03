package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func answerJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func answerRow(item fillModelInput, status any, fields ...curation.FillField) map[string]any {
	if fields == nil {
		fields = []curation.FillField{}
	}
	return map[string]any{"item_id": item.ID, "digest": item.Digest, "status": status, "fields": fields, "hints": []any{}}
}

func TestFillStatusRequiredCells(t *testing.T) {
	item := fillModelInput{ID: "i1", Digest: "digest", Releases: []curation.FillRelease{{ID: "r1", Files: []curation.FillFile{
		{ID: "f1", RoleCredits: []metadata.ArtistTagEvidence{
			{Role: "composer", TagKey: "COMPOSER", OccurrenceIndex: 5},
			{Role: "composer", TagKey: "COMPOSER", OccurrenceIndex: 8},
		}}, {ID: "f2"},
	}}}}
	album, first, second := map[string]any{}, map[string]any{}, map[string]any{}
	for _, field := range strings.Fields("album album_artist year album_type region medium edition catalog_number barcode label genre release_date") {
		album[field] = "none"
	}
	for _, field := range strings.Fields("title artist isrc") {
		first[field], second[field] = "none", "none"
	}
	roles := map[string]any{"0": "none", "1": "new"}
	first["role_credits"] = roles
	card := map[string]any{"r1": album, "f1": first, "f2": second}
	schema := fillAnswerSchema([]fillModelInput{item})
	validate := func() error {
		return tool.ValidateInput(schema, answerJSON(t, map[string]any{"items": []any{answerRow(item, card)}}))
	}
	if err := validate(); err != nil {
		t.Fatal(err)
	}
	withoutStatus := answerRow(item, card)
	delete(withoutStatus, "status")
	if tool.ValidateInput(schema, answerJSON(t, map[string]any{"items": []any{withoutStatus}})) == nil {
		t.Fatal("Schema 接受了没有 status 的答复")
	}
	for section, obj := range map[string]map[string]any{"status": card, "r1": album, "f1": first, "f2": second, "roles": roles} {
		for key, value := range obj {
			delete(obj, key)
			if validate() == nil {
				t.Errorf("Schema 接受缺键 %s.%s", section, key)
			}
			obj[key] = value
		}
	}
	second["role_credits"] = map[string]any{}
	if validate() == nil {
		t.Error("无角色文件接受了 role_credits")
	}
	delete(second, "role_credits")
	roles["5"] = "none"
	if validate() == nil {
		t.Fatal("角色键接受了标签 occurrence_index")
	}
}

func TestFillStatusMixedFollowup(t *testing.T) {
	release := curation.FillRelease{ID: "release", Files: []curation.FillFile{{ID: "file", Tags: map[string][]string{"COMMENT": {"2024"}}}}}
	item := curation.FillItem{ID: "scope", Digest: "digest", Releases: []curation.FillRelease{release}, Previous: map[curation.FillSlot][]curation.FillCheck{}}
	for field, value := range map[string]string{"edition": "初版", "label": "厂牌"} {
		key := curation.FillSlot{Target: release.ID, Field: field}
		item.Previous[key] = []curation.FillCheck{{FillField: curation.FillField{Target: release.ID, Field: field, Value: value, Source: curation.FillCitation{File: "file", Tag: "COMMENT", Quote: value}}, Accepted: true}}
	}
	rows := []fillRow{newFillRow(item, 1)}
	m := rows[0].modelInput
	card := fillTestStatus(m, "r1.year", "r1.medium")
	year := curation.FillField{Target: "r1", Field: "year", Value: "2024", Source: curation.FillCitation{File: "f1", Tag: "COMMENT", Quote: "2024"}}
	bindFillAnswers(rows, []json.RawMessage{answerJSON(t, answerRow(m, card, year))})
	plan := planFillFollowup(rows)
	if len(plan.conflicts) != 2 || len(plan.schema) != 2 || plan.schema["items"] == nil || plan.schema["decisions"] == nil {
		t.Fatalf("应合并两项冲突与介质修复：%+v", plan)
	}
	decisions := map[string]string{}
	want := map[string]string{"edition": "keep", "label": "scan", "year": "new", "medium": "none"}
	for _, c := range plan.conflicts {
		decisions[c.id] = want[c.slot.Field]
	}
	revised := answerRow(m, fillTestStatus(m))
	msg := map[string]any{"decisions": decisions, "items": []any{revised}}
	schema := answerJSON(t, fillObjectSchema(plan.schema))
	if err := tool.ValidateInput(schema, answerJSON(t, msg)); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"items", "decisions"} {
		v := msg[k]
		delete(msg, k)
		if tool.ValidateInput(schema, answerJSON(t, msg)) == nil {
			t.Errorf("合并答复缺少 %s 仍通过 Schema", k)
		}
		msg[k] = v
	}
	raw, choices := decodeFillFollowup(string(answerJSON(t, msg)), plan.schema)
	repair := []fillRow{newFillRow(item, 1)}
	bindFillAnswers(repair, raw)
	applyFillRepairs(&rows[0], repair[0], plan.repairs[0])
	plan.resolve(rows, choices)
	row := rows[0]
	for field, disposition := range want {
		if got := row.slots[curation.FillSlot{Target: release.ID, Field: field}]; got != disposition {
			t.Errorf("%s 处置 %q，期望 %q", field, got, disposition)
		}
	}
	if row.reconcile != (model.CorrectionReconcile{Kept: 1, Reverted: 1}) || len(row.Checks) != 1 || row.Checks[0].Field != "year" || row.Checks[0].Value != "2024" || !row.Checks[0].Accepted {
		t.Fatalf("合并处置或本轮新值有误：%+v，%+v", row.reconcile, row.Checks)
	}
}

func TestFillStatusSchemaLinearGrowth(t *testing.T) {
	size := func(n int) int {
		files := make([]curation.FillFile, n)
		for i := range files {
			files[i].ID = fmt.Sprintf("f%04d", i)
		}
		return len(fillAnswerSchema([]fillModelInput{{ID: "i1", Digest: "digest", Releases: []curation.FillRelease{{ID: "r1", Files: files}}}}))
	}
	a, b, c := size(16), size(32), size(64)
	if b <= a || c-b != 2*(b-a) {
		t.Fatalf("文件数 16/32/64，Schema 字节数 %d/%d/%d", a, b, c)
	}
}

func TestFillStatusBlindAndReconcile(t *testing.T) {
	for _, tc := range []struct {
		name, status, old, answer, disposition string
		want                                   model.CorrectionReconcile
	}{
		{"同值", "new", "新版", "", "new", model.CorrectionReconcile{Same: 1}},
		{"改值", "new", "旧版", "", "new", model.CorrectionReconcile{Changed: 1}},
		{"保留", "none", "旧版", `{"decisions":{"c1":"keep"}}`, "keep", model.CorrectionReconcile{Kept: 1}},
		{"撤回", "none", "旧版", `{"decisions":{"c1":"scan"}}`, "scan", model.CorrectionReconcile{Reverted: 1}},
		{"缺键", "none", "旧版", `{"decisions":{}}`, "keep", model.CorrectionReconcile{Defaulted: 1}},
		{"非法", "none", "旧版", `{"decisions":{"c1":"new"}}`, "keep", model.CorrectionReconcile{Defaulted: 1}},
		{"额度为零", "none", "旧版", "", "keep", model.CorrectionReconcile{Defaulted: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := curation.FillSlot{Target: "release", Field: "edition"}
			old := curation.FillField{Target: key.Target, Field: key.Field, Value: tc.old, Source: curation.FillCitation{File: "file", Tag: "COMMENT", Quote: "上一轮独有的出处"}}
			item := curation.FillItem{ID: "scope", Digest: "digest", Previous: map[curation.FillSlot][]curation.FillCheck{key: {{FillField: old, Accepted: true}}},
				Releases: []curation.FillRelease{{ID: key.Target, Files: []curation.FillFile{{ID: "file", Tags: map[string][]string{"COMMENT": {"新版"}}}}}}}
			rows := []fillRow{newFillRow(item, 1)}
			input := string(answerJSON(t, rows[0].modelInput))
			if strings.Contains(input, "上一轮独有的出处") || strings.Contains(input, "旧版") || strings.Contains(strings.ToLower(input), "previous") {
				t.Fatalf("首轮输入泄露旧值：%s", input)
			}
			card := fillTestStatus(rows[0].modelInput)
			var fields []curation.FillField
			if tc.status == "new" {
				card = fillTestStatus(rows[0].modelInput, "r1.edition")
				fields = []curation.FillField{{Target: "r1", Field: "edition", Value: "新版", Source: curation.FillCitation{File: "f1", Tag: "COMMENT", Quote: "新版"}}}
			}
			bindFillAnswers(rows, []json.RawMessage{answerJSON(t, answerRow(rows[0].modelInput, card, fields...))})
			if tc.name == "额度为零" {
				req := stewardapi.FillTrialRequest{Tool: &provider.ToolDefinition{}, RemainingDay: 20}
				err := (backgroundLauncher{}).repairFillAnswers(t.Context(), "", "", req, stewardapi.FillTrialReply{}, rows, &model.CorrectionReply{Input: 13, Output: 7})
				if err != nil {
					t.Fatal(err)
				}
			} else {
				plan := planFillFollowup(rows)
				if tc.status == "new" {
					if len(plan.schema) != 0 {
						t.Fatalf("新值触发追问：%v", plan.schema)
					}
				} else {
					if len(plan.schema) != 1 || plan.schema["decisions"] == nil || !strings.Contains(plan.feedback, tc.old) || !strings.Contains(plan.feedback, old.Source.Quote) {
						t.Fatalf("冲突计划 %+v", plan)
					}
					schema := answerJSON(t, fillObjectSchema(plan.schema))
					valid := tc.want.Defaulted == 0
					if err := tool.ValidateInput(schema, json.RawMessage(tc.answer)); (err == nil) != valid {
						t.Fatalf("决定 Schema 验证 %s：%v", tc.answer, err)
					}
				}
				_, choices := decodeFillFollowup(tc.answer, plan.schema)
				plan.resolve(rows, choices)
			}
			if row := rows[0]; row.Error != "" || row.slots[key] != tc.disposition || row.reconcile != tc.want {
				t.Fatalf("格处置 %q，计数 %+v，范围错误 %q", row.slots[key], row.reconcile, row.Error)
			}
		})
	}
}

func TestFillStatusUnresolvedRepair(t *testing.T) {
	item := curation.FillItem{ID: "scope", Digest: "digest", Releases: []curation.FillRelease{{ID: "release", Files: []curation.FillFile{{ID: "file"}}}}}
	bind := func() []fillRow {
		rows := []fillRow{newFillRow(item, 1)}
		m := rows[0].modelInput
		var status map[string]map[string]any
		if err := json.Unmarshal(fillTestStatus(m, "r1.label"), &status); err != nil {
			t.Fatal(err)
		}
		delete(status["r1"], "album")
		field := curation.FillField{Target: "r1", Field: "edition", Value: "非法行", Source: curation.FillCitation{File: "f1", Tag: "COMMENT", Quote: "非法行"}}
		bindFillAnswers(rows, []json.RawMessage{answerJSON(t, answerRow(m, status, field))})
		return rows
	}
	rows := bind()
	plan := planFillFollowup(rows)
	applyFillRepairs(&rows[0], bind()[0], plan.repairs[0])
	plan.resolve(rows, nil)
	want := map[string]string{"album": "missing_status", "label": "missing_value", "edition": "status_conflict"}
	if len(rows[0].Checks) != len(want) {
		t.Fatalf("修复后字段行 %+v", rows[0].Checks)
	}
	for _, c := range rows[0].Checks {
		if want[c.Field] != c.Reason || rows[0].slots[item.Slot(c.FillField)] != "none" || !c.Repaired || c.Value != "" || c.Unverified || c.Accepted {
			t.Fatalf("修复后不一致的格 %+v", c)
		}
		delete(want, c.Field)
	}
	if len(want) != 0 {
		t.Fatalf("缺少原因：%v", want)
	}
	// 同一字段混入通过、拒绝和沿用项，使分子分母都可验证。
	for _, c := range []curation.FillCheck{{Accepted: true}, {Reason: "invalid_source"}, {Carried: true, Accepted: true}, {Carried: true, Unverified: true}, {Carried: true, Unverified: true}} {
		c.Field = "edition"
		rows[0].Checks = append(rows[0].Checks, c)
	}
	s := summarizeFill(FillReport{Albums: rows})
	if r := s.Fields["edition"]; r.Total != 2 || r.Passed != 1 || r.Rate == nil || *r.Rate != 0.5 || s.Fields["album"].Total != 0 || s.Fields["label"].Total != 0 {
		t.Fatalf("统计含答题卡或沿用项：%+v", s.Fields)
	}
}
