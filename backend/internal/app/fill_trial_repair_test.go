package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
)

func TestFillTrialRepairReplacesArtistGroup(t *testing.T) {
	item := curation.FillItem{ID: "范围", Digest: "摘要", Releases: []curation.FillRelease{{
		ID: "发行", Files: []curation.FillFile{{
			ID: "文件", Tags: map[string][]string{"ALBUMARTIST": {"青", "白"}, "COMMENT": {"首版"}},
		}},
	}}}
	rows := []fillRow{newFillRow(item, 1)}
	bind := func(rows []fillRow, fields string) {
		t.Helper()
		cells := []string{"r1.album_artist"}
		if strings.Contains(fields, `"edition"`) {
			cells = append(cells, "r1.edition")
		}
		bindFillAnswers(rows, []json.RawMessage{json.RawMessage(`{"item_id":"i1","digest":"摘要","status":` + string(fillTestStatus(rows[0].modelInput, cells...)) + `,"fields":[` + fields + `],"hints":[]}`)})
		if rows[0].Error != "" {
			t.Fatalf("绑定修正答案失败：%q", rows[0].Error)
		}
	}
	const blue = `{"target":"r1","field":"album_artist","value":"青","source":{"file_id":"f1","tag":"ALBUMARTIST","quote":"青"}}`
	const white = `{"target":"r1","field":"album_artist","value":"白","source":{"file_id":"f1","tag":"ALBUMARTIST","quote":"白"}}`
	const edition = `{"target":"r1","field":"edition","value":"首版","source":{"file_id":"f1","tag":"COMMENT","quote":"首版"}}`
	bind(rows, strings.Join([]string{white, blue, edition}, ","))
	plans, feedback := fillRepairs(rows)
	if len(plans[0]) != 1 || len(plans[0][0].indices) != 2 ||
		!strings.Contains(feedback, white) || !strings.Contains(feedback, blue) || strings.Contains(feedback, edition) {
		t.Fatalf("修复范围应为整组署名：%+v，反馈 %q", plans, feedback)
	}

	revised := []fillRow{newFillRow(item, 1)}
	bind(revised, blue+","+white)
	checks := curation.CheckFillAnswers(item, mergeFillRepairs(rows[0], revised[0], plans[0]))
	if len(checks) != 3 || checks[0].Value != "青" || checks[1].Value != "白" || checks[2].Value != "首版" {
		t.Fatalf("应整组替换署名并保留已通过的版本说明，实际 %+v", checks)
	}
	for _, check := range checks {
		if !check.Accepted || check.Unverified {
			t.Errorf("修复后应通过核对：%+v", check)
		}
	}
}
