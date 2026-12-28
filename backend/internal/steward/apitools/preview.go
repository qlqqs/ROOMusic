package apitools

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

// Names 只为展示查名字，执行始终使用原始工具输入。
type Names interface {
	Name(ctx context.Context, kind, id string) (string, bool, error)
}

type previewNames struct {
	ctx   context.Context
	names Names
}

func (n previewNames) get(kind, id string) string {
	if kind == "source" {
		if id == "web_search" {
			return webSearchLabel.In(i18n.FromContext(n.ctx))
		}
		if product := SourceProductName(id); product != "" {
			return product
		}
	}
	if n.names == nil || id == "" {
		return ""
	}
	value, found, err := n.names.Name(n.ctx, kind, id)
	if err != nil || !found {
		return ""
	}
	// 扫描名称由时间戳和固定前缀组成；曲库对象的名称由用户提供，原样显示。
	if kind == "scan" {
		if timestamp, ok := strings.CutPrefix(value, "扫描 · "); ok {
			return i18n.Tf("扫描 · %s", "Scan · %s", timestamp).In(i18n.FromContext(n.ctx))
		}
	}
	return strings.TrimSpace(value)
}

func (e Endpoint) previewer(names Names, nameAdoption tool.Previewer) tool.Previewer {
	if e.Tool == "api_adopt_musicbrainz_name" {
		if nameAdoption == nil {
			return nil
		}
		return func(ctx context.Context, c tool.Caller, raw json.RawMessage) (tool.Preview, error) {
			p, err := nameAdoption(ctx, c, raw)
			p.Label, p.Icon = i18n.T(e.Action, e.actionEn).In(i18n.FromContext(ctx)), e.Icon
			return p, err
		}
	}
	return func(ctx context.Context, c tool.Caller, raw json.RawMessage) (tool.Preview, error) {
		return e.preview(ctx, c, raw, names)
	}
}

// 开关决定方案标题。关闭定时扫描时，扫描时间也从展示参数中省略。
var toggleActions = map[string]struct {
	field                string
	on, off              i18n.Text
	offIcon, omitWhenOff string
}{
	"api_set_source_enabled":      {field: "enabled", on: i18n.T("开启外部来源", "Enable external source"), off: i18n.T("关闭外部来源", "Disable external source")},
	"api_set_subsonic_enabled":    {field: "enabled", on: i18n.T("开启客户端接入", "Enable client access"), off: i18n.T("关闭客户端接入", "Disable client access")},
	"api_set_insights_enabled":    {field: "enabled", on: i18n.T("开启匿名统计", "Enable anonymous statistics"), off: i18n.T("关闭匿名统计", "Disable anonymous statistics")},
	"api_update_user":             {field: "disabled", on: i18n.T("停用成员", "Disable member"), off: i18n.T("启用成员", "Enable member")},
	"api_ignore_artist_candidate": {field: "ignored", on: i18n.T("忽略重复艺人提醒", "Ignore duplicate artist alert"), off: i18n.T("恢复重复艺人提醒", "Restore duplicate artist alert"), offIcon: "revert"},
	"api_set_scan_schedule":       {field: "enabled", on: i18n.T("设置定时扫描", "Schedule scans"), off: i18n.T("关闭定时扫描", "Turn off scheduled scans"), omitWhenOff: "hour"},
}

func (e Endpoint) applyToggle(locale i18n.Locale, p *tool.Preview, args map[string]json.RawMessage) {
	rule, ok := toggleActions[e.Tool]
	if !ok {
		return
	}
	switch string(args[rule.field]) {
	case "true":
		p.Label = rule.on.In(locale)
	case "false":
		p.Label = rule.off.In(locale)
		if rule.offIcon != "" {
			p.Icon = rule.offIcon
		}
		if rule.omitWhenOff != "" {
			delete(args, rule.omitWhenOff)
		}
	default:
		return
	}
	delete(args, rule.field)
}

