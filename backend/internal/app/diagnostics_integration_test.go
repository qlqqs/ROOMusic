package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/insights"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

const (
	diagnosticsAdminPath      = "/api/v1/admin/diagnostics"
	diagnosticsReleasePath    = diagnosticsAdminPath + "/release-groups/"
	diagnosticsAlbumTitle     = "合成整理专辑"
	diagnosticsAlbumArtist    = "合成演奏者"
	diagnosticsCorrectedTitle = "人工修正的专辑标题"
	diagnosticsCommentURL     = "https://liner-notes.example.invalid/recording"
	diagnosticsFirstTrack     = "Album/01.flac"
	diagnosticsSecondTrack    = "Album/02.flac"
	diagnosticsRemovedTrack   = "Album/03.flac"
)

func prepareDiagnosticsRelease(t *testing.T, app *integrationTestApplication, admin *integrationTestUser) (rootID, groupID, releaseID string) {
	t.Helper()
	for i, path := range []string{diagnosticsFirstTrack, diagnosticsSecondTrack, diagnosticsRemovedTrack} {
		tags := []string{"ALBUM=" + diagnosticsAlbumTitle, "ARTIST=" + diagnosticsAlbumArtist,
			fmt.Sprintf("TITLE=合成曲目 %d", i+1), fmt.Sprintf("TRACKNUMBER=%d", i+1)}
		if i == 0 {
			tags = append(tags, "COMMENT=录音资料见 "+diagnosticsCommentURL)
		}
		writeSyntheticTrack(t, filepath.Join(app.allowedRoot, path), byte(i+1), tags...)
	}
	rootID = createRoot(t, app, *admin, app.allowedRoot, "create-diagnostics-root")
	runScan(t, app, admin)
	var groups struct {
		Items []catalog.ReleaseGroupSummary `json:"items"`
	}
	getJSON(t, app, admin, "/api/v1/release-groups", &groups)
	if len(groups.Items) != 1 || groups.Items[0].Representative.Title != diagnosticsAlbumTitle || groups.Items[0].Representative.TrackCount != 3 {
		t.Fatalf("扫描应生成一个有三首曲目的合成专辑，得到 %+v", groups.Items)
	}
	groupID, releaseID = groups.Items[0].ID, groups.Items[0].Representative.ID

	var detail catalog.ReleaseDetail
	getJSON(t, app, admin, "/api/v1/releases/"+releaseID, &detail)
	corrected := app.request(t, http.MethodPatch, "/api/v1/releases/"+releaseID+"/corrections",
		correctionBody(int(detail.Revision), map[string]any{"title": setChange(diagnosticsCorrectedTitle)}), admin, idempotencyHeader(uuid.New()))
	if corrected.Code != http.StatusOK {
		t.Fatalf("人工修正专辑标题返回 HTTP %d：%s", corrected.Code, corrected.Body)
	}
	if err := os.Remove(filepath.Join(app.allowedRoot, diagnosticsRemovedTrack)); err != nil {
		t.Fatal(err)
	}
	return rootID, groupID, releaseID
}

