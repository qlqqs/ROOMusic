package httpserver

import (
	"bufio"
	"compress/gzip"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const (
	// 更小的响应压缩后省不下一个网络包，不值得花 CPU。
	minCompressBytes = 1 << 10
	// 动态响应在请求路径上压缩，级别 5 兼顾速度与体积；静态文件在启动时用最高级别压好。
	responseCompressionLevel = 5
)

var compressibleTypes = map[string]bool{
	"application/json":          true,
	"application/xml":           true,
	"text/xml":                  true,
	"text/html":                 true,
	"text/css":                  true,
	"text/javascript":           true,
	"application/javascript":    true,
	"text/plain":                true,
	"image/svg+xml":             true,
	"application/manifest+json": true,
}

// uncompressedRoutes 登记事件流、音频、封面与备份下载的路由，只用来匹配。这些响应的类型本来就不在白名单里；
// 单独登记是因为压缩会拖延事件、打断字节范围，不能因为以后有人改了响应类型就开始压缩。
var uncompressedRoutes = routeSet(
	"GET /api/v1/me/playback/events",
	"GET /api/v1/me/steward/conversations/{id}/events",
	"POST /api/v1/me/steward/conversations/{id}/messages",
	"POST /api/v1/me/steward/conversations/{id}/continue",
	"POST /api/v1/me/steward/conversations/{id}/plans/{plan_id}/decision",
	"POST /api/v1/me/steward/conversations/{id}/plans/{plan_id}/review",
	"/api/v1/me/playback/zones/{zone_id}/streams/",
	"/sonos/streams/",
	"/upnp/streams/",
	"/rest/stream", "/rest/stream.view",
	"/rest/download", "/rest/download.view",
	"/rest/getCoverArt", "/rest/getCoverArt.view",
	"/api/v1/artworks/",
	"GET /api/v1/system/backups/{name}",
)

func routeSet(patterns ...string) *http.ServeMux {
	routes := http.NewServeMux()
	for _, pattern := range patterns {
		routes.Handle(pattern, http.NotFoundHandler())
	}
	return routes
}

var gzipWriters = sync.Pool{New: func() any {
	writer, err := gzip.NewWriterLevel(io.Discard, responseCompressionLevel)
	if err != nil {
		panic(err)
	}
	return writer
}}

// Compress 按 gzip 传输 JSON、XML 与文本响应，包在 Middleware 外层，完成日志因此记录压缩前的字节数。
// 只改变传输编码：不接受 gzip 的客户端、HEAD 与 Range 请求、非 200 响应和已有 Content-Encoding 的响应都原样返回。
func Compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := uncompressedRoutes.Handler(r); pattern != "" {
			next.ServeHTTP(w, r)
			return
		}
		compressed := &compressWriter{
			ResponseWriter: w,
			allowed:        r.Method != http.MethodHead && r.Header.Get("Range") == "" && AcceptsGzip(r),
		}
		next.ServeHTTP(compressed, r)
		// 处理函数 panic 时不收尾：补上 gzip 结尾会让客户端把中断的响应当成完整内容。
		compressed.finish()
	})
}

type compressState int

const (
	compressHeaderPending compressState = iota // 还没有写状态码
	compressUndecided                          // 可以压缩但长度未知，状态码与正文先留在 pending 里
	compressOff
	compressOn
)

type compressWriter struct {
	http.ResponseWriter
	allowed bool // 请求本身允许压缩
	state   compressState
	pending []byte
	gzip    *gzip.Writer
}

