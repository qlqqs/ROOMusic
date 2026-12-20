package main

import (
	"net"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// 启动阶段：等待或启动数据库、执行待恢复的备份、连接并迁移数据库、装配应用。
const (
	startupPhaseDatabase  = "database"
	startupPhaseRestoring = "restoring"
	startupPhaseMigrating = "migrating"
	startupPhaseStarting  = "starting"
)

// startupPage 是启动期间返回的说明页，不依赖前端构建产物，5 秒后自动刷新。
const startupPage = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="5">
<title>ROOMusic</title>
<style>body{font-family:system-ui,sans-serif;max-width:32rem;margin:20vh auto;padding:0 1.5rem;line-height:1.6;color:#222}p{margin:.5rem 0}</style>
</head>
<body>
<p>ROOMusic 正在启动或升级数据库，完成后页面会自动刷新。曲库较大时可能需要几分钟。</p>
<p lang="en">ROOMusic is starting or upgrading its database. This page refreshes automatically when it is ready. Large libraries may take a few minutes.</p>
</body>
</html>
`

// startupHandler 在端口监听后、应用装配完成前接住请求：/healthz 为 200，/readyz 为 503 并带当前阶段；
// /api 请求与数据库不可用时一样回 503 错误信封，前端按服务暂不可用处理；其他请求为 503 说明页。
// complete 之后原子切换到完整的处理器。
type startupHandler struct {
	phase   atomic.Value
	handler atomic.Pointer[http.Handler]
}

func newStartupHandler() *startupHandler {
	startup := &startupHandler{}
	startup.phase.Store(startupPhaseDatabase)
	return startup
}

func (startup *startupHandler) setPhase(phase string) {
	startup.phase.Store(phase)
}

func (startup *startupHandler) complete(handler http.Handler) {
	startup.handler.Store(&handler)
}

func (startup *startupHandler) ServeHTTP(responseWriter http.ResponseWriter, request *http.Request) {
	if handler := startup.handler.Load(); handler != nil {
		(*handler).ServeHTTP(responseWriter, request)
		return
	}
	switch request.URL.Path {
	case "/healthz":
		httpserver.HealthHandler(responseWriter, request)
	case "/readyz":
		httpserver.WriteJSON(responseWriter, http.StatusServiceUnavailable, map[string]string{"status": "not_ready", "phase": startup.phase.Load().(string)})
	default:
		header := responseWriter.Header()
		header.Set("Cache-Control", "no-store")
		header.Set("Retry-After", "5")
		if request.URL.Path == "/api" || strings.HasPrefix(request.URL.Path, "/api/") {
			httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_unavailable", i18n.T("ROOMusic 正在启动，请稍后再试。", "ROOMusic is starting. Try again shortly."))
			return
		}
		header.Set("Content-Type", "text/html; charset=utf-8")
		responseWriter.WriteHeader(http.StatusServiceUnavailable)
		if request.Method != http.MethodHead {
			_, _ = responseWriter.Write([]byte(startupPage))
		}
	}
}

// listenHTTP 绑定 HTTP 监听地址。显式指定 IPv4 通配地址时只创建 IPv4 套接字，保持 host 部署的发布范围。
func listenHTTP(address string) (net.Listener, error) {
	network := "tcp"
	if host, _, _ := net.SplitHostPort(address); host == "0.0.0.0" {
		network = "tcp4"
	}
	return net.Listen(network, address)
}
