package apitools

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sort"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func Definitions(mux *http.ServeMux, logger *slog.Logger, nameAdoption tool.Previewer) []tool.Definition {
	defs := []tool.Definition{
		{Name: "find_api", Description: "优先使用专用工具；没有专用工具时按关键词或页面查找管理接口，用 call_api 调用结果中的工具。user_fields 由用户确认时填写。", MinRole: tool.RoleAdmin, Scope: tool.ScopePersonal, ReadOnly: true, Input: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"},"page":{"type":"string"}},"additionalProperties":false}`), Output: json.RawMessage(`{"type":"object"}`), Handler: find},
		{Name: "call_api", Description: "按 find_api 返回的工具名及 input_schema 调用接口。不要填写 user_fields。", MinRole: tool.RoleAdmin, Scope: tool.ScopePersonal, ReadOnly: true, Input: json.RawMessage(`{"type":"object","properties":{"tool":{"type":"string"},"input":{"type":"object"}},"required":["tool","input"],"additionalProperties":false}`), Output: json.RawMessage(`{}`), Handler: func(context.Context, tool.Caller, json.RawMessage) (json.RawMessage, error) {
			return nil, &tool.Error{Code: tool.CodeInvalidInput, Message: "请选择 find_api 登记的接口工具，并提供 input 对象"}
		}},
	}
	for _, e := range Endpoints {
		if !e.ModelSafe && !e.Write {
			continue
		}
		d := tool.Definition{Name: e.Tool, Label: e.Summary, Description: e.Summary, MinRole: tool.RoleAdmin, Scope: tool.ScopePersonal, ReadOnly: !e.Write, Revertible: e.Revertible, Deferred: true, Sensitive: e.Sensitive, Untrusted: true, UserFields: e.UserFields, Input: e.Input, Output: json.RawMessage(`{}`)}
		if e.Write {
			d.Scope = tool.ScopeShared
			d.Preview = e.preview
			if e.Tool == "api_adopt_musicbrainz_name" {
				d.Preview = nameAdoption
			}
		}
		d.Handler = func(ctx context.Context, c tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
			return e.invoke(ctx, mux, logger, c, raw)
		}
		defs = append(defs, d)
	}
	return defs
}

func find(_ context.Context, _ tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
	var in struct{ Query, Page string }
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	matches := []Endpoint{}
	for _, e := range Endpoints {
		if !e.ModelSafe && !e.Write {
			continue
		}
		if !strings.Contains(e.Page, strings.TrimSpace(in.Page)) {
			continue
		}
		terms := e.Tool + " " + e.Summary + " " + e.Page + " " + string(e.Input)
		for _, field := range e.UserFields {
			terms += " " + field.Name + " " + field.Label
		}
		terms = strings.ToLower(terms)
		match := true
		for _, word := range strings.Fields(strings.ToLower(in.Query)) {
			if !strings.Contains(terms, word) {
				match = false
				break
			}
		}
		if match {
			matches = append(matches, e)
			if len(matches) == 20 {
				break
			}
		}
	}
	return json.Marshal(map[string]any{"items": matches})
}
func (e Endpoint) arguments(c tool.Caller, raw json.RawMessage) (map[string]json.RawMessage, error) {
	var args map[string]json.RawMessage
	if err := json.Unmarshal(raw, &args); err != nil || args == nil {
		return nil, &tool.Error{Code: tool.CodeInvalidInput, Message: "input 必须是对象"}
	}
	if e.preventSelf {
		var id string
		if json.Unmarshal(args["id"], &id) == nil && strings.EqualFold(c.User.ID, id) {
			return nil, &tool.Error{Code: "self_target_not_allowed", Message: "不能通过管家对自己执行此成员操作，请到设置页操作"}
		}
	}
	return args, nil
}
func (e Endpoint) preview(_ context.Context, c tool.Caller, raw json.RawMessage) (tool.Preview, error) {
	args, err := e.arguments(c, raw)
	if err != nil {
		return tool.Preview{}, err
	}
	names := make([]string, 0, len(args))
	for k := range args {
		names = append(names, k)
	}
	sort.Strings(names)
	p := tool.Preview{Label: e.Summary, Summary: e.Summary, Target: e.Page, Sensitive: e.Sensitive, UserFields: e.UserFields, Changes: []tool.Change{}}
	for _, k := range names {
		p.Changes = append(p.Changes, tool.Change{Field: k, After: args[k]})
	}
	for _, f := range e.UserFields {
		p.Changes = append(p.Changes, tool.Change{Field: f.Label, After: "待填写"})
	}
	return p, nil
}
