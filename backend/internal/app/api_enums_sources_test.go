package app

import (
	"fmt"
	"go/ast"
	"go/types"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// 取值来源的种类与按名称汇总：enumEntry 描述一个名称的来源，各 enum… 类型按语法树收集字面量，collectEnum 检查并汇总。
// 按文本解析 SQL、JSON Schema 与迁移约束的来源在 api_enums_text_test.go。

// enumEntry 是一个对外名称的取值来源。
type enumEntry struct {
	sources []enumSource
	// exclude 是来源里有、但这个字段不会给出的取值，各写理由；取值在来源里消失时失败。
	exclude map[string]string
	// covered 登记来源里看不懂的写法（“包.函数: 表达式”），各写由哪个来源补上；写法消失时失败。
	covered map[string]string
}

// enumSource 收集一组取值；found 是取值及其位置，unknown 是看不懂的写法（“包.函数: 表达式” → 位置）。
type enumSource interface {
	describe() string
	collect(index *enumIndex) (found []enumValue, unknown map[string]string, err error)
}

type enumValue struct {
	value    string
	position string
}

// enumFunc 直接调用已有的取值函数。
type enumFunc struct {
	name   string
	values func() []string
}

func (source enumFunc) describe() string { return source.name + "()" }

func (source enumFunc) collect(*enumIndex) ([]enumValue, map[string]string, error) {
	var found []enumValue
	for _, value := range source.values() {
		found = append(found, enumValue{value: value, position: source.name + "()"})
	}
	return found, nil, nil
}

// enumConsts 读一个包里某类型（typ）或某名称前缀（prefix）的全部常量。
type enumConsts struct {
	pkg, typ, prefix string
}

func (source enumConsts) describe() string {
	if source.typ != "" {
		return source.pkg + " 类型 " + source.typ + " 的常量"
	}
	return source.pkg + " 常量 " + source.prefix + "*"
}

func (source enumConsts) collect(index *enumIndex) ([]enumValue, map[string]string, error) {
	pkg, err := index.pkg(source.pkg)
	if err != nil {
		return nil, nil, err
	}
	if source.typ != "" && !pkg.types[source.typ] {
		return nil, nil, fmt.Errorf("包 %s 里没有类型 %s", source.pkg, source.typ)
	}
	result := &resolution{}
	for _, name := range sortedKeys(pkg.constants) {
		constant := pkg.constants[name]
		if (source.typ != "" && constant.typ != source.typ) || (source.prefix != "" && !strings.HasPrefix(name, source.prefix)) {
			continue
		}
		enumScope{index: index, file: constant.file, visiting: map[ast.Node]bool{}}.resolveConst(constant, result)
	}
	return result.values, result.unknown, nil
}

// enumVar 读包级变量或常量的值（切片字面量取每个元素）。
type enumVar struct {
	pkg, name string
}

func (source enumVar) describe() string { return source.pkg + "." + source.name }

func (source enumVar) collect(index *enumIndex) ([]enumValue, map[string]string, error) {
	pkg, err := index.pkg(source.pkg)
	if err != nil {
		return nil, nil, err
	}
	value := pkg.variables[source.name]
	if value == nil {
		value = pkg.constants[source.name]
	}
	if value == nil {
		return nil, nil, fmt.Errorf("包 %s 里没有 %s", source.pkg, source.name)
	}
	result := &resolution{}
	enumScope{index: index, file: value.file, visiting: map[ast.Node]bool{}}.resolveConst(value, result)
	return result.values, result.unknown, nil
}

// enumAssigned 收集包里赋给某字段的取值：x.F = v、T{F: v}，以及映射字面量里的 "f": v。
// typ 限定结构体字面量的类型（这时不看 x.F = v），function 限定所在函数，keys 表示取映射字面量的键。
type enumAssigned struct {
	pkg, field, typ, function string
	keys                      bool
	local                     bool   // field 是函数里的局部变量名（配合 function 用）
	receiver                  string // 只看 x.F = v，且 x 的原文匹配这个正则
}

func (source enumAssigned) describe() string {
	text := source.pkg + " 字段 " + source.field
	if source.typ != "" {
		text += "（" + source.typ + "）"
	}
	if source.function != "" {
		text += "，函数 " + source.function
	}
	if source.receiver != "" {
		text += "，赋值对象 " + source.receiver
	}
	return text
}

func (source enumAssigned) collect(index *enumIndex) ([]enumValue, map[string]string, error) {
	result := &resolution{}
	matched := 0
	err := eachFunction(index, source.pkg, source.function, func(scope enumScope, body ast.Node) {
		elided := map[*ast.CompositeLit]string{} // 省略类型的元素字面量 → 外层给出的元素类型
		ast.Inspect(body, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.CompositeLit:
				elementType := ""
				switch outer := node.Type.(type) {
				case *ast.ArrayType:
					elementType = compositeTypeName(outer.Elt)
				case *ast.MapType:
					elementType = compositeTypeName(outer.Value)
				case nil:
					elementType = elided[node]
				}
				for _, element := range node.Elts {
					if pair, ok := element.(*ast.KeyValueExpr); ok {
						element = pair.Value
					}
					if inner, ok := element.(*ast.CompositeLit); ok && inner.Type == nil {
						elided[inner] = elementType
					}
				}
			}
			return true
		})
		ast.Inspect(body, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				if source.typ != "" {
					// 不做类型推断，限定类型时只看结构体字面量。
					return true
				}
				for i, left := range node.Lhs {
					name := ""
					switch left := left.(type) {
					case *ast.SelectorExpr:
						if source.receiver == "" || regexp.MustCompile(source.receiver).MatchString(types.ExprString(left.X)) {
							name = left.Sel.Name
						}
					case *ast.Ident:
						if source.local {
							name = left.Name
						}
					}
					if name != source.field {
						continue
					}
					matched++
					if len(node.Lhs) == len(node.Rhs) {
						source.value(scope, node.Rhs[i], result)
					} else if call, ok := node.Rhs[0].(*ast.CallExpr); !ok || !scope.resolveCall(call, i, result) {
						// a, b = f()：取 f 的第 i 个返回值；其他多值写法（映射取值、类型断言等）看不懂。
						result.fail(scope, node.Rhs[0])
					}
				}
			case *ast.CompositeLit:
				if source.receiver != "" {
					return true
				}
				typeName := compositeTypeName(node.Type)
				if node.Type == nil {
					typeName = elided[node]
				}
				if source.typ != "" && typeName != source.typ {
					return true
				}
				for i, element := range node.Elts {
					pair, ok := element.(*ast.KeyValueExpr)
					if !ok {
						// 不写字段名的结构体字面量按字段顺序对应。
						if fields := scope.structFields(node.Type); i < len(fields) && fields[i] == source.field && node.Type != nil {
							matched++
							source.value(scope, element, result)
						}
						continue
					}
					key := ""
					switch k := pair.Key.(type) {
					case *ast.Ident:
						key = k.Name
					case *ast.BasicLit:
						key, _ = strconv.Unquote(k.Value)
					}
					if key == source.field {
						matched++
						source.value(scope, pair.Value, result)
					}
				}
			}
			return true
		})
	})
	if err != nil {
		return nil, nil, err
	}
	if matched == 0 {
		return nil, nil, fmt.Errorf("%s 没有找到任何赋值", source.describe())
	}
	return result.values, result.unknown, nil
}

