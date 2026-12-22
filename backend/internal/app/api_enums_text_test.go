package app

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// 按文本取值的来源：SQL 片段里的 IN、等号、CASE 与列别名，JSON Schema 的 enum，迁移里的 CHECK 约束。

// enumSQL 从包里（限定 function 时只在该函数里）的 SQL 文本取值：
// column 非空时取 “column IN ('a','b')” 与 “column='a'”，否则取 alias 列的 'a' AS alias 与 CASE … THEN 'a' … ELSE 'b' END。
type enumSQL struct {
	pkg, function, column, alias string
}

func (source enumSQL) describe() string {
	text := source.pkg
	if source.function != "" {
		text += " 函数 " + source.function
	}
	if source.column != "" {
		return text + " SQL 条件 " + source.column + " IN (…)"
	}
	return text + " SQL 列 " + source.alias
}

var (
	sqlQuoted    = regexp.MustCompile(`'([^']*)'`)
	sqlCaseToken = regexp.MustCompile(`(?i)\b(CASE|END|THEN|ELSE)\b\s*(?:('[^']*')|([^\s,)]*))`)
)

func (source enumSQL) collect(index *enumIndex) ([]enumValue, map[string]string, error) {
	var found []enumValue
	unknown := map[string]string{}
	err := eachFunction(index, source.pkg, source.function, func(scope enumScope, body ast.Node) {
		// 字符串拼接先折叠（与写表测试同一套），一段 SQL 拆在几行常量里也能整体看。
		var visit func(ast.Node) bool
		visit = func(node ast.Node) bool {
			expression, ok := node.(ast.Expr)
			if !ok {
				return true
			}
			if binary, isBinary := expression.(*ast.BinaryExpr); isBinary && binary.Op != token.ADD {
				return true
			}
			if _, isBinary := expression.(*ast.BinaryExpr); !isBinary {
				if literal, isLiteral := expression.(*ast.BasicLit); !isLiteral || literal.Kind != token.STRING {
					return true
				}
			}
			parts := flattenConcat(expression, nil)
			for _, part := range parts {
				if part.expression != nil {
					ast.Inspect(part.expression, visit)
				}
			}
			first := slices.IndexFunc(parts, func(part stringPart) bool { return part.literal != nil })
			if first < 0 {
				return false
			}
			text := joinParts(parts)
			position := index.position(parts[first].literal)
			if source.column != "" {
				for _, values := range sqlColumnValues(text, source.column) {
					for _, value := range values {
						found = append(found, enumValue{value: value, position: position})
					}
				}
				return false
			}
			values, branches := sqlCaseValues(text, source.alias)
			if source.alias != "" {
				values = append(values, sqlAliasValues(text, source.alias)...)
			}
			for _, value := range values {
				found = append(found, enumValue{value: value, position: position})
			}
			for _, branch := range branches {
				unknown[scope.file.pkg.path+"."+scope.where()+": SQL "+branch] = position
			}
			return false
		}
		ast.Inspect(body, visit)
	})
	if err != nil {
		return nil, nil, err
	}
	return found, unknown, nil
}

// sqlColumnValues 找出文本里 column IN ('a','b') 与 column='a' 的取值，每处一组。
func sqlColumnValues(text, column string) [][]string {
	pattern := regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_])` + regexp.QuoteMeta(column) + `\s*(?:IN\s*\(((?:\s*'[^']*'\s*,?)+)\)|=\s*('[^']*'))`)
	var groups [][]string
	for _, match := range pattern.FindAllStringSubmatch(text, -1) {
		var values []string
		for _, quoted := range sqlQuoted.FindAllStringSubmatch(match[1]+match[2], -1) {
			values = append(values, quoted[1])
		}
		groups = append(groups, values)
	}
	return groups
}

// sqlAliasValues 找出 'x' AS alias、'x'::text AS alias 写法的字面量列，以及 jsonb 键 alias 的字面量值。
func sqlAliasValues(text, alias string) []string {
	var values []string
	for _, match := range regexp.MustCompile(`'([^']*)'(?:::[a-z]+)?\s+AS\s+`+regexp.QuoteMeta(alias)+`\b`).FindAllStringSubmatch(text, -1) {
		values = append(values, match[1])
	}
	// jsonb_build_object 里的 'alias','x' 与 'alias',coalesce(…,'x')。
	for _, match := range regexp.MustCompile(`'`+regexp.QuoteMeta(alias)+`'\s*,\s*(?:coalesce\([^,()]+,\s*)?'([^']*)'`).FindAllStringSubmatch(text, -1) {
		values = append(values, match[1])
	}
	return values
}

