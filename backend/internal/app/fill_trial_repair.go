package app

import (
	"context"
	"encoding/json"
	"errors"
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
	slot curation.FillSlot
	id   string
}

type fillFollowup struct {
	repairs   []fillRepairGroup
	cells     map[string]bool
	conflicts []fillConflict
	schema    fillSchema
	feedback  string
}

func planFillFollowup(row *fillRow) fillFollowup {
	if row.Error != "" {
		return fillFollowup{}
	}
	repairs, feedback := fillRepairs(row)
	var instructions strings.Builder
	instructions.WriteString(feedback)
	properties := fillSchema{}
	var cells map[string]bool
	decisions := fillSchema{}
	var conflicts []fillConflict
	if len(repairs) > 0 {
		cells = map[string]bool{}
		for _, g := range repairs {
			cells[row.submitted[g.indices[0]].label] = true
		}
		properties["items"] = fillObjectSchema(fillSchema{row.Input.ShortID: fillItemSchema(row.modelInput, nil, cells)})
		instructions.WriteString("\nitems 以待修复项号为键，保留 digest，只提交上面列出的格。")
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
		conflicts = append(conflicts, fillConflict{key, id})
		prior, _ := json.Marshal(previousFillFeedback(shortIDs, old))
		fmt.Fprintf(&instructions, "\n%s %s %s 本轮填无，上一轮 %s。上一轮的值在本轮输入里仍有逐字出处、且与 scan 不同，答 keep；否则答 scan，撤回到扫描值。", id, row.Input.ShortID, cell.label(), prior)
	})
	if len(decisions) > 0 {
		properties["decisions"] = fillObjectSchema(decisions)
		instructions.WriteString("\ndecisions 按冲突编号逐格回答 keep 或 scan。")
	}
	return fillFollowup{repairs: repairs, cells: cells, conflicts: conflicts, schema: properties, feedback: instructions.String()}
}

func decodeFillFollowup(answer string, schema fillSchema) (map[string]json.RawMessage, map[string]json.RawMessage) {
	obj, ok := fillReplyObject(answer, slices.Collect(maps.Keys(schema))...)
	if !ok {
		return nil, nil
	}
	items, _ := fillObjectEntries(obj["items"])
	var choices map[string]json.RawMessage
	if httpserver.UniqueJSONObject(obj["decisions"]) == nil {
		_ = json.Unmarshal(obj["decisions"], &choices)
	}
	return items, choices
}

func (l backgroundLauncher) repairFillAnswers(ctx context.Context, actor, name string, req stewardapi.FillTrialRequest, first stewardapi.FillTrialReply, rows []fillRow, reply *model.CorrectionReply) error {
	for i := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		row := &rows[i]
		plan := planFillFollowup(row)
		if len(plan.schema) == 0 {
			continue
		}
		follow := req
		if req.RemainingDay >= 0 {
			follow.RemainingDay = max(0, req.RemainingDay-reply.Input-reply.Output)
		}
		if follow.RemainingDay == 0 {
			plan.resolve(row, nil)
			continue
		}
		input, err := json.Marshal([]fillModelInput{row.modelInput})
		if err != nil {
			return err
		}
		answer, err := json.Marshal(map[string]any{"items": map[string]json.RawMessage{row.Input.ShortID: row.Raw}})
		if err != nil {
			return err
		}
		prior := stewardapi.FillTrialReply{Answer: string(answer)}
		if first.Call != nil {
			call := *first.Call
			call.Arguments = answer
			prior.Call = &call
		}
		follow.Messages = append([]provider.Message{fillTextMessage(provider.RoleUser, string(input))}, fillRepairMessages(prior, plan.feedback)...)
		follow.ToolSchema = plan.toolSchema
		second, err := l.api.FillTrialMessages(ctx, actor, name, follow)
		addFillUsage(reply, second)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, stewardapi.ErrFillOutputLimit) {
			row.Error = "output_limit"
			continue
		}
		var revised, choices map[string]json.RawMessage
		if err == nil {
			revised, choices = decodeFillFollowup(second.Answer, plan.schema)
		}
		if second.Sent && len(plan.repairs) > 0 {
			repaired := []fillRow{{Input: row.Input, modelInput: row.modelInput, selectedCells: plan.cells}}
			bindFillRows(repaired, revised, second.Call != nil)
			applyFillRepairs(row, repaired[0], plan.repairs)
		}
		plan.resolve(row, choices)
	}
	return nil
}

