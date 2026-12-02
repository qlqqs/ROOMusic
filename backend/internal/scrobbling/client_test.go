package scrobbling

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/buildinfo"
)

func testHTTPClient(client *http.Client) func(context.Context, *sql.Tx, string) (*http.Client, error) {
	return func(context.Context, *sql.Tx, string) (*http.Client, error) { return client, nil }
}

func TestLastFMSigning(t *testing.T) {
	forms := make(chan url.Values, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		forms <- r.PostForm
		io.WriteString(w, `{"session":{"name":"listener","key":"session-key"}}`)
	}))
	defer server.Close()
	s := &Service{mock: server.URL, client: testHTTPClient(server.Client())}
	keys := appKeys{api: "test-key", secret: "test-secret"}
	result, err := s.lastCall(t.Context(), keys, url.Values{
		"token": {"test-token"}, "method": {"auth.getSession"},
		"format": {"xml"}, "callback": {"example"},
	})
	if err != nil || result.Session != (lastSession{"listener", "session-key"}) {
		t.Fatalf("兑换结果不符，错误 %v", err)
	}
	// MD5("api_keytest-keymethodauth.getSessiontokentest-tokentest-secret")
	form := <-forms
	if got := form.Get("api_sig"); got != "e41d3e6ad9435493c2d9fdd15598a30e" || form.Get("format") != "json" {
		t.Fatalf("签名或格式不符：%q, %q", got, form.Get("format"))
	}
}

func TestLastFMNowPlayingEncoding(t *testing.T) {
	forms := make(chan url.Values, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		forms <- r.PostForm
		io.WriteString(w, `{"nowplaying":{"ignoredMessage":{"code":"0"}}}`)
	}))
	defer server.Close()
	s := &Service{mock: server.URL, client: testHTTPClient(server.Client())}
	result, err := s.submitLast(t.Context(), appKeys{api: "test-key", secret: "test-secret"}, "test-session", []track{{
		playID: "fixture", title: "Display track", artist: "Display artist",
		album: "Display album", albumArtist: "Display album artist", durationMS: 123456, position: 7,
		recordingMBID: "recording-id", start: time.Unix(1770000123, 0),
	}}, true)
	if err != nil || result.sent || len(result.done) != 0 {
		t.Fatalf("正在播放的提交结果 %+v / %v", result, err)
	}
	form := <-forms
	for key, want := range map[string]string{
		"method": "track.updateNowPlaying", "track": "Display track", "artist": "Display artist",
		"album": "Display album", "albumArtist": "Display album artist",
		"duration": "123", "trackNumber": "7", "mbid": "recording-id",
	} {
		if got := form.Get(key); got != want {
			t.Errorf("正在播放字段 %s=%q，期望 %q", key, got, want)
		}
	}
	for _, key := range []string{"timestamp", "timestamp[0]", "track[0]"} {
		if form.Has(key) {
			t.Errorf("正在播放请求包含计次字段 %s", key)
		}
	}
}

