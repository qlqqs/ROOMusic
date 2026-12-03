package main

import (
	"encoding/json"

	"github.com/extism/go-pdk"
)

//go:wasmimport extism:host/user upstream_fetch
func upstreamFetch(uint64) uint64

//go:wasmexport describe
func describe() uint32 {
	pdk.OutputString(`{"capabilities":["cover_art"]}`)
	return 0
}

//go:wasmexport cover_art
func coverArt() uint32 {
	var q struct{ Title, Artist string }
	if pdk.InputJSON(&q) != nil {
		return 3
	}
	in, err := pdk.AllocateJSON(map[string]any{"upstream": "main", "path": "cover", "query": map[string]string{"title": q.Title, "artist": q.Artist}})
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
	if json.Unmarshal(reply.ReadBytes(), &response) != nil || response.Status != 200 {
		return 1
	}
	pdk.Output(response.Body)
	return 0
}

func main() {}
