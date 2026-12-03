package upstreammock

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

//go:embed testdata/plugin-track-flat.json
var pluginFlatFixture []byte

//go:embed testdata/plugin-track-nested.json
var pluginNestedFixture []byte

// 只解码筛选使用的字段，响应中保留源条目的完整内容。
type pluginTrackEntry[T any] struct {
	fields T
	raw    json.RawMessage
}

func (e *pluginTrackEntry[T]) UnmarshalJSON(b []byte) error {
	e.raw = slices.Clone(b)
	return json.Unmarshal(b, &e.fields)
}

type flatTrackFields struct {
	Song      string `json:"song"`
	Performer string `json:"performer"`
	Record    string `json:"record"`
	Seconds   int    `json:"seconds"`
}

type nestedAlbumFields struct {
	Code       string                 `json:"code"`
	Name       string                 `json:"name"`
	Credits    []nestedTrackPerformer `json:"albumCredits"`
	TrackCount int                    `json:"trackCount"`
	Pressing   struct {
		Media []pluginArchiveDisc `json:"media"`
	} `json:"pressing"`
}

type nestedTrackPerformer struct {
	Name string `json:"name"`
}

type nestedTrackFields struct {
	Name       string                 `json:"name"`
	Disc       int                    `json:"disc"`
	Index      int                    `json:"index"`
	Performers []nestedTrackPerformer `json:"performers"`
	Playback   struct {
		Milliseconds int `json:"milliseconds"`
	} `json:"playback"`
}

type nestedTrackGroup struct {
	Album pluginTrackEntry[nestedAlbumFields]   `json:"album"`
	Songs []pluginTrackEntry[nestedTrackFields] `json:"songs"`
}

type pluginTrackCatalogs struct {
	flat   []pluginTrackEntry[flatTrackFields]
	nested []nestedTrackGroup
}

func loadPluginTrackCatalogs() (pluginTrackCatalogs, error) {
	var catalogs pluginTrackCatalogs
	if err := json.Unmarshal(pluginFlatFixture, &catalogs.flat); err != nil {
		return catalogs, fmt.Errorf("plugin-track-flat.json: %w", err)
	}
	if err := json.Unmarshal(pluginNestedFixture, &catalogs.nested); err != nil {
		return catalogs, fmt.Errorf("plugin-track-nested.json: %w", err)
	}
	return catalogs, nil
}

func (s *Server) flatPluginTracks(r *http.Request, empty bool) response {
	if empty {
		return missing()
	}
	q := r.URL.Query()
	duration, limit, err := pluginTrackBounds(q, "seconds", "take")
	if err != nil {
		return problem(http.StatusBadRequest, err.Error())
	}
	song, artist, album := q.Get("song"), q.Get("performer"), q.Get("record")
	var matches []json.RawMessage
	for _, entry := range s.pluginTracks.flat {
		track := entry.fields
		if strings.EqualFold(song, track.Song) &&
			(artist == "" || strings.EqualFold(artist, track.Performer)) &&
			(album == "" || strings.EqualFold(album, track.Record)) &&
			(duration == 0 || duration == track.Seconds) {
			matches = append(matches, entry.raw)
		}
	}
	if len(matches) == 0 {
		return missing()
	}
	return ok(object{"matches": matches[:min(limit, len(matches))], "more": len(matches) > limit})
}

func (s *Server) nestedPluginTracks(r *http.Request, empty bool) response {
	if empty {
		return missing()
	}
	q := r.URL.Query()
	duration, limit, err := pluginTrackBounds(q, "duration_s", "page_size")
	if err != nil {
		return problem(http.StatusBadRequest, err.Error())
	}
	name, artist, album := q.Get("name"), q.Get("credited"), q.Get("release")
	albums := make([]object, 0)
	total := 0
	for _, group := range s.pluginTracks.nested {
		if album != "" && !strings.EqualFold(album, group.Album.fields.Name) {
			continue
		}
		var songs []json.RawMessage
		for _, entry := range group.Songs {
			track := entry.fields
			if !strings.EqualFold(name, track.Name) || (duration != 0 && duration != track.Playback.Milliseconds/1000) {
				continue
			}
			if artist != "" && !slices.ContainsFunc(track.Performers, func(performer nestedTrackPerformer) bool {
				return strings.EqualFold(artist, performer.Name)
			}) {
				continue
			}
			total++
			if total <= limit {
				songs = append(songs, entry.raw)
			}
		}
		if len(songs) != 0 {
			albums = append(albums, object{"album": group.Album.raw, "songs": songs})
		}
	}
	return ok(object{"count": total, "albums": albums})
}

func pluginTrackBounds(q url.Values, durationKey, limitKey string) (int, int, error) {
	duration, err := strconv.Atoi(q.Get(durationKey))
	if err != nil || duration < 0 {
		return 0, 0, fmt.Errorf("%s 必须是非负整数", durationKey)
	}
	limit, err := strconv.Atoi(q.Get(limitKey))
	if err != nil || limit < 1 {
		return 0, 0, fmt.Errorf("%s 必须是正整数", limitKey)
	}
	return duration, limit, nil
}
