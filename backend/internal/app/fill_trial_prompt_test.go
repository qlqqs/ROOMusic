package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
)

func TestFillPromptExamplesPassVerifier(t *testing.T) {
	wantFields := [][]string{{"f1.title"}, {"r1.release_date"}, {"f1.artist", "f1.artist", "f1.alias"}, nil}
	if len(fillPromptExamples) != len(wantFields) {
		t.Fatalf("提示词例子有 %d 个，期望 %d 个", len(fillPromptExamples), len(wantFields))
	}
	for i, example := range fillPromptExamples {
		t.Run(fmt.Sprintf("例%d_%s", i+1, example.Title), func(t *testing.T) {
			row := decodeFillPromptExample(t, example)
			fields := make([]curation.FillField, 0, len(row.submitted))
			var gotFields []string
			for _, entry := range row.submitted {
				fields = append(fields, row.Input.restore(curation.FillField{
					Target: entry.Target, Field: entry.Field, Value: entry.Value, Source: entry.Source,
				}))
				gotFields = append(gotFields, entry.Target+"."+entry.Field)
			}
			if !slices.Equal(gotFields, wantFields[i]) {
				t.Errorf("解码字段 = %v，期望 %v，答复 %s", gotFields, wantFields[i], example.Answer)
			}
			for _, check := range curation.CheckFillFields(row.Input.FillItem, fields) {
				if !check.Accepted || !check.Different {
					t.Errorf("%s.%s=%q：accepted=%t different=%t reason=%q（现值 %q，引文 %q）",
						check.Target, check.Field, check.Value, check.Accepted, check.Different, check.Reason, check.Scan, check.Source.Quote)
				}
			}
			if i == 3 && len(row.slots)-row.MissingCells != 3 {
				t.Errorf("期望明确填写 3 个“无”，实际作答 %d 格", len(row.slots)-row.MissingCells)
			}
		})
	}
}

func decodeFillPromptExample(t *testing.T, example fillPromptExample) fillRow {
	t.Helper()
	var input fillModelInput
	if err := json.Unmarshal([]byte(example.Input), &input); err != nil {
		t.Fatalf("解码例子输入：%v", err)
	}
	// 例子按发给模型的结构书写，公共标签合并回各文件后交给核对器。
	var wire struct {
		Releases []struct {
			Common map[string][]string `json:"common_tags"`
		} `json:"releases"`
	}
	if err := json.Unmarshal([]byte(example.Input), &wire); err != nil {
		t.Fatalf("解码例子公共标签：%v", err)
	}
	for i, release := range wire.Releases {
		for j := range input.Releases[i].Files {
			file := &input.Releases[i].Files[j]
			if file.Tags == nil {
				file.Tags = map[string][]string{}
			}
			for key, values := range release.Common {
				file.Tags[key] = values
			}
		}
	}
	item := curation.FillItem{ID: input.ID, Digest: input.Digest, Releases: input.Releases}
	ids := make(map[string]string)
	for _, dir := range input.Directories {
		ids[dir.ID] = dir.Path
		item.Directories = append(item.Directories, dir.Path)
	}
	// 例子里的发行和文件短号可直接作为合成编号，目录出处还原为路径。
	for _, release := range item.Releases {
		ids[release.ID] = release.ID
		for i := range release.Files {
			file := &release.Files[i]
			ids[file.ID] = file.ID
			if file.Real == nil {
				// 例子的 tags 都是原始语义字段，按 fillFile 的口径用于真实标签保护。
				file.Real = file.Tags
			}
		}
	}
	row := fillRow{Input: fillReportInput{FillItem: item, ShortID: input.ID, IDs: ids}, modelInput: input}
	answer, ok := fillObject(json.RawMessage(example.Answer))
	// 例子只列相关格，用文字回包入口允许省略其他格。
	if !ok || !row.bindCells(answer, false) {
		t.Fatalf("无法解码例子答复 %s", example.Answer)
	}
	return row
}

func TestFillTrialPromptCorrectionInstructions(t *testing.T) {
	for _, rule := range []string{
		"该格现值（scan）有误或缺失，且本地文字能逐字给出正确的值",
		"现值已经正确、与 scan 相同",
		"scan、scan_tags、scan_artists 只供比较",
	} {
		if !strings.Contains(fillTrialPrompt, rule) {
			t.Errorf("系统提示词缺少 %q", rule)
		}
	}
	_, input, hasInput := strings.Cut(fillTrialPrompt, "【输入】")
	input, _, hasNext := strings.Cut(input, "【出处】")
	if !hasInput || !hasNext {
		t.Fatal("系统提示词缺少输入说明段")
	}
	for _, field := range []string{
		"item_id 是", "digest 是", "directories：", "directory_id 是",
		"release_id 是", "scan 是库里当前的发行信息", "scan_artists 是已存的专辑艺人人名", "has_cue、has_log 表示",
		"file_id 是", "path 是文件路径", "cue 是对应的 CUE 路径", "cue_tags 列出", "；tags 是", "readings 是",
		"scan 是库里当前的曲目信息", "scan_artists 是已存的曲目艺人人名", "scan_tags 是", "non_real_tag_keys 列出", "role_credits 是", "common_tags 是", "value_index",
	} {
		if !strings.Contains(input, field) {
			t.Errorf("输入说明缺少 %q", field)
		}
	}
	for _, example := range fillPromptExamples {
		if !strings.Contains(fillTrialPrompt, example.Title) {
			t.Errorf("系统提示词缺少例子 %q", example.Title)
		}
	}
}

func TestFillFollowupCorrectionInstructions(t *testing.T) {
	item := curation.FillItem{
		ID: "范围", Digest: "摘要",
		Releases: []curation.FillRelease{{ID: "发行", Files: []curation.FillFile{{ID: "文件",
			Tags: map[string][]string{"COMMENT": {"初版"}},
		}}}},
		Previous: map[curation.FillSlot][]curation.FillCheck{
			{Target: "发行", Field: "edition"}: {{
				FillField: curation.FillField{Target: "发行", Field: "edition", Value: "初版",
					Source: curation.FillCitation{File: "文件", Tag: "COMMENT", Quote: "初版"}},
				Accepted: true, Different: true,
			}},
		},
	}
	rows := []fillRow{newFillRow(item, 1)}
	input := rows[0].modelInput
	first := fillTestRow(input)
	first["r1"].(fillTestObject)["medium"] = "非法"
	bindFillRows(rows, map[string]json.RawMessage{input.ID: answerJSON(t, first)}, false)
	feedback := planFillFollowup(&rows[0]).feedback
	for _, rule := range []string{
		"仍有逐字出处、且与 scan 不同，答 keep",
		"与现值相同或缺乏依据填无",
	} {
		if !strings.Contains(feedback, rule) {
			t.Errorf("后续反馈缺少 %q，实际 %q", rule, feedback)
		}
	}
}
