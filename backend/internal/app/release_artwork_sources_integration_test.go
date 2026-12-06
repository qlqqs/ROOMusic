package app

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/plugins"
	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func TestPostgreSQLReleaseArtworkExternalSources(t *testing.T) {
	const (
		caa          = "coverartarchive"
		mbRelease    = "30000000-0000-4000-8000-000000000001"
		mbGroup      = "20000000-0000-4000-8000-000000000001"
		pluginSource = "plugin:itunes-demo"
		albumID      = "jp:910002"
	)
	app, mock, _ := newCurationMockApplication(t, "", newProgramClock())
	admin := app.createUser(t, "admin")
	manifest, wasm := examplePluginFiles(t, "itunes")
	response := previewPluginRequest(t, app, admin, demoPluginArchive(t, manifest, wasm))
	requireStewardAPIStatus(t, response, http.StatusOK)
	var preview plugins.Preview
	requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &preview))
	requireStewardAPIStatus(t, app.request(t, http.MethodPost, pluginAPIBase, map[string]string{"preview_token": preview.Token}, &admin, nil), http.StatusCreated)
	requireStewardAPIStatus(t, app.request(t, http.MethodPut, curationBase+"/sources/"+pluginSource, map[string]bool{"enabled": true}, &admin, nil), http.StatusOK)
	// 插件注册会触发文件标识重扫，外部来源在扫描结束后才可请求。
	requireCurationOK(t, app.app.WaitForScans(t.Context()))
	root := b3Root(t, app)

	original, err := os.ReadFile("../upstreammock/testdata/cover.png")
	requireCurationOK(t, err)
	img, _, err := image.Decode(bytes.NewReader(original))
	requireCurationOK(t, err)
	var caaThumbnail bytes.Buffer
	requireCurationOK(t, jpeg.Encode(&caaThumbnail, img, nil))
	var unexpected atomic.Int64
	sentinel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		unexpected.Add(1)
		w.Write(original)
	}))
	t.Cleanup(sentinel.Close)

	for _, tc := range []struct {
		kind, provider, externalID, service, expectedPath string
		image                                             []byte
	}{
		{"release", caa, mbRelease, caa, "/coverartarchive/release/" + mbRelease, caaThumbnail.Bytes()},
		{"release_group", caa, mbGroup, caa, "/coverartarchive/release-group/" + mbGroup, caaThumbnail.Bytes()},
		{"album", pluginSource, albumID, "plugins", "/plugins/itunes-demo/main/lookup", original},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			f := seedArtworkRelease(t, app, &admin, root, "External "+tc.kind)
			query := url.Values{"provider": {tc.provider}, "kind": {tc.kind}, "external_id": {tc.externalID}}
			body := map[string]any{"source": "external", "provider": tc.provider, "kind": tc.kind, "external_id": tc.externalID, "expected_revision": 1}
			requests := func() []struct{ Path string } {
				t.Helper()
				r := httptest.NewRecorder()
				mock.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/_mock/requests?service="+tc.service, nil))
				requireStewardAPIStatus(t, r, http.StatusOK)
				var rows []struct{ Path string }
				requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &rows))
				return rows
			}
			beforeRequests := requests()
			query.Set("url", sentinel.URL)
			requireAPIError(t, f.request(t, http.MethodGet, "/external-cover?"+query.Encode(), nil, ""), http.StatusBadRequest, "invalid_input")
			query.Del("url")
			body["url"] = sentinel.URL
			requireAPIError(t, f.request(t, http.MethodPut, "/artwork", body, uuid.New()), http.StatusBadRequest, "invalid_json")
			delete(body, "url")
			body["external_id"] = sentinel.URL
			requireAPIError(t, f.request(t, http.MethodPut, "/artwork", body, uuid.New()), http.StatusBadRequest, "invalid_input")
			body["external_id"] = tc.externalID
			if got := requests(); !reflect.DeepEqual(got, beforeRequests) || unexpected.Load() != 0 {
				t.Fatalf("带任意网址的请求产生了上游访问，来源记录 %v -> %v，任意网址次数 %d", beforeRequests, got, unexpected.Load())
			}
			f.requireNoManualArtwork(t, 1)

			var preview curation.ExternalCoverPreview
			getJSON(t, app, &admin, f.path("/external-cover?")+query.Encode(), &preview)
			decoded, format, err := image.DecodeConfig(bytes.NewReader(preview.Data))
			requireCurationOK(t, err)
			if preview.Width != 64 || preview.Height != 64 || decoded.Width != 64 || decoded.Height != 64 || preview.MIME != "image/"+format {
				t.Fatalf("预览为 %d×%d %s，编码为 %d×%d %s", preview.Width, preview.Height, preview.MIME, decoded.Width, decoded.Height, format)
			}
			f.requireNoManualArtwork(t, 1)
			f.requireShownArtwork(t, nil)

			stored, _ := externalArtworkFile(t, app, tc.image)
			result := f.receipt(t, f.request(t, http.MethodPut, "/artwork", body, uuid.New()), 2)
			if result.ManualRef == nil || *result.ManualRef != stored.Key {
				t.Fatalf("写入回执应指向已知来源的正封面 %s，实际 %+v", stored.Key, result)
			}
			f.requireShownArtwork(t, &stored)
			requireExternalArtworkHTTP(t, app, &admin, stored, tc.image)
			seen := false
			for _, row := range requests() {
				if strings.TrimRight(row.Path, "/") == tc.expectedPath {
					seen = true
					break
				}
			}
			if !seen {
				t.Fatalf("模拟来源 %s 未记录预期请求 %s，实际 %v", tc.service, tc.expectedPath, requests())
			}
		})
	}
}