func TestListenBrainzMetadataAndBatchEncoding(t *testing.T) {
	type captured struct {
		payload submission
		size    int
	}
	requests := make(chan captured, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		var data submission
		if err := json.Unmarshal(raw, &data); err != nil {
			t.Error(err)
		}
		if r.URL.Path != "/1/submit-listens" || !strings.HasPrefix(r.UserAgent(), "ROOMusic/") {
			t.Errorf("请求路径或 User-Agent 不符：%s / %s", r.URL.Path, r.UserAgent())
		}
		requests <- captured{data, len(raw)}
		io.WriteString(w, `{"status":"ok"}`)
	}))
	defer server.Close()
	song := track{
		playID: "first", title: "Display track", artist: "Display artist",
		album: "Display release", albumArtist: "Display album artist",
		recordingMBID: "recording-id", releaseMBID: "release-id",
		start: time.Unix(1770000123, 987000000), durationMS: 123456, position: 7,
	}
	for _, tc := range []struct {
		name      string
		tracks    []track
		playing   bool
		wantCount int
	}{
		{"single", []track{song}, false, 1},
		{"playing_now", []track{song}, true, 1},
		{"import", []track{song, {playID: "oversize", title: strings.Repeat("x", 10241)}, {playID: "second", title: "Second"}}, false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Service{client: testHTTPClient(server.Client())}
			result, err := s.submitBrainz(t.Context(), nil, "user", server.URL, "test-token", tc.tracks, tc.playing)
			if err != nil || !result.sent || len(result.done) != len(tc.tracks) {
				t.Fatalf("提交结果=%+v, err=%v", result, err)
			}
			if tc.name == "import" && !reflect.DeepEqual(result.done, []string{"oversize", "first", "second"}) {
				t.Fatalf("完成条目=%v", result.done)
			}
			got := <-requests
			if got.payload.Type != tc.name || len(got.payload.Payload) != tc.wantCount {
				t.Fatalf("提交类型和条数=%s/%d", got.payload.Type, len(got.payload.Payload))
			}
			var item listen
			if err := json.Unmarshal(got.payload.Payload[0], &item); err != nil {
				t.Fatal(err)
			}
			want := metadata{"Display artist", "Display track", "Display release", additionalInfo{"recording-id", "release-id", 123456, 7, "ROOMusic", item.Track.Info.Version, "Display album artist"}}
			if item.Track != want || item.Track.Info.Version == "" {
				t.Errorf("实际元数据 %+v", item.Track)
			}
			if tc.playing && item.At != nil || !tc.playing && (item.At == nil || *item.At != 1770000123) {
				t.Error("开始时间与提交类型不符")
			}
		})
	}
	t.Run("request size", func(t *testing.T) {
		long := song
		long.title = ""
		version := buildinfo.Current().Version
		if version == "" {
			version = "dev"
		}
		longArtist := metadata{long.artist, long.title, long.album, additionalInfo{long.recordingMBID, long.releaseMBID, long.durationMS, long.position, "ROOMusic", version, long.albumArtist}}
		at := long.start.Unix()
		raw, err := json.Marshal(listen{&at, longArtist})
		if err != nil {
			t.Fatal(err)
		}
		long.title += strings.Repeat("x", 10240-len(raw))
		tracks := make([]track, 1000)
		for i := range tracks {
			tracks[i] = long
			tracks[i].playID = fmt.Sprint(i)
		}
		s := &Service{client: testHTTPClient(server.Client())}
		result, err := s.submitBrainz(t.Context(), nil, "user", server.URL, "test-token", tracks, false)
		if err != nil || !result.sent {
			t.Fatalf("提交临界大小失败：%v", err)
		}
		got := <-requests
		if got.size > 10240000 || len(got.payload.Payload) != 999 || len(result.done) != 999 || result.done[998] != "998" {
			t.Fatalf("字节截断结果：字节 %d，发送 %d，完成 %d", got.size, len(got.payload.Payload), len(result.done))
		}
	})
}

func TestScrobbleRetryClassification(t *testing.T) {
	for _, tc := range []struct {
		status        int
		header, value string
		delay         time.Duration
		want          error
	}{
		{429, "Retry-After", "17", 17 * time.Second, ErrUnavailable},
		{503, "X-RateLimit-Reset-In", "11", 11 * time.Second, ErrUnavailable},
		{503, "Retry-After", "invalid", 0, ErrUnavailable},
		{401, "", "", 0, ErrCredential},
		{400, "", "", 0, ErrUnavailable},
	} {
		t.Run(fmt.Sprint(tc.status, "/", tc.value), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.header != "" {
					w.Header().Set(tc.header, tc.value)
				}
				w.WriteHeader(tc.status)
			}))
			defer server.Close()
			s := &Service{client: testHTTPClient(server.Client())}
			req, err := http.NewRequestWithContext(t.Context(), "GET", server.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			err = s.request(t.Context(), nil, "user", req, nil, false)
			if !errors.Is(err, tc.want) {
				t.Fatalf("结果 %v，期望 %v", err, tc.want)
			}
			var retry *retryError
			if tc.status >= 429 && (!errors.As(err, &retry) || retry.delay != tc.delay) {
				t.Fatalf("退避信息 %+v，期望 %v", retry, tc.delay)
			}
		})
	}
}