func (source enumAssigned) value(scope enumScope, value ast.Expr, result *resolution) {
	if literal, ok := value.(*ast.CompositeLit); ok && source.keys {
		if _, isMap := literal.Type.(*ast.MapType); isMap {
			for _, element := range literal.Elts {
				scope.resolve(element.(*ast.KeyValueExpr).Key, result)
			}
			return
		}
	}
	scope.resolve(value, result)
}

// structFields 给出字面量类型（本包或引入的包里的结构体）按顺序的字段名。
func (scope enumScope) structFields(expression ast.Expr) []string {
	switch expression := expression.(type) {
	case *ast.Ident:
		return scope.file.pkg.structs[expression.Name]
	case *ast.SelectorExpr:
		if packageName, ok := expression.X.(*ast.Ident); ok {
			if pkg := scope.index.packages[scope.file.imports[packageName.Name]]; pkg != nil {
				return pkg.structs[expression.Sel.Name]
			}
		}
	}
	return nil
}

func compositeTypeName(expression ast.Expr) string {
	switch expression := expression.(type) {
	case *ast.Ident:
		return expression.Name
	case *ast.SelectorExpr:
		return expression.Sel.Name
	}
	return ""
}

// enumArgument 收集包里调用某函数（或方法）时第 n 个参数的取值。
// when 只取另一个参数写成指定表达式的调用（参数序号 → 表达式原文）。
type enumArgument struct {
	pkg, callee string
	n           int
	function    string
	when        map[int]string
}

