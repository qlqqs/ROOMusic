package main

import (
	"encoding/json"
	"strings"

	"github.com/extism/go-pdk"
)

//go:wasmimport extism:host/user upstream_fetch
func upstreamFetch(uint64) uint64

//go:wasmexport describe
func describe() uint32 {
	pdk.OutputString(`{"capabilities":["album_search","album_tracks"]}`)
	return 0
}

func fetch(path, name string) (body string, ok bool) {
	in, _ := pdk.AllocateJSON(map[string]any{"upstream": "main", "path": path, "query": map[string]string{"name": name}})
	defer in.Free()
	ptr := upstreamFetch(in.Offset())
	if ptr == 0 {
		return "", false
	}
	reply := pdk.FindMemory(ptr)
	defer reply.Free()
	var r struct {
		Status int
		Error  string
		Body   []byte `json:"body_base64"`
	}
	if json.Unmarshal(reply.ReadBytes(), &r) != nil || r.Error != "" || r.Status != 200 {
		return "", false
	}
	return string(r.Body), true
}

// 上游的响应决定这次调用怎样结束：busy 要求稍后再试，slow 不再返回，bad 给出无效结果，twice 再问一次，其余是没有匹配。
//
//go:wasmexport album_search
func albumSearch() uint32 {
	var q struct{ Title string }
	if pdk.InputJSON(&q) != nil {
		return 3
	}
	body, ok := fetch("albums/find", q.Title)
	switch {
	case !ok || strings.Contains(body, "busy"):
		return 2
	case strings.Contains(body, "slow"):
		for {
		}
	case strings.Contains(body, "bad"):
		pdk.OutputString(`{}{`)
		return 0
	case strings.Contains(body, "twice"):
		if _, ok = fetch("albums/more", q.Title); !ok {
			return 2
		}
	}
	return 1
}

//go:wasmexport album_tracks
func albumTracks() uint32 { return 1 }

func main() {}
