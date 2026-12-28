package httpserver

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/textproto"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

// compressibleText 返回指定长度的合成文本，每行内容不同，解压后错位或串内容都能比出来。
func compressibleText(label string, size int) []byte {
	var text bytes.Buffer
	for line := 0; text.Len() < size; line++ {
		fmt.Fprintf(&text, "%s 第 %d 行\n", label, line)
	}
	return text.Bytes()[:size]
}

func gunzip(t *testing.T, compressed []byte) []byte {
	t.Helper()
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatalf("响应不是 gzip：%v", err)
	}
	// 只允许一个 gzip 流，结尾之后多写的内容也算错。
	reader.Multistream(false)
	content, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("解压：%v", err)
	}
	return content
}

// respond 写出带给定响应头的完整响应。
func respond(status int, header http.Header, body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		maps.Copy(w.Header(), header.Clone())
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}
}

func fetch(handler http.Handler, method, target string, header http.Header) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, nil)
	maps.Copy(request.Header, header.Clone())
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func acceptGzip(extra ...string) http.Header {
	header := http.Header{"Accept-Encoding": {"gzip"}}
	for i := 0; i < len(extra); i += 2 {
		header.Set(extra[i], extra[i+1])
	}
	return header
}

func headerWithoutVary(response *httptest.ResponseRecorder) http.Header {
	header := response.Result().Header.Clone()
	header.Del("Vary")
	return header
}

// requireUntouched 核对经过中间件的响应与不经过时相同，Vary 除外。
func requireUntouched(t *testing.T, handler http.Handler, method, target string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	want, got := fetch(handler, method, target, header), fetch(Compress(handler), method, target, header)
	if got.Code != want.Code || !bytes.Equal(got.Body.Bytes(), want.Body.Bytes()) {
		t.Fatalf("响应为 HTTP %d、%d 字节，期望 HTTP %d、%d 字节原文", got.Code, got.Body.Len(), want.Code, want.Body.Len())
	}
	if gotHeader, wantHeader := headerWithoutVary(got), headerWithoutVary(want); !maps.EqualFunc(gotHeader, wantHeader, slices.Equal) {
		t.Fatalf("响应头为 %v，期望 %v", gotHeader, wantHeader)
	}
	return got
}

func requireVary(t *testing.T, response *httptest.ResponseRecorder, want ...string) {
	t.Helper()
	if got := response.Result().Header.Values("Vary"); !slices.Equal(got, want) {
		t.Fatalf("Vary = %q，期望 %q", got, want)
	}
}

func requireCompressed(t *testing.T, response *httptest.ResponseRecorder, want []byte) {
	t.Helper()
	header := response.Result().Header
	if response.Code != http.StatusOK || header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("响应为 HTTP %d，Content-Encoding %q，期望 200 gzip", response.Code, header.Get("Content-Encoding"))
	}
	if got := gunzip(t, response.Body.Bytes()); !bytes.Equal(got, want) {
		t.Fatalf("解压得到 %d 字节，与 %d 字节的原文不同", len(got), len(want))
	}
}

func TestCompressSelectsContentTypes(t *testing.T) {
	body := compressibleText("类型", 8<<10)
	for _, contentType := range []string{
		"application/json", "application/xml", "text/xml", "text/html", "text/css", "text/javascript",
		"application/javascript", "text/plain", "image/svg+xml", "application/manifest+json",
		"application/json; charset=utf-8", "text/html;charset=utf-8", "Application/JSON", "TEXT/HTML ; Charset=UTF-8",
	} {
		t.Run("压缩 "+contentType, func(t *testing.T) {
			handler := respond(http.StatusOK, http.Header{"Content-Type": {contentType}}, body)
			response := fetch(Compress(handler), http.MethodGet, "/data", acceptGzip())
			requireCompressed(t, response, body)
			requireVary(t, response, "Accept-Encoding")
			if response.Body.Len() >= len(body) {
				t.Fatalf("压缩后 %d 字节，没有小于原文 %d 字节", response.Body.Len(), len(body))
			}
			if got := response.Header().Get("Content-Type"); got != contentType {
				t.Fatalf("Content-Type = %q，期望 %q", got, contentType)
			}
		})
	}
	for _, contentType := range []string{
		"image/png", "image/jpeg", "image/webp", "application/octet-stream", "text/event-stream", "audio/flac",
		"font/woff2", "application/zip", "application/vnd.apple.mpegurl", "application/jsonp", "",
	} {
		t.Run("不压 "+contentType, func(t *testing.T) {
			handler := respond(http.StatusOK, http.Header{"Content-Type": {contentType}}, body)
			requireVary(t, requireUntouched(t, handler, http.MethodGet, "/data", acceptGzip()))
		})
	}
}