func (source enumArgument) describe() string {
	text := fmt.Sprintf("%s 调用 %s 的第 %d 个参数", source.pkg, source.callee, source.n+1)
	if source.function != "" {
		text += "，函数 " + source.function
	}
	for _, i := range slices.Sorted(maps.Keys(source.when)) {
		text += fmt.Sprintf("，第 %d 个参数为 %s", i+1, source.when[i])
	}
	return text
}

func (source enumArgument) collect(index *enumIndex) ([]enumValue, map[string]string, error) {
	result := &resolution{}
	matched := 0
	err := eachFunction(index, source.pkg, source.function, func(scope enumScope, body ast.Node) {
		ast.Inspect(body, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || calleeName(call.Fun) != source.callee {
				return true
			}
			for i, text := range source.when {
				if i >= len(call.Args) || types.ExprString(call.Args[i]) != text {
					return true
				}
			}
			matched++
			for i, argument := range call.Args {
				if i == source.n {
					scope.resolve(argument, result)
				}
			}
			return true
		})
	})
	if err != nil {
		return nil, nil, err
	}
	if matched == 0 {
		return nil, nil, fmt.Errorf("%s 没有找到任何调用", source.describe())
	}
	return result.values, result.unknown, nil
}

func calleeName(fun ast.Expr) string {
	switch fun := fun.(type) {
	case *ast.Ident:
		return fun.Name
	case *ast.SelectorExpr:
		return fun.Sel.Name
	case *ast.IndexExpr:
		return calleeName(fun.X)
	}
	return ""
}

// enumReturned 收集包里某函数第 n 个返回值的取值。
type enumReturned struct {
	pkg, function string
	n             int
}

func (source enumReturned) describe() string {
	return fmt.Sprintf("%s 函数 %s 的第 %d 个返回值", source.pkg, source.function, source.n+1)
}

func (source enumReturned) collect(index *enumIndex) ([]enumValue, map[string]string, error) {
	pkg, err := index.pkg(source.pkg)
	if err != nil {
		return nil, nil, err
	}
	functions := pkg.functions[source.function]
	if len(functions) != 1 {
		return nil, nil, fmt.Errorf("包 %s 里名为 %s 的函数有 %d 个", source.pkg, source.function, len(functions))
	}
	result := &resolution{}
	returns(enumScope{index: index, file: functions[0].file, function: functions[0], visiting: map[ast.Node]bool{}}, source.n, result)
	return result.values, result.unknown, nil
}

// enumCase 收集包里 switch tag 的 case 取值（tag 是 switch 表达式原文）：发出的值先经这个 switch 放行时用它补上。
type enumCase struct {
	pkg, function, tag string
}

func (source enumCase) describe() string {
	return fmt.Sprintf("%s 函数 %s 里 switch %s 的 case", source.pkg, source.function, source.tag)
}

