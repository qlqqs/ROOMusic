// Package apitools 为管家提供具名接口目录与预览，并按主路由的访问规则发现和调用实例内接口。
package apitools

import (
	"encoding/json"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

// Endpoint 的路径参数来自模板，GET 的其余参数进入查询，其他方法默认进入 JSON 请求体。
type Endpoint struct {
	Tool        string `json:"tool"`
	Method      string `json:"-"`
	Pattern     string `json:"-"`
	Action      string `json:"-"`
	Icon        string `json:"-"`
	targetKind  string
	targetField string
	Summary     string           `json:"summary"`
	Page        string           `json:"page"`
	Input       json.RawMessage  `json:"input_schema"`
	Write       bool             `json:"write"`
	Revertible  bool             `json:"revertible"`
	Sensitive   bool             `json:"sensitive"`
	UserFields  []tool.UserField `json:"user_fields"`
	Redact      []string         `json:"-"`
	ModelSafe   bool             `json:"-"`
	Query       []string         `json:"-"`
	preventSelf bool
	paginated   bool

	actionEn, summaryEn, pageEn string
}

type access int

const (
	read access = iota
	write
	reversible
	sensitive
)

type field struct {
	name     string
	schema   json.RawMessage
	required bool
}

const (
	text          = `{"type":"string"}`
	integer       = `{"type":"integer"}`
	boolean       = `{"type":"boolean"}`
	stringsSchema = `{"type":"array","items":{"type":"string"}}`
)

func required(name, schema string) field { return field{name, json.RawMessage(schema), true} }
func optional(name, schema string) field { return field{name, json.RawMessage(schema), false} }

func endpoint(route, name string, summary, page i18n.Text, policy access, fields ...field) Endpoint {
	method, path, _ := strings.Cut(route, " ")
	props := map[string]json.RawMessage{}
	requiredNames := []string{}
	for _, part := range strings.Split(path, "/") {
		if strings.HasPrefix(part, "{") {
			fields = append(fields, required(strings.Trim(part, "{}"), `{"type":"string","minLength":1}`))
		}
	}
	for _, f := range fields {
		props[f.name] = f.schema
		if f.required {
			requiredNames = append(requiredNames, f.name)
		}
	}
	schema, err := json.Marshal(map[string]any{"type": "object", "additionalProperties": false, "properties": props, "required": requiredNames})
	if err != nil {
		panic(err)
	}
	paginated := policy == read && method == "GET" && props["page"] != nil && props["page_size"] != nil
	return Endpoint{paginated: paginated, Tool: "api_" + name, Method: method, Pattern: "/api/v1/" + path, Summary: summary.Zh, summaryEn: summary.En, Page: page.Zh, pageEn: page.En, Input: schema, Write: policy != read, Revertible: policy == reversible, Sensitive: policy == sensitive, ModelSafe: true, UserFields: []tool.UserField{}}
}
func (e Endpoint) redact(paths ...string) Endpoint        { e.Redact = paths; return e }
func (e Endpoint) user(fields ...tool.UserField) Endpoint { e.UserFields = fields; return e }
func (e Endpoint) otherMember() Endpoint                  { e.preventSelf = true; return e }
func (e Endpoint) query(names ...string) Endpoint         { e.Query = names; return e }
func (e Endpoint) availableToModel() bool                 { return e.ModelSafe || e.Write }
func (e Endpoint) unsafeOutput() Endpoint                 { e.ModelSafe = false; return e }

func (e Endpoint) action(label i18n.Text, icon string) Endpoint {
	e.Action, e.actionEn, e.Icon = label.Zh, label.En, icon
	return e
}

func (e Endpoint) on(kind, field string) Endpoint {
	e.targetKind, e.targetField = kind, field
	return e
}
