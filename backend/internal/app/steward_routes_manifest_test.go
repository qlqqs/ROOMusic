package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
)

// 主路由在装配时才完整。由覆盖测试导出清单，运行时只使用 ServeMux 的公开接口。
func checkStewardRouteManifest(t *testing.T, mux *http.ServeMux, patterns []string) {
	t.Helper()
	var routes []apitools.Route
	for _, registered := range patterns {
		method, pattern, qualified := strings.Cut(registered, " ")
		probeMethod := method
		if !qualified {
			method, pattern, probeMethod = "*", registered, http.MethodGet
		}
		segments := strings.Split(pattern, "/")
		for i, segment := range segments {
			if segment == "{$}" {
				segments[i] = ""
			} else if strings.HasPrefix(segment, "{") {
				segments[i] = "route-param"
			}
		}
		req := httptest.NewRequest(probeMethod, strings.Join(segments, "/"), nil)
		handler, matched := mux.Handler(req)
		if matched != registered {
			t.Fatalf("模式 %s 的探测请求匹配到 %s", registered, matched)
		}
		value := reflect.ValueOf(handler)
		if value.Kind() != reflect.Func {
			method, _ := value.Type().MethodByName("ServeHTTP")
			value = method.Func
		}
		routes = append(routes, apitools.Route{Method: method, Pattern: pattern, Handler: runtime.FuncForPC(value.Pointer()).Name()})
	}
	generated, err := json.MarshalIndent(routes, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	generated = append(generated, '\n')
	path := filepath.Join("..", "steward", "apitools", "routes.json")
	if os.Getenv("ROOMUSIC_UPDATE_API_ROUTES") == "1" {
		if err := os.WriteFile(path, generated, 0644); err != nil {
			t.Fatal(err)
		}
		return
	}
	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(current, generated) {
		t.Error("主路由清单已变化，请从 backend 目录运行 ROOMUSIC_UPDATE_API_ROUTES=1 mise exec -- go test ./internal/app -run '^TestStewardAPIRouteCoverage$' -count=1")
	}
}
