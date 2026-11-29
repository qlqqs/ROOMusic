package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

func (l backgroundLauncher) repairFillAnswers(ctx context.Context, actor, name string, req stewardapi.FillTrialRequest, first stewardapi.FillTrialReply, rows []fillRow, reply *model.CorrectionReply) error {
	if req.RemainingDay >= 0 {
		req.RemainingDay = max(0, req.RemainingDay-reply.Input-reply.Output)
	}
	if req.RemainingDay == 0 {
		return nil
	}
	plans, feedback := fillRepairs(rows)
	if feedback == "" {
		return nil
	}
	req.Messages = append(req.Messages, fillRepairMessages(first, feedback)...)
	second, err := l.api.FillTrialMessages(ctx, actor, name, req)
	addFillUsage(reply, second.Usage)
	if ctx.Err() != nil || !second.Sent {
		return ctx.Err()
	}
	revised := make([]fillRow, len(rows))
	for i := range rows {
		revised[i] = fillRow{Input: rows[i].Input, modelInput: rows[i].modelInput}
	}
	validReply := err == nil && bindCorrectionReply(revised, second, req.Tool.InputSchema) == ""
	for i, plan := range plans {
		if len(plan) == 0 {
			continue
		}
		if validReply && revised[i].Error == "" {
			rows[i].Checks = mergeFillRepairs(rows[i], revised[i], plan)
		}
		for j := range rows[i].Checks {
			rows[i].Checks[j].Repaired = true
		}
		rows[i].Checks = curation.CheckFillAnswers(rows[i].Input.FillItem, rows[i].Checks)
	}
	return nil
}

func fillTextMessage(role provider.Role, text string) provider.Message {
	return provider.Message{Role: role, Content: []provider.ContentBlock{{Type: provider.BlockText, Text: text}}}
}

func fillRepairMessages(first stewardapi.FillTrialReply, feedback string) []provider.Message {
	if first.Call == nil {
		return []provider.Message{fillTextMessage(provider.RoleAssistant, first.Answer), fillTextMessage(provider.RoleUser, feedback)}
	}
	return []provider.Message{
		{Role: provider.RoleAssistant, Content: []provider.ContentBlock{{Type: provider.BlockToolCall, ToolCall: first.Call}}},
		{Role: provider.RoleTool, Content: []provider.ContentBlock{{Type: provider.BlockToolResult,
			ToolResult: &provider.ToolResult{CallID: first.Call.ID, Content: "部分字段未通过核对。"}}}},
		fillTextMessage(provider.RoleUser, feedback),
	}
}

var fillRejectionText = map[string]string{
	"invalid_source":               "出处的键、编号或类型不符合本项的出处形式",
	"unknown_source_file":          "引用的文件编号在本项中不存在",
	"unknown_source_directory":     "引用的目录编号在本项中不存在",
	"invalid_target_or_field":      "目标编号、字段名或字段类型有误",
	"invalid_split":                "姓名和连接词必须分别使用字符串数组",
	"split_mismatch":               "各段、顺序或连接词不能还原完整署名；多值标签须按原顺序逐条引用完整值",
	"stored_single_artist":         "扫描已将带斜线的名字存为单人，须保留这个名字",
	"album_type_unknown":           "专辑类型无法归类，请核对标签中的原文",
	"invalid_value":                "字段值不符合该字段的取值规则",
	"invalid_date":                 "日期的写法或日历值无效",
	"invalid_year":                 "年份须为四位数",
	"invalid_isrc":                 "录音码的写法无效",
	"invalid_genre":                "流派须一值一行",
	"year_conflict":                "日期与扫描或本次提交的年份不一致",
	"duplicate_field":              "同一目标重复提交了此字段或出处",
	"empty_value_or_quote":         "字段值或逐字引文为空",
	"quote_not_found":              "在所引的标签或路径段中找不到这段引文",
	"value_not_in_quote":           "值须是引文的连续片段",
	"unknown_path_segment":         "段号超出对应路径范围",
	"unsupported_transformation":   "从出处得到该值的删改超出了允许范围",
	"real_tag_replacement":         "该值无法从已有的真实标签按规则得到",
	"album_artist_reused_fragment": "专辑名与艺人引用了同一片段",
}

type fillRepairField struct {
	Target, Field, Value string
	Source               curation.FillCitation
}

func repairField(raw json.RawMessage) fillRepairField {
	var field fillRepairField
	_ = json.Unmarshal(raw, &field)
	return field
}

