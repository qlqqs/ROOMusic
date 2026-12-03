package apitools

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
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
	if n.names == nil || id == "" {
		return ""
	}
	value, found, err := n.names.Name(n.ctx, kind, id)
	if err != nil || !found {
		return ""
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
			p.Label, p.Icon = e.Action, e.Icon
			return p, err
		}
	}
	return func(ctx context.Context, c tool.Caller, raw json.RawMessage) (tool.Preview, error) {
		return e.preview(ctx, c, raw, names)
	}
}

// 开关决定方案标题。关闭定时扫描时，扫描时间也从展示参数中省略。
var toggleActions = map[string]struct {
	field, on, off       string
	offIcon, omitWhenOff string
}{
	"api_set_source_enabled":      {field: "enabled", on: "开启外部来源", off: "关闭外部来源"},
	"api_set_subsonic_enabled":    {field: "enabled", on: "开启客户端接入", off: "关闭客户端接入"},
	"api_set_insights_enabled":    {field: "enabled", on: "开启匿名统计", off: "关闭匿名统计"},
	"api_update_user":             {field: "disabled", on: "停用成员", off: "启用成员"},
	"api_ignore_artist_candidate": {field: "ignored", on: "忽略重复艺人提醒", off: "恢复重复艺人提醒", offIcon: "revert"},
	"api_set_scan_schedule":       {field: "enabled", on: "设置定时扫描", off: "关闭定时扫描", omitWhenOff: "hour"},
}