func TestCompressDeclaredLengthThreshold(t *testing.T) {
	for _, size := range []int{0, 1, 1023} {
		body := compressibleText("短", size)
		handler := respond(http.StatusOK, http.Header{"Content-Type": {"application/json"}, "Content-Length": {strconv.Itoa(size)}}, body)
		requireVary(t, requireUntouched(t, handler, http.MethodGet, "/data", acceptGzip()), "Accept-Encoding")
	}
	for _, size := range []int{1024, 1025, 64 << 10} {
		body := compressibleText("长", size)
		handler := respond(http.StatusOK, http.Header{"Content-Type": {"application/json"}, "Content-Length": {strconv.Itoa(size)}}, body)
		response := fetch(Compress(handler), http.MethodGet, "/data", acceptGzip())
		requireCompressed(t, response, body)
		if got := response.Result().Header.Values("Content-Length"); len(got) != 0 {
			t.Fatalf("%d 字节的响应压缩后仍声明长度 %q", size, got)
		}
	}
}

// 长度未知时经真实连接核对：没有攒够的响应由 net/http 补上准确的 Content-Length。
func TestCompressUnknownLengthThreshold(t *testing.T) {
	for _, testCase := range []struct {
		size, chunk int
		compressed  bool
	}{
		{0, 1, false}, {10, 3, false}, {1023, 100, false}, {1023, 1023, false},
		{1024, 100, true}, {1024, 1024, true}, {1025, 1023, true}, {100_000, 700, true},
	} {
		t.Run(fmt.Sprintf("%d 字节每次写 %d", testCase.size, testCase.chunk), func(t *testing.T) {
			body := compressibleText("分段", testCase.size)
			server := newCompressServer(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				for chunk := range slices.Chunk(body, testCase.chunk) {
					if n, err := w.Write(chunk); n != len(chunk) || err != nil {
						t.Errorf("Write = %d, %v，期望 %d", n, err, len(chunk))
					}
				}
			})
			response := server.get(t, t.Context())
			received, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			if testCase.compressed {
				if response.Header.Get("Content-Encoding") != "gzip" || !bytes.Equal(gunzip(t, received), body) {
					t.Fatalf("达到 1 KiB 应压缩且内容不变，响应头 %v", response.Header)
				}
				return
			}
			if response.Header.Get("Content-Encoding") != "" || !bytes.Equal(received, body) || response.ContentLength != int64(len(body)) {
				t.Fatalf("不足 1 KiB 应原样返回，收到 %d 字节，声明长度 %d，响应头 %v", len(received), response.ContentLength, response.Header)
			}
		})
	}
}

func TestCompressImplicitStatus(t *testing.T) {
	body := compressibleText("隐式状态", 4<<10)
	response := fetch(Compress(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write(body)
	})), http.MethodGet, "/data", acceptGzip())
	requireCompressed(t, response, body)
}

