package apitools

import (
	"context"
	_ "embed"
	"encoding/json"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const (
	defaultRoutePageSize = 20
	maxRoutePageSize     = 100
)

// Route 描述应用装配的入口。没有方法限定的模式使用 "*"。
type Route struct {
	Method  string `json:"method"`
	Pattern string `json:"pattern"`
	Handler string `json:"handler"`
	RouteAccess
}

//go:embed routes.json
var routeManifest []byte

var catalogRoutes = func() map[string]Endpoint {
	byPattern := make(map[string]Endpoint, len(Endpoints))
	for _, endpoint := range Endpoints {
		byPattern[endpoint.Method+" "+endpoint.Pattern] = endpoint
	}
	return byPattern
}()

var routes = func() []Route {
	var items []Route
	if err := json.Unmarshal(routeManifest, &items); err != nil {
		panic(err)
	}
	for i, route := range items {
		pattern := route.Pattern
		if route.Method != "*" {
			pattern = route.Method + " " + route.Pattern
		}
		items[i].RouteAccess = ClassifyRoute(route.Method, route.Pattern, pattern)
	}
	return items
}()

func listRoutes(_ context.Context, _ tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Query    string
		Method   string
		Page     int
		PageSize int `json:"page_size"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if in.Page == 0 {
		in.Page = 1
	}
	if in.PageSize == 0 {
		in.PageSize = defaultRoutePageSize
	}
	words := strings.Fields(strings.ToLower(in.Query))
	items := []Route{}
	for _, route := range routes {
		if in.Method != "" && route.Method != "*" && !strings.EqualFold(in.Method, route.Method) {
			continue
		}
		if route.matches(words) {
			items = append(items, route)
		}
	}
	total := len(items)
	start := total
	if in.Page-1 <= total/in.PageSize {
		start = (in.Page - 1) * in.PageSize
	}
	return json.Marshal(map[string]any{"items": items[start:min(start+in.PageSize, total)], "page": in.Page, "page_size": in.PageSize, "total": total})
}

func (r Route) matches(words []string) bool {
	text := strings.ToLower(strings.Join([]string{r.Method, r.Pattern, r.Handler, r.Tool, r.Exclusion}, " "))
	for _, word := range words {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}
