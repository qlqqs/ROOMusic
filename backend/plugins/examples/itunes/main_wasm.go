package main

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/extism/go-pdk"
)

const (
	success uint32 = iota
	noMatch
	tryLater
	invalidResponse
)

const albumTracksLimit = 200

type searchQuery struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Limit  int    `json:"limit"`
}

type searchResult[T any] struct {
	Total      int  `json:"total"`
	TotalKnown bool `json:"total_known"`
	Complete   bool `json:"complete"`
	Items      []T  `json:"items"`
}

//go:wasmimport extism:host/user upstream_fetch
func upstreamFetch(uint64) uint64

//go:wasmexport describe
func describe() uint32 {
	pdk.OutputString(`{"capabilities":["album_search","album_tracks","track_search","cover_art","file_id_lookup"]}`)
	return success
}

//go:wasmexport album_search
func albumSearch() uint32 {
	return searchCandidates("album", entry.isAlbum, entry.albumCandidate)
}

//go:wasmexport file_id_lookup
func fileIDLookup() uint32 {
	var q struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := pdk.InputJSON(&q); err != nil {
		pdk.SetError(err)
		return invalidResponse
	}
	result := searchResult[albumCandidate]{TotalKnown: true, Complete: true, Items: []albumCandidate{}}
	id, err := strconv.ParseUint(q.Value, 10, 63)
	if err != nil || id == 0 || q.Key != "plID" {
		return output(result)
	}
	for _, store := range []string{"tw", "jp", "us"} {
		entries, code := fetch("lookup", map[string]string{"entity": "album", "country": store, "id": q.Value})
		if code != success {
			return code
		}
		for _, e := range entries {
			if e.isAlbum() && e.CollectionID == int64(id) {
				result.Items = append(result.Items, e.albumCandidate(store))
			}
		}
		if len(result.Items) > 0 {
			break
		}
	}
	result.Total = len(result.Items)
	return output(result)
}

//go:wasmexport track_search
func trackSearch() uint32 {
	return searchCandidates("song", func(e entry) bool {
		return e.isSong() && e.CollectionID > 0 && e.DiscNumber > 0 && e.TrackNumber > 0
	}, entry.trackCandidate)
}

func searchCandidates[T any](entity string, matches func(entry) bool, candidate func(entry, string) T) uint32 {
	q := searchQuery{Limit: 10}
	if err := pdk.InputJSON(&q); err != nil {
		pdk.SetError(err)
		return invalidResponse
	}
	if q.Limit < 1 || q.Limit > 50 {
		pdk.SetErrorString("limit 必须在 1 至 50 之间")
		return invalidResponse
	}
	entries, store, complete, code := search(q, entity, matches)
	if code != success {
		return code
	}
	items := make([]T, 0, min(len(entries), q.Limit))
	for _, e := range entries[:min(len(entries), q.Limit)] {
		items = append(items, candidate(e, store))
	}
	return output(searchResult[T]{Total: len(items), TotalKnown: complete, Complete: complete, Items: items})
}

func search(q searchQuery, entity string, matches func(entry) bool) ([]entry, string, bool, uint32) {
	title := strings.TrimSpace(q.Title)
	if title == "" {
		return nil, "", false, noMatch
	}
	term := strings.TrimSpace(title + " " + strings.TrimSpace(q.Artist))
	params := map[string]string{"term": term, "media": "music", "entity": entity, "limit": strconv.Itoa(q.Limit)}
	for _, store := range storesForQuery(term) {
		params["country"] = store
		entries, code := fetch("search", params)
		if code != success {
			return nil, "", false, code
		}
		complete := len(entries) < q.Limit
		matched := entries[:0]
		for _, e := range entries {
			if matches(e) {
				matched = append(matched, e)
			}
		}
		if len(matched) > 0 {
			return matched, store, complete, success
		}
	}
	return nil, "", false, noMatch
}

