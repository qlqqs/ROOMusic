package httpapi

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
)

// HLS 列表是否压缩与全站中间件对同一请求的判断一致。
func TestHLSPlaylistCompressionMatchesMiddleware(t *testing.T) {
	playlist := []byte("#EXTM3U\n" + strings.Repeat("#EXTINF:4.000,\n0.m4s\n", 100))
	site := httpserver.Compress(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(playlist)
	}))
	for _, tc := range []struct {
		name       string
		encodings  []string
		compressed bool
	}{
		{"gzip", []string{"gzip"}, true},
		{"q 为 0", []string{"gzip;q=0"}, false},
		{"q 为 0.5", []string{"gzip;q=0.5"}, true},
		{"列表里有 gzip", []string{"br, gzip"}, true},
		{"identity", []string{"identity"}, false},
		{"不带头", nil, false},
		{"多个头，后一个是 gzip", []string{"br", "gzip"}, true},
		{"多个头，gzip 的 q 为 0", []string{"br", "gzip;q=0"}, false},
		{"x-gzip", []string{"x-gzip"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/data", nil)
			for _, encoding := range tc.encodings {
				request.Header.Add("Accept-Encoding", encoding)
			}
			response, reference := httptest.NewRecorder(), httptest.NewRecorder()
			writeHLSPlaylist(response, request, playlist)
			site.ServeHTTP(reference, request)

			header := response.Result().Header
			if got, want := header.Get("Content-Encoding"), reference.Result().Header.Get("Content-Encoding"); got != want {
				t.Errorf("Content-Encoding 为 %q，全站中间件为 %q", got, want)
			}
			if got := header.Values("Vary"); !slices.Equal(got, []string{"Accept-Encoding"}) {
				t.Errorf("Vary = %q", got)
			}
			if got := header.Get("Content-Type"); got != "application/vnd.apple.mpegurl" {
				t.Errorf("Content-Type = %q", got)
			}
			body, encoding, length := response.Body.Bytes(), "", strconv.Itoa(len(playlist))
			if tc.compressed {
				// 压缩后的长度事先不知道，不能带原文的长度。
				encoding, length = "gzip", ""
				reader, err := gzip.NewReader(bytes.NewReader(body))
				if err != nil {
					t.Fatalf("响应不是 gzip：%v", err)
				}
				if body, err = io.ReadAll(reader); err != nil {
					t.Fatal(err)
				}
			}
			if got := header.Get("Content-Encoding"); got != encoding {
				t.Errorf("Content-Encoding = %q，期望 %q", got, encoding)
			}
			if got := header.Get("Content-Length"); got != length {
				t.Errorf("Content-Length = %q，期望 %q", got, length)
			}
			if !bytes.Equal(body, playlist) {
				t.Errorf("列表内容有 %d 字节，与 %d 字节的原文不同", len(body), len(playlist))
			}
		})
	}
}
