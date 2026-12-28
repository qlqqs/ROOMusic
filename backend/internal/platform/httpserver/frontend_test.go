package httpserver

import (
	"bytes"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

func testWebAssets() fs.FS {
	return fstest.MapFS{
		"index.html":                       {Data: []byte("<!doctype html><title>ROOMusic</title>")},
		"assets/index-AbC12345.js":         {Data: []byte("console.log('app')")},
		"assets/index-Zy98xW76.css":        {Data: []byte("body{}")},
		"assets/lora-latin-Q1w2E3r4.woff2": {Data: []byte("font")},
		"licenses/README.txt":              {Data: []byte("licenses readme")},
		"licenses/lora-OFL.txt":            {Data: []byte("OFL text")},
		"robots.txt":                       {Data: []byte("User-agent: *")},
	}
}

func serve(handler http.Handler, method, target string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, target, nil))
	return recorder
}

const (
	immutable  = "public, max-age=31536000, immutable"
	revalidate = "no-cache"
)

func TestFrontendCacheHeaders(t *testing.T) {
	handler := Frontend(testWebAssets(), nil)
	for _, testCase := range []struct {
		name         string
		target       string
		status       int
		cacheControl string
		bodyContains string
	}{
		{"root is the index and always revalidates", "/", http.StatusOK, revalidate, "ROOMusic"},
		{"SPA route falls back to the index and revalidates", "/albums/example", http.StatusOK, revalidate, "ROOMusic"},
		{"asset scripts are immutable", "/assets/index-AbC12345.js", http.StatusOK, immutable, "console.log"},
		{"asset styles are immutable", "/assets/index-Zy98xW76.css", http.StatusOK, immutable, "body{}"},
		{"asset fonts are immutable", "/assets/lora-latin-Q1w2E3r4.woff2", http.StatusOK, immutable, "font"},
		{"license files revalidate", "/licenses/lora-OFL.txt", http.StatusOK, revalidate, "OFL text"},
		{"other root files revalidate", "/robots.txt", http.StatusOK, revalidate, "User-agent"},
		// 清理路径后不在 assets/ 里：不能因为字面上带着 assets/ 就被长期缓存。
		{"path traversal out of assets is not immutable", "/assets/../licenses/README.txt", http.StatusOK, revalidate, "licenses readme"},
		{"path traversal into assets is immutable", "/licenses/../assets/index-AbC12345.js", http.StatusOK, immutable, "console.log"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			response := serve(handler, http.MethodGet, testCase.target)
			if response.Code != testCase.status {
				t.Fatalf("status = %d, want %d: %s", response.Code, testCase.status, response.Body.String())
			}
			if got := response.Header().Get("Cache-Control"); got != testCase.cacheControl {
				t.Fatalf("Cache-Control = %q, want %q", got, testCase.cacheControl)
			}
			if !strings.Contains(response.Body.String(), testCase.bodyContains) {
				t.Fatalf("body %q does not contain %q", response.Body.String(), testCase.bodyContains)
			}
		})
	}
}

func TestFrontendIndexHasNoValidatorAndKeepsItsContentType(t *testing.T) {
	response := serve(Frontend(testWebAssets(), nil), http.MethodGet, "/")
	if got := response.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	// 入口页很小，每次重新下载比维护校验值更简单：不发 ETag 与 Last-Modified。
	for _, header := range []string{"ETag", "Last-Modified"} {
		if got := response.Header().Get(header); got != "" {
			t.Fatalf("index should not carry %s, got %q", header, got)
		}
	}
}

func TestFrontendDoesNotListDirectories(t *testing.T) {
	handler := Frontend(testWebAssets(), nil)
	for _, target := range []string{"/assets", "/assets/", "/assets/./"} {
		response := serve(handler, http.MethodGet, target)
		if response.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", target, response.Code)
		}
		if got := response.Header().Get("Cache-Control"); got != "" {
			t.Fatalf("%s: a 404 must not carry Cache-Control, got %q", target, got)
		}
		for _, name := range []string{"index-AbC12345.js", "lora-latin"} {
			if strings.Contains(response.Body.String(), name) {
				t.Fatalf("%s: response lists the directory: %s", target, response.Body.String())
			}
		}
	}
	// 其他目录回落到入口页，由前端路由显示“页面不存在”，同样不列目录。
	for _, target := range []string{"/licenses", "/licenses/"} {
		response := serve(handler, http.MethodGet, target)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "ROOMusic") {
			t.Fatalf("%s: expected the index fallback, got HTTP %d: %s", target, response.Code, response.Body.String())
		}
		if got := response.Header().Get("Cache-Control"); got != revalidate {
			t.Fatalf("%s: Cache-Control = %q, want %q", target, got, revalidate)
		}
		if strings.Contains(response.Body.String(), "lora-OFL.txt") {
			t.Fatalf("%s: response lists the directory: %s", target, response.Body.String())
		}
	}
}

