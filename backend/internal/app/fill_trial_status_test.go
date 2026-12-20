package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

func TestFillCellsRequiredCells(t *testing.T) {
	item := fillModelInput{ID: "i1", Digest: "digest", Releases: []curation.FillRelease{{ID: "r1", Files: []curation.FillFile{
		{ID: "f1", RoleCredits: []metadata.ArtistTagEvidence{
			{Role: "composer", TagKey: "COMPOSER", OccurrenceIndex: 5},
			{Role: "composer", TagKey: "COMPOSER", OccurrenceIndex: 8},
		}}, {ID: "f2"},
	}}}}
	row := fillTestRow(item)
	album, first, second := row["r1"].(fillTestObject), row["f1"].(fillTestObject), row["f2"].(fillTestObject)
	roles := first["role_credits"].(fillTestObject)
	items := fillTestObject{"i1": row}
	schema := fillAnswerSchema([]fillModelInput{item})
	validate := func() error { return validateFillSchema(schema, answerJSON(t, fillTestObject{"items": items})) }
	if err := validate(); err != nil {
		t.Fatal(err)
	}
	for section, obj := range map[string]map[string]any{"items": items, "i1": row, "r1": album, "f1": first, "f2": second, "roles": roles} {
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
	roles["5"] = "无"
	if validate() == nil {
		t.Fatal("角色键接受了标签 occurrence_index")
	}
}

func TestFillCellsMixedFollowup(t *testing.T) {
	release := curation.FillRelease{ID: "release", Files: []curation.FillFile{{ID: "file", Tags: map[string][]string{"COMMENT": {"2024"}}}}}
	item := curation.FillItem{ID: "scope", Digest: "digest", Releases: []curation.FillRelease{release}, Previous: map[curation.FillSlot][]curation.FillCheck{}}
	for field, value := range map[string]string{"edition": "初版", "label": "厂牌"} {
		key := curation.FillSlot{Target: release.ID, Field: field}
		item.Previous[key] = []curation.FillCheck{{FillField: curation.FillField{Target: release.ID, Field: field, Value: value, Source: curation.FillCitation{File: "file", Tag: "COMMENT", Quote: value}}, Accepted: true}}
	}
	rows := []fillRow{newFillRow(item, 1)}
	m := rows[0].modelInput
	year := curation.FillField{Target: "r1", Field: "year", Value: "2024", Source: curation.FillCitation{File: "f1", Tag: "COMMENT", Quote: "2024"}}
	first := fillTestRow(m, year)
	first["r1"].(fillTestObject)["medium"] = "非法"
	bindFillRows(rows, map[string]json.RawMessage{m.ID: answerJSON(t, first)}, false)
	plan := planFillFollowup(&rows[0])
	if len(plan.conflicts) != 2 || len(plan.schema) != 2 || plan.schema["items"] == nil || plan.schema["decisions"] == nil {
		t.Fatalf("应合并两项冲突与介质修复：%+v", plan)
	}
	decisions := map[string]string{}
	want := map[string]string{"edition": "keep", "label": "scan", "year": "new", "medium": "none"}
	for _, c := range plan.conflicts {
		decisions[c.id] = want[c.slot.Field]
	}
	revised := fillTestObject{"digest": m.Digest, "r1": fillTestObject{"medium": "无"}}
	msg := map[string]any{"decisions": decisions, "items": fillTestObject{m.ID: revised}}
	schema := plan.toolSchema()
	if err := validateFillSchema(schema, answerJSON(t, msg)); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"items", "decisions"} {
		v := msg[k]
		delete(msg, k)
		if validateFillSchema(schema, answerJSON(t, msg)) == nil {
			t.Errorf("合并答复缺少 %s 仍通过 Schema", k)
		}
		msg[k] = v
	}
	raw, choices := decodeFillFollowup(string(answerJSON(t, msg)), plan.schema)
	repair := []fillRow{newFillRow(item, 1)}
	repair[0].selectedCells = plan.cells
	bindFillRows(repair, raw, false)
	applyFillRepairs(&rows[0], repair[0], plan.repairs)
	plan.resolve(&rows[0], choices)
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

func TestFillCellsSchemaLinearGrowth(t *testing.T) {
	sample := func(n int) fillModelInput {
		files := make([]curation.FillFile, n)
		for i := range files {
			files[i] = curation.FillFile{ID: fmt.Sprintf("f%d", i+1), RoleCredits: []metadata.ArtistTagEvidence{{Role: "composer", TagKey: "COMPOSER", RawValue: "甲 & 乙"}}}
		}
		return fillModelInput{ID: "i1", Digest: "digest", Releases: []curation.FillRelease{{ID: "r1", Files: files}}}
	}
	size := func(n int) int {
		return len(fillAnswerSchema([]fillModelInput{sample(n)}))
	}
	t.Logf("13 个文件各一条角色，Schema 为 %d 字节", size(13))
	a, b, c := size(16), size(32), size(64)
	if b <= a || c-b != 2*(b-a) {
		t.Fatalf("文件数 16/32/64，Schema 字节数 %d/%d/%d", a, b, c)
	}
	for _, shape := range []struct{ items, files int }{{1, 97}, {8, 12}, {8, 35}, {8, 650}} {
		batch := make([]fillModelInput, shape.items)
		for i := range batch {
			batch[i] = sample(shape.files)
			batch[i].ID = fmt.Sprintf("i%d", i+1)
			batch[i].Digest = fmt.Sprintf("%064x", i+1)
		}
		counts := fillBatchSchema(batch).size()
		schema := fillAnswerSchema(batch)
		t.Logf("%d 项各 %d 文件：%d 属性，%d 计限字符，序列化 %d 字符", shape.items, shape.files, counts.properties, counts.characters, utf8.RuneCount(schema))
		if tooLarge := schema == nil; tooLarge != (shape.files == 650) {
			t.Fatalf("大小检查结果 %t，实际统计 %+v", tooLarge, counts)
		}
		if shape.items == 8 && shape.files == 12 {
			if n := utf8.RuneCount(schema); n < 7000 || n > 10000 {
				t.Fatalf("8 项各 12 轨的严格 Schema 为 %d 字符，期望 7000–10000", n)
			}
			rows := fillTestObject{}
			for _, item := range batch {
				rows[item.ID] = fillTestRow(item, curation.FillField{Target: "r1", Field: "album", Value: "夜潮",
					Source: curation.FillCitation{File: "f12", Tag: "ALBUM", Quote: "夜潮"}})
			}
			if err := validateFillSchema(schema, answerJSON(t, fillTestObject{"items": rows})); err != nil {
				t.Fatalf("8 项各 12 轨的合法答复未通过严格 Schema：%v", err)
			}
		}
	}
}

func TestFillCellsBlindAndReconcile(t *testing.T) {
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
			var fields []curation.FillField
			if tc.status == "new" {
				fields = []curation.FillField{{Target: "r1", Field: "edition", Value: "新版", Source: curation.FillCitation{File: "f1", Tag: "COMMENT", Quote: "新版"}}}
			}
			bindFillRows(rows, map[string]json.RawMessage{"i1": answerJSON(t, fillTestRow(rows[0].modelInput, fields...))}, false)
			if tc.name == "额度为零" {
				req := stewardapi.FillTrialRequest{Tool: &provider.ToolDefinition{}, DailyOutput: func(int64) int64 { return -1 }}
				err := (backgroundLauncher{}).repairFillAnswers(t.Context(), "", "", req, stewardapi.FillTrialReply{}, rows, &model.CorrectionReply{Input: 13, Output: 7})
				if err != nil {
					t.Fatal(err)
				}
			} else {
				plan := planFillFollowup(&rows[0])
				if tc.status == "new" {
					if len(plan.schema) != 0 {
						t.Fatalf("新值触发追问：%v", plan.schema)
					}
				} else {
					if len(plan.schema) != 1 || plan.schema["decisions"] == nil || !strings.Contains(plan.feedback, tc.old) || !strings.Contains(plan.feedback, old.Source.Quote) {
						t.Fatalf("冲突计划 %+v", plan)
					}
					schema := plan.toolSchema()
					valid := tc.want.Defaulted == 0
					if err := validateFillSchema(schema, json.RawMessage(tc.answer)); (err == nil) != valid {
						t.Fatalf("决定 Schema 验证 %s：%v", tc.answer, err)
					}
				}
				_, choices := decodeFillFollowup(tc.answer, plan.schema)
				plan.resolve(&rows[0], choices)
			}
			if row := rows[0]; row.Error != "" || row.slots[key] != tc.disposition || row.reconcile != tc.want {
				t.Fatalf("格处置 %q，计数 %+v，范围错误 %q", row.slots[key], row.reconcile, row.Error)
			}
		})
	}
}