func (e Endpoint) preview(ctx context.Context, c tool.Caller, raw json.RawMessage, names Names) (tool.Preview, error) {
	args, err := e.arguments(c, raw)
	if err != nil {
		return tool.Preview{}, err
	}
	locale := i18n.FromContext(ctx)
	p := tool.Preview{Label: i18n.T(e.Action, e.actionEn).In(locale), Icon: e.Icon, Summary: i18n.T(e.Summary, e.summaryEn).In(locale), Target: i18n.T(e.Page, e.pageEn).In(locale), Sensitive: e.Sensitive, Changes: []tool.Change{}}
	if c.ReviewPreview {
		// 独立审查读取字段证据，方案卡的翻译与名称查询只用于用户预览。
		for _, k := range slices.Sorted(maps.Keys(args)) {
			p.Changes = append(p.Changes, tool.Change{Field: k, After: args[k]})
		}
		return p, nil
	}
	e.applyToggle(locale, &p, args)
	n := previewNames{ctx: ctx, names: names}
	if target := n.get(e.targetKind, stringValue(args[e.targetField])); target != "" {
		p.Target = target
	}
	for _, key := range slices.Sorted(maps.Keys(args)) {
		if key == e.targetField {
			continue
		}
		value := args[key]
		switch key {
		case "reason", "basis":
			statement := stringValue(value)
			if key == "basis" && len(statement) == 64 {
				if _, err := hex.DecodeString(statement); err == nil {
					continue
				}
			}
			if statement != "" {
				if p.Statement != "" {
					p.Statement += "\n\n"
				}
				p.Statement += statement
			}
		case "changes":
			p.Params = append(p.Params, correctionParams(locale, e.Tool == "api_correct_track", value)...)
		case "overrides":
			var overrides map[string]json.RawMessage
			if json.Unmarshal(value, &overrides) == nil {
				for _, field := range slices.Sorted(maps.Keys(overrides)) {
					addParam(&p, i18n.Tf("手动指定%s", "%s override", paramLabels[field].In(locale)).In(locale), displayScalar(locale, field, overrides[field]))
				}
			}
		default:
			label, display := e.parameter(n, key, value)
			addParam(&p, label, display)
		}
	}
	return p, nil
}

func addParam(p *tool.Preview, label, value string) {
	if label != "" && value != "" {
		p.Params = append(p.Params, tool.Param{Label: label, Value: value})
	}
}

func (e Endpoint) parameter(n previewNames, key string, raw json.RawMessage) (string, string) {
	locale := i18n.FromContext(n.ctx)
	id := stringValue(raw)
	switch key {
	case "source_release_id":
		if e.Tool == "api_claim_release" {
			return i18n.T("旧版本", "Older release").In(locale), n.get("release", id)
		}
	case "release_id":
		if string(raw) == "null" && e.Tool == "api_set_group_default" {
			return i18n.T("默认版本", "Default release").In(locale), i18n.T("自动选择", "Select automatically").In(locale)
		}
	case "user_ids":
		if len(stringList(raw)) == 0 {
			return i18n.T("成员", "Members").In(locale), i18n.T("无人", "No one").In(locale)
		}
	case "names":
		return i18n.T("备份", "Backups").In(locale), strings.Join(stringList(raw), i18n.T("、", ", ").In(locale))
	case "sources":
		ids := stringList(raw)
		for i, id := range ids {
			if name := n.get("source", id); name != "" {
				ids[i] = name
			}
		}
		return i18n.T("来源先后", "Source order").In(locale), strings.Join(ids, i18n.T("、", ", ").In(locale))
	case "name":
		switch e.Tool {
		case "api_set_source_key", "api_clear_source_key":
			return i18n.T("密钥类型", "Key type").In(locale), keyName(id, locale)
		case "api_add_artist_alias":
			return i18n.T("别名", "Alias").In(locale), id
		}
	case "scope":
		switch e.Tool {
		case "api_revert_curation_scope":
			return n.scopeParameter(raw)
		case "api_dismiss_match_conflict":
			return i18n.T("范围", "Scope").In(locale), i18n.T("全部外部来源", "All external sources").In(locale)
		}
	case "target":
		return n.targetParameter(raw)
	case "issue":
		return i18n.T("问题", "Issue").In(locale), n.issueLabel(id)
	}
	if ref, ok := referenceFields[key]; ok {
		if ref.multiple {
			return ref.label.In(locale), n.list(ref.kind, raw)
		}
		return ref.label.In(locale), n.get(ref.kind, id)
	}
	label := paramLabels[key].In(locale)
	if label == "" {
		// 只投影有显示规则的字段，包括编号在内的其余输入留在执行快照。
		return "", ""
	}
	return label, displayScalar(locale, key, raw)
}