func TestFrontendMissingAssetIsNotFoundAndNeverFallsBack(t *testing.T) {
	handler := Frontend(testWebAssets(), nil)
	for _, target := range []string{"/assets/missing-AbC12345.js", "/assets/deep/missing.css", "/assets/index-AbC12345.js/extra"} {
		response := serve(handler, http.MethodGet, target)
		if response.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", target, response.Code)
		}
		if strings.Contains(response.Body.String(), "ROOMusic") {
			t.Fatalf("%s: a missing asset must not fall back to the index", target)
		}
		if got := response.Header().Get("Cache-Control"); got != "" {
			t.Fatalf("%s: a 404 must not carry Cache-Control, got %q", target, got)
		}
	}
}

func TestFrontendHeadRequestsCarryTheSameCacheHeaders(t *testing.T) {
	handler := Frontend(testWebAssets(), nil)
	for target, want := range map[string]string{"/assets/index-AbC12345.js": immutable, "/": revalidate, "/licenses/lora-OFL.txt": revalidate} {
		response := serve(handler, http.MethodHead, target)
		if response.Code != http.StatusOK {
			t.Fatalf("HEAD %s: status = %d", target, response.Code)
		}
		if got := response.Header().Get("Cache-Control"); got != want {
			t.Fatalf("HEAD %s: Cache-Control = %q, want %q", target, got, want)
		}
	}
}

func TestFrontendWithoutIndexReportsUnavailable(t *testing.T) {
	handler := Frontend(fstest.MapFS{"assets/app-AbC12345.js": {Data: []byte("x")}}, nil)
	response := serve(handler, http.MethodGet, "/anything")
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
	if got := response.Header().Get("Cache-Control"); got == immutable {
		t.Fatalf("an unavailable frontend must never be cached as immutable")
	}
}

func compressibleWebAssets() fstest.MapFS {
	return fstest.MapFS{
		"index.html":                       {Data: compressibleText("<!doctype html><title>ROOMusic</title>", 9<<10)},
		"assets/index-AbC12345.js":         {Data: compressibleText("console.log('app')", 200<<10)},
		"assets/index-Zy98xW76.css":        {Data: compressibleText("body{color:red}", 40<<10)},
		"assets/logo-Lm34Nop5.svg":         {Data: compressibleText("<svg/>", 1<<10)},
		"assets/small-Qr56Stu7.js":         {Data: compressibleText("small()", 1<<10-1)},
		"assets/cover-Vw78Xyz9.png":        {Data: compressibleText("png", 40<<10)},
		"assets/lora-latin-Q1w2E3r4.woff2": {Data: compressibleText("font", 40<<10)},
		"licenses/lora-OFL.txt":            {Data: compressibleText("OFL text", 4<<10)},
	}
}

func appFrontend(assets fs.FS) http.Handler {
	return Compress(Middleware(slog.New(slog.DiscardHandler), Frontend(assets, nil)))
}

