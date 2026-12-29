package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/playback"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

const audioAnalysisSettingsURL = "/api/v1/admin/audio-analysis/settings"
const audioAnalysisSamples = "audio-analysis-settings"

func newAudioAnalysisAPIApp(t *testing.T, analyzer *analysis.Analyzer, allowed bool, embed string, workers int) *integrationTestApplication {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := newConfiguredIntegrationTestApplication(t, logger, config.Server{
		SonicAnalysis: allowed, EmbedPath: embed, AnalysisWorkers: workers,
	}, WithAnalysis(analyzer))
	t.Cleanup(func() {
		app.shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := app.app.WaitForAnalysis(ctx); err != nil {
			t.Error(err)
		}
	})
	return app
}

func TestPostgreSQLAudioAnalysisSettingsAPISamples(t *testing.T) {
	ffmpeg := requireTestFFmpeg(t)
	analyzer, err := analysis.Open(t.Context(), ffmpeg)
	if err != nil {
		t.Fatal(err)
	}
	// 消费合成 PCM，返回一个有效的固定浮点向量和全零标签，供应用真实启动自检使用。
	embed := filepath.Join(t.TempDir(), "synthetic-embed")
	script := "#!/bin/sh\ncat >/dev/null\nprintf '\\000\\000\\200\\077'\ndd if=/dev/zero bs=7136 count=1 2>/dev/null\n"
	if err := os.WriteFile(embed, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ROOMUSIC_DATABASE_URL", postgrestest.BaseURL(t))
	t.Setenv("ROOMUSIC_DB_PASSWORD_FILE", "")
	t.Setenv("ROOMUSIC_AUDIO_ANALYSIS_WORKERS", "4")
	env, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	app := newAudioAnalysisAPIApp(t, analyzer, true, embed, env.AnalysisWorkers)
	admin, member := app.createUser(t, "admin"), app.createUser(t, "user")
	samples := newAPISampleRecorder(t, app)
	samples.scope = audioAnalysisSamples
	samples.forbid(admin.token)
	samples.forbid(member.token)
	request := func(method string, body any, actor *integrationTestUser) *httptest.ResponseRecorder {
		t.Helper()
		response := app.request(t, method, audioAnalysisSettingsURL, body, actor, map[string]string{"X-Request-ID": sampleRequestID})
		if got := response.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("音频设置响应 Cache-Control = %q，期望 no-store", got)
		}
		return response
	}
	check := func(response *httptest.ResponseRecorder, want playback.AudioAnalysisSettings) {
		t.Helper()
		if response.Code != http.StatusOK {
			t.Fatalf("读取或更新设置 HTTP %d：%s", response.Code, response.Body)
		}
		var got playback.AudioAnalysisSettings
		if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil || got != want {
			t.Fatalf("设置 = %+v，期望 %+v，错误 %v", got, want, err)
		}
	}
	record := func(name string, response *httptest.ResponseRecorder, want playback.AudioAnalysisSettings) {
		t.Helper()
		check(response, want)
		samples.record("audio-analysis/"+name, response, 200)
	}
	want := playback.AudioAnalysisSettings{SonicStatus: "disabled", Workers: 4, LoudnessAvailable: true, LoudnessMode: "library"}
	record("settings-from-env", request("GET", nil, &admin), want)
	for _, method := range []string{"GET", "PUT"} {
		requireAPIError(t, request(method, map[string]any{"workers": 3}, &member), 403, "forbidden")
	}
	for _, tc := range []struct {
		name string
		body string
		code string
	}{
		{"empty", "{}", "invalid_input"},
		{"unknown", `{"unknown":true}`, "invalid_json"},
		{"unknown-with-valid", `{"workers":3,"unknown":true}`, "invalid_json"},
		{"enabled-type", `{"sonic_enabled":"true"}`, "invalid_json"},
		{"paused-type", `{"sonic_paused":1}`, "invalid_json"},
		{"workers-type", `{"workers":"3"}`, "invalid_json"},
		{"fractional", `{"workers":1.5}`, "invalid_json"},
		{"null", `{"workers":null}`, "invalid_json"},
		{"zero", `{"workers":0}`, "invalid_input"},
		{"too-many", `{"workers":17}`, "invalid_input"},
		{"loudness-mode-invalid", `{"loudness_mode":"always"}`, "invalid_input"},
		{"loudness-mode-type", `{"loudness_mode":true}`, "invalid_json"},
		{"loudness-mode-null", `{"loudness_mode":null}`, "invalid_json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireAPIError(t, request("PUT", json.RawMessage(tc.body), &admin), 400, tc.code)
		})
	}
	check(request("GET", nil, &admin), want)
	for _, mode := range []string{"playback", "off", "library"} {
		want.LoudnessMode = mode
		response := request("PUT", map[string]string{"loudness_mode": mode}, &admin)
		if mode == "off" {
			record("settings-loudness-off", response, want)
		} else {
			check(response, want)
		}
		check(request("GET", nil, &admin), want)
		reloaded := playback.NewAnalysisSettings(app.database, playback.AnalysisDeployment{
			SonicAllowed: true, SonicReady: true, LoudnessAvailable: true, WorkersFromEnv: 4,
		})
		if err := reloaded.Load(t.Context()); err != nil || reloaded.Settings() != want {
			t.Fatalf("重新载入响度挡位 %s 后设置 = %+v，错误 %v，期望 %+v", mode, reloaded.Settings(), err, want)
		}
	}
	response := request("PUT", map[string]any{"sonic_paused": true}, &admin)
	requireAPIError(t, response, 409, "sonic_disabled")
	samples.record("audio-analysis/settings-error-sonic-disabled", response, 409)

	want.SonicStatus, want.Workers = "enabled", 3
	record("settings-enabled", request("PUT", map[string]any{"sonic_enabled": true, "workers": 3}, &admin), want)
	check(request("GET", nil, &admin), want)
	daily := app.request(t, "PUT", recommendationSettingsURL, map[string]bool{"daily_mix_enabled": true}, &admin, nil)
	if daily.Code != 200 {
		t.Fatalf("开启每日推荐 HTTP %d：%s", daily.Code, daily.Body)
	}
	assertRecommend := func(available bool) {
		t.Helper()
		response := app.request(t, "GET", recommendationSettingsURL, nil, &admin, nil)
		if response.Code != 200 {
			t.Fatalf("推荐设置 HTTP %d：%s", response.Code, response.Body)
		}
		body := decodeJSONMap(t, response)
		if body["daily_mix_enabled"] != true || body["sonic_available"] != available {
			t.Fatalf("推荐设置 %v，期望每日推荐保持开启、声音分析可用性 %t", body, available)
		}
	}
	assertRecommend(true)
	want.SonicPaused = true
	record("settings-enabled-paused", request("PUT", map[string]bool{"sonic_paused": true}, &admin), want)
	check(request("GET", nil, &admin), want)
	assertRecommend(true)

	// 建立进度夹具期间模拟扫描中，避免工作者处理尚未写齐的分析快照。
	scanID := uuid.New()
	mustExec(t, app, `INSERT INTO scan_runs(id,status,started_at) VALUES($1,'running',NOW())`, scanID)
	// 两首已完成响度的合成曲目，其中一首有声音向量，另一首等待继续批量分析。
	library := createPlaybackLibrary(t, app)
	seedID := library.addTrack(t, app, playbackTrackSpec{relative: "seed.flac", content: flacBytes(1234)})
	library.addTrack(t, app, playbackTrackSpec{relative: "pending.flac", content: flacBytes(1234)})
	testsupport.RefreshFieldLayers(t, app.database)
	store := catalog.NewStore(app.database)
	candidates, err := store.ListAnalysisCandidates(t.Context(), analysis.Version, 10, catalog.AnalysisCandidateFilter{Loudness: true, Model: sonic.Model, TagsVersion: sonic.TagsVersion})
	if err != nil || len(candidates) != 2 {
		t.Fatalf("合成候选数 = %d，错误 %v", len(candidates), err)
	}
	for _, candidate := range candidates {
		if err := store.SaveTrackAnalysis(t.Context(), candidate, analysis.Version, catalog.TrackAnalysisResult{
			Status: "done", DurationMS: int32Ptr(1000), Waveform: []byte{1},
		}); err != nil {
			t.Fatal(err)
		}
		if candidate.TrackID == seedID {
			embedding, err := sonic.EncodeEmbedding(sonic.Embedding{1})
			if err != nil {
				t.Fatal(err)
			}
			if err := store.SaveTrackEmbedding(t.Context(), candidate, sonic.Model, sonic.TagsVersion, embedding, make([]byte, sonic.TagCount*2), ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	progress := app.request(t, "GET", "/api/v1/audio-analysis/progress", nil, &member, nil)
	var counts playback.AnalysisProgress
	if err := json.Unmarshal(progress.Body.Bytes(), &counts); err != nil || progress.Code != 200 ||
		counts != (playback.AnalysisProgress{
			AnalysisCounts: playback.AnalysisCounts{Total: 2, Analyzed: 1, State: "paused"},
			Sonic:          playback.SonicAnalysisCounts{AnalysisCounts: playback.AnalysisCounts{Total: 2, Analyzed: 1, State: "paused"}},
		}) {
		t.Fatalf("暂停进度 HTTP %d %s，错误 %v", progress.Code, progress.Body, err)
	}
	samples.record("audio-analysis/progress-paused", progress, 200)
	mustExec(t, app, `UPDATE scan_runs SET status='succeeded',finished_at=NOW() WHERE id=$1`, scanID)

	similarRequest := func() *httptest.ResponseRecorder {
		return app.request(t, "GET", "/api/v1/similar?type=track&count=1&id="+seedID, nil, &member, nil)
	}
	if response := similarRequest(); response.Code != 200 {
		t.Fatalf("暂停期间相似曲目 HTTP %d：%s", response.Code, response.Body)
	}
	// 索引文件写在应用的数据目录下，随目录持久化。
	if files, err := filepath.Glob(filepath.Join(app.dataDirectory, "cache", "similar", "*.idx")); err != nil || len(files) != 1 {
		t.Fatalf("数据目录内的相似索引文件为 %v，错误 %v", files, err)
	}
	want.SonicStatus, want.SonicPaused = "disabled", false
	record("settings-disabled", request("PUT", map[string]bool{"sonic_enabled": false}, &admin), want)
	requireAPIError(t, similarRequest(), 503, "sonic_unavailable")
	assertRecommend(false)
	want.LoudnessMode = "off"
	check(request("PUT", map[string]string{"loudness_mode": "off"}, &admin), want)
	progress = app.request(t, "GET", audioAnalysisProgressURL, nil, &member, nil)
	if err := json.Unmarshal(progress.Body.Bytes(), &counts); err != nil || progress.Code != 200 ||
		counts != (playback.AnalysisProgress{
			AnalysisCounts: playback.AnalysisCounts{Total: 2, Analyzed: 2, State: "off"},
			Sonic:          playback.SonicAnalysisCounts{AnalysisCounts: playback.AnalysisCounts{Total: 2, Analyzed: 1, State: "unavailable"}},
		}) {
		t.Fatalf("关闭响度后的进度 HTTP %d %s，错误 %v", progress.Code, progress.Body, err)
	}
	samples.record("audio-analysis/progress-off", progress, 200)
	want.LoudnessMode = "library"
	check(request("PUT", map[string]string{"loudness_mode": "library"}, &admin), want)
	want.SonicStatus = "enabled"
	check(request("PUT", map[string]bool{"sonic_enabled": true}, &admin), want)
	assertRecommend(true)
	if response := similarRequest(); response.Code != 200 {
		t.Fatalf("重新开启时相似曲目 HTTP %d：%s", response.Code, response.Body)
	}
	for _, tc := range []struct {
		name    string
		allowed bool
		embed   string
	}{
		{"deployment_off", false, embed},
		{"unavailable", true, filepath.Join(t.TempDir(), "missing-embed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			instance := newAudioAnalysisAPIApp(t, analyzer, tc.allowed, tc.embed, 1)
			user := instance.createUser(t, "admin")
			samples.forbid(user.token)
			response := instance.request(t, "GET", audioAnalysisSettingsURL, nil, &user, nil)
			if got := response.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("音频设置响应 Cache-Control = %q，期望 no-store", got)
			}
			record("settings-"+tc.name, response, playback.AudioAnalysisSettings{
				SonicStatus: tc.name, Workers: 1, LoudnessAvailable: true, LoudnessMode: "library",
			})
			response = instance.request(t, "PUT", audioAnalysisSettingsURL, map[string]bool{"sonic_enabled": true},
				&user, map[string]string{"X-Request-ID": sampleRequestID})
			if got := response.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("音频设置响应 Cache-Control = %q，期望 no-store", got)
			}
			requireAPIError(t, response, 409, "sonic_unavailable")
			samples.record("audio-analysis/settings-error-"+tc.name, response, 409)
		})
	}
	t.Run("loudness-unavailable", func(t *testing.T) {
		instance := newAudioAnalysisAPIApp(t, nil, false, "", 1)
		user := instance.createUser(t, "admin")
		samples.forbid(user.token)
		want := playback.AudioAnalysisSettings{SonicStatus: "deployment_off", Workers: 1, LoudnessMode: "library"}
		check(instance.request(t, "GET", audioAnalysisSettingsURL, nil, &user, nil), want)
		response := instance.request(t, "PUT", audioAnalysisSettingsURL, map[string]string{"loudness_mode": "off"},
			&user, map[string]string{"X-Request-ID": sampleRequestID})
		requireAPIError(t, response, 409, "loudness_unavailable")
		samples.record("audio-analysis/settings-error-loudness-unavailable", response, 409)
		check(instance.request(t, "GET", audioAnalysisSettingsURL, nil, &user, nil), want)
	})
	samples.finish()
}
