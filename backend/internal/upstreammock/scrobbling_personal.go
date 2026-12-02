package upstreammock

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type mockListen struct {
	At    int64  `json:"listened_at"`
	MSID  string `json:"recording_msid"`
	Track struct {
		Artist string `json:"artist_name"`
		Title  string `json:"track_name"`
		Album  string `json:"release_name"`
	} `json:"track_metadata"`
}
type mockPlaylist struct {
	owner, title string
	public       bool
	tracks       []mockTrack
}
type mockTrack struct {
	Identifier []string `json:"identifier"`
}
type mockScrobbles struct {
	listens   map[string]map[mockListen]bool
	msids     map[[3]string]string
	loves     map[[2]string]bool
	lastLoves map[[3]string]bool
	playlists map[string]*mockPlaylist
}

func newMockScrobbles() mockScrobbles {
	return mockScrobbles{listens: make(map[string]map[mockListen]bool), msids: make(map[[3]string]string),
		loves: make(map[[2]string]bool), lastLoves: make(map[[3]string]bool), playlists: make(map[string]*mockPlaylist)}
}
func (s *mockScrobbles) addListen(user string, l mockListen) {
	key := [3]string{l.Track.Artist, l.Track.Title, l.Track.Album}
	if s.msids[key] == "" {
		s.msids[key] = uuid.New()
	}
	l.MSID = s.msids[key]
	if s.listens[user] == nil {
		s.listens[user] = make(map[mockListen]bool)
	}
	s.listens[user][l] = true
}
func (s *Server) mockUserListens(r *http.Request) response {
	q := r.URL.Query()
	if q.Has("min_ts") && q.Has("max_ts") {
		return problem(400, "时间边界互斥")
	}
	minTS, maxTS := int64(0), int64(1<<63-1)
	count := 25
	var err error
	if q.Has("min_ts") {
		minTS, err = strconv.ParseInt(q.Get("min_ts"), 10, 64)
	}
	if q.Has("max_ts") {
		maxTS, err = strconv.ParseInt(q.Get("max_ts"), 10, 64)
	}
	if err != nil {
		return problem(400, "时间边界无效")
	}
	if q.Has("count") {
		count, err = strconv.Atoi(q.Get("count"))
	}
	if err != nil || count <= 0 || count > 1000 {
		return problem(400, "条数无效")
	}
	listens := []mockListen{}
	for l := range s.scrobbles.listens[r.PathValue("name")] {
		if l.At > minTS && l.At < maxTS {
			listens = append(listens, l)
		}
	}
	slices.SortFunc(listens, func(a, b mockListen) int {
		if a.At > b.At {
			return -1
		}
		if a.At < b.At {
			return 1
		}
		return strings.Compare(a.Track.Title, b.Track.Title)
	})
	return ok(object{"payload": object{"listens": listens[:min(count, len(listens))], "user_id": r.PathValue("name")}})
}
func (s *Server) lookupRecording(r *http.Request) response {
	q := r.URL.Query()
	artist, title := q.Get("artist_name"), q.Get("recording_name")
	if artist == "" || title == "" {
		return problem(400, "需要艺人和曲名")
	}
	for _, v := range s.data.Recordings {
		if strings.EqualFold(title, v.Title) && strings.EqualFold(artist, s.data.artist(v.Artist).Name) {
			return ok(object{"recording_mbid": v.ID})
		}
	}
	return ok(object{})
}
func (s *Server) mockFeedback(r *http.Request, user string) response {
	var in struct {
		MBID  *string `json:"recording_mbid"`
		MSID  *string `json:"recording_msid"`
		Score *int    `json:"score"`
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || in.Score == nil || *in.Score < -1 || *in.Score > 1 || in.MBID == nil && in.MSID == nil {
		return problem(400, "红心参数无效")
	}
	for _, id := range []*string{in.MBID, in.MSID} {
		if id != nil && !uuid.Valid(*id) {
			return problem(400, "录音编号无效")
		}
	}
	for _, id := range []*string{in.MBID, in.MSID} {
		if id != nil {
			key := [2]string{user, *id}
			if *in.Score == 0 {
				delete(s.scrobbles.loves, key)
			} else {
				s.scrobbles.loves[key] = *in.Score == 1
			}
		}
	}
	return ok(object{"status": "ok"})
}

const mockPlaylistExt = "https://musicbrainz.org/doc/jspf#playlist"
const mockRecordingURI = "https://musicbrainz.org/recording/"

type playlistInput struct {
	Title     *string `json:"title"`
	Extension map[string]struct {
		Public *bool `json:"public"`
	} `json:"extension"`
	Tracks []struct {
		Identifier json.RawMessage `json:"identifier"`
	} `json:"track"`
}

func parsePlaylist(r *http.Request) (*playlistInput, []mockTrack, bool) {
	var doc struct {
		Playlist *playlistInput `json:"playlist"`
	}
	if decodeJSON(r.Body, &doc) != nil || doc.Playlist == nil {
		return nil, nil, false
	}
	p := doc.Playlist
	if p.Title != nil && *p.Title == "" {
		return nil, nil, false
	}
	tracks := make([]mockTrack, 0, len(p.Tracks))
	for _, t := range p.Tracks {
		var uris []string
		if json.Unmarshal(t.Identifier, &uris) != nil {
			var legacy string
			if json.Unmarshal(t.Identifier, &legacy) != nil {
				return nil, nil, false
			}
			uris = []string{legacy}
		}
		i := slices.IndexFunc(uris, func(uri string) bool { id, ok := strings.CutPrefix(uri, mockRecordingURI); return ok && uuid.Valid(id) })
		if i < 0 {
			return nil, nil, false
		}
		tracks = append(tracks, mockTrack{[]string{uris[i]}})
	}
	return p, tracks, true
}

func (s *Server) mockPlaylist(r *http.Request, user string) response {
	id := r.PathValue("id")
	p := s.scrobbles.playlists[id]
	if id != "" {
		if !uuid.Valid(id) {
			return problem(400, "歌单编号无效")
		}
		if p == nil || p.owner != user && !p.public {
			return missing()
		}
		if r.Method == "GET" {
			return ok(object{"playlist": object{"title": p.title, "track": p.tracks, "extension": object{mockPlaylistExt: object{"public": p.public}}}})
		}
		if p.owner != user {
			return problem(403, "无权修改此歌单")
		}
	}
	switch {
	case id == "", strings.Contains(r.URL.Path, "/edit/"), strings.HasSuffix(r.URL.Path, "/item/add"), r.PathValue("offset") != "":
		in, tracks, valid := parsePlaylist(r)
		if !valid {
			return problem(400, "JSPF 歌单无效")
		}
		public := in.Extension[mockPlaylistExt].Public
		switch {
		case id == "":
			if in.Title == nil || public == nil {
				return problem(400, "需要歌单名称和公开状态")
			}
			id = uuid.New()
			s.scrobbles.playlists[id] = &mockPlaylist{user, *in.Title, *public, tracks}
			return ok(object{"status": "ok", "playlist_mbid": id})
		case strings.Contains(r.URL.Path, "/edit/"):
			if in.Title != nil {
				p.title = *in.Title
			}
			if public != nil {
				p.public = *public
			}
		default:
			if in.Tracks == nil || len(tracks) > 100 {
				return problem(400, "每次追加最多 100 首")
			}
			offset := len(p.tracks)
			if raw := r.PathValue("offset"); raw != "" {
				n, err := strconv.Atoi(raw)
				if err != nil || n < 0 {
					return missing()
				}
				offset = min(n, offset)
			}
			p.tracks = slices.Insert(p.tracks, offset, tracks...)
		}
	case strings.HasSuffix(r.URL.Path, "/item/delete"):
		var in struct{ Index, Count *int }
		if decodeJSON(r.Body, &in) != nil || in.Index == nil || in.Count == nil || *in.Count <= 0 || *in.Index < 0 || *in.Count > len(p.tracks)-*in.Index {
			return problem(400, "删除范围无效")
		}
		p.tracks = slices.Delete(p.tracks, *in.Index, *in.Index+*in.Count)
	case strings.HasSuffix(r.URL.Path, "/item/move"):
		var in struct {
			MBID            string
			From, To, Count *int
		}
		if decodeJSON(r.Body, &in) != nil || !uuid.Valid(in.MBID) || in.From == nil || in.To == nil || in.Count == nil ||
			*in.Count <= 0 || *in.From < 0 || *in.Count > len(p.tracks)-*in.From || *in.To < 0 || *in.To > len(p.tracks)-*in.Count {
			return problem(400, "移动范围无效")
		}
		items := slices.Clone(p.tracks[*in.From : *in.From+*in.Count])
		p.tracks = slices.Delete(p.tracks, *in.From, *in.From+*in.Count)
		p.tracks = slices.Insert(p.tracks, *in.To, items...)
	case r.PathValue("action") == "delete":
		delete(s.scrobbles.playlists, id)
	default:
		return missing()
	}
	return ok(object{"status": "ok"})
}
