package main

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/extism/go-pdk"
)

type searchQuery struct {
	Title           string `json:"title"`
	Artist          string `json:"artist"`
	Album           string `json:"album"`
	DurationSeconds int    `json:"duration_seconds"`
	Limit           int    `json:"limit"`
}

type searchResult struct {
	Total      int         `json:"total"`
	TotalKnown bool        `json:"total_known"`
	Complete   bool        `json:"complete"`
	Items      []candidate `json:"items"`
}

//go:wasmimport extism:host/user upstream_fetch
func upstreamFetch(uint64) uint64

//go:wasmexport describe
func describe() uint32 {
	pdk.OutputString(`{"capabilities":["track_search","album_search","album_tracks"]}`)
	return 0
}

//go:wasmexport track_search
func trackSearch() uint32 {
	q := searchQuery{Limit: 10}
	if err := pdk.InputJSON(&q); err != nil {
		pdk.SetError(err)
		return 3
	}
	q.Title = strings.TrimSpace(q.Title)
	if q.Title == "" {
		return 1
	}

	params := map[string]string{
		"name": q.Title, "credited": q.Artist, "release": q.Album,
		"duration_s": strconv.Itoa(q.DurationSeconds), "page_size": strconv.Itoa(q.Limit),
	}
	var page archivePage
	if code := fetchArchive("albums/search", params, &page); code != 0 {
		return code
	}
	items := make([]candidate, 0)
	for _, group := range page.Albums {
		release, sources := group.Album.release()
		for _, song := range group.Songs {
			items = append(items, song.candidate(group.Album, release, sources))
		}
	}
	if len(items) == 0 {
		return 1
	}
	result := searchResult{Total: page.Count, TotalKnown: true, Complete: len(items) == page.Count, Items: items}
	if err := pdk.OutputJSON(result); err != nil {
		pdk.SetError(err)
		return 3
	}
	return 0
}

func fetchArchive(path string, query map[string]string, page any) uint32 {
	req, err := pdk.AllocateJSON(map[string]any{"upstream": "main", "path": path, "query": query})
	if err != nil {
		pdk.SetError(err)
		return 3
	}
	defer req.Free()
	ptr := upstreamFetch(req.Offset())
	if ptr == 0 {
		return 2
	}
	out := pdk.FindMemory(ptr)
	defer out.Free()
	var reply struct {
		Status int    `json:"status"`
		Body   []byte `json:"body_base64"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(out.ReadBytes(), &reply); err != nil {
		pdk.SetError(err)
		return 3
	}
	switch {
	case reply.Error != "" || reply.Status == 429 || reply.Status >= 500:
		return 2
	case reply.Status == 404:
		return 1
	case reply.Status != 200:
		pdk.SetErrorString("专辑档案返回 HTTP " + strconv.Itoa(reply.Status))
		return 3
	}
	if err := json.Unmarshal(reply.Body, page); err != nil {
		pdk.SetError(err)
		return 3
	}
	return 0
}

func main() {}