func TestCompressHonoursRequest(t *testing.T) {
	body := compressibleText("请求", 8<<10)
	// 处理函数不理会 Range，仍返回 200 全文：判断只能来自请求头，不能靠 206。
	handler := respond(http.StatusOK, http.Header{"Content-Type": {"application/json"}, "Etag": {`"v1"`}, "Accept-Ranges": {"bytes"},
		"Content-Length": {strconv.Itoa(len(body))}}, body)
	for name, encodings := range map[string][]string{
		"没有请求头":         nil,
		"空值":            {""},
		"q 为 0":         {"gzip;q=0"},
		"q 为 0.000 带空格": {"br, gzip ; q=0.000"},
		"q 无法解析":        {"gzip;q=high"},
		"identity":      {"identity"},
		"其他编码":          {"br, deflate, zstd"},
		"名字相近":          {"x-gzip, gzipped"},
	} {
		t.Run(name, func(t *testing.T) {
			header := http.Header{}
			if encodings != nil {
				header["Accept-Encoding"] = encodings
			}
			requireVary(t, requireUntouched(t, handler, http.MethodGet, "/data", header), "Accept-Encoding")
		})
	}
	t.Run("HEAD", func(t *testing.T) {
		requireVary(t, requireUntouched(t, handler, http.MethodHead, "/data", acceptGzip()), "Accept-Encoding")
	})
	t.Run("Range", func(t *testing.T) {
		requireVary(t, requireUntouched(t, handler, http.MethodGet, "/data", acceptGzip("Range", "bytes=0-99")), "Accept-Encoding")
	})
	for name, encodings := range map[string][]string{
		"列表中间":  {"br, gzip, deflate"},
		"大小写":   {"GZIP"},
		"带权重":   {"br;q=1.0, gzip;q=0.5"},
		"权重带空格": {"gzip; Q = 0.001"},
		"多行请求头": {"br", "gzip"},
	} {
		t.Run("接受 "+name, func(t *testing.T) {
			requireCompressed(t, fetch(Compress(handler), http.MethodGet, "/data", http.Header{"Accept-Encoding": encodings}), body)
		})
	}
}

func TestCompressLeavesOtherResponses(t *testing.T) {
	body := compressibleText("响应", 8<<10)
	json := func(extra ...string) http.Header {
		header := http.Header{"Content-Type": {"application/json"}, "Etag": {`"v1"`}, "Accept-Ranges": {"bytes"}}
		for i := 0; i < len(extra); i += 2 {
			header.Set(extra[i], extra[i+1])
		}
		return header
	}
	for name, testCase := range map[string]struct {
		status int
		header http.Header
		body   []byte
	}{
		"201":                 {http.StatusCreated, json(), body},
		"204":                 {http.StatusNoContent, json(), nil},
		"206":                 {http.StatusPartialContent, json("Content-Range", "bytes 0-8191/9000"), body},
		"304":                 {http.StatusNotModified, json(), nil},
		"404":                 {http.StatusNotFound, json(), body},
		"500 带长度":             {http.StatusInternalServerError, json("Content-Length", strconv.Itoa(len(body))), body},
		"已有编码":                {http.StatusOK, json("Content-Encoding", "br"), body},
		"200 带 Content-Range": {http.StatusOK, json("Content-Range", "bytes 0-8191/8192"), body},
	} {
		t.Run(name, func(t *testing.T) {
			requireVary(t, requireUntouched(t, respond(testCase.status, testCase.header, testCase.body), http.MethodGet, "/data", acceptGzip()), "Accept-Encoding")
		})
	}
}

func TestCompressRewritesHeaders(t *testing.T) {
	body := compressibleText("响应头", 8<<10)
	for _, testCase := range []struct{ name, etag, want string }{
		{"强校验值变弱", `"v1"`, `W/"v1"`},
		{"弱校验值不变", `W/"v1"`, `W/"v1"`},
		{"没有校验值", "", ""},
	} {
		for _, declared := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s 声明长度=%t", testCase.name, declared), func(t *testing.T) {
				header := http.Header{"Content-Type": {"application/json"}, "Accept-Ranges": {"bytes"}, "Cache-Control": {"private, no-cache"}}
				if declared {
					header.Set("Content-Length", strconv.Itoa(len(body)))
				}
				if testCase.etag != "" {
					header.Set("ETag", testCase.etag)
				}
				response := fetch(Compress(respond(http.StatusOK, header, body)), http.MethodGet, "/data", acceptGzip())
				requireCompressed(t, response, body)
				want := http.Header{"Content-Type": {"application/json"}, "Cache-Control": {"private, no-cache"},
					"Content-Encoding": {"gzip"}, "Vary": {"Accept-Encoding"}}
				if testCase.want != "" {
					want.Set("ETag", testCase.want)
				}
				if got := response.Result().Header; !maps.EqualFunc(got, want, slices.Equal) {
					t.Fatalf("响应头为 %v，期望 %v", got, want)
				}
			})
		}
	}
}