// 预压缩内容由前端处理器直接返回，套不套中间件都一样：不重复压缩，长度准确。
func TestFrontendServesPrecompressedAssets(t *testing.T) {
	assets := compressibleWebAssets()
	for layer, handler := range map[string]http.Handler{"前端处理器": Frontend(assets, nil), "经中间件": appFrontend(assets)} {
		for _, name := range []string{"assets/index-AbC12345.js", "assets/index-Zy98xW76.css", "assets/logo-Lm34Nop5.svg"} {
			t.Run(layer+" "+name, func(t *testing.T) {
				original := assets[name].Data
				plain := fetch(handler, http.MethodGet, "/"+name, nil)
				if plain.Code != http.StatusOK || plain.Header().Get("Content-Encoding") != "" || !bytes.Equal(plain.Body.Bytes(), original) {
					t.Fatalf("不接受 gzip 时应返回原文，HTTP %d，%d 字节，响应头 %v", plain.Code, plain.Body.Len(), plain.Header())
				}
				requireVary(t, plain, "Accept-Encoding")

				compressed := fetch(handler, http.MethodGet, "/"+name, acceptGzip())
				requireCompressed(t, compressed, original)
				requireVary(t, compressed, "Accept-Encoding")
				if got := compressed.Header().Get("Content-Length"); got != strconv.Itoa(compressed.Body.Len()) || compressed.Body.Len() >= len(original) {
					t.Fatalf("声明长度 %q，实际 %d 字节，原文 %d 字节", got, compressed.Body.Len(), len(original))
				}
				for _, header := range []string{"Content-Type", "Cache-Control"} {
					if got, want := compressed.Header().Get(header), plain.Header().Get(header); got != want || want == "" {
						t.Fatalf("压缩响应的 %s 为 %q，原文为 %q", header, got, want)
					}
				}

				head := fetch(handler, http.MethodHead, "/"+name, acceptGzip())
				if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != compressed.Header().Get("Content-Length") {
					t.Fatalf("HEAD 为 HTTP %d，正文 %d 字节，长度 %q", head.Code, head.Body.Len(), head.Header().Get("Content-Length"))
				}

				partial := fetch(handler, http.MethodGet, "/"+name, acceptGzip("Range", "bytes=10-109"))
				if partial.Code != http.StatusPartialContent || partial.Header().Get("Content-Encoding") != "" || !bytes.Equal(partial.Body.Bytes(), original[10:110]) {
					t.Fatalf("Range 应返回原文片段，HTTP %d，%d 字节，响应头 %v", partial.Code, partial.Body.Len(), partial.Header())
				}
				requireVary(t, partial, "Accept-Encoding")
			})
		}
	}
}

func TestFrontendPrecompressesOnlyEligibleAssets(t *testing.T) {
	assets := compressibleWebAssets()
	compressed := compressAssets(assets)
	for name := range assets {
		_, got := compressed[name]
		want := name == "assets/index-AbC12345.js" || name == "assets/index-Zy98xW76.css" || name == "assets/logo-Lm34Nop5.svg"
		if got != want {
			t.Errorf("%s 预压缩为 %t，期望 %t", name, got, want)
		}
	}
	for name, vary := range map[string][]string{
		"assets/small-Qr56Stu7.js":         {"Accept-Encoding"},
		"assets/cover-Vw78Xyz9.png":        nil,
		"assets/lora-latin-Q1w2E3r4.woff2": nil,
	} {
		t.Run(name, func(t *testing.T) {
			response := requireUntouched(t, Frontend(assets, nil), http.MethodGet, "/"+name, acceptGzip())
			if response.Code != http.StatusOK || response.Header().Get("Content-Encoding") != "" || !bytes.Equal(response.Body.Bytes(), assets[name].Data) {
				t.Fatalf("应返回原文，HTTP %d，%d 字节，响应头 %v", response.Code, response.Body.Len(), response.Header())
			}
			requireVary(t, response, vary...)
		})
	}
}

// 入口页和 assets/ 以外的文本不预压缩，由中间件压缩，缓存头不变。
func TestFrontendIndexIsCompressedByMiddleware(t *testing.T) {
	assets := compressibleWebAssets()
	for target, name := range map[string]string{"/": "index.html", "/albums/example": "index.html", "/licenses/lora-OFL.txt": "licenses/lora-OFL.txt"} {
		t.Run(target, func(t *testing.T) {
			if direct := fetch(Frontend(assets, nil), http.MethodGet, target, acceptGzip()); !bytes.Equal(direct.Body.Bytes(), assets[name].Data) {
				t.Fatalf("前端处理器本身应返回原文，得到 %d 字节", direct.Body.Len())
			}
			response := fetch(appFrontend(assets), http.MethodGet, target, acceptGzip())
			requireCompressed(t, response, assets[name].Data)
			requireVary(t, response, "Accept-Encoding")
			if got := response.Header().Get("Cache-Control"); got != revalidate {
				t.Fatalf("Cache-Control = %q，期望 %q", got, revalidate)
			}
			plain := fetch(appFrontend(assets), http.MethodGet, target, nil)
			if !bytes.Equal(plain.Body.Bytes(), assets[name].Data) {
				t.Fatalf("不接受 gzip 时应返回原文，得到 %d 字节", plain.Body.Len())
			}
			requireVary(t, plain, "Accept-Encoding")
		})
	}
}