func TestFillUnresolvedRepair(t *testing.T) {
	item := curation.FillItem{ID: "scope", Digest: "digest", Releases: []curation.FillRelease{{ID: "release", Files: []curation.FillFile{{ID: "file"}}}}}
	bind := func() []fillRow {
		rows := []fillRow{newFillRow(item, 1)}
		row := fillTestRow(rows[0].modelInput)
		row["r1"].(fillTestObject)["edition"] = fillTestObject{"value": "新版", "source": fillTestObject{}}
		bindFillRows(rows, map[string]json.RawMessage{"i1": answerJSON(t, row)}, false)
		return rows
	}
	rows := bind()
	plan := planFillFollowup(&rows[0])
	applyFillRepairs(&rows[0], bind()[0], plan.repairs)
	plan.resolve(&rows[0], nil)
	if len(rows[0].Checks) != 1 || rows[0].Checks[0].Reason != "invalid_source" || !rows[0].Checks[0].Repaired {
		t.Fatal(rows[0].Checks)
	}
	for _, c := range []curation.FillCheck{{Accepted: true}, {Accepted: true, Carried: true}, {Unverified: true, Carried: true}} {
		c.Field = "edition"
		rows[0].Checks = append(rows[0].Checks, c)
	}
	if r := summarizeFill(FillReport{Albums: rows}).Fields["edition"]; r.Total != 2 || r.Passed != 1 || r.Rate == nil || *r.Rate != 0.5 {
		t.Fatal(r)
	}
}