//go:wasmexport album_tracks
func albumTracks() uint32 {
	var q struct {
		AlbumID string `json:"album_id"`
		Cursor  string `json:"cursor"`
	}
	if err := pdk.InputJSON(&q); err != nil {
		pdk.SetError(err)
		return invalidResponse
	}
	if q.Cursor != "" {
		return noMatch
	}
	album, songs, code := lookup(q.AlbumID, true)
	if code != success {
		return code
	}
	media, discs := albumMedia(album.CollectionID, songs)
	if len(media) == 0 {
		return noMatch
	}
	tracks := 0
	for _, disc := range media {
		tracks += disc.TrackCount
	}
	page := struct {
		AlbumID     string   `json:"album_id"`
		TotalDiscs  int      `json:"total_discs"`
		TotalTracks int      `json:"total_tracks"`
		Complete    bool     `json:"complete"`
		SourceURL   string   `json:"source_url"`
		Media       []medium `json:"media"`
	}{q.AlbumID, discs, album.TrackCount, discs == len(media) && tracks == album.TrackCount, album.CollectionViewURL, media}
	return output(page)
}

//go:wasmexport cover_art
func coverArt() uint32 {
	var q struct {
		AlbumID string `json:"album_id"`
		Title   string `json:"title"`
		Artist  string `json:"artist"`
	}
	if err := pdk.InputJSON(&q); err != nil {
		pdk.SetError(err)
		return invalidResponse
	}
	var album entry
	id := q.AlbumID
	if id != "" {
		var code uint32
		album, _, code = lookup(id, false)
		if code != success {
			return code
		}
	} else {
		title, artist := strings.TrimSpace(q.Title), strings.TrimSpace(q.Artist)
		matches := func(e entry) bool {
			return e.isAlbum() && strings.EqualFold(e.CollectionName, title) &&
				(artist == "" || strings.EqualFold(e.ArtistName, artist)) && coverURL(e.ArtworkURL) != ""
		}
		entries, store, _, code := search(searchQuery{Title: title, Artist: artist, Limit: 10}, "album", matches)
		if code != success {
			return code
		}
		album = entries[0]
		id = albumID(store, album.CollectionID)
	}
	art := coverURL(album.ArtworkURL)
	if art == "" {
		return noMatch
	}
	return output(map[string]string{"url": art, "album_id": id, "title": album.CollectionName, "artist": album.ArtistName})
}

func lookup(value string, withSongs bool) (entry, []entry, uint32) {
	store, id, ok := splitAlbumID(value)
	if !ok {
		return entry{}, nil, noMatch
	}
	params := map[string]string{"id": strconv.FormatInt(id, 10), "country": store}
	if withSongs {
		params["entity"] = "song"
		params["limit"] = strconv.Itoa(albumTracksLimit)
	}
	entries, code := fetch("lookup", params)
	if code != success {
		return entry{}, nil, code
	}
	if len(entries) == 0 || !entries[0].isAlbum() || entries[0].CollectionID != id {
		return entry{}, nil, noMatch
	}
	return entries[0], entries[1:], success
}

func fetch(path string, query map[string]string) ([]entry, uint32) {
	req, err := pdk.AllocateJSON(map[string]any{"upstream": "main", "path": path, "query": query})
	if err != nil {
		pdk.SetError(err)
		return nil, invalidResponse
	}
	defer req.Free()
	ptr := upstreamFetch(req.Offset())
	if ptr == 0 {
		return nil, tryLater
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
		return nil, invalidResponse
	}
	switch {
	case reply.Error != "" || reply.Status == 429 || reply.Status == 403 || reply.Status >= 500:
		return nil, tryLater
	case reply.Status != 200:
		pdk.SetErrorString("iTunes 返回 HTTP " + strconv.Itoa(reply.Status))
		return nil, invalidResponse
	}
	var body struct {
		Results []entry `json:"results"`
	}
	if err := json.Unmarshal(reply.Body, &body); err != nil {
		pdk.SetError(err)
		return nil, invalidResponse
	}
	if body.Results == nil {
		pdk.SetErrorString("iTunes 响应缺少 results 数组")
		return nil, invalidResponse
	}
	return body.Results, success
}

func output(value any) uint32 {
	if err := pdk.OutputJSON(value); err != nil {
		pdk.SetError(err)
		return invalidResponse
	}
	return success
}

func main() {}