func (w *compressWriter) WriteHeader(status int) {
	if status >= 100 && status < 200 {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	if w.state != compressHeaderPending {
		return
	}
	header := w.Header()
	if !compressibleType(header.Get("Content-Type")) {
		w.passThrough(status)
		return
	}
	varyByEncoding(header)
	if !w.allowed || status != http.StatusOK || header.Get("Content-Encoding") != "" || header.Get("Content-Range") != "" {
		w.passThrough(status)
		return
	}
	length := header.Get("Content-Length")
	if length == "" {
		w.state = compressUndecided
		return
	}
	if size, err := strconv.ParseInt(length, 10, 64); err != nil || size < minCompressBytes {
		w.passThrough(status)
		return
	}
	w.compress()
}

func (w *compressWriter) Write(payload []byte) (int, error) {
	if w.state == compressHeaderPending {
		w.WriteHeader(http.StatusOK)
	}
	if w.state == compressUndecided {
		if len(w.pending)+len(payload) < minCompressBytes {
			w.pending = append(w.pending, payload...)
			return len(payload), nil
		}
		if err := w.compressPending(); err != nil {
			return 0, err
		}
	}
	if w.state == compressOn {
		return w.gzip.Write(payload)
	}
	return w.ResponseWriter.Write(payload)
}

func (w *compressWriter) passThrough(status int) {
	w.state = compressOff
	w.ResponseWriter.WriteHeader(status)
}

func (w *compressWriter) compress() {
	header := w.Header()
	header.Set("Content-Encoding", "gzip")
	header.Del("Content-Length")
	// 字节范围对应的是原文，不能与压缩后的内容拼接。
	header.Del("Accept-Ranges")
	// 强校验值要求逐字节相同，压缩后只能声明内容等价。
	if tag := header.Get("ETag"); strings.HasPrefix(tag, `"`) {
		header.Set("ETag", "W/"+tag)
	}
	w.state = compressOn
	w.ResponseWriter.WriteHeader(http.StatusOK)
	w.gzip = gzipWriters.Get().(*gzip.Writer)
	w.gzip.Reset(w.ResponseWriter)
}

func (w *compressWriter) compressPending() error {
	w.compress()
	_, err := w.gzip.Write(w.pending)
	w.pending = nil
	return err
}

// finish 在处理函数正常返回后送出留存的短响应，或写完 gzip 结尾。
func (w *compressWriter) finish() {
	switch w.state {
	case compressUndecided:
		w.passThrough(http.StatusOK)
		_, _ = w.ResponseWriter.Write(w.pending)
	case compressOn:
		_ = w.gzip.Close()
		gzipWriters.Put(w.gzip)
	}
}

func (w *compressWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *compressWriter) Flush() {
	_ = w.FlushError()
}

// FlushError 先把 gzip 已收到的内容写成完整的数据块，再刷下层，客户端立即能解出已写的部分。
// 主动刷新说明响应是分段产生的，长度未定时直接开始压缩。
func (w *compressWriter) FlushError() error {
	if w.state == compressHeaderPending {
		w.WriteHeader(http.StatusOK)
	}
	if w.state == compressUndecided {
		if err := w.compressPending(); err != nil {
			return err
		}
	}
	if w.state == compressOn {
		if err := w.gzip.Flush(); err != nil {
			return err
		}
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *compressWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	connection, buffer, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.state = compressOff
	}
	return connection, buffer, err
}

func compressibleType(contentType string) bool {
	mediaType, _, _ := strings.Cut(contentType, ";")
	return compressibleTypes[strings.ToLower(strings.TrimSpace(mediaType))]
}

// AcceptsGzip 报告 Accept-Encoding 是否列出 gzip 且 q 不为 0。自己压缩响应的处理函数也用它判断。
func AcceptsGzip(r *http.Request) bool {
	for _, value := range r.Header.Values("Accept-Encoding") {
		for item := range strings.SplitSeq(value, ",") {
			coding, parameters, _ := strings.Cut(item, ";")
			if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
				continue
			}
			name, weight, found := strings.Cut(parameters, "=")
			if !found || !strings.EqualFold(strings.TrimSpace(name), "q") {
				return true
			}
			quality, err := strconv.ParseFloat(strings.TrimSpace(weight), 64)
			return err == nil && quality > 0
		}
	}
	return false
}

func varyByEncoding(header http.Header) {
	if !slices.Contains(header.Values("Vary"), "Accept-Encoding") {
		header.Add("Vary", "Accept-Encoding")
	}
}