func TestPostgreSQLDiagnosticsReleaseGroupReport(t *testing.T) {
	app := newIntegrationTestApplication(t, withPausedScanTimers)
	admin := app.createUser(t, "admin")
	rootID, groupID, releaseID := prepareDiagnosticsRelease(t, app, &admin)

	for _, tc := range []struct {
		id, code string
		status   int
	}{
		{"non-uuid", "invalid_id", http.StatusBadRequest},
		{uuid.New(), "not_found", http.StatusNotFound},
	} {
		response := app.request(t, http.MethodGet, diagnosticsReleasePath+tc.id, nil, &admin, nil)
		requireAPIError(t, response, tc.status, tc.code)
	}
	response := app.request(t, http.MethodGet, diagnosticsReleasePath+groupID, nil, &admin, nil)
	report := zonesSampleDecode[groupReport](t, response, http.StatusOK)
	for _, forbidden := range []string{os.TempDir(), app.allowedRoot, app.dataDirectory, diagnosticsCommentURL} {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Errorf("专辑报告泄露了合成路径前缀或网址 %q", forbidden)
		}
	}
	if report.GroupID != groupID || report.Curation == nil || report.Truncated || report.Errors == nil || len(report.Errors) != 0 || len(report.Releases) != 1 {
		t.Fatalf("报告的组 ID、整理设置或发行列表不符：%s", response.Body)
	}
	release := report.Releases[0]
	if release.ReleaseID != releaseID || !release.ManualCorrections || release.Evidence.ReleaseID != releaseID {
		t.Errorf("发行 ID、报告中的修正标记或依据 ID 不符：%+v", release)
	}
	if !slices.ContainsFunc(release.Evidence.Fields, func(field catalog.ReleaseFieldEvidence) bool {
		return field.Field == "title" && field.Layer == "manual" && field.Shown && string(field.Value) == `"`+diagnosticsCorrectedTitle+`"`
	}) {
		t.Error("整理依据缺少生效的人工标题修正")
	}
	assertDiagnosticsTags(t, "common_tags", release.CommonTags, []reportTag{
		{Key: "ALBUM", Value: diagnosticsAlbumTitle}, {Key: "ARTIST", Value: diagnosticsAlbumArtist},
	})
	wantFiles := map[string][]reportTag{
		diagnosticsFirstTrack: {
			{Key: "TITLE", Value: "合成曲目 1"}, {Key: "TRACKNUMBER", Value: "1"},
			{Key: "COMMENT", Value: "录音资料见 [redacted]"},
		},
		diagnosticsSecondTrack:  {{Key: "TITLE", Value: "合成曲目 2"}, {Key: "TRACKNUMBER", Value: "2"}},
		diagnosticsRemovedTrack: nil,
	}
	for _, file := range release.Files {
		want, ok := wantFiles[file.Path]
		if !ok || filepath.IsAbs(file.Path) || file.RootID != rootID || file.SourceStatus != "present" {
			t.Errorf("报告文件路径、登记根或扫描状态不符：%+v", file)
			continue
		}
		delete(wantFiles, file.Path)
		if file.Path == diagnosticsRemovedTrack {
			if file.ErrorCode != "file_not_found" || file.Format != "" || file.Tags != nil {
				t.Errorf("扫描后删除的文件应只报告 file_not_found：%+v", file)
			}
			continue
		}
		if file.ErrorCode != "" || file.Format != "flac" {
			t.Errorf("应读出正常的 FLAC 文件：%+v", file)
		}
		assertDiagnosticsTags(t, file.Path, file.Tags, want)
	}
	if len(wantFiles) > 0 {
		t.Errorf("报告缺少文件：%v", wantFiles)
	}

	t.Run("curation settings unavailable", func(t *testing.T) {
		// 沿用隔离测试库的表改名方式，使真实设置读取失败。
		mustExec(t, app, `ALTER TABLE curation_settings RENAME TO curation_settings_unavailable`)
		t.Cleanup(func() { mustExec(t, app, `ALTER TABLE curation_settings_unavailable RENAME TO curation_settings`) })
		const errorCode = "features_curation_unavailable"
		response := app.request(t, http.MethodGet, diagnosticsReleasePath+groupID, nil, &admin, nil)
		degraded := zonesSampleDecode[struct {
			Curation json.RawMessage `json:"curation"`
			Errors   []string        `json:"errors"`
			Releases []releaseReport `json:"releases"`
		}](t, response, http.StatusOK)
		if string(degraded.Curation) != "null" || !slices.Equal(degraded.Errors, []string{errorCode}) || len(degraded.Releases) != 1 || degraded.Releases[0].ReleaseID != releaseID {
			t.Errorf("整理设置不可读时应返回 null 和分类错误，并保留发行：%s", response.Body)
		}

		export := app.request(t, http.MethodGet, diagnosticsAdminPath, nil, &admin, nil)
		global := zonesSampleDecode[struct {
			Features map[string]json.RawMessage `json:"features"`
			Status   diagnostics.Status         `json:"status"`
		}](t, export, http.StatusOK)
		if string(global.Features["curation"]) != "null" || !slices.Contains(global.Status.Errors, errorCode) || !strings.HasPrefix(string(global.Features["proxy"]), "{") {
			t.Errorf("全局诊断应保留其他设置并报告整理设置读取错误：%s", export.Body)
		}
	})
}

func assertDiagnosticsTags(t *testing.T, location string, got, want []reportTag) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s 标签 = %+v，期望 %+v", location, got, want)
		return
	}
	for _, tag := range want {
		if !slices.Contains(got, tag) {
			t.Errorf("%s 标签 %+v 缺少 %+v", location, got, tag)
		}
	}
}