// sqlCaseValues 找出以 “END AS alias”（或 'alias',CASE … END 的 jsonb 键）结尾的 CASE 里 THEN 与 ELSE 后的字面量，alias 为空时取全部最外层 CASE；
// 不是字面量的分支放进 unknown。
func sqlCaseValues(text, alias string) (values, unknown []string) {
	ends := regexp.MustCompile(`(?i)\bEND\s*(?:\)\s*)?(?:AS\s+)?`+regexp.QuoteMeta(alias)+`\b`).FindAllStringIndex(text, -1)
	keyed := regexp.MustCompile(`'`+regexp.QuoteMeta(alias)+`'\s*,\s*CASE\b`).FindAllStringIndex(text, -1)
	tokens := sqlCaseToken.FindAllStringSubmatchIndex(text, -1)
	// 从每个结尾往前找配对的 CASE，取同一层的 THEN 与 ELSE 字面量。
	takeCase := func(endToken int) {
		depth := 0
		var level []string
		for i := endToken; i >= 0; i-- {
			word := strings.ToUpper(text[tokens[i][2]:tokens[i][3]])
			switch word {
			case "END":
				depth++
			case "CASE":
				depth--
				if depth == 0 {
					values = append(values, level...)
					return
				}
			default:
				if depth == 1 && tokens[i][4] >= 0 {
					quoted := text[tokens[i][4]:tokens[i][5]]
					level = append(level, quoted[1:len(quoted)-1])
				} else if depth == 1 {
					unknown = append(unknown, word+" "+text[tokens[i][6]:tokens[i][7]])
				}
			}
		}
	}
	if alias == "" {
		// 不限定列名：取文本里每个最外层 CASE。
		depth := 0
		for i, token := range tokens {
			switch strings.ToUpper(text[token[2]:token[3]]) {
			case "CASE":
				depth++
			case "END":
				depth--
				if depth == 0 {
					takeCase(i)
				}
			}
		}
		return values, unknown
	}
	for _, end := range ends {
		for i := len(tokens) - 1; i >= 0; i-- {
			if tokens[i][2] == end[0] {
				takeCase(i)
				break
			}
		}
	}
	for _, key := range keyed {
		// 从键后的 CASE 往后找配对的 END。
		depth := 0
		for i, token := range tokens {
			if token[2] < key[1]-4 {
				continue
			}
			word := strings.ToUpper(text[token[2]:token[3]])
			if word == "CASE" {
				depth++
			} else if word == "END" {
				depth--
				if depth == 0 {
					takeCase(i)
					break
				}
			}
		}
	}
	return values, unknown
}

// enumSchema 读 JSON Schema 文本中属性 property 的 enum 取值，每处属性都算。constant 非空时只读包里这个常量；
// 为空时读包里每一段字符串字面量（同一合同在几个包里各写一份时用）。parent 非空时只取 parent 对象下的 property。
type enumSchema struct {
	pkg, constant, parent, property string
}

func (source enumSchema) describe() string {
	where := "字符串字面量"
	if source.constant != "" {
		where = "常量 " + source.constant
	}
	property := source.property
	if source.parent != "" {
		property = source.parent + "." + property
	}
	return fmt.Sprintf("%s %s 里属性 %s 的 enum", source.pkg, where, property)
}

