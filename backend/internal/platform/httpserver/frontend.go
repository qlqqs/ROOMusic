package httpserver

import (
	"bytes"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path"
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
//   - assets/ 下存在的文件原样返回并长期缓存；缺失的资源与 assets/ 目录本身返回 404，不列目录；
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
		request.URL.Path = "/" + requestedPath
		fileServer.ServeHTTP(responseWriter, request)
	})
}

func serveIndex(responseWriter http.ResponseWriter, indexHTML []byte) {
	responseWriter.Header().Set("Content-Type", "text/html; charset=utf-8")
	responseWriter.Header().Set("Cache-Control", revalidateCacheControl)
	_, _ = responseWriter.Write(indexHTML)
}
