package libraryfilter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

type Error struct {
	Message string
}

func (e *Error) Error() string { return e.Message }

func Invalid(message string) error { return &Error{Message: message} }

type node struct {
	All   []node          `json:"all"`
	Any   []node          `json:"any"`
	Field string          `json:"field"`
	Op    string          `json:"op"`
	Value json.RawMessage `json:"value"`
}

var operators = []string{"eq", "ne", "contains", "not_contains", "empty", "not_empty", "gt", "gte", "lt", "lte", "regex", "not_regex"}

func Operators() []string { return slices.Clone(operators) }

type Pattern struct{ Field, Value string }

type Plan struct {
	Columns, Values, Predicate string
	Args                       []any
	Patterns                   []Pattern
}

type compiler struct {
	Plan
	names         []string
	count         int
	tracks, admin bool
}

func (p *Plan) Bind(value any) string {
	p.Args = append(p.Args, value)
	return "$" + strconv.Itoa(len(p.Args))
}

func Compile(raw json.RawMessage, tracks, admin bool) (Plan, error) {
	return compile(raw, tracks, admin, true)
}

func compile(raw json.RawMessage, tracks, admin, matchedValues bool) (Plan, error) {
	var root node
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !json.Valid(raw) || d.Decode(&root) != nil {
		return Plan{}, Invalid("where 需要由 all 或 any 组成的条件组")
	}
	c := compiler{tracks: tracks, admin: admin}
	predicate, err := c.group(root, 1)
	if err != nil {
		return Plan{}, err
	}
	c.Predicate = predicate
	var cols, values []string
	for i, name := range c.names {
		f := fields[name]
		col := "f" + strconv.Itoa(i)
		cols = append(cols, f.expression+" AS "+col)
		if !matchedValues {
			continue
		}
		value := col
		if f.kind == "text" || f.kind == "enum" {
			value = "coalesce(" + col + ",'')"
		}
		values = append(values, c.Bind(name)+"::text", value)
	}
	c.Columns = strings.Join(cols, ",")
	c.Values = "jsonb_build_object(" + strings.Join(values, ",") + ")"
	return c.Plan, nil
}

func (c *compiler) group(n node, depth int) (string, error) {
	if depth > 2 {
		return "", Invalid("where 条件组最多两层")
	}
	if (n.All == nil) == (n.Any == nil) || n.Field != "" || n.Op != "" || n.Value != nil {
		return "", Invalid("每组须指定 all 或 any 中的一项")
	}
	items, join := n.All, " AND "
	if n.Any != nil {
		items, join = n.Any, " OR "
	}
	if len(items) == 0 {
		return "", Invalid("条件组不能为空")
	}
	var parts []string
	for _, child := range items {
		var expr string
		var err error
		if child.All != nil || child.Any != nil {
			expr, err = c.group(child, depth+1)
		} else {
			expr, err = c.condition(child)
		}
		if err != nil {
			return "", err
		}
		parts = append(parts, expr)
	}
	return "(" + strings.Join(parts, join) + ")", nil
}

func (c *compiler) condition(n node) (string, error) {
	c.count++
	if c.count > 8 {
		return "", Invalid("where 最多 8 个条件")
	}
	f, ok := fields[n.Field]
	if !ok {
		return "", Invalid(fmt.Sprintf("第 %d 项的字段不适用于此查询", c.count))
	}
	if f.admin && !c.admin {
		return "", Invalid("仅管理员可筛选 " + n.Field)
	}
	if !c.tracks && strings.HasPrefix(n.Field, "track.") {
		return "", Invalid(fmt.Sprintf("第 %d 项 %s 仅适用于曲目查询", c.count, n.Field))
	}
	idx := slices.Index(c.names, n.Field)
	if idx < 0 {
		idx = len(c.names)
		c.names = append(c.names, n.Field)
	}
	col := "f" + strconv.Itoa(idx)
	expr, err := c.compare(f, n, col)
	if err != nil {
		return "", Invalid(fmt.Sprintf("第 %d 项 %s：%s", c.count, n.Field, err.Error()))
	}
	return expr, nil
}