func (plan fillFollowup) toolSchema() json.RawMessage {
	root := fillObjectSchema(plan.schema)
	if plan.schema["items"] != nil {
		root["$defs"] = fillDefinitions()
	}
	return root.boundedJSON()
}

func (plan fillFollowup) resolve(row *fillRow, choices map[string]json.RawMessage) {
	for _, c := range plan.conflicts {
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
	for slot := range row.Input.Previous {
		if row.slots[slot] == "none" {
			row.slots[slot] = "keep"
			row.reconcile.Defaulted++
		}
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
	row.MissingCells += revised.MissingCells
	if revised.Error == "" {
		checks := mergeFillRepairs(*row, revised, plan)
		omitted := map[curation.FillSlot]bool{}
		for _, group := range plan {
			key := row.Input.Slot(row.Checks[group.indices[0]].FillField)
			if revised.slots[key] == "none" {
				row.slots[key] = "none"
				omitted[key] = true
			}
		}
		row.Checks = slices.DeleteFunc(checks, func(c curation.FillCheck) bool {
			return !c.Accepted && omitted[row.Input.Slot(c.FillField)]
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
	const intro = "首轮已结束。仅提交本条消息要求的部分。"
	feedback = "\n" + strings.TrimPrefix(feedback, "\n")
	if first.Call == nil {
		const format = "\n按本条消息指定的键返回 JSON；items 以短项号为键，每项保留 digest 并仅重交反馈列出的格。"
		return []provider.Message{fillTextMessage(provider.RoleAssistant, first.Answer), fillTextMessage(provider.RoleUser, intro+format+feedback)}
	}
	return []provider.Message{
		{Role: provider.RoleAssistant, Content: []provider.ContentBlock{{Type: provider.BlockToolCall, ToolCall: first.Call}}},
		{Role: provider.RoleTool, Content: []provider.ContentBlock{{Type: provider.BlockToolResult,
			ToolResult: &provider.ToolResult{CallID: first.Call.ID, Content: "首轮答复已核对。"}}}},
		fillTextMessage(provider.RoleUser, intro+feedback),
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

func (f fillRepairField) artist() bool {
	return f.Field == "artist" || f.Field == "album_artist" || f.Field == "alias"
}

// 普通单值字段与艺人按目标、字段替换；流派和角色继续区分各自的值或标签出现位置。
func (f fillRepairField) sameGroup(other fillRepairField) bool {
	if f.Target == other.Target && f.artist() && other.artist() {
		return true
	}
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

func fillRepairs(row *fillRow) ([]fillRepairGroup, string) {
	var groups []fillRepairGroup
	var feedback strings.Builder
	fields := make([]fillRepairField, len(row.Checks))
	artists := map[string]bool{}
	for j, c := range row.Checks {
		f := row.submitted[j].fillRepairField
		fields[j] = f
		if !c.Accepted && f.artist() {
			artists[row.submitted[j].label] = true
		}
	}
	for j, c := range row.Checks {
		f := fields[j]
		if c.Accepted && !artists[row.submitted[j].label] {
			continue
		}
		reason := fillRejectionText[c.Reason]
		if c.Accepted {
			reason = "请连同同组艺人按原顺序重新提交"
		}
		fmt.Fprintf(&feedback, "\n%s %s 第%d条 %s（%s %s）", row.Input.ShortID, row.submitted[j].label, j+1, row.submitted[j].raw, c.Reason, reason)
		g := 0
		for g < len(groups) && !groups[g].field.sameGroup(f) {
			g++
		}
		if g == len(groups) {
			groups = append(groups, fillRepairGroup{field: f})
		}
		groups[g].indices = append(groups[g].indices, j)
		if c.Reason == "invalid_target_or_field" {
			groups[g].invalidTarget = true
		}
	}
	if feedback.Len() == 0 {
		return groups, ""
	}
	return groups, "请修正下列格；艺人拆分整组核对，与现值相同或缺乏依据填无。" + feedback.String()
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
			passed = append(passed, row.submitted[j].fillRepairField)
		}
	}
	replacements := make([][]curation.FillCheck, len(plan))
	for i, field := range revised.submitted {
		f := field.fillRepairField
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
