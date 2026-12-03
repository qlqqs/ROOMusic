package app

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
)

func blankSource(kind, id, tag, encoding string, segment int, quote string) fillTestObject {
	return fillTestObject{"kind": kind, "id": id, "tag": tag, "encoding": encoding, "segment": segment, "quote": quote}
}

func TestFillBlankExpandsCells(t *testing.T) {
	item := blankBatch(1, 1)[0]
	file := &item.Releases[0].Files[0]
	file.Tags = map[string][]string{"ARTIST": {"青 (Qing)"}, "GENRE": {"Jazz", "Soul"}}
	rows := []fillRow{newFillRow(item, 1)}
	answer := fillTestRow(rows[0].modelInput)
	track := answer["f1"].(fillTestObject)
	source := blankSource("tag", "f1", "ARTIST", "", 0, "青 (Qing)")
	track["artist"] = []any{
		fillTestObject{"kind": "name", "value": "青", "source": source},
		fillTestObject{"kind": "alias", "value": "Qing", "source": source},
	}
	track["role_credits"].(fillTestObject)["0"] = fillTestObject{"parts": []string{"甲", "乙"}, "joins": []string{" & "}}
	album := answer["r1"].(fillTestObject)
	album["genre"] = []any{
		fillTestObject{"value": "Jazz", "source": blankSource("tag", "f1", "GENRE", "", 0, "Jazz")},
		fillTestObject{"value": "Soul", "source": blankSource("tag", "f1", "GENRE", "", 0, "Soul")},
	}
	bindFillRows(rows, map[string]json.RawMessage{"i1": answerJSON(t, answer)}, true)
	row := rows[0]
	if row.Error != "" || len(row.Checks) != 5 {
		t.Fatalf("展开项错误 %q，检查项 %+v", row.Error, row.Checks)
	}
	groups := map[curation.FillSlot][]string{}
	for _, check := range row.Checks {
		key := curation.FillSlot{Target: check.Target, Field: check.Field}
		groups[key] = append(groups[key], check.Value)
		if !check.Accepted {
			t.Errorf("填值未通过核对：%+v", check)
		}
		if check.Field == "composer" {
			src := check.Source
			if src.File != file.ID || src.Tag != "COMPOSER" || src.Occurrence == nil || *src.Occurrence != 4 ||
				src.Quote != "甲 & 乙" || !slices.Equal(check.Parts, []string{"甲", "乙"}) || !slices.Equal(check.Joins, []string{" & "}) {
				t.Errorf("角色未按输入还原：%+v", check)
			}
		}
	}
	want := map[curation.FillSlot][]string{
		{Target: file.ID, Field: "artist"}: {"青"}, {Target: file.ID, Field: "alias"}: {"Qing"},
		{Target: file.ID, Field: "composer"}: {"甲 / 乙"}, {Target: item.Releases[0].ID, Field: "genre"}: {"Jazz", "Soul"},
	}
	if !reflect.DeepEqual(groups, want) {
		t.Errorf("实际展开 %+v，期望 %+v", groups, want)
	}
	curation.WalkFillSlots(item.Releases, func(slot curation.FillSlot, _ int) {
		want := "none"
		if slot.Field == "artist" || slot.Field == "genre" || slot.Field == "composer" {
			want = "new"
		}
		if row.slots[slot] != want {
			t.Errorf("%+v 处置 %q，期望 %q", slot, row.slots[slot], want)
		}
	})
}

