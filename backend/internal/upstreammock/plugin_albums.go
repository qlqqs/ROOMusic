package upstreammock

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

type pluginArchiveDisc struct {
	Position   int      `json:"position"`
	Title      string   `json:"title,omitempty"`
	Format     string   `json:"format,omitempty"`
	TrackCount int      `json:"track_count"`
	DiscIDs    []string `json:"disc_ids,omitempty"`
	Songs      []any    `json:"songs"`
}

func (s *Server) nestedPluginAlbums(r *http.Request, empty bool) response {
	if empty {
		return missing()
	}
	q := r.URL.Query()
	count, limit, err := pluginTrackBounds(q, "track_count", "page_size")
	if err != nil {
		return problem(http.StatusBadRequest, err.Error())
	}
	name, artist := q.Get("name"), q.Get("credited")
	var albums []json.RawMessage
	for _, group := range s.pluginTracks.nested {
		a := group.Album.fields
		if !strings.EqualFold(a.Name, name) || count != 0 && a.TrackCount != 0 && count != a.TrackCount {
			continue
		}
		if artist != "" && !slices.ContainsFunc(a.Credits, func(c nestedTrackPerformer) bool { return strings.EqualFold(c.Name, artist) }) {
			continue
		}
		albums = append(albums, group.Album.raw)
	}
	if len(albums) == 0 {
		return missing()
	}
	return ok(object{"count": len(albums), "albums": albums[:min(limit, len(albums))]})
}

func (s *Server) nestedPluginAlbumTracks(r *http.Request, empty bool) response {
	if empty {
		return missing()
	}
	q := r.URL.Query()
	limit, err := strconv.Atoi(q.Get("page_size"))
	if err != nil || limit < 1 {
		return problem(http.StatusBadRequest, "page_size 必须是正整数")
	}
	offset := 0
	if cursor := q.Get("cursor"); cursor != "" {
		offset, err = strconv.Atoi(cursor)
		if err != nil || offset < 0 {
			return problem(http.StatusBadRequest, "无效曲表游标")
		}
	}
	for _, group := range s.pluginTracks.nested {
		if group.Album.fields.Code == q.Get("code") {
			return pluginAlbumPage(group, offset, limit)
		}
	}
	return missing()
}

func pluginAlbumPage(group nestedTrackGroup, offset, limit int) response {
	a := group.Album.fields
	discs := a.Pressing.Media
	if len(discs) == 0 {
		// 选集只提供档案中已有的一行，允许演示读不全的情况。
		if offset != 0 {
			return missing()
		}
		song := group.Songs[0]
		disc := pluginArchiveDisc{Position: song.fields.Disc, TrackCount: song.fields.Index, Songs: []any{song.raw}}
		return ok(object{"album": group.Album.raw, "discCount": 1, "trackCount": disc.TrackCount, "complete": false, "discs": []pluginArchiveDisc{disc}})
	}
	if offset >= a.TrackCount {
		return missing()
	}
	first := offset
	for _, disc := range discs {
		if first >= disc.TrackCount {
			first -= disc.TrackCount
			continue
		}
		n := min(limit, disc.TrackCount-first)
		disc.Songs = make([]any, 0, n)
		for i := first + 1; i <= first+n; i++ {
			disc.Songs = append(disc.Songs, pluginAlbumSong(group, disc.Position, i))
		}
		next := ""
		if offset+n < a.TrackCount {
			next = strconv.Itoa(offset + n)
		}
		return ok(object{
			"album": group.Album.raw, "discCount": len(discs), "trackCount": a.TrackCount,
			"complete": next == "", "cursor": next, "discs": []pluginArchiveDisc{disc},
		})
	}
	return missing()
}

func pluginAlbumSong(group nestedTrackGroup, disc, index int) any {
	for _, song := range group.Songs {
		if song.fields.Disc == disc && song.fields.Index == index {
			return song.raw
		}
	}
	code := disc*100 + index
	return object{
		"number": code, "name": "海岸档案 " + strconv.Itoa(code), "disc": disc, "index": index,
		"performers": group.Album.fields.Credits, "playback": object{"milliseconds": 170000 + code*100},
		"master": object{"id": "archive-recording-" + strconv.Itoa(code)},
	}
}
