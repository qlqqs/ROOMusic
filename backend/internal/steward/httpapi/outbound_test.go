package httpapi

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

func TestProbeRedirectReportsConfigurationError(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		targetHits.Add(1)
	}))
	defer target.Close()
	targetHost, _, err := net.SplitHostPort(target.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/login", http.StatusTemporaryRedirect)
	}))
	defer source.Close()

	ctx := t.Context()
	client, err := OutboundClientForRole(ctx, "admin", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()

	result, err := provider.Probe(ctx, client, source.URL, "合成密钥", "")
	if hits := targetHits.Load(); hits != 0 {
		t.Errorf("重定向目标收到 %d 次请求，预期 0 次", hits)
	}
	if err == nil {
		t.Fatal("探测重定向端点应返回错误")
	}
	var probeErr *provider.Error
	if !errors.As(err, &probeErr) {
		t.Fatalf("探测错误类型为 %T，预期 *provider.Error", err)
	}
	if class := probeErr.BackgroundClass(); class != "configuration" {
		t.Errorf("探测错误的后台分类为 %q，预期 configuration", class)
	}

	foundModelsFailure := false
	for _, failure := range result.Failures {
		if failure.Step != "models" {
			continue
		}
		foundModelsFailure = true
		if failure.Error == nil {
			t.Fatalf("%s 协议的 models 步骤缺少错误", failure.Protocol)
		}
		if failure.Error.Kind != provider.ErrorOther || failure.Error.StatusCode != http.StatusTemporaryRedirect {
			t.Errorf("%s 协议的 models 错误为 %v，预期 other 和 HTTP 307", failure.Protocol, failure.Error)
		}
		if message := failure.Error.Message; !strings.Contains(message, targetHost) || !strings.Contains(message, "请填写服务商文档中的 API 地址") {
			t.Errorf("%s 协议的 models 错误消息 %q 应包含目标主机 %q 和 API 地址提示", failure.Protocol, message, targetHost)
		}
	}
	if !foundModelsFailure {
		t.Fatal("探测报告缺少 models 失败步骤")
	}
}
