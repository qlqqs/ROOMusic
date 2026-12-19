package main

import (
	"encoding/json"

	"github.com/extism/go-pdk"
)

//go:wasmimport extism:host/user upstream_fetch
func upstreamFetch(uint64) uint64

//go:wasmexport describe
func describe() uint32 {
	pdk.OutputString(`{"capabilities":["album_description"]}`)
	return 0
}

//go:wasmexport album_description
func albumDescription() uint32 {
	// 原样转发全部字段，让测试上游能区分字段缺失与空字符串。
	var query map[string]string
	if pdk.InputJSON(&query) != nil {
		return 3
	}
	in, err := pdk.AllocateJSON(map[string]any{"upstream": "main", "path": "album_description", "query": query})
	if err != nil {
		return 3
	}
	defer in.Free()
	ptr := upstreamFetch(in.Offset())
	if ptr == 0 {
		return 2
	}
	reply := pdk.FindMemory(ptr)
	defer reply.Free()
	var response struct {
		Status int
		Body   []byte `json:"body_base64"`
	}
	if json.Unmarshal(reply.ReadBytes(), &response) != nil {
		return 2
	}
	switch response.Status {
	case 404:
		return 1
	case 200:
		pdk.Output(response.Body)
		return 0
	default:
		return 2
	}
}

func main() {}