func TestCompressAppendsVaryOnce(t *testing.T) {
	for _, testCase := range []struct{ existing, want []string }{
		{nil, []string{"Accept-Encoding"}},
		{[]string{"Origin"}, []string{"Origin", "Accept-Encoding"}},
		{[]string{"Accept-Encoding"}, []string{"Accept-Encoding"}},
		{[]string{"Origin", "Accept-Encoding"}, []string{"Origin", "Accept-Encoding"}},
	} {
		for _, size := range []int{100, 8 << 10} {
			header := http.Header{"Content-Type": {"application/json"}}
			if testCase.existing != nil {
				header["Vary"] = testCase.existing
			}
			for _, request := range []http.Header{acceptGzip(), {}} {
				requireVary(t, fetch(Compress(respond(http.StatusOK, header, compressibleText("Vary", size))), http.MethodGet, "/data", request), testCase.want...)
			}
		}
	}
}

type compressServer struct {
	*httptest.Server
	client *http.Client
}

// newCompressServer 按应用的次序套上两层中间件；客户端不自动解压，读到的就是线上的字节。
func newCompressServer(t *testing.T, handler http.HandlerFunc) *compressServer {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := httptest.NewServer(Compress(Middleware(logger, handler)))
	transport := &http.Transport{DisableCompression: true}
	t.Cleanup(func() {
		transport.CloseIdleConnections()
		server.Close()
	})
	return &compressServer{Server: server, client: &http.Client{Transport: transport}}
}

func (s *compressServer) get(t *testing.T, ctx context.Context) *http.Response {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL+"/data", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Accept-Encoding", "gzip")
	response, err := s.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	return response
}

// 处理函数写完每一段后停在通道上，只有客户端解出这一段才放行，因此读到内容时处理函数一定还没有返回。
func TestCompressFlushDeliversWrittenPart(t *testing.T) {
	parts := [][]byte{[]byte(`{"part":1}`), []byte(`{"part":2}`), compressibleText("第三段", 4<<10)}
	received := make(chan struct{})
	server := newCompressServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		for _, part := range parts {
			_, _ = w.Write(part)
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Errorf("Flush：%v", err)
			}
			select {
			case <-received:
			case <-r.Context().Done():
				return
			}
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	response := server.get(t, ctx)
	if response.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("主动刷新的响应应直接开始压缩，响应头 %v", response.Header)
	}
	reader, err := gzip.NewReader(response.Body)
	if err != nil {
		t.Fatalf("读取已刷新的内容：%v", err)
	}
	for i, part := range parts {
		got := make([]byte, len(part))
		if _, err := io.ReadFull(reader, got); err != nil || !bytes.Equal(got, part) {
			t.Fatalf("第 %d 段刷新后读到 %q，%v", i+1, got, err)
		}
		received <- struct{}{}
	}
	if rest, err := io.ReadAll(reader); err != nil || len(rest) != 0 {
		t.Fatalf("结尾多出 %d 字节，%v", len(rest), err)
	}
}

// 没写正文就刷新时只送出响应头，客户端立即拿到状态。
func TestCompressFlushBeforeWriteSendsHeader(t *testing.T) {
	release := make(chan struct{})
	server := newCompressServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte("后写的正文"))
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	response := server.get(t, ctx)
	close(release)
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got := gunzip(t, body); response.StatusCode != http.StatusOK || string(got) != "后写的正文" {
		t.Fatalf("HTTP %d，正文 %q", response.StatusCode, got)
	}
}

func TestCompressPassesInformationalStatus(t *testing.T) {
	body := compressibleText("提示响应", 4<<10)
	server := newCompressServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Link", "</assets/app.css>; rel=preload")
		w.WriteHeader(http.StatusEarlyHints)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	})
	var hints []int
	ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{Got1xxResponse: func(code int, header textproto.MIMEHeader) error {
		if header.Get("Link") == "" || header.Get("Content-Encoding") != "" {
			t.Errorf("1xx 响应头为 %v", header)
		}
		hints = append(hints, code)
		return nil
	}})
	response := server.get(t, ctx)
	received, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(hints, []int{http.StatusEarlyHints}) || response.StatusCode != http.StatusOK {
		t.Fatalf("1xx 状态 %v，最终状态 %d", hints, response.StatusCode)
	}
	if !bytes.Equal(gunzip(t, received), body) {
		t.Fatal("1xx 之后的正文与原文不同")
	}
}

