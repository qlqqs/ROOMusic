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
	answer := `{"items":[
		{"item_id":"i1","digest":"摘要一","status":` + string(fillTestStatus(items[0], "r1.album", "r1.album_artist", "f1.title", "r1.edition", "f1.role_credits.0")) + `,"fields":[
			{"target":"r1","field":"album","value":"夜潮","source":{"file_id":"f1","tag":"ALBUM","quote":"夜潮"}},
			{"target":"r1","field":"album_artist","value":"星","source":{"file_id":"f1","tag":"ALBUMARTIST","encoding":"GBK","quote":"星"}},
			{"target":"f1","field":"title","value":"一","source":{"file_id":"f1","segment":1,"quote":"一.flac"}},
			{"target":"r1","field":"edition","value":"初版","source":{"file_id":"f1","cue_segment":0,"quote":"初版.cue"}},
			{"target":"r1","field":"album","value":"海图","source":{"directory_id":"d1","segment":1,"quote":"海图"}},
			{"target":"f1","field":"composer","parts":["青","空"],"joins":[" & "],"source":{"file_id":"f1","tag":"COMPOSER","occurrence_index":0,"quote":"青 & 空"}}
		],"hints":[{"release_id":"r1","origin":"local","title":"夜潮","artist":""}]},
		{"item_id":"i2","digest":"摘要二","status":` + string(fillTestStatus(items[1], "f2.title")) + `,"fields":[{"target":"f2","field":"title","value":"二","source":{"file_id":"f2","tag":"TITLE","quote":"二"}}],"hints":[]}
	]}`
	if err := tool.ValidateInput(schema, json.RawMessage(answer)); err != nil {
		t.Fatalf("合法答案未通过 Schema：%v", err)
	}
	for _, tc := range []struct{ name, from, to string }{
		{"未知项号", `"item_id":"i1"`, `"item_id":"i9"`},
		{"其他项的摘要", `"digest":"摘要一"`, `"digest":"摘要二"`},
		{"未知目标", `"target":"r1"`, `"target":"r9"`},
		{"目录只作出处", `"target":"r1"`, `"target":"d1"`},
		{"旧目录归组名", `"field":"album"`, `"field":"group"`},
		{"未知字段", `"field":"album"`, `"field":"disc_number"`},
		{"其他项的文件", `"file_id":"f1"`, `"file_id":"f2"`},
		{"未知出处目录", `"directory_id":"d1"`, `"directory_id":"d9"`},
		{"未知线索发行", `"release_id":"r1"`, `"release_id":"r9"`},
		{"线索出处", `"origin":"local"`, `"origin":"memory"`},
		{"出处混用键", `"tag":"ALBUM"`, `"tag":"ALBUM","segment":0`},
		{"多余键", `"value":"夜潮"`, `"value":"夜潮","extra":true`},
		{"段号类型错误", `"segment":1`, `"segment":"1"`},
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
	bindFillAnswers(rows, []json.RawMessage{json.RawMessage(`{
		"item_id":"i1","digest":"摘要","hints":[],"status":` + string(fillTestStatus(rows[0].modelInput, "f1.role_credits.0")) + `,
		"fields":[{"target":"f1","field":"composer","parts":"青 & 空","joins":[" & "],
			"source":{"file_id":"f1","tag":"COMPOSER","occurrence_index":0,"quote":"青 & 空"}}]
	}`)})
	checks := rows[0].Checks
	if len(checks) != 1 || checks[0].Reason != "invalid_split" || checks[0].Accepted || checks[0].Unverified {
		t.Fatalf("无法解码姓名数组应保留 invalid_split，实际 %+v，项错误 %q", checks, rows[0].Error)
	}
}
