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
	field := func(field, value, tag string) curation.FillField {
		return curation.FillField{Target: "r1", Field: field, Value: value, Source: curation.FillCitation{File: "f1", Tag: tag, Quote: value}}
	}
	blue, white, edition := field("album_artist", "青", "ALBUMARTIST"), field("album_artist", "白", "ALBUMARTIST"), field("edition", "首版", "COMMENT")
	bind := func(rows []fillRow, fields ...curation.FillField) {
		bindFillRows(rows, map[string]json.RawMessage{"i1": answerJSON(t, fillTestRow(rows[0].modelInput, fields...))}, false)
		if rows[0].Error != "" {
			t.Fatal(rows[0].Error)
		}
	}
	bind(rows, white, blue, edition)
	plans, feedback := fillRepairs(rows)
	if len(plans[0]) != 1 || len(plans[0][0].indices) != 2 ||
		!strings.Contains(feedback, white.Value) || !strings.Contains(feedback, blue.Value) || strings.Contains(feedback, edition.Value) {
		t.Fatalf("修复范围应为整组署名：%+v，反馈 %q", plans, feedback)
	}

	revised := []fillRow{newFillRow(item, 1)}
	bind(revised, blue, white)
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