func (n previewNames) list(kind string, raw json.RawMessage) string {
	locale := i18n.FromContext(n.ctx)
	ids := stringList(raw)
	var values []string
	for _, id := range ids {
		if name := n.get(kind, id); name != "" {
			values = append(values, name)
		}
	}
	if len(values) < len(ids) {
		values = append(values, i18n.Tf("共 %d 项", "Total: %d", len(ids)).In(locale))
	}
	return strings.Join(values, i18n.T("、", ", ").In(locale))
}

func joinDetails(label string, details ...string) string {
	parts := []string{label}
	for _, detail := range details {
		if detail != "" {
			parts = append(parts, detail)
		}
	}
	return strings.Join(parts, " · ")
}

func stringValue(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return strings.TrimSpace(s)
}

func stringList(raw json.RawMessage) []string {
	var values []string
	if json.Unmarshal(raw, &values) != nil {
		return nil
	}
	return values
}

func displayScalar(locale i18n.Locale, key string, raw json.RawMessage) string {
	if string(raw) == "null" {
		switch key {
		case "max_sample_rate", "daily_token_limit", "max_output_tokens":
			return i18n.T("不限", "Unlimited").In(locale)
		}
		return ""
	}
	if values, ok := enumLabels[key]; ok {
		return values[stringValue(raw)].In(locale)
	}
	return scalar(locale, raw)
}

func scalar(locale i18n.Locale, raw json.RawMessage) string {
	switch string(raw) {
	case "true":
		return i18n.T("开", "On").In(locale)
	case "false":
		return i18n.T("关", "Off").In(locale)
	}
	if len(raw) != 0 && (raw[0] == '-' || raw[0] >= '0' && raw[0] <= '9') {
		return string(raw)
	}
	return stringValue(raw)
}

func correctionParams(locale i18n.Locale, track bool, raw json.RawMessage) []tool.Param {
	var changes map[string]struct {
		Mode  string
		Value json.RawMessage
	}
	if json.Unmarshal(raw, &changes) != nil {
		return nil
	}
	var params []tool.Param
	for _, field := range slices.Sorted(maps.Keys(changes)) {
		label := fieldLabel(locale, track, field)
		if label == "" || strings.HasSuffix(field, "_ids") || strings.HasSuffix(field, "_id") {
			continue
		}
		change := changes[field]
		var value string
		switch change.Mode {
		case "set":
			value = scalar(locale, change.Value)
			if field == "lyrics" {
				value = i18n.T("更新歌词", "Update lyrics").In(locale)
			} else if value == "" {
				value = strings.Join(stringList(change.Value), i18n.T("、", ", ").In(locale))
			}
			if value == "" {
				value = i18n.Tf("更新%s", "Update %s", label).In(locale)
			}
		case "clear":
			value = i18n.T("移除人工修正", "Remove manual correction").In(locale)
		case "null":
			value = i18n.T("设为空", "Leave blank").In(locale)
		default:
			continue
		}
		params = append(params, tool.Param{Label: label, Value: value})
	}
	return params
}
