package app

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strconv"
	"strings"
)

// 源码索引与表达式求值：把 backend 源码按包整理（enumIndex），再把表达式求成可能的字符串取值（enumScope.resolve），
// 看不懂的写法记进 resolution.unknown。

// enumIndex 是按包整理的源码：包路径相对 backend/internal（cmd 下为 cmd/…）。
type enumIndex struct {
	fileSet   *token.FileSet
	packages  map[string]*enumPackage
	migration func() (map[string][]string, error)
}

type enumPackage struct {
	path      string
	files     []*enumFile
	constants map[string]*enumConst
	variables map[string]*enumConst // 包级 var，只用于初值是字面量的情形
	types     map[string]bool
	structs   map[string][]string        // 结构体类型 → 按顺序的字段名，用于不写字段名的字面量
	functions map[string][]*enumFunction // 函数名，方法同时按“接收者.方法”与方法名登记
}

type enumFile struct {
	file    *ast.File
	pkg     *enumPackage
	imports map[string]string // 本文件里的包名 → 包路径
}

type enumConst struct {
	name  string
	typ   string // 声明里写的类型名，未写时取转换的类型名
	value ast.Expr
	file  *enumFile
}

type enumFunction struct {
	name string // 函数名或“接收者.方法”
	decl *ast.FuncDecl
	file *enumFile
}

const backendModule = "github.com/qlqq/roomusic/backend/"

func newEnumIndex(fileSet *token.FileSet, files []backendSource) *enumIndex {
	index := &enumIndex{fileSet: fileSet, packages: map[string]*enumPackage{}}
	for _, source := range files {
		path := pathDir(source.relative)
		path = strings.TrimPrefix(path, "internal/")
		pkg := index.packages[path]
		if pkg == nil {
			pkg = &enumPackage{path: path, constants: map[string]*enumConst{}, variables: map[string]*enumConst{}, types: map[string]bool{}, structs: map[string][]string{}, functions: map[string][]*enumFunction{}}
			index.packages[path] = pkg
		}
		file := &enumFile{file: source.file, pkg: pkg, imports: map[string]string{}}
		pkg.files = append(pkg.files, file)
		for _, spec := range source.file.Imports {
			importPath, _ := strconv.Unquote(spec.Path.Value)
			if !strings.HasPrefix(importPath, backendModule) {
				continue
			}
			importPath = strings.TrimPrefix(strings.TrimPrefix(importPath, backendModule), "internal/")
			name := importPath[strings.LastIndexByte(importPath, '/')+1:]
			if spec.Name != nil {
				name = spec.Name.Name
			}
			file.imports[name] = importPath
		}
		for _, declaration := range source.file.Decls {
			switch declaration := declaration.(type) {
			case *ast.FuncDecl:
				function := &enumFunction{name: declarationName(declaration), decl: declaration, file: file}
				pkg.functions[function.name] = append(pkg.functions[function.name], function)
				if declaration.Recv != nil && function.name != declaration.Name.Name {
					pkg.functions[declaration.Name.Name] = append(pkg.functions[declaration.Name.Name], function)
				}
			case *ast.GenDecl:
				for _, spec := range declaration.Specs {
					switch spec := spec.(type) {
					case *ast.TypeSpec:
						pkg.types[spec.Name.Name] = true
						if structType, ok := spec.Type.(*ast.StructType); ok {
							var fields []string
							for _, field := range structType.Fields.List {
								if len(field.Names) == 0 {
									fields = append(fields, types.ExprString(field.Type))
								}
								for _, name := range field.Names {
									fields = append(fields, name.Name)
								}
							}
							pkg.structs[spec.Name.Name] = fields
						}
					case *ast.ValueSpec:
						if declaration.Tok != token.CONST && declaration.Tok != token.VAR {
							continue
						}
						for i, name := range spec.Names {
							value := &enumConst{name: name.Name, file: file}
							if i < len(spec.Values) {
								value.value = spec.Values[i]
							}
							if ident, ok := spec.Type.(*ast.Ident); ok {
								value.typ = ident.Name
							} else if call, ok := value.value.(*ast.CallExpr); ok && len(call.Args) == 1 {
								if ident, ok := call.Fun.(*ast.Ident); ok {
									value.typ = ident.Name
								}
							}
							if declaration.Tok == token.CONST {
								pkg.constants[name.Name] = value
							} else {
								pkg.variables[name.Name] = value
							}
						}
					}
				}
			}
		}
	}
	return index
}

func (index *enumIndex) pkg(path string) (*enumPackage, error) {
	pkg := index.packages[path]
	if pkg == nil {
		return nil, fmt.Errorf("找不到包 %s", path)
	}
	return pkg, nil
}

func (index *enumIndex) position(node ast.Node) string {
	position := index.fileSet.Position(node.Pos())
	return fmt.Sprintf("%s:%d", position.Filename, position.Line)
}

