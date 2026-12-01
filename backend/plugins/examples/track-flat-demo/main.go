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

type catalogTrack struct {
	Entry     int    `json:"entry"`
	Song      string `json:"song"`
	Performer string `json:"performer"`
	Record    string `json:"record"`
	RecordKey string `json:"record_key"`
	Disc      int    `json:"disc"`
	Slot      int    `json:"slot"`
	Seconds   int    `json:"seconds"`
	Page      string `json:"page"`
}

type catalogPage struct {
	Matches []catalogTrack `json:"matches"`
	More    bool           `json:"more"`
}

type candidate struct {
	ExternalID      string   `json:"external_id"`
	Title           string   `json:"title"`
	Artists         []string `json:"artists"`
	Album           string   `json:"album,omitempty"`
	AlbumID         string   `json:"album_id,omitempty"`
	DiscNumber      int      `json:"disc_number,omitempty"`
	TrackNumber     int      `json:"track_number,omitempty"`
	DurationSeconds int      `json:"duration_seconds,omitempty"`
	SourceURL       string   `json:"source_url"`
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
	pdk.OutputString(`{"capabilities":["track_search"]}`)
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
		"song": q.Title, "performer": q.Artist, "record": q.Album,
		"seconds": strconv.Itoa(q.DurationSeconds), "take": strconv.Itoa(q.Limit),
	}
	var page catalogPage
	if code := fetchCatalog(params, &page); code != 0 {
		return code
	}
	if len(page.Matches) == 0 {
		return 1
	}
	items := make([]candidate, 0, len(page.Matches))
	for _, track := range page.Matches {
		items = append(items, candidate{
			ExternalID: strconv.Itoa(track.Entry), Title: track.Song, Artists: []string{track.Performer},
			Album: track.Record, AlbumID: track.RecordKey, DiscNumber: track.Disc, TrackNumber: track.Slot,
			DurationSeconds: track.Seconds, SourceURL: track.Page,
		})
	}
	result := searchResult{Total: len(items), TotalKnown: false, Complete: !page.More, Items: items}
	if err := pdk.OutputJSON(result); err != nil {
		pdk.SetError(err)
		return 3
	}
	return 0
}

func fetchCatalog(query map[string]string, page *catalogPage) uint32 {
	req, err := pdk.AllocateJSON(map[string]any{"upstream": "main", "path": "search", "query": query})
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
		pdk.SetErrorString("曲目目录返回 HTTP " + strconv.Itoa(reply.Status))
		return 3
	}
	if err := json.Unmarshal(reply.Body, page); err != nil {
		pdk.SetError(err)
		return 3
	}
	return 0
}

func main() {}