func TestPostgreSQLDiagnosticsFeaturesRedaction(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin, enabler := app.createUser(t, "admin"), app.createUser(t, "admin")
	const (
		sourceKey        = "synthetic-acoustid-user-Z9Q7"
		proxyHost        = "diagnostics-proxy.example.invalid"
		proxyUser        = "diagnostics-proxy-user"
		stewardHost      = "diagnostics-steward.example.invalid"
		curationHost     = "diagnostics-curation.example.invalid"
		stewardEndpoint  = "https://" + stewardHost + "/v1"
		curationEndpoint = "https://" + curationHost + "/v1"
		curationModel    = "diagnostics-fixture-curation-model"
	)
	for _, tc := range []struct {
		path string
		body map[string]any
		user *integrationTestUser
	}{
		{curationBase + "/sources/acoustid/keys/user", map[string]any{"key": sourceKey}, &admin},
		{outboundProxyPath, map[string]any{"enabled": false, "scheme": "socks5", "host": proxyHost, "port": 1080, "username": proxyUser, "version": 1}, &admin},
		{curationBase + "/settings", map[string]any{"enabled": true, "model": curationModel}, &enabler},
	} {
		response := app.request(t, http.MethodPut, tc.path, tc.body, tc.user, nil)
		if response.Code != http.StatusOK {
			t.Fatalf("保存合成配置 %s 返回 HTTP %d：%s", tc.path, response.Code, response.Body)
		}
	}
	// 保存两个用户的模型连接。整理使用开启者的配置，共用同一份管家模型存储。
	store := runtime.NewStore(app.database)
	for _, tc := range []struct{ id, endpoint, protocol string }{
		{admin.id, stewardEndpoint, "openai"},
		{enabler.id, curationEndpoint, "responses"},
	} {
		if _, err := store.SaveUserSettings(t.Context(), tc.id, runtime.UserSettingsInput{Endpoint: tc.endpoint, Protocol: tc.protocol, Model: "diagnostics-fixture-steward-model"}); err != nil {
			t.Fatal(err)
		}
	}

	response := app.request(t, http.MethodGet, diagnosticsAdminPath, nil, &admin, nil)
	export := zonesSampleDecode[struct {
		Features diagnosticFeatures `json:"features"`
		Status   diagnostics.Status `json:"status"`
	}](t, response, http.StatusOK)
	for _, forbidden := range []string{sourceKey, sourceKey[len(sourceKey)-4:], proxyHost, proxyUser, stewardHost, curationHost, stewardEndpoint, curationEndpoint} {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Errorf("诊断导出泄露了合成密钥、代理或模型连接信息 %q", forbidden)
		}
	}
	features := export.Features
	if len(export.Status.Errors) != 0 {
		t.Errorf("功能设置导出出现错误 %v", export.Status.Errors)
	}
	if !slices.ContainsFunc(features.Sources, func(source sourceSummary) bool {
		return source.ID == "acoustid" && source.Configured["user"]
	}) {
		t.Error("AcoustID 未报告用户密钥已配置")
	}
	if features.Proxy == nil || features.Proxy.Enabled || features.Proxy.Scheme != "socks5" || features.Steward.ModelConfigured == nil || !*features.Steward.ModelConfigured {
		t.Errorf("代理或管家模型摘要不符：%+v", features)
	}
	if summary := features.Curation; summary == nil || !summary.Enabled || !summary.Active || summary.Model == nil || *summary.Model != curationModel || summary.ModelProtocol == nil || *summary.ModelProtocol != "responses" {
		t.Errorf("整理摘要未报告开启者的模型协议和整理专用模型：%+v", summary)
	}
}

// 诊断只读匿名统计的开关：上报内容算不出来时，开关仍照常给出，与设置页的一致。
func TestPostgreSQLDiagnosticsReadsOnlyTheInsightsSwitch(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	read := func() (diagnosticFeatures, []string) {
		t.Helper()
		export := zonesSampleDecode[struct {
			Features diagnosticFeatures `json:"features"`
			Status   diagnostics.Status `json:"status"`
		}](t, app.request(t, http.MethodGet, diagnosticsAdminPath, nil, &admin, nil), http.StatusOK)
		return export.Features, export.Status.Errors
	}
	for _, enabled := range []bool{false, true} {
		status := systemDecode[insights.Status](t, app.request(t, http.MethodPut, insightsAdminPath, map[string]bool{"enabled": enabled}, &admin, nil))
		if features, _ := read(); features.Insights == nil || features.Insights.Enabled != status.Enabled || status.Enabled != enabled {
			t.Errorf("诊断的开关 %+v，设置页 %v，期望 %v", features.Insights, status.Enabled, enabled)
		}
	}
	// 上报内容要统计播放设备，改掉表名后它算不出来。
	mustExec(t, app, `ALTER TABLE playback_devices RENAME TO playback_devices_unavailable`)
	if response := app.request(t, http.MethodGet, insightsAdminPath, nil, &admin, nil); response.Code == http.StatusOK {
		t.Fatalf("样本应让上报内容算不出来，设置页却返回 %s", response.Body)
	}
	features, errors := read()
	if features.Insights == nil || !features.Insights.Enabled || slices.Contains(errors, "features_insights_unavailable") {
		t.Errorf("上报内容算不出来时诊断的开关 %+v，错误 %v，期望仍为开启", features.Insights, errors)
	}
}
