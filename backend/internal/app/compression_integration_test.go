package app

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
)

// 同一请求带与不带 gzip 各取一次：解压后逐字节相同，除传输编码外响应头相同。
func TestPostgreSQLResponseCompression(t *testing.T) {
	a := newSubsonicTestApplication(t)
	admin := setupSubsonicAdmin(t, a)
	f := &personalFixture{t: t, app: a, user: admin}
	for i := range 12 {
		f.create(fmt.Sprintf("压缩用的合成歌单 %d", i+1), []string{})
	}
	get := func(path string, user *integrationTestUser, encoding string) *httptest.ResponseRecorder {
		t.Helper()
		headers := map[string]string{"X-Request-ID": sampleRequestID}
		if encoding != "" {
			headers["Accept-Encoding"] = encoding
		}
		return a.request(t, http.MethodGet, path, nil, user, headers)
	}
	params := subsonicParameters(subsonicAdmin, subsonicPassword, "token")
	jsonQuery := params.Encode()
	params.Set("f", "xml")
	xmlQuery := params.Encode()

	for _, testCase := range []struct {
		name, path, contentType string
		user                    *integrationTestUser
	}{
		{"网页接口", playlistsURL, "application/json", &admin},
		{"Subsonic JSON", "/rest/getPlaylists.view?" + jsonQuery, "application/json", nil},
		{"Subsonic XML", "/rest/getPlaylists.view?" + xmlQuery, "application/xml; charset=utf-8", nil},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			plain, compressed := get(testCase.path, testCase.user, ""), get(testCase.path, testCase.user, "gzip")
			for _, response := range []*httptest.ResponseRecorder{plain, compressed} {
				if response.Code != http.StatusOK || response.Header().Get("Content-Type") != testCase.contentType ||
					!slices.Equal(response.Header().Values("Vary"), []string{"Accept-Encoding"}) {
					t.Fatalf("HTTP %d，响应头 %v", response.Code, response.Header())
				}
			}
			if plain.Header().Get("Content-Encoding") != "" || !bytes.Contains(plain.Body.Bytes(), []byte("压缩用的合成歌单 12")) {
				t.Fatalf("不接受 gzip 时应返回原文，响应头 %v", plain.Header())
			}
			if compressed.Header().Get("Content-Encoding") != "gzip" || compressed.Body.Len() >= plain.Body.Len() {
				t.Fatalf("接受 gzip 时应压缩，%d 字节，原文 %d 字节，响应头 %v", compressed.Body.Len(), plain.Body.Len(), compressed.Header())
			}
			reader, err := gzip.NewReader(compressed.Body)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := io.ReadAll(reader); err != nil || !bytes.Equal(got, plain.Body.Bytes()) {
				t.Fatalf("解压得到 %d 字节，%v，与原文 %d 字节不同", len(got), err, plain.Body.Len())
			}
			want, got := plain.Header().Clone(), compressed.Header().Clone()
			got.Del("Content-Encoding")
			if !maps.EqualFunc(got, want, slices.Equal) {
				t.Fatalf("压缩响应头为 %v，原文为 %v", got, want)
			}
		})
	}

	// 音频与封面接口缺少 id 时返回 XML 错误。XML 在压缩类型里，没有 Vary 说明走的是排除路由；
	// 不是“未知接口”说明排除表里的名字与 Subsonic 实际注册的一致。
	for _, endpoint := range []string{"stream", "download", "getCoverArt"} {
		for _, suffix := range []string{"", ".view"} {
			response := get("/rest/"+endpoint+suffix+"?"+xmlQuery, nil, "gzip")
			if response.Code != http.StatusOK || !strings.HasPrefix(response.Header().Get("Content-Type"), "application/xml") {
				t.Errorf("%s%s 为 HTTP %d：%s", endpoint, suffix, response.Code, response.Body)
			}
			if vary := response.Header().Values("Vary"); len(vary) != 0 || response.Header().Get("Content-Encoding") != "" {
				t.Errorf("%s%s 没有被排除，响应头 %v", endpoint, suffix, response.Header())
			}
		}
	}
}

// openEventStream 带 Accept-Encoding: gzip 打开播放事件流，返回逐帧读取的函数和处理函数结束的信号。
func openEventStream(t *testing.T, handler http.Handler, user integrationTestUser) (frame func() string, finished <-chan struct{}) {
	t.Helper()
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		handler.ServeHTTP(w, r)
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(func() {
		cancel()
		server.Close()
	})
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+zonesSamplePrefix+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	// 自己写这个请求头时，客户端不会代为解压，读到的就是线上的字节。
	request.Header.Set("Accept-Encoding", "gzip")
	request.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: user.token})
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" ||
		response.Header.Get("Content-Encoding") != "" || response.Header.Get("Vary") != "" {
		t.Fatalf("事件流为 HTTP %d，响应头 %v", response.StatusCode, response.Header)
	}
	reader := bufio.NewReader(response.Body)
	return func() string {
		t.Helper()
		var text strings.Builder
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("读取事件流：%v，已读 %q", err, text.String())
			}
			text.WriteString(line)
			if line == "\n" {
				return text.String()
			}
		}
	}, done
}

func requireSnapshotWhileOpen(t *testing.T, frame string, finished <-chan struct{}) {
	t.Helper()
	data, ok := strings.CutPrefix(frame, "event: snapshot\ndata: ")
	if !ok || !json.Valid([]byte(data)) {
		t.Fatalf("首帧为 %q", frame)
	}
	select {
	case <-finished:
		t.Fatal("首个快照到达时处理函数已经返回")
	default:
	}
}

func TestPostgreSQLPlaybackEventsAreNotCompressed(t *testing.T) {
	a := newIntegrationTestApplication(t)
	frame, finished := openEventStream(t, a.handler, a.createUser(t, "user"))
	requireSnapshotWhileOpen(t, frame(), finished)
}

// 心跳用播放区夹具的假时钟推进，不等真实的 15 秒；中间件的次序与应用相同。
func TestPostgreSQLPlaybackHeartbeatPassesCompression(t *testing.T) {
	f := newZonesSampleFixture(t)
	handler := httpserver.Compress(httpserver.Middleware(slog.New(slog.DiscardHandler), f.mux))
	start := f.clock.Now()
	frame, finished := openEventStream(t, handler, f.user)
	requireSnapshotWhileOpen(t, frame(), finished)
	// 快照写出之后才装心跳定时器，装好了再推进时钟。
	armed := func() bool {
		f.clock.mu.Lock()
		defer f.clock.mu.Unlock()
		return slices.ContainsFunc(f.clock.timers, func(timer *zonesSampleTimer) bool {
			return !timer.stopped && timer.at.Equal(start.Add(15*time.Second))
		})
	}
	for deadline := time.Now().Add(5 * time.Second); !armed(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("事件流没有安装 15 秒的心跳定时器")
		}
	}
	f.clock.Advance(15 * time.Second)
	if got := frame(); got != ": ping\n\n" {
		t.Fatalf("心跳帧为 %q", got)
	}
}
