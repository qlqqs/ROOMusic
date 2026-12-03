package app

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

type fillConflict struct {
	row  int
	slot curation.FillSlot
	id   string
}

type fillFollowup struct {
	repairs   [][]fillRepairGroup
	conflicts []fillConflict
	schema    fillSchema
	feedback  string
}

func planFillFollowup(rows []fillRow) fillFollowup {
	plans, feedback := fillRepairs(rows)
	var instructions strings.Builder
	instructions.WriteString(feedback)
	var items []fillSchema
	decisions := fillSchema{}
	var conflicts []fillConflict
	for i := range rows {
		row := &rows[i]
		if row.Error != "" {
			continue
		}
		if len(plans[i])+len(row.issues) > 0 {
			items = append(items, fillItemSchema(row.modelInput))
		}
		shortIDs := map[string]string{}
		for short, id := range row.Input.IDs {
			shortIDs[id] = short
		}
		bySlot := map[curation.FillSlot][]curation.FillCheck{}
		for _, c := range row.Checks {
			key := row.Input.Slot(c.FillField)
			bySlot[key] = append(bySlot[key], c)
		}
		row.walkCells(func(cell fillCell) {
			key := cell.slot
			if reason := row.issues[key]; reason != "" {
				fmt.Fprintf(&instructions, "\n%s %s %s：%s。原字段 %s", row.Input.ShortID, cell.label(), reason, fillRejectionText[reason], row.issueFields[key])
			}
			old := row.Input.Previous[key]
			if len(old) == 0 {
				return
			}
			if row.slots[key] == "new" {
				if slices.EqualFunc(old, bySlot[key], sameFillValue) {
					row.reconcile.Same++
				} else {
					row.reconcile.Changed++
				}
				return
			}
			id := "c" + strconv.Itoa(len(conflicts)+1)
			decisions[id] = fillEnum("keep", "scan")
			conflicts = append(conflicts, fillConflict{i, key, id})
			prior, _ := json.Marshal(previousFillFeedback(shortIDs, old))
			fmt.Fprintf(&instructions, "\n%s %s %s 本轮 none，上一轮 %s。保留上一轮答 keep，撤回到扫描值答 scan。", id, row.Input.ShortID, cell.label(), prior)
		})
	}
	properties := fillSchema{}
	if len(items) > 0 {
		properties["items"] = fillArraySchema(items)
		instructions.WriteString("\nitems 里重交待修复项的答题卡与对应字段，其余格沿用首轮。")
	}
	if len(decisions) > 0 {
		properties["decisions"] = fillObjectSchema(decisions)
		instructions.WriteString("\ndecisions 按冲突编号逐格回答 keep 或 scan。")
	}
	return fillFollowup{plans, conflicts, properties, instructions.String()}
}

func decodeFillFollowup(answer string, schema fillSchema) ([]json.RawMessage, map[string]json.RawMessage) {
	body := strings.TrimSpace(answer)
	if fence, text, ok := strings.Cut(body, "\n"); ok && (fence == "```" || strings.EqualFold(fence, "```json")) {
		if raw, closed := strings.CutSuffix(text, "\n```"); closed {
			body = strings.TrimSpace(raw)
		}
	}
	raw := json.RawMessage(body)
	if !json.Valid(raw) {
		return nil, nil
	}
	obj, ok := fillObject(raw, slices.Collect(maps.Keys(schema))...)
	if !ok {
		return nil, nil
	}
	var items []json.RawMessage
	var choices map[string]json.RawMessage
	_ = json.Unmarshal(obj["items"], &items)
	if httpserver.UniqueJSONObject(obj["decisions"]) == nil {
		_ = json.Unmarshal(obj["decisions"], &choices)
	}
	return items, choices
}

func (l backgroundLauncher) repairFillAnswers(ctx context.Context, actor, name string, req stewardapi.FillTrialRequest, first stewardapi.FillTrialReply, rows []fillRow, reply *model.CorrectionReply) error {
	plan := planFillFollowup(rows)
	if len(plan.schema) == 0 {
		return nil
	}
	tool := *req.Tool
	tool.InputSchema, _ = json.Marshal(fillObjectSchema(plan.schema))
	req.Tool = &tool
	req.System += "\n首轮已结束。仅提交最后一条消息要求的部分。"
	req.TextFormat = "\n按最后一条消息指定的键返回 JSON；items 中保留 item_id 与 digest。"
	if req.RemainingDay >= 0 {
		req.RemainingDay = max(0, req.RemainingDay-reply.Input-reply.Output)
	}
	var choices map[string]json.RawMessage
	if req.RemainingDay != 0 {
		req.Messages = append(req.Messages, fillRepairMessages(first, plan.feedback)...)
		second, err := l.api.FillTrialMessages(ctx, actor, name, req)
		addFillUsage(reply, second.Usage)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var revised []json.RawMessage
		if err == nil {
			revised, choices = decodeFillFollowup(second.Answer, plan.schema)
		}
		if second.Sent {
			repaired := make([]fillRow, len(rows))
			for i, row := range rows {
				repaired[i] = fillRow{Input: row.Input, modelInput: row.modelInput}
			}
			bindFillRows(repaired, revised, second.Call != nil)
			for i := range rows {
				if len(plan.repairs[i])+len(rows[i].issues) == 0 {
					continue
				}
				applyFillRepairs(&rows[i], repaired[i], plan.repairs[i])
			}
		}
	}
	plan.resolve(rows, choices)
	return nil
}

