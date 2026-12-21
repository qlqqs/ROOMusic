package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
)

func serveStartup(handler http.Handler, method, target string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, target, nil))
	return recorder
}

func TestStartupHandlerHealthAndReadinessFollowPhase(t *testing.T) {
	startup := newStartupHandler()

	health := serveStartup(startup, http.MethodGet, "/healthz")
	if health.Code != http.StatusOK || !strings.Contains(health.Body.String(), `"status":"ok"`) {
		t.Fatalf("启动期 /healthz 应为 200 ok，实际 HTTP %d：%s", health.Code, health.Body.String())
	}

	for _, phase := range []string{startupPhaseDatabase, startupPhaseRestoring, startupPhaseMigrating, startupPhaseStarting} {
		if phase != startupPhaseDatabase {
			startup.setPhase(phase)
		}
		recorder := serveStartup(startup, http.MethodGet, "/readyz")
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("阶段 %s：/readyz 应为 503，实际 %d", phase, recorder.Code)
		}
		var body map[string]string
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("阶段 %s：/readyz 不是 JSON：%v，%s", phase, err, recorder.Body.String())
		}
		if body["status"] != "not_ready" || body["phase"] != phase {
			t.Fatalf("阶段 %s：/readyz 应带 not_ready 与当前阶段，实际 %v", phase, body)
		}
	}
}

func TestStartupHandlerAPIReturnsUnavailableEnvelope(t *testing.T) {
	startup := newStartupHandler()
	startup.setPhase(startupPhaseMigrating)
	for _, request := range []struct{ method, target string }{
		{http.MethodGet, "/api"},
		{http.MethodGet, "/api/"},
		{http.MethodGet, "/api/v1/me"},
		{http.MethodPost, "/api/v1/example"},
	} {
		recorder := serveStartup(startup, request.method, request.target)
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s：应为 503，实际 %d", request.method, request.target, recorder.Code)
		}
		if got := recorder.Header().Get("Retry-After"); got != "5" {
			t.Errorf("%s %s：Retry-After = %q，期望 5", request.method, request.target, got)
		}
		if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s %s：Cache-Control = %q，期望 no-store", request.method, request.target, got)
		}
		if got := recorder.Header().Get("Content-Type"); got != "application/json" {
			t.Errorf("%s %s：Content-Type = %q，前端要靠 JSON 信封识别服务暂不可用", request.method, request.target, got)
		}
		var envelope httpserver.APIError
		if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("%s %s：响应不是错误信封：%v，%s", request.method, request.target, err, recorder.Body.String())
		}
		if envelope.Error.Code != "database_unavailable" || envelope.Error.Message == "" {
			t.Errorf("%s %s：信封应为 database_unavailable 且带说明，实际 %+v", request.method, request.target, envelope)
		}
	}
}

func TestStartupHandlerServesAutoRefreshPageForOtherPaths(t *testing.T) {
	startup := newStartupHandler()
	for _, target := range []string{"/", "/albums/1", "/api-example", "/assets/index-AbC12345.js"} {
		recorder := serveStartup(startup, http.MethodGet, target)
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET %s：应为 503，实际 %d", target, recorder.Code)
		}
		for header, want := range map[string]string{
			"Retry-After":   "5",
			"Cache-Control": "no-store",
			"Content-Type":  "text/html; charset=utf-8",
		} {
			if got := recorder.Header().Get(header); got != want {
				t.Errorf("GET %s：%s = %q，期望 %q", target, header, got, want)
			}
		}
		body := recorder.Body.String()
		for _, fragment := range []string{`<meta http-equiv="refresh" content="5">`, "正在启动或升级数据库", "is starting or upgrading its database"} {
			if !strings.Contains(body, fragment) {
				t.Errorf("GET %s：说明页缺少 %q", target, fragment)
			}
		}
	}

	head := serveStartup(startup, http.MethodHead, "/")
	if head.Code != http.StatusServiceUnavailable || head.Body.Len() != 0 {
		t.Fatalf("HEAD / 应为 503 且无正文，实际 HTTP %d、正文 %d 字节", head.Code, head.Body.Len())
	}
	if got := head.Header().Get("Retry-After"); got != "5" {
		t.Fatalf("HEAD /：Retry-After = %q，期望 5", got)
	}
}

func TestStartupHandlerCompleteSwitchesEveryPathToFullHandler(t *testing.T) {
	startup := newStartupHandler()
	startup.complete(http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		responseWriter.Header().Set("X-Test-Handler", "full")
		responseWriter.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(responseWriter, request.URL.Path)
	}))
	for _, target := range []string{"/healthz", "/readyz", "/api/v1/me", "/"} {
		recorder := serveStartup(startup, http.MethodGet, target)
		if recorder.Code != http.StatusTeapot || recorder.Header().Get("X-Test-Handler") != "full" || recorder.Body.String() != target {
			t.Fatalf("切换后 GET %s 应交给完整处理器，实际 HTTP %d：%s", target, recorder.Code, recorder.Body.String())
		}
		if got := recorder.Header().Get("Retry-After"); got != "" {
			t.Fatalf("切换后 GET %s 不应带启动期的 Retry-After，实际 %q", target, got)
		}
	}
}

