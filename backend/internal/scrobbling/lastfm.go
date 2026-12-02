package scrobbling

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Last.fm 协议待真实账号核对：网页授权传 api_key、cb，回调的 token 用 auth.getSession 交换；
// api_sig 将除 format、callback 外的参数按名字排序，拼接名和值及 shared secret 后取 MD5。
// track.scrobble 最多 50 首，timestamp 为开始时刻 UTC 秒；track.updateNowPlaying 使用无下标字段。
// 错误 9 表示会话失效，11、16 为临时故障，29 为限速；ignoredMessage 非零的条目不重试。
const lastBatchSize = 50

var bundledAPIKey, bundledSharedSecret string

func (s *Service) authorizationURL(key, cb string) string {
	base := "https://www.last.fm/api/auth/"
	if s.mock != "" {
		base = s.mock + "/lastfm/auth/"
	}
	return base + "?" + url.Values{"api_key": {key}, "cb": {cb}}.Encode()
}

type lastSession struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}
type lastResponse struct {
	Code      int         `json:"error"`
	Session   lastSession `json:"session"`
	Scrobbles struct {
		Scrobble json.RawMessage `json:"scrobble"`
	} `json:"scrobbles"`
	NowPlaying json.RawMessage `json:"nowplaying"`
}

func (r lastResponse) failure() error {
	switch r.Code {
	case 0:
		return nil
	case 9, 4, 14, 15:
		return ErrCredential
	case 6:
		return errListenRejected
	case 11, 16:
		return &retryError{}
	case 29:
		return &retryError{30 * time.Second}
	default:
		return ErrUnavailable
	}
}

func (s *Service) lastCall(ctx context.Context, k appKeys, form url.Values) (lastResponse, error) {
	form.Set("api_key", k.api)
	names := make([]string, 0, len(form))
	for name := range form {
		if name != "format" && name != "callback" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	hash := md5.New()
	for _, name := range names {
		hash.Write([]byte(name))
		hash.Write([]byte(form.Get(name)))
	}
	hash.Write([]byte(k.secret))
	form.Set("api_sig", hex.EncodeToString(hash.Sum(nil)))
	form.Set("format", "json")
	endpoint := "https://ws.audioscrobbler.com/2.0/"
	if s.mock != "" {
		endpoint = s.mock + "/lastfm/2.0/"
	}
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return lastResponse{}, ErrUnavailable
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out lastResponse
	err = s.request(ctx, nil, "admin", req, &out, true)
	return out, err
}
func (s *Service) session(ctx context.Context, k appKeys, token string) (lastSession, error) {
	res, err := s.lastCall(ctx, k, url.Values{"method": {"auth.getSession"}, "token": {token}})
	if err == nil && (!validSecret(res.Session.Key) || res.Session.Name == "" || res.Session.Name == token || res.Session.Name == res.Session.Key) {
		err = ErrUnavailable
	}
	return res.Session, err
}
func (s *Service) submitLast(ctx context.Context, k appKeys, credential string, tracks []track, playing bool) (batchResult, error) {
	method := "track.scrobble"
	if playing {
		method = "track.updateNowPlaying"
	}
	form := url.Values{"method": {method}, "sk": {credential}}
	for i, t := range tracks {
		suffix := ""
		if !playing {
			suffix = "[" + strconv.Itoa(i) + "]"
			form.Set("timestamp"+suffix, strconv.FormatInt(t.start.Unix(), 10))
		}
		form.Set("artist"+suffix, t.artist)
		form.Set("track"+suffix, t.title)
		for key, value := range map[string]string{"album": t.album, "albumArtist": t.albumArtist, "mbid": t.recordingMBID} {
			if value != "" {
				form.Set(key+suffix, value)
			}
		}
		if t.position > 0 {
			form.Set("trackNumber"+suffix, strconv.Itoa(t.position))
		}
		if t.durationMS > 0 {
			form.Set("duration"+suffix, strconv.Itoa(t.durationMS/1000))
		}
	}
	res, err := s.lastCall(ctx, k, form)
	if err != nil {
		return batchResult{}, err
	}
	if playing {
		if len(res.NowPlaying) == 0 {
			return batchResult{}, ErrUnavailable
		}
		return batchResult{}, nil
	}
	var items []struct {
		Ignored struct {
			Code string `json:"code"`
		} `json:"ignoredMessage"`
	}
	raw := res.Scrobbles.Scrobble
	if len(raw) > 0 && raw[0] == '{' {
		raw = append(append([]byte{'['}, raw...), ']')
	}
	if json.Unmarshal(raw, &items) != nil || len(items) != len(tracks) {
		return batchResult{}, ErrUnavailable
	}
	var out batchResult
	for i, item := range items {
		code, err := strconv.Atoi(item.Ignored.Code)
		if err != nil {
			return batchResult{}, ErrUnavailable
		}
		out.done = append(out.done, tracks[i].playID)
		if code == 0 {
			out.delivered = append(out.delivered, tracks[i].playID)
		}
		out.sent = out.sent || code == 0
	}
	return out, nil
}