func (plan fillFollowup) resolve(rows []fillRow, choices map[string]json.RawMessage) {
	for _, c := range plan.conflicts {
		row := &rows[c.row]
		if row.slots[c.slot] == "new" {
			continue
		}
		var choice string
		_ = json.Unmarshal(choices[c.id], &choice)
		switch choice {
		case "scan":
			row.reconcile.Reverted++
		case "keep":
			row.reconcile.Kept++
		default:
			choice = "keep"
			row.reconcile.Defaulted++
		}
		row.slots[c.slot] = choice
	}
	for i := range rows {
		row := &rows[i]
		for slot := range row.Input.Previous {
			if row.slots[slot] == "none" {
				row.slots[slot] = "keep"
				row.reconcile.Defaulted++
			}
		}
		row.appendStatusErrors()
	}
}

func sameFillValue(a, b curation.FillCheck) bool {
	return a.Field == b.Field && a.Value == b.Value && (!curation.IsRoleCreditField(a.Field) || slices.Equal(a.Parts, b.Parts) && slices.Equal(a.Joins, b.Joins))
}

func previousFillFeedback(shortIDs map[string]string, checks []curation.FillCheck) []fillPriorValue {
	out := make([]fillPriorValue, len(checks))
	for i, c := range checks {
		f := c.FillField
		f.Target, f.Source.File, f.Source.Directory = shortIDs[f.Target], shortIDs[f.Source.File], shortIDs[f.Source.Directory]
		out[i] = fillPriorValue{f, c.Parts, c.Joins}
	}
	return out
}

type fillPriorValue struct {
	curation.FillField
	Parts []string `json:"parts,omitempty"`
	Joins []string `json:"joins,omitempty"`
}

func applyFillRepairs(row *fillRow, revised fillRow, plan []fillRepairGroup) {
	row.repairSent = true
	if revised.Error == "" {
		// 答题卡修复按整格替换。其余核对错误继续按原建议分组匹配。
		ordinary := revised
		ordinary.Checks, ordinary.rawFields = nil, nil
		var restored []curation.FillCheck
		for i, c := range revised.Checks {
			if row.issues[row.Input.Slot(c.FillField)] != "" {
				restored = append(restored, c)
			} else {
				ordinary.Checks = append(ordinary.Checks, c)
				ordinary.rawFields = append(ordinary.rawFields, revised.rawFields[i])
			}
		}
		checks := append(mergeFillRepairs(*row, ordinary, plan), restored...)
		for key := range row.issues {
			if reason := revised.issues[key]; reason != "" {
				if reason != "missing_status" || len(revised.issueFields[key]) > 0 {
					row.issues[key] = reason
				}
				continue
			}
			delete(row.issues, key)
			row.slots[key] = revised.slots[key]
		}
		omit := map[curation.FillSlot]bool{}
		for _, g := range plan {
			key := row.Input.Slot(row.Checks[g.indices[0]].FillField)
			if reason := revised.issues[key]; reason != "" && (reason != "missing_status" || len(revised.issueFields[key]) > 0) {
				row.issues[key], row.slots[key] = reason, "none"
				omit[key] = true
			} else if revised.slots[key] == "none" && revised.issues[key] == "" {
				row.slots[key] = "none"
				omit[key] = true
			}
		}
		row.Checks = slices.DeleteFunc(checks, func(c curation.FillCheck) bool {
			key := row.Input.Slot(c.FillField)
			return omit[key] && (!c.Accepted || row.issues[key] != "")
		})
		for _, c := range row.Checks {
			key := row.Input.Slot(c.FillField)
			if _, ok := row.slots[key]; ok {
				row.slots[key] = "new"
			}
		}
	}
	for j := range row.Checks {
		row.Checks[j].Repaired = true
	}
	row.Checks = curation.CheckFillAnswers(row.Input.FillItem, row.Checks)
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
			ToolResult: &provider.ToolResult{CallID: first.Call.ID, Content: "首轮答复已核对。"}}}},
		fillTextMessage(provider.RoleUser, feedback),
	}
}

var fillRejectionText = map[string]string{
	"missing_status":               "缺少合法的 new 或 none 状态",
	"missing_value":                "状态为 new，须给出对应字段行",
	"status_conflict":              "状态为 none，却给出了字段行",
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