func (source enumSchema) collect(index *enumIndex) ([]enumValue, map[string]string, error) {
	var texts []enumValue
	if source.constant != "" {
		pkg, err := index.pkg(source.pkg)
		if err != nil {
			return nil, nil, err
		}
		constant := pkg.constants[source.constant]
		if constant == nil {
			return nil, nil, fmt.Errorf("包 %s 里没有常量 %s", source.pkg, source.constant)
		}
		result := &resolution{}
		enumScope{index: index, file: constant.file, visiting: map[ast.Node]bool{}}.resolveConst(constant, result)
		if len(result.values) != 1 {
			return nil, result.unknown, fmt.Errorf("%s 不是一段字符串", source.describe())
		}
		texts = result.values
	} else {
		err := eachFunction(index, source.pkg, "", func(scope enumScope, body ast.Node) {
			ast.Inspect(body, func(node ast.Node) bool {
				if literal, ok := node.(*ast.BasicLit); ok && literal.Kind == token.STRING {
					if text, err := strconv.Unquote(literal.Value); err == nil {
						texts = append(texts, enumValue{value: text, position: index.position(literal)})
					}
				}
				return true
			})
		})
		if err != nil {
			return nil, nil, err
		}
	}
	property := `"` + regexp.QuoteMeta(source.property) + `"\s*:\s*\{[^{}]*?"enum"\s*:\s*\[([^\]]*)\]`
	if source.parent != "" {
		// parent 对象的 properties 里，property 之前的兄弟属性都是不含嵌套对象的一层。
		property = `"` + regexp.QuoteMeta(source.parent) + `"\s*:\s*\{[^{}]*?"properties"\s*:\s*\{(?:\s*"[^"]+"\s*:\s*\{[^{}]*\}\s*,)*\s*` + property
	}
	pattern := regexp.MustCompile(property)
	var found []enumValue
	for _, text := range texts {
		for _, match := range pattern.FindAllStringSubmatch(text.value, -1) {
			var values []string
			if err := json.Unmarshal([]byte("["+match[1]+"]"), &values); err != nil {
				return nil, nil, fmt.Errorf("%s：%w", source.describe(), err)
			}
			for _, value := range values {
				found = append(found, enumValue{value: value, position: text.position})
			}
		}
	}
	return found, nil, nil
}

// enumCheck 读迁移里 table.column 的 CHECK (column IN (…)) 约束（按迁移顺序取最后一次定义）。
type enumCheck struct {
	table, column string
}

func (source enumCheck) describe() string {
	return "迁移约束 " + source.table + "." + source.column
}

func (source enumCheck) collect(index *enumIndex) ([]enumValue, map[string]string, error) {
	checks, err := index.migration()
	if err != nil {
		return nil, nil, err
	}
	values, ok := checks[source.table+"."+source.column]
	if !ok {
		return nil, nil, fmt.Errorf("迁移里没有 %s.%s 的 CHECK (… IN (…)) 约束", source.table, source.column)
	}
	var found []enumValue
	for _, value := range values {
		found = append(found, enumValue{value: value, position: "migrations: " + source.table + "." + source.column})
	}
	return found, nil, nil
}

var (
	migrationStatementTable = regexp.MustCompile(`(?is)^\s*(?:CREATE\s+(?:UNLOGGED\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?|ALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?(?:ONLY\s+)?)([a-z_][a-z0-9_.]*)`)
	migrationCheckIn        = regexp.MustCompile(`(?is)CHECK\s*\(\s*\(?\s*([a-z_][a-z0-9_]*)\s*\)?\s*IN\s*\(((?:\s*'[^']*'\s*(?:::\s*text\s*)?,?)+)\)`)
	migrationCheckAny       = regexp.MustCompile(`(?is)CHECK\s*\(\s*\(?\s*([a-z_][a-z0-9_]*)\s*\)?\s*=\s*ANY\s*\(\s*\(?\s*ARRAY\s*\[((?:\s*'[^']*'\s*(?:::\s*text\s*)?,?)+)\]`)
)

// migrationChecks 按迁移顺序读出每个 table.column 的 CHECK 取值。
func migrationChecks(directory string) (map[string][]string, error) {
	names, err := filepath.Glob(filepath.Join(directory, "*.sql"))
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	var text strings.Builder
	for _, name := range names {
		if strings.HasSuffix(name, ".down.sql") {
			continue
		}
		content, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		text.Write(content)
		text.WriteString(";\n")
	}
	return migrationChecksFromText(text.String()), nil
}

// migrationChecksFromText 按语句顺序读 CHECK 约束，同一列后出现的定义覆盖前面的。
func migrationChecksFromText(content string) map[string][]string {
	checks := map[string][]string{}
	for _, statement := range strings.Split(sqlComment.ReplaceAllString(content, " "), ";") {
		table := migrationStatementTable.FindStringSubmatch(statement)
		if table == nil {
			continue
		}
		for _, pattern := range []*regexp.Regexp{migrationCheckIn, migrationCheckAny} {
			for _, match := range pattern.FindAllStringSubmatch(statement, -1) {
				var values []string
				for _, quoted := range sqlQuoted.FindAllStringSubmatch(match[2], -1) {
					values = append(values, quoted[1])
				}
				checks[tableName(table[1])+"."+strings.ToLower(match[1])] = values
			}
		}
	}
	return checks
}
