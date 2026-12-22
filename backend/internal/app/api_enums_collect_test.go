package app

import (
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"
)

// 收集器的单元测试：用内存里的两个小包核对每种来源的收集结果，以及看不懂、找不到、登记失效时报错。

// enumSampleFiles 是收集器单元测试用的两个小包：sample 引用 other 的常量。
var enumSampleFiles = map[string]string{
	"internal/other/other.go": `package other

const Remote = "remote"
`,
	"internal/sample/sample.go": `package sample

import "github.com/qlqq/roomusic/backend/internal/other"

type Mode string

const (
	ModeFast Mode = "fast"
	ModeSlow Mode = "slow"
	kindLocal     = "local"
	unrelated     = 1
)

type Item struct {
	Name   string
	State  string
	Layers map[string]int
}

var Names = []string{"alpha", kindLocal}

func assign(x *Item, flag bool) {
	x.State = "ready"
	_ = Item{State: other.Remote}
	_ = Item{"n", "positional", map[string]int{"k3": 3}}
	_ = []Item{{State: "elided"}}
	_ = map[string]Item{"key": {State: "in_map"}}
	_ = Item{Layers: map[string]int{"k1": 1, "k2": 2}}
	state := "local_a"
	if flag {
		state = "local_b"
	}
	_ = state
}

func unknown(x *Item, in string) {
	x.State = in
}

func call() {
	report("a", "first")
	report("b", ([...]string{"i1", "i2"})[0])
	report("c", "pre" + "fix")
}

func report(group, value string) {}

func pair() (string, error) {
	if true {
		return "p1", nil
	}
	return kindLocal, nil
}

func forward() (string, error) { return pair() }

func multi(x *Item) {
	x.State, _ = pair()
}

func multiUnknown(x *Item, m map[string]string) {
	var ok bool
	x.State, ok = m["k"]
	_ = ok
}

func used() {
	v, _ := pair()
	report("d", v)
}

func choose(kind string) {
	switch kind {
	case "c1", "c2":
	case string(ModeFast):
	}
}

const querySQL = ` + "`" + `SELECT CASE WHEN a THEN 'yes' ELSE 'no' END AS answer, 'fixed' AS answer,
 jsonb_build_object('answer',coalesce(x,'jsonb')) FROM t WHERE status IN ('s1','s2') AND status='s3'` + "`" + `

const brokenSQL = ` + "`" + `SELECT CASE WHEN a THEN 'yes' ELSE col END AS answer` + "`" + `

const schema = ` + "`" + `{"properties":{"kind":{"type":"string","enum":["k1","k2"]},"fix":{"type":"object","properties":{"note":{"type":"string"},"kind":{"enum":["f1"]}}}}}` + "`" + `
`,
}

func enumSampleIndex(t *testing.T) *enumIndex {
	t.Helper()
	fileSet := token.NewFileSet()
	var files []backendSource
	for _, relative := range sortedKeys(enumSampleFiles) {
		file, err := parser.ParseFile(fileSet, relative, enumSampleFiles[relative], parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, backendSource{relative: relative, file: file})
	}
	index := newEnumIndex(fileSet, files)
	index.migration = func() (map[string][]string, error) {
		return migrationChecksFromText(`CREATE TABLE things (status text NOT NULL CHECK (status IN ('old','gone')));
ALTER TABLE things DROP CONSTRAINT things_status_check, ADD CONSTRAINT things_status_check CHECK (status = ANY (ARRAY['new'::text,'kept'::text]));
ALTER TABLE things ADD CONSTRAINT things_finished_check CHECK ((status = ANY (ARRAY['new'::text])) = (finished_at IS NOT NULL));
CREATE TABLE devices (kind text CHECK (kind IN ('lan','local')), source text CHECK (source IN ('builtin') OR source ~ '^plugin:'),
 CHECK (kind IN ('lan') AND external_id IS NOT NULL OR kind IN ('local') AND external_id IS NULL), CHECK (source IN ('other') OR kind = 'lan'));`), nil
	}
	return index
}

