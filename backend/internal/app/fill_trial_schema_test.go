package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestFillTrialAnswerSchema(t *testing.T) {
	items := []fillModelInput{
		{ID: "i1", Digest: "摘要一", Directories: []fillDirectory{{ID: "d1"}},
			Releases: []curation.FillRelease{{ID: "r1", Files: []curation.FillFile{{ID: "f1", RoleCredits: []metadata.ArtistTagEvidence{{Role: "composer", TagKey: "COMPOSER"}}}}}}},
		{ID: "i2", Digest: "摘要二", Releases: []curation.FillRelease{{ID: "r1", Files: []curation.FillFile{{ID: "f1"}, {ID: "f2"}}}}},
	}
	schema := fillAnswerSchema(items)
	row := fillTestRow(items[0], curation.FillField{Target: "r1", Field: "album", Value: "夜潮", Source: curation.FillCitation{File: "f1", Tag: "ALBUM", Quote: "夜潮"}})
	row["f1"].(fillTestObject)["role_credits"].(fillTestObject)["0"] = fillTestObject{"parts": []string{"青", "空"}, "joins": []string{" & "}}
	row["hints"] = []fillTestObject{{"release_id": "r1", "origin": "local", "title": "夜潮", "artist": ""}}
	answer := string(answerJSON(t, fillTestObject{"items": fillTestObject{"i1": row, "i2": fillTestRow(items[1])}}))
	if err := tool.ValidateInput(schema, json.RawMessage(answer)); err != nil {
		t.Fatalf("合法答案未通过 Schema：%v", err)
	}
	for _, tc := range []struct{ name, from, to string }{
		{"未知项号", `"i1":`, `"i9":`},
		{"其他项的摘要", `"digest":"摘要一"`, `"digest":"摘要二"`},
		{"未知目标", `"r1":`, `"r9":`},
		{"目录只作出处", `"r1":`, `"d1":`},
		{"旧目录归组名", `"album":`, `"group":`},
		{"未知字段", `"album":`, `"disc_number":`},
		{"线索出处", `"origin":"local"`, `"origin":"memory"`},
		{"出处多余键", `"tag":"ALBUM"`, `"tag":"ALBUM","file_id":"f1"`},
		{"多余键", `"value":"夜潮"`, `"value":"夜潮","extra":true`},
		{"段号类型错误", `"segment":0`, `"segment":"0"`},
		{"姓名数组类型错误", `"parts":["青","空"]`, `"parts":["青",1]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := json.RawMessage(strings.Replace(answer, tc.from, tc.to, 1))
			if err := tool.ValidateInput(schema, raw); err == nil {
				t.Fatalf("Schema 接受非法答案 %s", raw)
			}
		})
	}
}

func TestFillTrialInvalidRolePartsRemainDecodeError(t *testing.T) {
	item := curation.FillItem{ID: "范围", Digest: "摘要", Releases: []curation.FillRelease{{
		ID: "发行", Files: []curation.FillFile{{ID: "轨道", RoleCredits: []metadata.ArtistTagEvidence{{Role: "composer", TagKey: "COMPOSER"}}}},
	}}}
	rows := []fillRow{newFillRow(item, 1)}
	bindFillRows(rows, map[string]json.RawMessage{"i1": json.RawMessage(`{"digest":"摘要","f1":{"role_credits":{"0":{"parts":"青 & 空","joins":[" & "]}}}}`)}, false)
	checks := rows[0].Checks
	if len(checks) != 1 || checks[0].Reason != "invalid_split" || checks[0].Accepted || checks[0].Unverified {
		t.Fatalf("无法解码姓名数组应保留 invalid_split，实际 %+v，项错误 %q", checks, rows[0].Error)
	}
}
