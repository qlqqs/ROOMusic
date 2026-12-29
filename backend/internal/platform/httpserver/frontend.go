package httpserver

import (
	"bytes"
	"compress/gzip"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// WebFrontend 提供静态文件和本次启动时读到的入口脚本文件名。
type WebFrontend struct {
	http.Handler
	Build string
}

// 前端的缓存策略。assets/ 下的文件名带内容哈希（Vite 构建），内容变化就换名，所以可以长期缓存；
// 入口页与其他根目录文件的名字固定，必须每次验证才能拿到新版本。
const (
	immutableAssetCacheControl = "public, max-age=31536000, immutable"
	revalidateCacheControl     = "no-cache"
)

// Frontend 提供前端单页应用：
//   - assets/ 下存在的文件长期缓存，脚本与样式按 gzip 传输（启动时压好）；缺失的资源与 assets/ 目录本身返回 404，不列目录；
//   - 其他存在的文件（licenses/ 下的许可文本等）原样返回，每次验证；
//   - 其余路径（含 / 与根目录以外的目录）回落到 index.html，每次验证，由前端路由决定显示什么。
func Frontend(webAssets fs.FS, logger *slog.Logger) WebFrontend {
	if webAssets != nil {
		if indexHTML, err := fs.ReadFile(webAssets, "index.html"); err == nil {
			return WebFrontend{Handler: serveFrontend(webAssets, indexHTML), Build: entryScriptName(indexHTML)}
		}
	}
	if logger == nil {
		logger = slog.Default()
	}
	logger.Warn("frontend assets missing", "event", "platform.frontend.missing", "module", "platform")
	return WebFrontend{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "前端未构建，开发请使用 Vite 开发服务器（默认端口 5173）。", http.StatusServiceUnavailable)
	})}
}

func entryScriptName(indexHTML []byte) string {
	tokens := html.NewTokenizer(bytes.NewReader(indexHTML))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return ""
		case html.StartTagToken:
			tag := tokens.Token()
			if tag.Data != "script" {
				continue
			}
			var src, scriptType string
			for _, attr := range tag.Attr {
				switch attr.Key {
				case "src":
					src = attr.Val
				case "type":
					scriptType = attr.Val
				}
			}
			if strings.EqualFold(scriptType, "module") && src != "" {
				if entry, err := url.Parse(src); err == nil && entry.Path != "" {
					return path.Base(entry.Path)
				}
			}
		}
	}
}

func (web WebFrontend) WithAPIBuildHeader(next http.Handler) http.Handler {
	if web.Build == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, apiFallbackPattern) {
			w.Header().Set("X-RooMusic-Frontend", web.Build)
		}
		next.ServeHTTP(w, r)
	})
}

func serveFrontend(webAssets fs.FS, indexHTML []byte) http.Handler {
	fileServer := http.FileServer(http.FS(webAssets))
	compressed := compressAssets(webAssets)
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		requestedPath := strings.TrimPrefix(path.Clean(request.URL.Path), "/")
		if requestedPath == "." || requestedPath == "" {
			serveIndex(responseWriter, indexHTML)
			return
		}
		// 先清理路径再判断前缀：/assets/../licenses/x.txt 清理后不在 assets/ 里，不能因为字面上带着 assets/ 就被长期缓存。
		inAssets := requestedPath == "assets" || strings.HasPrefix(requestedPath, "assets/")
		info, statError := fs.Stat(webAssets, requestedPath)
		if statError != nil || info.IsDir() {
			if inAssets {
				http.NotFound(responseWriter, request)
				return
			}
			serveIndex(responseWriter, indexHTML)
			return
		}
		if inAssets {
			responseWriter.Header().Set("Cache-Control", immutableAssetCacheControl)
		} else {
			responseWriter.Header().Set("Cache-Control", revalidateCacheControl)
		}
		if asset, ok := compressed[requestedPath]; ok {
			varyByEncoding(responseWriter.Header())
			if request.Header.Get("Range") == "" && AcceptsGzip(request) {
				asset.serve(responseWriter, request)
				return
			}
		}
		request.URL.Path = "/" + requestedPath
		fileServer.ServeHTTP(responseWriter, request)
	})
}

// compressedAsset 是 assets/ 下一个文件压缩后的内容。
type compressedAsset struct {
	contentType string
	body        []byte
}

// compressAssets 把 assets/ 下可压缩的文件压好放进内存。文件内容随构建固定，压一次就能用最高级别，请求时不再花 CPU。
func compressAssets(webAssets fs.FS) map[string]compressedAsset {
	compressed := make(map[string]compressedAsset)
	// 没有 assets/ 目录或读取中断时，没压好的文件仍由 http.FileServer 返回原文。
	_ = fs.WalkDir(webAssets, "assets", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		// 与 http.FileServer 用同一个来源，压缩与否类型都一致。
		contentType := mime.TypeByExtension(path.Ext(name))
		if !compressibleType(contentType) {
			return nil
		}
		content, err := fs.ReadFile(webAssets, name)
		if err != nil || len(content) < minCompressBytes {
			return err
		}
		var body bytes.Buffer
		writer, err := gzip.NewWriterLevel(&body, gzip.BestCompression)
		if err != nil {
			return err
		}
		if _, err := writer.Write(content); err != nil {
			return err
		}
		if err := writer.Close(); err != nil {
			return err
		}
		compressed[name] = compressedAsset{contentType: contentType, body: body.Bytes()}
		return nil
	})
	return compressed
}

func (asset compressedAsset) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", asset.contentType)
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Set("Content-Length", strconv.Itoa(len(asset.body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(asset.body)
	}
}

func serveIndex(responseWriter http.ResponseWriter, indexHTML []byte) {
	responseWriter.Header().Set("Content-Type", "text/html; charset=utf-8")
	responseWriter.Header().Set("Cache-Control", revalidateCacheControl)
	_, _ = responseWriter.Write(indexHTML)
}