func (source enumCase) collect(index *enumIndex) ([]enumValue, map[string]string, error) {
	result := &resolution{}
	matched := 0
	err := eachFunction(index, source.pkg, source.function, func(scope enumScope, body ast.Node) {
		ast.Inspect(body, func(node ast.Node) bool {
			statement, ok := node.(*ast.SwitchStmt)
			if !ok || statement.Tag == nil || types.ExprString(statement.Tag) != source.tag {
				return true
			}
			matched++
			for _, clause := range statement.Body.List {
				for _, value := range clause.(*ast.CaseClause).List {
					scope.resolve(value, result)
				}
			}
			return true
		})
	})
	if err != nil {
		return nil, nil, err
	}
	if matched == 0 {
		return nil, nil, fmt.Errorf("%s 没有找到", source.describe())
	}
	return result.values, result.unknown, nil
}

// eachFunction 在包里（限定 function 时只在该函数里）逐个顶层声明调用 visit；path 以 /... 结尾时包括全部子包，为 ... 时是全部包。
func eachFunction(index *enumIndex, path, function string, visit func(scope enumScope, body ast.Node)) error {
	var files []*enumFile
	if path == "..." {
		for _, name := range sortedKeys(index.packages) {
			files = append(files, index.packages[name].files...)
		}
	} else if root, subtree := strings.CutSuffix(path, "/..."); subtree {
		for _, name := range sortedKeys(index.packages) {
			if name == root || strings.HasPrefix(name, root+"/") {
				files = append(files, index.packages[name].files...)
			}
		}
		if len(files) == 0 {
			return fmt.Errorf("找不到包 %s", path)
		}
	} else {
		pkg, err := index.pkg(path)
		if err != nil {
			return err
		}
		files = pkg.files
	}
	found := false
	for _, file := range files {
		for _, declaration := range file.file.Decls {
			name := declarationName(declaration)
			scope := enumScope{index: index, file: file, visiting: map[ast.Node]bool{}, declared: name}
			if function != "" && name != function && !strings.HasSuffix(name, "."+function) {
				continue
			}
			if funcDecl, ok := declaration.(*ast.FuncDecl); ok {
				scope.function = &enumFunction{name: name, decl: funcDecl, file: file}
			}
			found = true
			visit(scope, declaration)
		}
	}
	if !found {
		return fmt.Errorf("包 %s 里没有函数 %s", path, function)
	}
	return nil
}

// collectEnum 算出一个名称的取值；problems 是来源错误、未登记的看不懂写法与失效的排除项。
func collectEnum(index *enumIndex, entry enumEntry) (values []string, positions map[string][]string, problems []string) {
	positions = map[string][]string{}
	unknown := map[string]string{}
	for _, source := range entry.sources {
		found, sourceUnknown, err := source.collect(index)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		if len(found) == 0 && len(sourceUnknown) == 0 {
			problems = append(problems, source.describe()+" 收到 0 个取值")
		}
		for _, value := range found {
			positions[value.value] = append(positions[value.value], value.position)
		}
		for key, position := range sourceUnknown {
			unknown[key] = position
		}
	}
	for _, key := range sortedKeys(unknown) {
		if _, ok := entry.covered[key]; !ok {
			problems = append(problems, fmt.Sprintf("看不懂的写法 %q（%s）：改成字面量或常量，或在 covered 登记由哪个来源补上", key, unknown[key]))
		}
	}
	for _, key := range sortedKeys(entry.covered) {
		if _, ok := unknown[key]; !ok {
			problems = append(problems, fmt.Sprintf("covered 登记的写法 %q 已经不在来源里：从名单里删掉", key))
		}
	}
	for _, value := range sortedKeys(entry.exclude) {
		if _, ok := positions[value]; !ok {
			problems = append(problems, fmt.Sprintf("exclude 登记的 %q 已经不在来源里：从名单里删掉", value))
		}
		delete(positions, value)
	}
	values = sortedKeys(positions)
	if len(values) == 0 && len(problems) == 0 {
		problems = append(problems, "没有任何取值")
	}
	return values, positions, problems
}