// ---- 表达式求值 ----

// enumScope 是求值时所在的文件与函数。
type enumScope struct {
	index    *enumIndex
	file     *enumFile
	function *enumFunction // 包级声明里为 nil
	visiting map[ast.Node]bool
	declared string // eachFunction 访问的顶层声明名
}

// where 是看不懂的写法登记用的位置名：函数名，包级声明用声明名。
func (scope enumScope) where() string {
	switch {
	case scope.function != nil:
		return scope.function.name
	case scope.declared != "":
		return scope.declared
	}
	return "_"
}

// resolution 收集一个表达式可能的字符串取值；看不懂的写法记进 unknown。
type resolution struct {
	values  []enumValue
	unknown map[string]string
}

func (r *resolution) add(value, position string) {
	r.values = append(r.values, enumValue{value: value, position: position})
}

func (r *resolution) fail(scope enumScope, expression ast.Expr) {
	if r.unknown == nil {
		r.unknown = map[string]string{}
	}
	r.unknown[scope.file.pkg.path+"."+scope.where()+": "+types.ExprString(expression)] = scope.index.position(expression)
}

func (scope enumScope) resolve(expression ast.Expr, result *resolution) {
	switch expression := expression.(type) {
	case *ast.BasicLit:
		if expression.Kind == token.STRING {
			if value, err := strconv.Unquote(expression.Value); err == nil {
				result.add(value, scope.index.position(expression))
				return
			}
		}
	case *ast.ParenExpr:
		scope.resolve(expression.X, result)
		return
	case *ast.BinaryExpr:
		// 字符串拼接：两边各只有一个取值时拼成一段，否则按看不懂处理。
		if expression.Op == token.ADD {
			left, right := &resolution{}, &resolution{}
			scope.resolve(expression.X, left)
			scope.resolve(expression.Y, right)
			if len(left.values) == 1 && len(right.values) == 1 && len(left.unknown)+len(right.unknown) == 0 {
				result.add(left.values[0].value+right.values[0].value, scope.index.position(expression))
				return
			}
		}
	case *ast.UnaryExpr:
		if expression.Op == token.AND {
			scope.resolve(expression.X, result)
			return
		}
	case *ast.CompositeLit:
		// 切片字面量取每个元素；映射字面量用 keys 来源取键。
		if _, isMap := expression.Type.(*ast.MapType); !isMap {
			for _, element := range expression.Elts {
				scope.resolve(element, result)
			}
			return
		}
	case *ast.Ident:
		if scope.resolveLocal(expression, result) {
			return
		}
		if constant := scope.file.pkg.constants[expression.Name]; constant != nil {
			scope.resolveConst(constant, result)
			return
		}
		if variable := scope.file.pkg.variables[expression.Name]; variable != nil && variable.value != nil {
			scope.resolveConst(variable, result)
			return
		}
	case *ast.SelectorExpr:
		if packageName, ok := expression.X.(*ast.Ident); ok {
			if path, imported := scope.file.imports[packageName.Name]; imported {
				if pkg := scope.index.packages[path]; pkg != nil {
					if constant := pkg.constants[expression.Sel.Name]; constant != nil {
						scope.resolveConst(constant, result)
						return
					}
				}
			}
		}
	case *ast.CallExpr:
		if scope.resolveCall(expression, 0, result) {
			return
		}
	case *ast.IndexExpr:
		// [...]string{"a", "b"}[i]：取字面量的全部元素。
		if literal, ok := ast.Unparen(expression.X).(*ast.CompositeLit); ok {
			if _, isMap := literal.Type.(*ast.MapType); !isMap {
				scope.resolve(literal, result)
				return
			}
		}
	case *ast.FuncLit:
		// 赋给字段的函数字面量取它的返回值。
		returnsIn(scope, expression.Body, 0, result)
		return
	}
	result.fail(scope, expression)
}

// resolveConst 求常量或字面量初值的包级变量。
func (scope enumScope) resolveConst(constant *enumConst, result *resolution) {
	if constant.value == nil || scope.visiting[constant.value] {
		result.fail(scope, ast.NewIdent(constant.name))
		return
	}
	scope.visiting[constant.value] = true
	defer delete(scope.visiting, constant.value)
	enumScope{index: scope.index, file: constant.file, visiting: scope.visiting}.resolve(constant.value, result)
}

