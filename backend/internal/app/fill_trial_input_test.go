package app

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
)

func TestFillTrialModelInputCommonTagsAndCitations(t *testing.T) {
	item := blankBatch(1, 2)[0]
	release := item.Releases[0]
	const commonTitle = "海图"
	for i := range release.Files {
		file := &release.Files[i]
		file.Tags = map[string][]string{
			"TITLE": {commonTitle}, "COMPOSER": {"独奏者", "甲 & 乙"},
			"COMMENT": {fmt.Sprintf("备注%d", i+1)}, "mb_recording": {"合成录音编号"},
		}
		file.Real = map[string][]string{"TITLE": {commonTitle}}
		file.ScanTags.Comments = []metadata.ScanComment{{Key: "COMMENT", Value: file.Tags["COMMENT"][0]}}
	}
	row := newFillRow(item, 1)
	raw := answerJSON(t, []fillModelInput{row.modelInput})
	if regexp.MustCompile(`(?i)"(real_tag_fields|mb_[^"]*)"\s*:`).Match(raw) {
		t.Errorf("模型输入包含应省略的键：%s", raw)
	}
	var wire []struct {
		Releases []struct {
			CommonTags map[string][]string `json:"common_tags"`
			Files      []struct {
				Tags     map[string][]string `json:"tags"`
				NonReal  []string            `json:"non_real_tag_keys"`
				Roles    []map[string]any    `json:"role_credits"`
				ScanTags metadata.ScanTags   `json:"scan_tags"`
			}
		}
	}
	requireCurationOK(t, json.Unmarshal(raw, &wire))
	if len(wire) != 1 || len(wire[0].Releases) != 1 {
		t.Fatalf("模型输入应含一个范围和一个发行：%s", raw)
	}
	compact := wire[0].Releases[0]
	wantCommon := map[string][]string{"TITLE": {commonTitle}, "COMPOSER": {"独奏者", "甲 & 乙"}}
	if !reflect.DeepEqual(compact.CommonTags, wantCommon) || len(compact.Files) != 2 {
		t.Fatalf("公共标签或文件数不符：%+v", compact)
	}
	for i, file := range compact.Files {
		wantTags := map[string][]string{"COMMENT": {fmt.Sprintf("备注%d", i+1)}}
		wantRoles := []map[string]any{{"role": "composer", "tag_key": "COMPOSER", "value_index": float64(1)}}
		if !reflect.DeepEqual(file.Tags, wantTags) || !reflect.DeepEqual(file.NonReal, []string{"COMMENT"}) ||
			!reflect.DeepEqual(file.Roles, wantRoles) || len(file.ScanTags.Comments) != 0 {
			t.Errorf("f%d 的差异标签、鉴真键或角色引用不符：%+v", i+1, file)
		}
	}

	for _, tc := range []struct{ name, albumSource, trackSource, trackReason string }{
		{"发行引用首轨", "f1", "f2", ""},
		{"发行引用末轨", "f2", "f2", ""},
		{"曲目引用另一轨", "f2", "f1", "invalid_target_or_field"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			field := func(target, name, file string) curation.FillField {
				return curation.FillField{Target: target, Field: name, Value: commonTitle,
					Source: curation.FillCitation{File: file, Tag: "TITLE", Quote: commonTitle}}
			}
			answer := fillTestRow(row.modelInput, field("r1", "album", tc.albumSource), field("f2", "title", tc.trackSource))
			rows := []fillRow{newFillRow(item, 1)}
			bindFillRows(rows, map[string]json.RawMessage{"i1": answerJSON(t, answer)}, true)
			if got := rows[0]; got.Error != "" || len(got.Checks) != 2 {
				t.Fatalf("应核对两条公共标签引用：%+v", got)
			}
			for _, check := range rows[0].Checks {
				wantTarget, wantReason := release.ID, ""
				if check.Field == "title" {
					wantTarget, wantReason = release.Files[1].ID, tc.trackReason
				}
				if check.Target != wantTarget || check.Accepted != (wantReason == "") || check.Reason != wantReason {
					t.Errorf("%s 的公共标签核对不符：%+v", check.Field, check)
				}
			}
		})
	}
}