// hijackRecorder 记录连接被接管之后还有没有经 ResponseWriter 写出内容。
type hijackRecorder struct {
	*httptest.ResponseRecorder
	connection net.Conn
	hijacked   bool
	late       int
}

func (r *hijackRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if r.connection == nil {
		return nil, nil, errors.New("合成的接管失败")
	}
	r.hijacked = true
	return r.connection, bufio.NewReadWriter(bufio.NewReader(r.connection), bufio.NewWriter(r.connection)), nil
}

func (r *hijackRecorder) WriteHeader(status int) {
	if r.hijacked {
		r.late++
	}
	r.ResponseRecorder.WriteHeader(status)
}

func (r *hijackRecorder) Write(payload []byte) (int, error) {
	if r.hijacked {
		r.late++
	}
	return r.ResponseRecorder.Write(payload)
}

func TestCompressStopsAfterHijack(t *testing.T) {
	for name, before := range map[string]func(http.ResponseWriter){
		"还没有响应":  func(http.ResponseWriter) {},
		"留存短正文时": func(w http.ResponseWriter) { _, _ = w.Write([]byte("短")) },
		"已开始压缩":  func(w http.ResponseWriter) { _, _ = w.Write(compressibleText("接管", 8<<10)) },
	} {
		t.Run(name, func(t *testing.T) {
			local, remote := net.Pipe()
			defer local.Close()
			defer remote.Close()
			recorder := &hijackRecorder{ResponseRecorder: httptest.NewRecorder(), connection: local}
			request := httptest.NewRequest(http.MethodGet, "/data", nil)
			request.Header.Set("Accept-Encoding", "gzip")
			Compress(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				before(w)
				connection, _, err := http.NewResponseController(w).Hijack()
				if err != nil || connection != local {
					t.Errorf("接管得到 %v，%v", connection, err)
				}
			})).ServeHTTP(recorder, request)
			if recorder.late != 0 {
				t.Fatalf("接管之后又写了 %d 次", recorder.late)
			}
		})
	}
	t.Run("接管失败时照常完成响应", func(t *testing.T) {
		body := compressibleText("接管失败", 8<<10)
		recorder := &hijackRecorder{ResponseRecorder: httptest.NewRecorder()}
		request := httptest.NewRequest(http.MethodGet, "/data", nil)
		request.Header.Set("Accept-Encoding", "gzip")
		Compress(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if _, _, err := w.(http.Hijacker).Hijack(); err == nil {
				t.Error("接管应失败")
			}
			_, _ = w.Write(body)
		})).ServeHTTP(recorder, request)
		requireCompressed(t, recorder.ResponseRecorder, body)
	})
}

