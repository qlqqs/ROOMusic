package app

import (
	"maps"
	"reflect"
	"slices"
)

// RegisteredPatterns 在完成装配后列举主路由表。标准库只公开按请求匹配，
// 覆盖测试从固定 Go 版本的冲突索引取原始模式，避免用接口清单自身充当覆盖基准。
func (application *App) RegisteredPatterns() []string {
	index := reflect.ValueOf(application.mux).Elem().FieldByName("index")
	patterns := map[string]struct{}{}
	collect := func(entries reflect.Value) {
		for i := 0; i < entries.Len(); i++ {
			name := entries.Index(i).Elem().FieldByName("str").String()
			patterns[name] = struct{}{}
		}
	}
	collect(index.FieldByName("multis"))
	groups := index.FieldByName("segments").MapRange()
	for groups.Next() {
		collect(groups.Value())
	}
	return slices.Sorted(maps.Keys(patterns))
}