// resolveLocal 把函数里的局部变量或参数换成赋给它的全部取值；不是局部名字时返回 false。
func (scope enumScope) resolveLocal(ident *ast.Ident, result *resolution) bool {
	if scope.function == nil {
		return false
	}
	declaration := scope.function.decl
	for _, list := range []*ast.FieldList{declaration.Recv, declaration.Type.Params} {
		if list == nil {
			continue
		}
		for _, field := range list.List {
			for _, name := range field.Names {
				if name.Name == ident.Name {
					// 参数的取值来自调用方，这里看不懂；命名返回值按函数里的赋值算。
					result.fail(scope, ident)
					return true
				}
			}
		}
	}
	var assigned []ast.Expr
	declared := false
	parameter := false
	ast.Inspect(declaration.Body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			for _, field := range node.Type.Params.List {
				for _, name := range field.Names {
					parameter = parameter || name.Name == ident.Name
				}
			}
		case *ast.AssignStmt:
			for i, left := range node.Lhs {
				if name, ok := left.(*ast.Ident); ok && name.Name == ident.Name {
					declared = true
					if len(node.Lhs) == len(node.Rhs) {
						assigned = append(assigned, node.Rhs[i])
					} else if call, ok := node.Rhs[0].(*ast.CallExpr); ok {
						// a, b := f()：取 f 的第 i 个返回值。
						assigned = append(assigned, &returnedValue{call: call, n: i})
					} else {
						assigned = append(assigned, node.Rhs[0])
					}
				}
			}
		case *ast.ValueSpec:
			for i, name := range node.Names {
				if name.Name == ident.Name {
					declared = true
					if i < len(node.Values) {
						assigned = append(assigned, node.Values[i])
					}
				}
			}
		case *ast.RangeStmt:
			for _, name := range []ast.Expr{node.Key, node.Value} {
				if name, ok := name.(*ast.Ident); ok && name.Name == ident.Name {
					declared = true
					assigned = append(assigned, node.X)
				}
			}
		}
		return true
	})
	if parameter && !declared {
		// 函数字面量的参数，取值来自调用方。
		result.fail(scope, ident)
		return true
	}
	if !declared {
		return false
	}
	if len(assigned) == 0 {
		result.fail(scope, ident)
	}
	for _, value := range assigned {
		if scope.visiting[value] {
			continue
		}
		scope.visiting[value] = true
		if returned, ok := value.(*returnedValue); ok {
			if !scope.resolveCall(returned.call, returned.n, result) {
				result.fail(scope, returned.call)
			}
		} else {
			scope.resolve(value, result)
		}
		delete(scope.visiting, value)
	}
	return true
}

// returnedValue 是多值赋值里某个调用的第 n 个返回值。
type returnedValue struct {
	ast.Expr
	call *ast.CallExpr
	n    int
}

// resolveCall 处理类型转换与本仓库里的函数调用（取该函数的第 n 个返回值）；其他调用返回 false。
func (scope enumScope) resolveCall(call *ast.CallExpr, n int, result *resolution) bool {
	var pkg *enumPackage
	var name string
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		pkg, name = scope.file.pkg, fun.Name
		if name == "string" && len(call.Args) == 1 && n == 0 {
			scope.resolve(call.Args[0], result)
			return true
		}
	case *ast.SelectorExpr:
		name = fun.Sel.Name
		if packageName, ok := fun.X.(*ast.Ident); ok {
			if path, imported := scope.file.imports[packageName.Name]; imported {
				pkg = scope.index.packages[path]
			}
		}
		if pkg == nil {
			// 方法调用：只在本包里名字唯一时跟进。
			pkg = scope.file.pkg
			if len(pkg.functions[name]) != 1 || pkg.functions[name][0].decl.Recv == nil {
				return false
			}
		}
	default:
		return false
	}
	if pkg == nil {
		return false
	}
	if pkg.types[name] && len(call.Args) == 1 && n == 0 {
		scope.resolve(call.Args[0], result)
		return true
	}
	functions := pkg.functions[name]
	if len(functions) != 1 {
		return false
	}
	function := functions[0]
	if scope.visiting[function.decl] {
		return true
	}
	scope.visiting[function.decl] = true
	defer delete(scope.visiting, function.decl)
	returns(enumScope{index: scope.index, file: function.file, function: function, visiting: scope.visiting}, n, result)
	return true
}

// returns 收集函数第 n 个返回值的取值（不进入函数字面量）。
func returns(scope enumScope, n int, result *resolution) {
	returnsIn(scope, scope.function.decl.Body, n, result)
}

// returnsIn 收集函数体 body 里 return 语句第 n 个值的取值（不进入内层函数字面量）。
func returnsIn(scope enumScope, body *ast.BlockStmt, n int, result *resolution) {
	ast.Inspect(body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			switch {
			case n < len(node.Results) && len(node.Results) > 1:
				scope.resolve(node.Results[n], result)
			case n == 0 && len(node.Results) == 1:
				scope.resolve(node.Results[0], result)
			case len(node.Results) == 1:
				// return f()：取 f 的第 n 个返回值。
				if call, ok := node.Results[0].(*ast.CallExpr); !ok || !scope.resolveCall(call, n, result) {
					result.fail(scope, node.Results[0])
				}
			default:
				result.fail(scope, &ast.Ident{Name: "return", NamePos: node.Pos()})
			}
		}
		return true
	})
}