// TestAPIEnumsCollectsSources 用内存里的小包核对每种来源的收集结果，以及看不懂、找不到、登记失效时报错。
func TestAPIEnumsCollectsSources(t *testing.T) {
	index := enumSampleIndex(t)
	for _, tc := range []struct {
		name     string
		entry    enumEntry
		want     []string
		problems []string // 每条问题须包含的文字，按顺序
	}{
		{"常量按类型", enumEntry{sources: []enumSource{enumConsts{pkg: "sample", typ: "Mode"}}}, []string{"fast", "slow"}, nil},
		{"常量按前缀", enumEntry{sources: []enumSource{enumConsts{pkg: "sample", prefix: "kind"}}}, []string{"local"}, nil},
		{"包级变量的元素与常量", enumEntry{sources: []enumSource{enumVar{"sample", "Names"}}}, []string{"alpha", "local"}, nil},
		{
			"字段赋值、键值与按位置的结构体、省略类型的元素、跨包常量",
			enumEntry{
				sources: []enumSource{enumAssigned{pkg: "sample", field: "State"}},
				covered: map[string]string{"sample.unknown: in": "参数", `sample.multiUnknown: m["k"]`: "映射取值"},
			},
			[]string{"elided", "in_map", "local", "p1", "positional", "ready", "remote"}, nil,
		},
		{"多值赋值取调用的返回值", enumEntry{sources: []enumSource{enumAssigned{pkg: "sample", field: "State", function: "multi"}}}, []string{"local", "p1"}, nil},
		{
			"多值赋值看不懂时报错",
			enumEntry{sources: []enumSource{enumAssigned{pkg: "sample", field: "State", function: "multiUnknown"}}},
			nil, []string{`看不懂的写法 "sample.multiUnknown: m[\"k\"]"`},
		},
		{"限定类型时只看字面量", enumEntry{sources: []enumSource{enumAssigned{pkg: "sample", field: "State", typ: "Item"}}}, []string{"elided", "in_map", "positional", "remote"}, nil},
		{"映射的键", enumEntry{sources: []enumSource{enumAssigned{pkg: "sample", field: "Layers", keys: true}}}, []string{"k1", "k2", "k3"}, nil},
		{"局部变量的全部赋值", enumEntry{sources: []enumSource{enumAssigned{pkg: "sample", field: "state", function: "assign", local: true}}}, []string{"local_a", "local_b"}, nil},
		{
			"调用参数：按条件筛选、数组下标、拼接、多返回值",
			enumEntry{sources: []enumSource{enumArgument{pkg: "sample", callee: "report", n: 1}}},
			[]string{"first", "i1", "i2", "local", "p1", "prefix"}, nil,
		},
		{"调用参数按其他参数筛选", enumEntry{sources: []enumSource{enumArgument{pkg: "sample", callee: "report", n: 1, when: map[int]string{0: `"a"`}}}}, []string{"first"}, nil},
		{"返回值跟随 return f()", enumEntry{sources: []enumSource{enumReturned{pkg: "sample", function: "forward"}}}, []string{"local", "p1"}, nil},
		{"switch 的 case", enumEntry{sources: []enumSource{enumCase{pkg: "sample", function: "choose", tag: "kind"}}}, []string{"c1", "c2", "fast"}, nil},
		{"SQL 的 IN 与等号", enumEntry{sources: []enumSource{enumSQL{pkg: "sample", function: "querySQL", column: "status"}}}, []string{"s1", "s2", "s3"}, nil},
		{"SQL 的 CASE、AS 与 jsonb 键", enumEntry{sources: []enumSource{enumSQL{pkg: "sample", function: "querySQL", alias: "answer"}}}, []string{"fixed", "jsonb", "no", "yes"}, nil},
		{"SQL 的非字面量分支要登记", enumEntry{sources: []enumSource{enumSQL{pkg: "sample", function: "brokenSQL", alias: "answer"}}}, []string{"yes"}, []string{"看不懂的写法 \"sample.brokenSQL: SQL ELSE col\""}},
		{"JSON Schema 的 enum", enumEntry{sources: []enumSource{enumSchema{pkg: "sample", constant: "schema", property: "kind"}}}, []string{"f1", "k1", "k2"}, nil},
		{"JSON Schema 限定上级属性、扫描字面量", enumEntry{sources: []enumSource{enumSchema{pkg: "sample", parent: "fix", property: "kind"}}}, []string{"f1"}, nil},
		{"迁移约束取最后一次定义", enumEntry{sources: []enumSource{enumCheck{"things", "status"}}}, []string{"kept", "new"}, nil},
		{"迁移约束带别的条件时不算取值清单", enumEntry{sources: []enumSource{enumCheck{"devices", "kind"}}}, []string{"lan", "local"}, nil},
		{"迁移约束 OR 同一列仍算，OR 另一列不算", enumEntry{sources: []enumSource{enumCheck{"devices", "source"}}}, []string{"builtin"}, nil},
		{"排除项", enumEntry{sources: []enumSource{enumConsts{pkg: "sample", typ: "Mode"}}, exclude: map[string]string{"slow": "原因"}}, []string{"fast"}, nil},
		{
			"看不懂的写法未登记时报错",
			enumEntry{sources: []enumSource{enumAssigned{pkg: "sample", field: "State", function: "unknown"}}},
			nil, []string{"看不懂的写法 \"sample.unknown: in\""},
		},
		{
			"登记失效与排除项消失时报错",
			enumEntry{
				sources: []enumSource{enumConsts{pkg: "sample", typ: "Mode"}},
				exclude: map[string]string{"gone": "原因"},
				covered: map[string]string{"sample.assign: x": "原因"},
			},
			[]string{"fast", "slow"}, []string{"covered 登记的写法 \"sample.assign: x\" 已经不在来源里", "exclude 登记的 \"gone\" 已经不在来源里"},
		},
		{"找不到包", enumEntry{sources: []enumSource{enumConsts{pkg: "missing", typ: "Mode"}}}, nil, []string{"找不到包 missing"}},
		{"找不到函数", enumEntry{sources: []enumSource{enumReturned{pkg: "sample", function: "absent"}}}, nil, []string{"名为 absent 的函数有 0 个"}},
		{"找不到类型", enumEntry{sources: []enumSource{enumConsts{pkg: "sample", typ: "Absent"}}}, nil, []string{"没有类型 Absent"}},
		{"找不到限定的函数", enumEntry{sources: []enumSource{enumCase{pkg: "sample", function: "absent", tag: "kind"}}}, nil, []string{"没有函数 absent"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values, _, problems := collectEnum(index, tc.entry)
			if !slices.Equal(values, tc.want) {
				t.Errorf("取值 %q，应为 %q", values, tc.want)
			}
			if len(problems) < len(tc.problems) {
				t.Fatalf("问题 %q，应包含 %q", problems, tc.problems)
			}
			for i, want := range tc.problems {
				if !strings.Contains(problems[i], want) {
					t.Errorf("问题 %q，第 %d 条应包含 %q", problems, i+1, want)
				}
			}
			if len(tc.problems) == 0 && len(problems) > 0 {
				t.Errorf("不应有问题：%q", problems)
			}
		})
	}
}
