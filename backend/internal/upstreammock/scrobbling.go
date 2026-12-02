package upstreammock

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func mockLastFMAuthorize(w http.ResponseWriter, r *http.Request) {
	cb, err := url.Parse(r.URL.Query().Get("cb"))
	if err != nil || cb.Host == "" || cb.User != nil || (cb.Scheme != "http" && cb.Scheme != "https") || cb.Path != "/settings/account" {
		http.Error(w, "回调地址无效", 400)
		return
	}
	values := cb.Query()
	values.Set("token", "mock-authorized")
	cb.RawQuery = values.Encode()
	http.Redirect(w, r, cb.String(), http.StatusFound)
}
func (s *Server) lastFM(r *http.Request, missing bool) response {
	if missing {
		return problem(404, "未找到")
	}
	if r.ParseForm() != nil || r.PostForm.Get("api_sig") == "" {
		return problem(400, "缺少签名")
	}
	switch r.PostForm.Get("method") {
	case "auth.getSession":
		if r.PostForm.Get("token") == "" || r.PostForm.Get("token") == "invalid" {
			return ok(object{"error": 14})
		}
		if r.PostForm.Get("token") == "synthetic-alternate" {
			return ok(object{"session": object{"name": "mock-lastfm-alternate", "key": "mock-alternate-session"}})
		}
		return ok(object{"session": object{"name": "mock-lastfm", "key": "mock-session-key"}})
	case "track.updateNowPlaying":
		return ok(object{"nowplaying": object{"ignoredMessage": object{"code": "0"}}})
	case "track.scrobble":
		return lastFMScrobbles(r, false)
	case "track.love", "track.unlove":
		artist, track := r.PostForm.Get("artist"), r.PostForm.Get("track")
		if r.PostForm.Get("sk") == "" || artist == "" || track == "" {
			return problem(400, "红心参数无效")
		}
		s.mu.Lock()
		user := "mock-lastfm"
		if r.PostForm.Get("sk") == "mock-alternate-session" {
			user = "mock-lastfm-alternate"
		}
		key := [3]string{user, artist, track}
		if r.PostForm.Get("method") == "track.love" {
			s.scrobbles.lastLoves[key] = true
		} else {
			delete(s.scrobbles.lastLoves, key)
		}
		s.mu.Unlock()
		return ok(object{})
	default:
		return problem(400, "未知方法")
	}
}
func lastFMScrobbles(r *http.Request, ignored bool) response {
	if r.ParseForm() != nil {
		return problem(400, "表单无效")
	}
	var items []object
	for i := 0; r.PostForm.Has("track[" + strconv.Itoa(i) + "]"); i++ {
		code := "0"
		if ignored && i == 0 {
			code = "1"
		}
		items = append(items, object{"ignoredMessage": object{"code": code}})
	}
	if len(items) == 0 || len(items) > 50 {
		return problem(400, "批次大小无效")
	}
	return ok(object{"scrobbles": object{"scrobble": items}})
}
func (s *Server) listenBrainz(r *http.Request, missing bool) response {
	if missing {
		return problem(404, "未找到")
	}
	token, okToken := strings.CutPrefix(r.Header.Get("Authorization"), "Token ")
	valid := okToken && token != "" && token != "invalid"
	user := "mock-listener"
	if token == "synthetic-alternate" {
		user = "mock-alternate"
	}
	if r.URL.Path == "/listenbrainz/1/validate-token" {
		return ok(object{"valid": valid, "user_name": user})
	}
	if !valid {
		return problem(401, "凭据无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case strings.Contains(r.URL.Path, "/playlist/"):
		return s.mockPlaylist(r, user)
	case strings.HasSuffix(r.URL.Path, "/recording-feedback"):
		return s.mockFeedback(r, user)
	case strings.HasSuffix(r.URL.Path, "/metadata/lookup/"):
		return s.lookupRecording(r)
	case strings.HasSuffix(r.URL.Path, "/listens"):
		return s.mockUserListens(r)
	}
	var data struct {
		Type    string            `json:"listen_type"`
		Payload []json.RawMessage `json:"payload"`
	}
	if err := json.NewDecoder(r.Body).Decode(&data); err != nil || len(data.Payload) == 0 || len(data.Payload) > 1000 {
		return problem(400, "批次大小无效")
	}
	var submitted []mockListen
	for _, raw := range data.Payload {
		if len(raw) > 10240 {
			return problem(400, "记录过大")
		}
		if data.Type != "playing_now" {
			var l mockListen
			if json.Unmarshal(raw, &l) != nil || l.At == 0 {
				return problem(400, "记录缺少播放时间")
			}
			submitted = append(submitted, l)
		}
	}
	for _, l := range submitted {
		s.scrobbles.addListen(user, l)
	}
	return ok(object{"status": "ok"})
}
