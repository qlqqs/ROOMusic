package main

import "github.com/extism/go-pdk"

//go:wasmexport describe
func describe() uint32 {
	pdk.OutputString(`{"capabilities":["track_search"]}`)
	return 0
}

//go:wasmexport track_search
func trackSearch() uint32 {
	var q struct {
		Title, Album string
		Limit        int
	}
	if pdk.InputJSON(&q) != nil {
		return 3
	}
	switch q.Title {
	case "无匹配":
		return 1
	case "稍后再试":
		return 2
	case "调用失败":
		pdk.SetErrorString("合成调用失败")
		return 3
	case "默认条数":
		if q.Limit != 10 {
			return 3
		}
	}
	pdk.OutputString(q.Album)
	return 0
}

func main() {}