func TestCompressPanicLeavesTruncatedStream(t *testing.T) {
	serve := func(handler http.HandlerFunc) (*httptest.ResponseRecorder, any) {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/data", nil)
		request.Header.Set("Accept-Encoding", "gzip")
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			Compress(Middleware(slog.New(slog.NewTextHandler(io.Discard, nil)), handler)).ServeHTTP(recorder, request)
		}()
		return recorder, recovered
	}
	t.Run("已开始压缩", func(t *testing.T) {
		body := compressibleText("中断", 64<<10)
		recorder, recovered := serve(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(body)
			_ = http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		})
		if recovered != http.ErrAbortHandler {
			t.Fatalf("panic 应原样抛出，得到 %v", recovered)
		}
		reader, err := gzip.NewReader(recorder.Body)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(reader)
		if !errors.Is(err, io.ErrUnexpectedEOF) || !bytes.Equal(got, body) {
			t.Fatalf("读到 %d 字节，%v，期望已刷新的 %d 字节后报告流不完整", len(got), err, len(body))
		}
	})
	t.Run("留存的短正文不送出", func(t *testing.T) {
		recorder, recovered := serve(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"half":`))
			panic(http.ErrAbortHandler)
		})
		if recovered != http.ErrAbortHandler || recorder.Body.Len() != 0 {
			t.Fatalf("panic 为 %v，送出 %d 字节", recovered, recorder.Body.Len())
		}
	})
}

// 逐条列出 uncompressedRoutes 的模式。应用里的路由是否还存在由 app 包的 TestUncompressedRoutesAreRegistered 核对。
func TestCompressSkipsExcludedRoutes(t *testing.T) {
	const conversation = "/api/v1/me/steward/conversations/c1"
	const streams = "/api/v1/me/playback/zones/z1/streams/"
	body := compressibleText("排除", 8<<10)
	handler := respond(http.StatusOK, http.Header{"Content-Type": {"application/json"}, "Etag": {`"v1"`}, "Accept-Ranges": {"bytes"}}, body)
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/me/playback/events"},
		{http.MethodGet, conversation + "/events"},
		{http.MethodPost, conversation + "/messages"},
		{http.MethodPost, conversation + "/continue"},
		{http.MethodPost, conversation + "/plans/p1/decision"},
		{http.MethodPost, conversation + "/plans/p1/review"},
		{http.MethodGet, streams + "7"},
		{http.MethodGet, streams + "7/segment-1.m4s"},
		{http.MethodGet, "/sonos/streams/token/audio.flac"},
		{http.MethodGet, "/upnp/streams/token"},
		{http.MethodGet, "/upnp/streams/token/artwork"},
		{http.MethodGet, "/rest/stream"},
		{http.MethodPost, "/rest/stream"},
		{http.MethodGet, "/rest/stream.view"},
		{http.MethodGet, "/rest/download"},
		{http.MethodGet, "/rest/download.view"},
		{http.MethodPost, "/rest/download.view"},
		{http.MethodGet, "/rest/getCoverArt"},
		{http.MethodGet, "/rest/getCoverArt.view"},
		{http.MethodGet, "/api/v1/artworks/a1"},
		{http.MethodGet, "/api/v1/system/backups/backup.zip"},
	} {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			requireVary(t, requireUntouched(t, handler, route.method, route.path+"?token=x", acceptGzip()))
		})
	}
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/me/playback"},
		{http.MethodPost, "/api/v1/me/playback/events"},
		{http.MethodGet, "/api/v1/me/playback/zones/z1/queue"},
		{http.MethodGet, conversation},
		{http.MethodGet, conversation + "/messages"},
		{http.MethodPost, conversation + "/read"},
		{http.MethodGet, "/rest/streams"},
		{http.MethodGet, "/rest/stream.view/extra"},
		{http.MethodGet, "/rest/getAlbum.view"},
		{http.MethodGet, "/api/v1/artworks-list"},
		{http.MethodGet, "/api/v1/system/backups"},
		{http.MethodGet, "/api/v1/system/backups/backup.zip/restore"},
		{http.MethodDelete, "/api/v1/system/backups/backup.zip"},
		{http.MethodGet, "/"},
	} {
		t.Run("照常压缩 "+route.method+" "+route.path, func(t *testing.T) {
			response := fetch(Compress(handler), route.method, route.path, acceptGzip())
			requireCompressed(t, response, body)
			requireVary(t, response, "Accept-Encoding")
		})
	}
}

// 写入器来自共用的池：并发响应的内容、长度各不相同，解压后必须各归各的。
func TestCompressConcurrentResponsesStayApart(t *testing.T) {
	handler := Compress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		size, err := strconv.Atoi(r.URL.Query().Get("size"))
		if err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		for chunk := range slices.Chunk(compressibleText(r.URL.Path, size), 1000) {
			_, _ = w.Write(chunk)
		}
	}))
	var group sync.WaitGroup
	for worker := range 16 {
		group.Go(func() {
			for round := range 20 {
				path, size := fmt.Sprintf("/data/%d-%d", worker, round), 2000+worker*997+round*131
				response := fetch(handler, http.MethodGet, fmt.Sprintf("%s?size=%d", path, size), acceptGzip())
				reader, err := gzip.NewReader(response.Body)
				if err != nil {
					t.Errorf("%s：%v", path, err)
					return
				}
				if got, err := io.ReadAll(reader); err != nil || !bytes.Equal(got, compressibleText(path, size)) {
					t.Errorf("%s：解压得到 %d 字节，%v，与自己的 %d 字节原文不同", path, len(got), err, size)
				}
			}
		})
	}
	group.Wait()
}