func (f fillRepairField) artist() bool {
	return f.Field == "artist" || f.Field == "album_artist"
}

// 普通单值字段与艺人按目标、字段替换；流派和角色继续区分各自的值或标签出现位置。
func (f fillRepairField) sameGroup(other fillRepairField) bool {
	if f.Target != other.Target || f.Field != other.Field {
		return false
	}
	if f.Field == "genre" {
		return f.Value == other.Value
	}
	if curation.IsRoleCreditField(f.Field) {
		a, b := f.Source, other.Source
		return a.Tag == b.Tag && a.Occurrence != nil && b.Occurrence != nil && *a.Occurrence == *b.Occurrence
	}
	return true
}

type fillRepairGroup struct {
	field         fillRepairField
	indices       []int
	invalidTarget bool
}

func fillRepairs(rows []fillRow) ([][]fillRepairGroup, string) {
	plans := make([][]fillRepairGroup, len(rows))
	var feedback strings.Builder
	for i, row := range rows {
		fields := make([]fillRepairField, len(row.Checks))
		type key struct{ target, field string }
		artists := map[key]bool{}
		for j, c := range row.Checks {
			f := repairField(row.rawFields[j])
			fields[j] = f
			if !c.Accepted && f.artist() {
				artists[key{f.Target, f.Field}] = true
			}
		}
		for j, c := range row.Checks {
			f := fields[j]
			if c.Accepted && !artists[key{f.Target, f.Field}] {
				continue
			}
			reason := fillRejectionText[c.Reason]
			if c.Accepted {
				reason = "请连同同组艺人按原顺序重新提交"
			}
			fmt.Fprintf(&feedback, "\n%s 第%d条 %s（%s %s）", row.Input.ShortID, j+1, row.rawFields[j], c.Reason, reason)
			g := 0
			for g < len(plans[i]) && !plans[i][g].field.sameGroup(f) {
				g++
			}
			if g == len(plans[i]) {
				plans[i] = append(plans[i], fillRepairGroup{field: f})
			}
			plans[i][g].indices = append(plans[i][g].indices, j)
			if c.Reason == "invalid_target_or_field" {
				plans[i][g].invalidTarget = true
			}
		}
	}
	if feedback.Len() == 0 {
		return plans, ""
	}
	return plans, "只重交下列字段；艺人拆分整组重交，改不了的省略。保留原项号和摘要。" + feedback.String()
}

func repairGroupFor(plan []fillRepairGroup, f fillRepairField) int {
	for i, group := range plan {
		if group.field.sameGroup(f) {
			return i
		}
	}
	// 更正错误编号、流派或角色出处后，只能替换能唯一定位的原建议。
	match := -1
	for i, group := range plan {
		old := group.field
		if old.Field != f.Field && (slices.Contains(curation.FillFieldNames(), old.Field) || old.Target != f.Target || old.Value != f.Value) {
			continue
		}
		if old.Target != f.Target && (!group.invalidTarget || old.Value != f.Value && old.Source.Quote != f.Source.Quote) {
			continue
		}
		if match >= 0 {
			return -1
		}
		match = i
	}
	return match
}

func mergeFillRepairs(row, revised fillRow, plan []fillRepairGroup) []curation.FillCheck {
	var passed []fillRepairField
	for j, c := range row.Checks {
		if c.Accepted {
			passed = append(passed, repairField(row.rawFields[j]))
		}
	}
	replacements := make([][]curation.FillCheck, len(plan))
	for i, raw := range revised.rawFields {
		f := repairField(raw)
		g := repairGroupFor(plan, f)
		if g < 0 {
			continue
		}
		// 同一目标的流派或角色可以已有通过行，修复不能覆盖或重复添加它们。
		if f.artist() || !slices.ContainsFunc(passed, f.sameGroup) {
			replacements[g] = append(replacements[g], revised.Checks[i])
		}
	}
	byIndex := map[int][]curation.FillCheck{}
	for i, group := range plan {
		if len(replacements[i]) == 0 {
			continue
		}
		for _, j := range group.indices {
			byIndex[j] = nil
		}
		byIndex[group.indices[0]] = replacements[i]
	}
	merged := make([]curation.FillCheck, 0, len(row.Checks))
	for i, c := range row.Checks {
		if replacement, ok := byIndex[i]; ok {
			merged = append(merged, replacement...)
		} else {
			merged = append(merged, c)
		}
	}
	return merged
}
