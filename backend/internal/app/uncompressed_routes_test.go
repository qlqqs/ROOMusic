package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
)

// uncompressedPatterns 从源码读出 httpserver.uncompressedRoutes 登记的模式：它是包内变量，运行时取不到。
func uncompressedPatterns(t *testing.T) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "platform", "httpserver", "compress.go"), nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var patterns []string
	ast.Inspect(file, func(node ast.Node) bool {
		spec, ok := node.(*ast.ValueSpec)
		if !ok || len(spec.Names) != 1 || spec.Names[0].Name != "uncompressedRoutes" || len(spec.Values) != 1 {
			return true
		}
		call, ok := spec.Values[0].(*ast.CallExpr)
		if !ok {
			t.Fatal("uncompressedRoutes 不再由函数调用生成，请同步改这里的读法")
		}
		for _, argument := range call.Args {
			literal, ok := argument.(*ast.BasicLit)
			if !ok {
				t.Fatal("uncompressedRoutes 的参数不全是字符串字面量，请同步改这里的读法")
			}
			pattern, err := strconv.Unquote(literal.Value)
			if err != nil {
				t.Fatal(err)
			}
			patterns = append(patterns, pattern)
		}
		return false
	})
	if len(patterns) == 0 {
		t.Fatal("没有读到 uncompressedRoutes 的模式")
	}
	return patterns
}

// 路由改名而排除表没跟着改时，事件流或音频会悄悄失去排除。Subsonic 的接口名由 /rest/ 内部分派，
// 这里只能核对到前缀，名字由 TestPostgreSQLResponseCompression 核对。
func TestUncompressedRoutesAreRegistered(t *testing.T) {
	dataDir := t.TempDir()
	backups := backup.NewService(config.Backup{Directory: filepath.Join(dataDir, "backups")}, nil)
	application := New(t.Context(), config.Server{DataDirectory: dataDir}, nil, testFrontend(), nil, WithBackups(backups))
	for _, excluded := range uncompressedPatterns(t) {
		method, path, qualified := strings.Cut(excluded, " ")
		if !qualified {
			method, path = http.MethodGet, excluded
		}
		segments := strings.Split(path, "/")
		for i, segment := range segments {
			if strings.HasPrefix(segment, "{") {
				segments[i] = "route-param"
			}
		}
		// 以 / 结尾的模式匹配整个子树，用子树下的一个路径探测。
		if last := len(segments) - 1; segments[last] == "" {
			segments[last] = "route-param"
		}
		_, registered := application.mux.Handler(httptest.NewRequest(method, strings.Join(segments, "/"), nil))
		switch registered {
		case "", "/", "/api", "/api/":
			t.Errorf("排除压缩的 %s 在应用里没有对应的路由，匹配到 %q", excluded, registered)
		}
	}
}
