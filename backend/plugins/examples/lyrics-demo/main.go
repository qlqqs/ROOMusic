package main

import (
	"encoding/json"

	"github.com/extism/go-pdk"
)

//go:wasmimport extism:host/user upstream_fetch
func upstreamFetch(uint64) uint64

//go:wasmexport describe
func describe() uint32 { pdk.OutputString(`{"capabilities":["lyrics","artist_bio"]}`); return 0 }

// 使用 -ldflags '-X main.echoLyrics=off' 构建不回显的 ABI 1 示例。
var echoLyrics = "on"

//go:wasmexport lyrics
func lyrics() uint32 {
	var q struct {
		Title    string `json:"title"`
		Artist   string `json:"artist"`
		TrackID  string `json:"track_id"`
		LyricsID string `json:"lyrics_id"`
	}
	if pdk.InputJSON(&q) != nil {
		return 1
	}
	return lookup("lyrics", map[string]string{"title": q.Title, "artist": q.Artist, "track_id": q.TrackID, "lyrics_id": q.LyricsID})
}

//go:wasmexport artist_bio
func artistBio() uint32 {
	var q struct{ MBID, Name, Lang string }
	if pdk.InputJSON(&q) != nil {
		return 1
	}
	return lookup("artist_bio", map[string]string{"mbid": q.MBID, "name": q.Name, "lang": q.Lang})
}

func lookup(path string, q map[string]string) uint32 {
	req, err := pdk.AllocateJSON(map[string]any{"upstream": "main", "path": path, "query": q})
	if err != nil {
		return 2
	}
	defer req.Free()
	ptr := upstreamFetch(req.Offset())
	if ptr == 0 {
		return 2
	}
	out := pdk.FindMemory(ptr)
	defer out.Free()
	var reply struct {
		Status int
		Body   []byte `json:"body_base64"`
	}
	if json.Unmarshal(out.ReadBytes(), &reply) != nil {
		return 2
	}
	switch reply.Status {
	case 404:
		return 1
	case 200:
		if path == "lyrics" && echoLyrics == "off" {
			var result struct {
				Kind      string `json:"kind"`
				Text      string `json:"text"`
				SourceURL string `json:"source_url"`
				ID        string `json:"external_id"`
			}
			if json.Unmarshal(reply.Body, &result) != nil || pdk.OutputJSON(result) != nil {
				return 3
			}
			return 0
		}
		pdk.Output(reply.Body)
		return 0
	default:
		return 2
	}
}

func main() {}
