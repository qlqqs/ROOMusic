package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
)

func TestSelectionActionsWithVersionYears(t *testing.T) {
	items := []curation.PendingItem{
		{ID: "release-1", Kind: "release_match", Candidates: json.RawMessage(`[]`)},
		{ID: "track-1", Kind: "recording_match", Candidates: json.RawMessage(`[]`)},
		{ID: "release-2", Kind: "release_match", Candidates: json.RawMessage(`[]`)},
	}
	const reply = `{"items":[
  {"item_id":"release-1","decision":"judge","groups":[{"name":{"release":"合成发行一","artist":"合成艺人","track":"合成曲目一"},"version":{"year":2018}}]},
  {"item_id":"track-1","decision":"judge","groups":[{"name":{"release":"合成发行二","artist":"合成艺人","track":"合成曲目二"},"version":{"year":2019}}]},
  {"item_id":"release-2","decision":"judge","groups":[{"name":{"release":"合成发行三","artist":"合成艺人","track":"合成曲目三"},"version":{"year":2020}}]}
]}`
	type expectedAction struct{ id, year, track string }
	first := expectedAction{"release-1", "2018", "合成曲目一"}
	second := expectedAction{"track-1", "2019", "合成曲目二"}
	third := expectedAction{"release-2", "2020", "合成曲目三"}
	all := []expectedAction{first, second, third}
	for _, tc := range []struct {
		name, reply string
		want        []expectedAction
	}{
		{"多行数字年份", reply, all},
		{"JSON 围栏", "```json\n" + reply + "\n```", all},
		{"数字和字符串混用", strings.Replace(reply, `"year":2018`, `"year":"2018"`, 1), all},
		{"跳过不合规项", strings.Replace(reply, `"year":2019`, `"year":20190`, 1), []expectedAction{first, third}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actions, err := selectionActions(tc.reply, items)
			if err != nil || len(actions) != len(tc.want) {
				t.Fatalf("期望 %d 个提交动作，实际 %+v，错误 %v", len(tc.want), actions, err)
			}
			for i, want := range tc.want {
				action := actions[i]
				if action.ID != want.id || action.Name != "submit_judge" {
					t.Fatalf("期望为 %s 生成 submit_judge，实际 %+v", want.id, action)
				}
				var answer curation.JudgeAnswer
				requireCurationOK(t, json.Unmarshal(action.Arguments, &answer))
				if len(answer.Groups) != 1 || answer.Groups[0].Version.Year != want.year || answer.Groups[0].Name.Track != want.track {
					t.Fatalf("%s 的线索为 %+v，期望年份 %q、曲名 %q", want.id, answer.Groups, want.year, want.track)
				}
			}
		})
	}
}

func Test整理由模型选择时严格限定已发送的候选(t *testing.T) {
	items := []curation.PendingItem{
		{ID: "甲项", Candidates: json.RawMessage(`[{"external_id":"30000000-0000-4000-8000-000000000001"},{"external_id":"invalid-id"}]`)},
		{ID: "乙项", Candidates: json.RawMessage(`[{"external_id":"30000000-0000-4000-8000-000000000002"}]`)},
	}
	valid := `{"items":[{"item_id":"甲项","decision":"judge","selected_id":"30000000-0000-4000-8000-000000000001"},{"item_id":"乙项","decision":"undetermined","reason":"定不了"}]}`
	actions, err := selectionActions(valid, items)
	requireCurationOK(t, err)
	if len(actions) != 2 || actions[0].ID != "甲项" || actions[0].Name != "submit_judge" ||
		actions[1].ID != "乙项" || actions[1].Name != "shelve_pending_item" {
		t.Fatalf("后台执行动作 %+v", actions)
	}

	fenced, err := selectionActions("```json\n"+valid+"\n```", items)
	requireCurationOK(t, err)
	if len(fenced) != 2 || fenced[0].ID != actions[0].ID || fenced[1].ID != actions[1].ID {
		t.Fatalf("代码块中的决定 %+v", fenced)
	}

	for _, tc := range []struct{ name, reply, wantID string }{
		{"已列出但编号格式无效", `{"items":[{"item_id":"甲项","decision":"judge","selected_id":"invalid-id"},{"item_id":"乙项","decision":"undetermined","reason":"定不了"}]}`, "乙项"},
		{"候选属于别项", `{"items":[{"item_id":"甲项","decision":"judge","selected_id":"30000000-0000-4000-8000-000000000002"},{"item_id":"乙项","decision":"undetermined","reason":"定不了"}]}`, "乙项"},
		{"缺少一个决定", `{"items":[{"item_id":"甲项","decision":"undetermined","reason":"定不了"}]}`, "甲项"},
		{"重复决定", `{"items":[{"item_id":"甲项","decision":"undetermined","reason":"定不了"},{"item_id":"乙项","decision":"undetermined","reason":"定不了"},{"item_id":"甲项","decision":"undetermined","reason":"定不了"}]}`, "乙项"},
		{"定不了附带编号", `{"items":[{"item_id":"甲项","decision":"undetermined","reason":"定不了","selected_id":"30000000-0000-4000-8000-000000000001"},{"item_id":"乙项","decision":"undetermined","reason":"定不了"}]}`, "乙项"},
		{"JSON 重复字段", `{"items":[{"item_id":"甲项","decision":"select","decision":"undetermined","reason":"定不了"},{"item_id":"乙项","decision":"undetermined","reason":"定不了"}]}`, "乙项"},
		{"JSON 外的文字", valid + "已完成", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actions, err := selectionActions(tc.reply, items)
			switch tc.wantID {
			case "":
				if err == nil || len(actions) != 0 {
					t.Fatalf("无效回复产生了动作 %+v，错误 %v", actions, err)
				}
			default:
				if err != nil || len(actions) != 1 || actions[0].ID != tc.wantID {
					t.Fatalf("期望仅执行 %s，实际动作 %+v，错误 %v", tc.wantID, actions, err)
				}
			}
		})
	}
}

func TestCurationModelRulesUndeterminedRequiresReason(t *testing.T) {
	item := curation.PendingItem{ID: "synthetic-item", Candidates: json.RawMessage(`[]`)}
	for _, tc := range []struct{ name, reply, reason string }{
		{"明确理由", `{"items":[{"item_id":"synthetic-item","decision":"undetermined","reason":"曲序证据不足"}]}`, "曲序证据不足"},
		{"缺理由", `{"items":[{"item_id":"synthetic-item","decision":"undetermined"}]}`, ""},
		{"空白理由", `{"items":[{"item_id":"synthetic-item","decision":"undetermined","reason":"  "}]}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actions, err := selectionActions(tc.reply, []curation.PendingItem{item})
			if tc.reason == "" {
				if err == nil || len(actions) != 0 {
					t.Fatalf("缺少明确理由不能产生结案动作，实际 %+v，错误 %v", actions, err)
				}
				return
			}
			requireCurationOK(t, err)
			if len(actions) != 1 || actions[0].ID != item.ID || actions[0].Name != "shelve_pending_item" {
				t.Fatalf("明确的定不了应产生一个结案动作：%+v", actions)
			}
			var payload map[string]string
			requireCurationOK(t, json.Unmarshal(actions[0].Arguments, &payload))
			if payload["reason"] != tc.reason {
				t.Fatalf("结案理由=%q，期望 %q", payload["reason"], tc.reason)
			}
		})
	}
}