func TestFillBlankSourceKinds(t *testing.T) {
	item := blankBatch(1, 1)[0]
	f := &item.Releases[0].Files[0]
	dir := "合成目录/初版"
	item.Directories = []string{dir}
	f.Path, f.Cue = dir+"/曲.flac", "合成目录/初版.cue"
	f.Readings = map[string]map[string]string{"GBK": {"album": "初版"}}
	segment := 1
	for _, tc := range []struct {
		name, field string
		source      fillTestObject
		citation    curation.FillCitation
	}{
		{"tag", "edition", blankSource("tag", "f1", "COMMENT", "", 0, "初版"), curation.FillCitation{File: f.ID, Tag: "COMMENT", Quote: "初版"}},
		{"encoded_tag", "album", blankSource("encoded_tag", "f1", "album", "GBK", 0, "初版"), curation.FillCitation{File: f.ID, Tag: "album", Encoding: "GBK", Quote: "初版"}},
		{"path", "edition", blankSource("path", "f1", "", "", 1, "初版"), curation.FillCitation{File: f.ID, Segment: &segment, Quote: "初版"}},
		{"cue_path", "edition", blankSource("cue_path", "f1", "", "", 1, "初版.cue"), curation.FillCitation{File: f.ID, CueSegment: &segment, Quote: "初版.cue"}},
		{"directory_path", "edition", blankSource("directory_path", "d1", "", "", 1, "初版"), curation.FillCitation{Directory: dir, Segment: &segment, Quote: "初版"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := bindBlankReleaseField(t, item, tc.field, tc.source)
			c := row.Checks[0]
			if !c.Accepted || c.Target != item.Releases[0].ID || c.Field != tc.field || c.Value != "初版" ||
				!reflect.DeepEqual(c.Source, tc.citation) || row.slots[item.Slot(c.FillField)] != "new" {
				t.Fatalf("核对项 %+v（期望出处 %+v），格处置 %+v", c, tc.citation, row.slots)
			}
		})
	}
}

func bindBlankReleaseField(t *testing.T, item curation.FillItem, field string, src fillTestObject) fillRow {
	t.Helper()
	rows := []fillRow{newFillRow(item, 1)}
	answer := fillTestRow(rows[0].modelInput)
	answer["r1"].(fillTestObject)[field] = fillTestObject{"value": "初版", "source": src}
	bindFillRows(rows, map[string]json.RawMessage{"i1": answerJSON(t, answer)}, true)
	if rows[0].Error != "" || len(rows[0].Checks) != 1 {
		t.Fatalf("项错误 %q，检查项 %+v", rows[0].Error, rows[0].Checks)
	}
	return rows[0]
}

func TestFillBlankInvalidSourcesPlanRepair(t *testing.T) {
	for _, tc := range []struct {
		name, kind, id, tag, encoding string
		segment                       int
		reason                        string
	}{
		{"标签附路径段", "tag", "f1", "COMMENT", "", 1, "invalid_source"},
		{"编码标签缺编码", "encoded_tag", "f1", "COMMENT", "", 0, "invalid_source"},
		{"路径附标签", "path", "f1", "COMMENT", "", 0, "invalid_source"},
		{"CUE 附编码", "cue_path", "f1", "", "gbk", 0, "invalid_source"},
		{"目录附标签", "directory_path", "d1", "COMMENT", "", 0, "invalid_source"},
		{"目录引用文件", "directory_path", "f1", "", "", 0, "unknown_source_directory"},
		{"文件引用目录", "tag", "d1", "COMMENT", "", 0, "unknown_source_file"},
		{"未知文件", "path", "f9", "", "", 0, "unknown_source_file"},
		{"未知目录", "directory_path", "d9", "", "", 0, "unknown_source_directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := blankSource(tc.kind, tc.id, tc.tag, tc.encoding, tc.segment, "初版")
			row := bindBlankReleaseField(t, blankBatch(1, 1)[0], "edition", src)
			if c := row.Checks[0]; c.Accepted || c.Reason != tc.reason {
				t.Fatalf("期望 %q，实际 %+v", tc.reason, c)
			}
			plan := planFillFollowup([]fillRow{row})
			if len(plan.repairs[0]) != 1 || !slices.Equal(plan.repairs[0][0].indices, []int{0}) ||
				plan.schema["items"] == nil || !strings.Contains(plan.feedback, tc.reason) || !strings.Contains(plan.feedback, "r1.edition") {
				t.Fatalf("非法出处未进入该格修复，反馈 %q", plan.feedback)
			}
		})
	}
}
