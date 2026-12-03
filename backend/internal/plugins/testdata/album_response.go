package main

import (
	"encoding/json"

	"github.com/extism/go-pdk"
)

//go:wasmimport extism:host/user upstream_fetch
func upstreamFetch(uint64) uint64

//go:wasmexport describe
func describe() uint32 {
	pdk.OutputString(`{"capabilities":["album_search","album_tracks"]}`)
	return 0
}

//go:wasmexport album_search
func albumSearch() uint32 { return fetch("search", "title") }

//go:wasmexport album_tracks
func albumTracks() uint32 { return fetch("tracks", "album_id") }

func fetch(path, key string) uint32 {
	var input map[string]json.RawMessage
	if pdk.InputJSON(&input) != nil {
		return 3
	}
	var value string
	if json.Unmarshal(input[key], &value) != nil {
		return 3
	}
	request, err := pdk.AllocateJSON(map[string]any{"upstream": "main", "path": path, "query": map[string]string{key: value}})
	if err != nil {
		return 3
	}
	defer request.Free()
	reply := pdk.FindMemory(upstreamFetch(request.Offset()))
	defer reply.Free()
	var response struct {
		Status int
		Body   []byte `json:"body_base64"`
	}
	if json.Unmarshal(reply.ReadBytes(), &response) != nil || response.Status != 200 {
		return 2
	}
	pdk.Output(response.Body)
	return 0
}

func main() {}
