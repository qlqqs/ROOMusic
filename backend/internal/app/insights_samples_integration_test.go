package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
)

// 样本固定平台字段，避免生成机器的架构和容器环境进入前端合同。
func TestPostgreSQLInsightsAPISamples(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	recorder := newAPISampleRecorder(t, app)
	recorder.scope = "insights"
	headers := map[string]string{"X-Request-ID": sampleRequestID}
	const base = "/api/v1/admin/insights"
	recordStatus := func(name, method string, body any) {
		t.Helper()
		r := app.request(t, method, base, body, &admin, headers)
		if r.Code != 200 {
			t.Fatalf("%s: %d %s", name, r.Code, r.Body)
		}
		var status map[string]any
		if err := json.Unmarshal(r.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		payload := status["payload"].(map[string]any)
		payload["arch"] = "amd64"
		payload["container"] = false
		r.Body.Reset()
		if err := json.NewEncoder(r.Body).Encode(status); err != nil {
			t.Fatal(err)
		}
		recorder.record("insights/"+name, r, 200)
	}
	recorder.record("insights/about", app.request(t, "GET", "/api/v1/system/about", nil, nil, headers), 200)
	recordStatus("status", "GET", nil)
	recordStatus("disabled", "PUT", map[string]bool{"enabled": false})
	recorder.record("insights/notice-acknowledgement", app.request(t, "POST", base+"/notice-acknowledgement", nil, &admin, headers), 204)
	forced := newConfiguredIntegrationTestApplication(t, nil, config.Server{InsightsDisabled: true})
	forcedAdmin := forced.createUser(t, "admin")
	recorder.record("insights/forced-off", forced.request(t, "PUT", base, map[string]bool{"enabled": true}, &forcedAdmin, headers), 409)
	recorder.finish()
}

func TestPostgreSQLUpdateCheckAPISamples(t *testing.T) {
	mock := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(mock.Close)
	build := func(o *options) { o.updateCheckVersion = "0.8.13" }
	app := newConfiguredIntegrationTestApplication(t, nil, config.Server{UpstreamMockURL: mock.URL}, build)
	admin := app.createUser(t, "admin")
	samples := newAPISampleRecorder(t, app)
	samples.scope = "update-check"
	const base = "/api/v1/admin/update-check"
	headers := map[string]string{"X-Request-ID": sampleRequestID}
	record := func(name string) {
		t.Helper()
		samples.record("update-check/"+name, app.request(t, "GET", base, nil, &admin, headers), 200)
	}
	setLatest := func(version string) {
		t.Helper()
		if _, err := app.database.ExecContext(t.Context(), `UPDATE update_check SET latest_version = $1,
			release_url = $2, last_attempt_at = now(), last_success_at = now(), last_error = NULL WHERE id`,
			version, "https://github.com/qlqqs/ROOMusic/releases/tag/v"+version); err != nil {
			t.Fatal(err)
		}
	}
	setLatest("0.8.13")
	record("no-update")
	setLatest("0.8.14")
	record("status")
	if _, err := app.database.ExecContext(t.Context(), `UPDATE update_check SET last_attempt_at = last_success_at + interval '24 hours', last_error = 'http_403' WHERE id`); err != nil {
		t.Fatal(err)
	}
	record("failed")
	samples.record("update-check/disabled", app.request(t, "PUT", base, map[string]bool{"enabled": false}, &admin, headers), 200)
	forced := newConfiguredIntegrationTestApplication(t, nil, config.Server{UpdateCheckDisabled: true}, build)
	forcedAdmin := forced.createUser(t, "admin")
	samples.record("update-check/forced-off", forced.request(t, "GET", base, nil, &forcedAdmin, headers), 200)
	samples.record("update-check/forced-off-conflict", forced.request(t, "PUT", base, map[string]bool{"enabled": true}, &forcedAdmin, headers), 409)
	samples.finish()
}