// 阶段与处理器在后台 goroutine 里更新，同时有请求在读；CI 的 -race 依靠这个用例发现数据竞争。
func TestStartupHandlerConcurrentPhaseUpdatesAndSwitch(t *testing.T) {
	startup := newStartupHandler()
	var requests sync.WaitGroup
	for range 8 {
		requests.Add(1)
		go func() {
			defer requests.Done()
			for range 50 {
				for _, target := range []string{"/readyz", "/healthz", "/api/v1/me", "/"} {
					serveStartup(startup, http.MethodGet, target)
				}
			}
		}()
	}
	for _, phase := range []string{startupPhaseRestoring, startupPhaseMigrating, startupPhaseStarting} {
		startup.setPhase(phase)
	}
	startup.complete(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		responseWriter.WriteHeader(http.StatusNoContent)
	}))
	requests.Wait()
	if recorder := serveStartup(startup, http.MethodGet, "/readyz"); recorder.Code != http.StatusNoContent {
		t.Fatalf("切换后 /readyz 应交给完整处理器，实际 %d", recorder.Code)
	}
}

func TestListenHTTPUsesIPv4SocketForIPv4Wildcard(t *testing.T) {
	listener, err := listenHTTP("0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	address := listener.Addr().(*net.TCPAddr)
	if address.IP.To4() == nil {
		t.Fatalf("0.0.0.0 应只创建 IPv4 套接字，实际监听 %s", address)
	}
}

// 端口被占用时，runServer 在启动数据库之前就以 1 退出，并记 platform.server.listen_failed。
func TestRunServerFailsImmediatelyWhenAddressInUse(t *testing.T) {
	occupied, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	t.Setenv("ROOMUSIC_HTTP_ADDR", occupied.Addr().String())
	// 外部数据库地址指向不存在的端口：若监听失败后仍继续，会进入等待数据库而不是立即返回。
	t.Setenv("ROOMUSIC_DATABASE_URL", "postgres://roomusic:synthetic@127.0.0.1:1/roomusic?sslmode=disable")
	t.Setenv("ROOMUSIC_ENV", "production")

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = writer
	output := make(chan string, 1)
	go func() {
		var buffer bytes.Buffer
		_, _ = io.Copy(&buffer, reader)
		output <- buffer.String()
	}()
	result := make(chan int, 1)
	started := time.Now()
	go func() { result <- runServer() }()
	var code int
	select {
	case code = <-result:
	case <-time.After(5 * time.Second):
		os.Stdout = stdout
		t.Fatal("端口被占用时 runServer 未在 5 秒内退出")
	}
	elapsed := time.Since(started)
	os.Stdout = stdout
	_ = writer.Close()
	logs := <-output

	if code != 1 {
		t.Fatalf("端口被占用时退出码应为 1，实际 %d；日志：%s", code, logs)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("端口被占用时应立即失败，实际耗时 %s", elapsed)
	}
	if !strings.Contains(logs, `"event":"platform.server.listen_failed"`) || !strings.Contains(logs, occupied.Addr().String()) {
		t.Fatalf("日志应记录 platform.server.listen_failed 与地址，实际：%s", logs)
	}
	for _, event := range []string{"platform.server.listening", "platform.server.starting", "platform.database"} {
		if strings.Contains(logs, event) {
			t.Fatalf("监听失败后不应再记 %s：%s", event, logs)
		}
	}
}

// 生产环境等待外部数据库期间，端口已由 startupHandler 应答：存活 200、就绪 503 带 database 阶段、页面为说明页。
func TestRunServerAnswersBeforeDatabaseIsReachable(t *testing.T) {
	probe, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := probe.Addr().String()
	_ = probe.Close()
	t.Setenv("ROOMUSIC_HTTP_ADDR", address)
	t.Setenv("ROOMUSIC_DATABASE_URL", "postgres://roomusic:synthetic@127.0.0.1:1/roomusic?sslmode=disable")
	t.Setenv("ROOMUSIC_ENV", "production")

	stdout := os.Stdout
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer devNull.Close()
	os.Stdout = devNull
	defer func() { os.Stdout = stdout }()

	result := make(chan int, 1)
	go func() { result <- runServer() }()
	client := &http.Client{Timeout: time.Second}
	base := "http://" + address
	var health *http.Response
	deadline := time.Now().Add(5 * time.Second)
	for {
		health, err = client.Get(base + "/healthz")
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("数据库不可达时端口应已在监听：%v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = health.Body.Close()
	if health.StatusCode != http.StatusOK {
		t.Fatalf("等待数据库期间 /healthz 应为 200，实际 %d", health.StatusCode)
	}

	ready, err := client.Get(base + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]string
	decodeErr := json.NewDecoder(ready.Body).Decode(&body)
	_ = ready.Body.Close()
	if ready.StatusCode != http.StatusServiceUnavailable || decodeErr != nil || body["phase"] != startupPhaseDatabase {
		t.Fatalf("等待数据库期间 /readyz 应为 503 且阶段为 database，实际 HTTP %d：%v %v", ready.StatusCode, body, decodeErr)
	}

	page, err := client.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	pageBody, _ := io.ReadAll(page.Body)
	_ = page.Body.Close()
	if page.StatusCode != http.StatusServiceUnavailable || page.Header.Get("Retry-After") != "5" || !strings.Contains(string(pageBody), "http-equiv=\"refresh\"") {
		t.Fatalf("等待数据库期间 / 应为 503 说明页，实际 HTTP %d：%s", page.StatusCode, pageBody)
	}

	// runServer 用 signal.NotifyContext 接住中断信号，等待数据库的循环随之结束。
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-result:
		if code != 0 {
			t.Fatalf("等待数据库时收到中断应以 0 退出，实际 %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("收到中断后 runServer 未在 10 秒内退出")
	}
}
