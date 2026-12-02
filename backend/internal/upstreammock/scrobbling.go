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
		return ok(object{"session": object{"name": "mock-lastfm", "key": "mock-session-key"}})
	case "track.updateNowPlaying":
		return ok(object{"nowplaying": object{"ignoredMessage": object{"code": "0"}}})
	case "track.scrobble":
		return lastFMScrobbles(r, false)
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
	if r.Method == "GET" {
		return ok(object{"valid": valid, "user_name": "mock-listener"})
	}
	if !valid {
		return problem(401, "凭据无效")
	}
	var data struct {
		Type    string            `json:"listen_type"`
		Payload []json.RawMessage `json:"payload"`
	}
	if err := json.NewDecoder(r.Body).Decode(&data); err != nil || len(data.Payload) == 0 || len(data.Payload) > 1000 {
		return problem(400, "批次大小无效")
	}
	for _, raw := range data.Payload {
		if len(raw) > 10240 {
			return problem(400, "记录过大")
		}
	}
	return ok(object{"status": "ok"})
}