func (c *compiler) compare(f field, n node, col string) (string, error) {
	if n.Op == "empty" || n.Op == "not_empty" {
		if n.Value != nil {
			return "", Invalid("empty/not_empty 不接受 value")
		}
		empty := col + " IS NULL"
		switch f.kind {
		case "text", "enum":
			empty = "nullif(" + col + ",'') IS NULL"
		case "list":
			empty = "coalesce(cardinality(" + col + "),0)=0"
		}
		if n.Op == "not_empty" {
			empty = "NOT (" + empty + ")"
		}
		return empty, nil
	}
	if n.Value == nil || string(n.Value) == "null" {
		return "", Invalid("缺少有效的 value")
	}
	textual := f.kind == "text" || f.kind == "list"
	if !slices.Contains(operators, n.Op) {
		return "", Invalid("比较方式无效")
	}
	switch n.Op {
	case "contains", "not_contains", "regex", "not_regex":
		if !textual {
			return "", Invalid("仅文本可使用包含或正则比较")
		}
	case "gt", "gte", "lt", "lte":
		if f.kind != "number" && f.kind != "time" {
			return "", Invalid("仅数字和时间可比较大小")
		}
	}
	param, err := c.value(f, n)
	if err != nil {
		return "", err
	}
	return comparisonSQL(f, n.Op, col, param), nil
}

func (c *compiler) value(f field, n node) (string, error) {
	switch f.kind {
	case "bool":
		var v bool
		if json.Unmarshal(n.Value, &v) != nil {
			return "", Invalid("需要布尔值")
		}
		return c.Bind(v) + "::boolean", nil
	case "number":
		var v float64
		if json.Unmarshal(n.Value, &v) != nil {
			return "", Invalid("需要有效数字")
		}
		return c.Bind(v) + "::float8", nil
	}
	var v string
	if json.Unmarshal(n.Value, &v) != nil || strings.ContainsRune(v, 0) {
		return "", Invalid("需要不含空字符的字符串")
	}
	if f.kind == "enum" && !slices.Contains(f.enum, v) {
		return "", Invalid("取值须为 " + strings.Join(f.enum, "/"))
	}
	switch {
	case f.kind == "time":
		t, err := time.Parse(time.RFC3339, v)
		if err != nil || t.Year() == 0 {
			return "", Invalid("需要 RFC 3339 时间")
		}
		return c.Bind(t) + "::timestamptz", nil
	case n.Op == "regex" || n.Op == "not_regex":
		if utf8.RuneCountInString(v) > 200 {
			return "", Invalid("正则最多 200 个字符")
		}
		c.Patterns = append(c.Patterns, Pattern{n.Field, v})
	case n.Op == "contains" || n.Op == "not_contains":
		v = "%" + releasesql.EscapeLikePattern(v) + "%"
	}
	return c.Bind(v) + "::text", nil
}

func comparisonSQL(f field, op, col, param string) string {
	textual := f.kind == "text" || f.kind == "list"
	lhs := col
	if f.kind == "list" {
		lhs = "entry"
	}
	var expr string
	switch op {
	case "eq", "ne":
		if textual {
			expr = "lower(" + lhs + ")=lower(" + param + ")"
		} else {
			expr = lhs + "=" + param
		}
	case "contains", "not_contains":
		expr = lhs + " ILIKE " + param + " ESCAPE '~'"
	case "regex", "not_regex":
		expr = lhs + " ~ " + param
	default:
		compare := map[string]string{"gt": ">", "gte": ">=", "lt": "<", "lte": "<="}[op]
		expr = lhs + compare + param
	}
	negative := op == "ne" || op == "not_contains" || op == "not_regex"
	if negative && textual {
		expr = "nullif(" + lhs + ",'') IS NOT NULL AND " + expr
	}
	if f.kind == "list" {
		expr = "EXISTS(SELECT FROM unnest(" + col + ") entry WHERE " + expr + ")"
	}
	if negative {
		expr = "(" + expr + ") IS NOT TRUE"
	}
	return expr
}