func (e Endpoint) applyToggle(p *tool.Preview, args map[string]json.RawMessage) {
	rule, ok := toggleActions[e.Tool]
	if !ok {
		return
	}
	switch string(args[rule.field]) {
	case "true":
		p.Label = rule.on
	case "false":
		p.Label = rule.off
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
	p := tool.Preview{Label: e.Action, Icon: e.Icon, Summary: e.Summary, Target: e.Page, Sensitive: e.Sensitive, UserFields: e.UserFields, Changes: []tool.Change{}}
	if c.ReviewPreview {
		// 独立审查读取字段证据，方案卡的翻译与名称查询只用于用户预览。
		for _, k := range slices.Sorted(maps.Keys(args)) {
			p.Changes = append(p.Changes, tool.Change{Field: k, After: args[k]})
		}
		return p, nil
	}
	e.applyToggle(&p, args)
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
			p.Params = append(p.Params, correctionParams(e.Tool == "api_correct_track", value)...)
		case "overrides":
			var overrides map[string]json.RawMessage
			if json.Unmarshal(value, &overrides) == nil {
				for _, field := range slices.Sorted(maps.Keys(overrides)) {
					addParam(&p, "手动指定"+paramLabels[field], displayScalar(field, overrides[field]))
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
	id := stringValue(raw)
	switch key {
	case "source_artist_id":
		return "并入", n.get("artist", id)
	case "other_artist_id":
		return "另一位艺人", n.get("artist", id)
	case "source_release_id":
		if e.Tool == "api_claim_release" {
			return "旧版本", n.get("release", id)
		}
		return "并入", n.get("release", id)
	case "release_id":
		if string(raw) == "null" && e.Tool == "api_set_group_default" {
			return "默认版本", "自动选择"
		}
		return "版本", n.get("release", id)
	case "group_id":
		return "移入专辑", n.get("release_group", id)
	case "alias_id":
		return "别名", n.get("alias", id)
	case "group_ids":
		return "专辑", n.list("release_group", raw)
	case "name_key_ids":
		return "署名", n.list("name_key", raw)
	case "user_ids":
		if len(stringList(raw)) == 0 {
			return "成员", "无人"
		}
		return "成员", n.list("user", raw)
	case "names":
		return "备份", strings.Join(stringList(raw), "、")
	case "source":
		return "来源", n.source(id)
	case "sources":
		ids := stringList(raw)
		for i, id := range ids {
			if name := n.source(id); name != "" {
				ids[i] = name
			}
		}
		return "来源先后", strings.Join(ids, "、")
	case "name":
		switch e.Tool {
		case "api_set_source_key", "api_clear_source_key":
			return "密钥类型", keyName(id)
		case "api_add_artist_alias":
			return "别名", id
		}
	case "scope":
		if e.Tool == "api_revert_curation_scope" {
			var scope struct {
				Kind, ID, Provider string
				ReleaseID          string `json:"release_id"`
			}
			if json.Unmarshal(raw, &scope) == nil {
				switch scope.Kind {
				case "provider":
					return "撤销范围", joinDetails("按来源", n.source(scope.Provider))
				case "batch":
					return "撤销范围", joinDetails("按批次", n.get("batch", scope.ID), n.get("release", scope.ReleaseID))
				}
			}
			return "", ""
		}
	case "target":
		var target struct {
			Kind        string
			DisplayName string `json:"display_name"`
			ArtistID    string `json:"artist_id"`
		}
		if json.Unmarshal(raw, &target) == nil {
			switch target.Kind {
			case "new":
				return "拆分到", joinDetails("新建艺人", target.DisplayName)
			case "restore":
				return "拆分到", joinDetails("恢复原艺人", n.get("artist", target.ArtistID))
			}
		}
		return "", ""
	case "issue":
		return "问题", n.issueLabel(id)
	}
	label := paramLabels[key]
	if label == "" {
		// 只投影有显示规则的字段，包括编号在内的其余输入留在执行快照。
		return "", ""
	}
	return label, displayScalar(key, raw)
}

func (n previewNames) list(kind string, raw json.RawMessage) string {
	ids := stringList(raw)
	var values []string
	for _, id := range ids {
		if name := n.get(kind, id); name != "" {
			values = append(values, name)
		}
	}
	if len(values) < len(ids) {
		values = append(values, fmt.Sprintf("共 %d 项", len(ids)))
	}
	return strings.Join(values, "、")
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

func displayScalar(key string, raw json.RawMessage) string {
	if string(raw) == "null" {
		switch key {
		case "max_sample_rate", "daily_token_limit":
			return "不限"
		}
		return ""
	}
	if values, ok := enumLabels[key]; ok {
		return values[stringValue(raw)]
	}
	return scalar(raw)
}

func scalar(raw json.RawMessage) string {
	switch string(raw) {
	case "true":
		return "开"
	case "false":
		return "关"
	}
	if len(raw) != 0 && (raw[0] == '-' || raw[0] >= '0' && raw[0] <= '9') {
		return string(raw)
	}
	return stringValue(raw)
}

func correctionParams(track bool, raw json.RawMessage) []tool.Param {
	var changes map[string]struct {
		Mode  string
		Value json.RawMessage
	}
	if json.Unmarshal(raw, &changes) != nil {
		return nil
	}
	var params []tool.Param
	for _, field := range slices.Sorted(maps.Keys(changes)) {
		label := catalog.FieldLabel(track, field)
		if label == "" || strings.HasSuffix(field, "_ids") || strings.HasSuffix(field, "_id") {
			continue
		}
		change := changes[field]
		var value string
		switch change.Mode {
		case "set":
			value = scalar(change.Value)
			if field == "lyrics" {
				value = "更新歌词"
			} else if value == "" {
				value = strings.Join(stringList(change.Value), "、")
			}
			if value == "" {
				value = "更新" + label
			}
		case "clear":
			value = "移除人工修正"
		case "null":
			value = "设为空"
		default:
			continue
		}
		params = append(params, tool.Param{Label: label, Value: value})
	}
	return params
}

func (n previewNames) issueLabel(issue string) string {
	switch issue {
	case "unidentified":
		return "识别不了"
	case "correction_shelved":
		return "修正搁置"
	case "grouping":
		return "专辑归组"
	case "missing_tracks":
		return "缺失曲目"
	}
	parts := strings.Split(issue, ":")
	field := catalog.FieldLabel(len(parts) == 3, parts[len(parts)-1])
	if field == "" || len(parts) == 1 {
		return field
	}
	var reason string
	switch parts[0] {
	case "uncertain":
		reason = "拿不准"
	case "plugin_unverified":
		reason = "插件资料未核对"
	case "model_unverified":
		reason = "模型修正待核实"
	case "model_rejected":
		reason = "模型修正未通过核对"
	}
	if len(parts) == 3 {
		return joinDetails("曲目"+field, n.get("track", parts[1]), reason)
	}
	return joinDetails(field, reason)
}