func TestPostgreSQLReleaseArtworkCorrectionReferences(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	root := b3Root(t, app)
	web := seedArtworkRelease(t, app, &admin, root, "HTTP Correction")
	steward := seedArtworkRelease(t, app, &admin, root, "Steward Correction")
	model := newStewardAPIFixtureWithReview(t, app, admin, "approved")
	const toolName = "correct_release"
	callSteward := func(t *testing.T, value any) runtime.ToolCall {
		t.Helper()
		conversation := model.conversation(t, "steward")
		input := correctionBody(1, map[string]any{"artwork": setChange(value)})
		input["release_id"] = steward.id
		input["basis"] = map[string]string{"source": "external", "note": "合成封面依据"}
		requireStewardAPIStatus(t, model.askTool(t, conversation, toolName, input), http.StatusOK)
		return model.call(t, conversation, toolName)
	}
	data := externalFixturePNG(t, 11, 12)
	stored, path := externalArtworkFile(t, app, data)
	requireCurationOK(t, os.MkdirAll(filepath.Dir(path), 0750))
	writeExternalFixture(t, path, data)

	for _, tc := range []struct {
		name  string
		value any
	}{
		{"URL", map[string]string{"ref": "https://example.invalid/cover.png"}},
		{"library_path", map[string]string{"root_id": root, "path": "HTTP Correction/cover.png"}},
		{"missing_key", map[string]string{"ref": strings.Repeat("a", 64) + ".png"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := web.request(t, http.MethodPatch, "/corrections", correctionBody(1, map[string]any{"artwork": setChange(tc.value)}), uuid.New())
			requireAPIError(t, response, http.StatusBadRequest, "invalid_correction")
			if !strings.Contains(response.Body.String(), "设封面") {
				t.Errorf("HTTP 错误应提示使用设封面，实际 %s", response.Body)
			}
			web.requireNoManualArtwork(t, 1)

			call := callSteward(t, tc.value)
			code := ""
			if call.ErrorCode != nil {
				code = *call.ErrorCode
			}
			if call.Status != "failed" || code != "invalid_correction" ||
				!bytes.Contains(call.Output, []byte("设封面")) {
				t.Fatalf("管家应返回 invalid_correction 并提示设封面，实际状态 %s、错误 %q、响应 %s", call.Status, code, call.Output)
			}
			steward.requireNoManualArtwork(t, 1)
		})
	}
	b3RequireCount(t, app, 0, "SELECT count(*) FROM operations WHERE target_id IN ($1,$2)", web.id, steward.id)

	ref := map[string]string{"ref": stored.Key}
	response := web.request(t, http.MethodPatch, "/corrections", correctionBody(1, map[string]any{"artwork": setChange(ref)}), uuid.New())
	requireStewardAPIStatus(t, response, http.StatusOK)
	web.requireShownArtwork(t, &stored)
	stewardAPICallOutput(t, callSteward(t, ref))
	steward.requireShownArtwork(t, &stored)
	for _, f := range []releaseArtworkFixture{web, steward} {
		state := f.attachments(t)
		if state.Revision != 2 || state.ManualRef == nil || *state.ManualRef != stored.Key {
			t.Fatalf("修正后人工封面应引用已有键 %s，实际 %+v", stored.Key, state)
		}
	}
}

func TestPostgreSQLReleaseArtworkStewardReviewEvidence(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	root := b3Root(t, app)
	const attachment = "Steward Sleeve/booklet.png"
	path := filepath.Join(app.allowedRoot, attachment)
	requireCurationOK(t, os.Mkdir(filepath.Dir(path), 0755))
	data := externalFixturePNG(t, 5, 8)
	writeExternalFixture(t, path, data)
	stored, _ := externalArtworkFile(t, app, data)

	for _, tc := range []struct {
		name  string
		clear bool
	}{
		{"api_set_release_artwork", false},
		{"api_clear_release_artwork", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := seedArtworkRelease(t, app, &admin, root, tc.name)
			f.seedAttachment(t, attachment, "png", 5, 8)
			revision := 1
			input := f.attachmentInput(attachment, 1)
			if tc.clear {
				f.receipt(t, f.request(t, http.MethodPut, "/artwork", input, uuid.New()), 2)
				revision = 2
				input = map[string]any{"expected_revision": revision}
			}
			var registered bool
			for _, endpoint := range apitools.Endpoints {
				if endpoint.Tool == tc.name {
					registered = endpoint.Write && endpoint.Revertible
					break
				}
			}
			if !registered {
				t.Fatal("封面写入接口须登记为可撤销写工具")
			}
			model := newStewardAPIFixtureWithReview(t, app, admin, "approved")
			conversation := model.conversation(t, "steward")
			input["id"] = f.id
			model.ask(t, conversation, tc.name, input)
			plan := stewardReviewPlan(t, model, conversation, tc.name)
			payload, _ := stewardReviewRequest(t, model, plan.Items[0])
			var targets []stewardReviewReleaseTarget
			requireCurationOK(t, json.Unmarshal(payload.Evidence[0].Facts.Targets, &targets))
			if len(targets) != 1 || targets[0].ID != f.id || targets[0].Type != "release" || targets[0].Revision != revision {
				t.Fatalf("送审证据应指向发行 %s 版本 %d，实际 %+v", f.id, revision, targets)
			}
			stewardReviewedOperation(t, model, conversation, plan)
			if tc.clear {
				f.requireShownArtwork(t, nil)
				f.requireNoManualArtwork(t, int64(revision)+1)
			} else {
				f.requireShownArtwork(t, &stored)
			}
		})
	}
}
