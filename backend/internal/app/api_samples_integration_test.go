package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"github.com/qlqq/roomusic/backend/internal/library/upload"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
	"github.com/qlqq/roomusic/backend/internal/steward/token"
)

// API 响应样本：用真实 handler 产生响应，规范化 UUID 与时间后，与提交在 testdata/api-samples 的 JSON 逐字比较。
// 前端 decoder 的契约测试读取同一批样本，所以后端响应一旦漂移，这里先失败。
// 确认是有意的合同变更后，用 ROOMUSIC_UPDATE_API_SAMPLES=1 ./scripts/test-integration.sh 重写样本，并同步前端 decoder。
const (
	apiSamplesDirectory = "testdata/api-samples"
	updateAPISamplesEnv = "ROOMUSIC_UPDATE_API_SAMPLES"
	sampleRequestID     = "sample-request"

	sampleAdminPassword     = "curator-sample-password"
	sampleListenerPassword  = "listener-sample-password"
	sampleArchivistPassword = "archivist-sample-password"
)

const bilingualDescriptionSamples = "bilingual-descriptions"

func TestPostgreSQLBilingualDescriptionAPISamples(t *testing.T) {
	f := newArtistMediaProgram(t, mediaUpstream{})
	app := f.application
	samples := newAPISampleRecorder(t, app)
	samples.scope = bilingualDescriptionSamples
	samples.forbid(f.admin.token)
	samples.forbid(f.ordinary.token)
	const chinese, english = "合成专辑介绍。", "An English album introduction."
	release := "/api/v1/releases/" + f.a
	artist := "/api/v1/artists/" + f.artist
	rev := readReleaseDescription(t, f.curationFixture).Revision
	requireDescriptionEdit(t, putDescription(t, app, &f.admin, f.a, uuid.New(), rev, chinese), f.a, "manual", rev+1)
	const bio = "合成艺人简介。"
	rev = f.media(t).Revision
	r := artistMediaCommand(t, app, &f.admin, http.MethodPut, f.artist, "/bio", uuid.New(),
		map[string]any{"expected_revision": rev, "text": bio, "lang": "zh"})
	requireArtistMediaEdit(t, r, f.artist, "", rev+1)

	get := func(path string, user *integrationTestUser, lang string) *httptest.ResponseRecorder {
		t.Helper()
		return app.request(t, http.MethodGet, path, nil, user, map[string]string{"X-Request-ID": sampleRequestID, "X-ROOMusic-Locale": lang})
	}
	for _, tc := range []struct{ base, missing, field, text string }{
		{release + "/description", "/api/v1/releases/" + uuid.New() + "/description", "description", chinese},
		{artist + "/bio", "/api/v1/artists/" + uuid.New() + "/bio", "bio", bio},
	} {
		t.Run(tc.field, func(t *testing.T) {
			for _, suffix := range []string{"", "?lang=fr"} {
				requireAPIError(t, get(tc.base+suffix, &f.admin, "en"), 400, "invalid_input")
			}
			requireAPIError(t, get(tc.base+"?lang=zh", &f.ordinary, "zh-CN"), 403, "forbidden")
			requireAPIError(t, get(tc.missing+"?lang=zh", &f.admin, "zh-CN"), 404, "not_found")
			present := get(tc.base+"?lang=zh", &f.admin, "en")
			requireStewardAPIStatus(t, present, 200)
			var values map[string]*catalog.ArtistBio
			requireCurationOK(t, json.Unmarshal(present.Body.Bytes(), &values))
			requireMediaText(t, values[tc.field], "zh", "manual", tc.text)
			samples.record(bilingualDescriptionSamples+"/"+tc.field, present, 200)
			missing := get(tc.base+"?lang=en", &f.admin, "zh-CN")
			requireStewardAPIStatus(t, missing, 200)
			value, ok := decodeJSONMap(t, missing)[tc.field]
			if !ok || value != nil {
				t.Fatalf("精确读取缺少语言时应返回 null：%s", missing.Body)
			}
			samples.record(bilingualDescriptionSamples+"/"+tc.field+"-null", missing, 200)
		})
	}
	if t.Failed() {
		return
	}
	rev = readReleaseDescription(t, f.curationFixture).Revision
	requireDescriptionEdit(t, putDescriptionInLanguage(t, app, &f.admin, f.a, uuid.New(), rev, english, "en"), f.a, "manual", rev+1)
	r = get(release, &f.ordinary, "en")
	requireStewardAPIStatus(t, r, 200)
	var detail catalog.ReleaseDetail
	requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &detail))
	requireMediaText(t, detail.Description, "en", "manual", english)
	requireMediaText(t, readReleaseDescription(t, f.curationFixture).Description, "zh", "manual", chinese)
	samples.record(bilingualDescriptionSamples+"/release-detail", r, 200)
	samples.finish()
}

func TestPostgreSQLAdminMusicUploadAPISamples(t *testing.T) {
	f := newUploadIntegration(t)
	samples := newAPISampleRecorder(t, f.app)
	samples.scope = "library-uploads"
	samples.forbid(f.admin.token)
	record := func(name string, response *httptest.ResponseRecorder, status int) {
		t.Helper()
		samples.record("library-uploads/"+name, response, status)
	}
	recordError := func(code string, response *httptest.ResponseRecorder, status int) {
		t.Helper()
		requireAPIError(t, response, status, code)
		record("errors/"+code, response, status)
	}
	record("targets-empty", f.call("GET", uploadAPI+"/targets", nil), http.StatusOK)
	record("recent-empty", f.call("GET", uploadAPI+"?page=1", nil), http.StatusOK)
	base, root := f.addRoot("music-library")
	readOnly, readOnlyID := f.addRoot("readonly-library")
	makeUploadRootReadOnly(t, readOnly)
	targets := f.call("GET", uploadAPI+"/targets", nil)
	items := requireUploadJSON[uploadTargets](t, targets, http.StatusOK).Items
	if len(items) != 2 || items[0].RootID != root || !items[0].Writable || items[0].Path != base ||
		items[1].RootID != readOnlyID || items[1].Writable || items[1].Path != readOnly {
		t.Fatalf("上传目标样本不符：%+v", items)
	}
	record("targets", targets, http.StatusOK)
	recordError("upload_unwritable", f.call("POST", uploadAPI, uploadManifest(readOnlyID, "", "single.flac", 4)), http.StatusServiceUnavailable)
	recordError("insufficient_space", f.call("POST", uploadAPI, uploadManifest(root, "", "huge.flac", math.MaxInt64)), http.StatusInsufficientStorage)
	disabled := createAndDisableRoot(t, f.app, f.admin, createLibraryDirectory(t, f.app, "disabled-library"), "upload-sample-disabled")
	recordError("root_disabled", f.call("POST", uploadAPI, uploadManifest(disabled, "", "single.flac", 4)), http.StatusConflict)

	audio := uploadTestAudio(t, 70, "Upload Sample")
	input := uploadManifest(root, "Album", "Album/01.flac", len(audio))
	input.Folders[0].Files = append(input.Folders[0].Files, upload.FileInput{RelativePath: "Album/notes.log", Size: 4})
	input.Folders = append(input.Folders, upload.FolderInput{Files: []upload.FileInput{{RelativePath: "single.flac", Size: 4}}})
	writeUploadTestFile(t, filepath.Join(base, "Album/notes.log"), []byte("keep"))
	writeUploadTestFile(t, filepath.Join(base, "single.flac"), []byte("keep"))
	response := f.call("POST", uploadAPI, input)
	batch := requireUploadJSON[upload.Batch](t, response, http.StatusCreated)
	requireUploadTokenName(t, batch.BatchInfo, "")
	file := batch.Folders[0].Files[0]
	record("chunk-pending", f.put(batch.ID, file, 0, audio[:10], "pending"), http.StatusOK)
	recordError("offset_conflict", f.chunk(batch.ID, file.ID, 0, audio[10:]), http.StatusConflict)
	f.put(batch.ID, file, 10, audio[10:], "staged")
	record("chunk-skipped", f.put(batch.ID, batch.Folders[0].Files[1], 0, []byte("skip"), "skipped"), http.StatusOK)
	// 暂时阻止扫描写入曲目，确保录到仍在运行的真实扫描。
	release := lockUploadScanWrites(t, f.app)
	f.put(batch.ID, batch.Folders[1].Files[0], 0, []byte("keep"), "same")
	batchURL := uploadAPI + "/" + batch.ID
	response = f.call("GET", batchURL, nil)
	scanning := requireUploadJSON[upload.Batch](t, response, http.StatusOK)
	if scanning.Status != "finished" || scanning.ScanID == nil || scanning.ScanStatus == nil || *scanning.ScanStatus != "running" {
		t.Fatalf("未取得扫描中的批次：%+v", scanning.BatchInfo)
	}
	record("batch-scanning", response, http.StatusOK)
	response = f.call("GET", uploadAPI, nil)
	active := requireUploadJSON[upload.RecentPage](t, response, http.StatusOK)
	if len(active.Items) != 1 || active.Items[0].ID != batch.ID || active.Items[0].TrackCount != 1 {
		t.Fatalf("正在扫描的上传批次应只计入已发布的音频：%+v", active.Items)
	}
	record("recent-scanning", response, http.StatusOK)
	release()
	f.finishedScan(batch.ID)
	record("batch-skipped", f.call("GET", batchURL, nil), http.StatusOK)
	requireUploadBytes(t, filepath.Join(base, "Album/notes.log"), []byte("keep"))

	same := f.create(uploadManifest(root, "Album", "Album/01.flac", len(audio)))
	record("chunk-same", f.put(same.ID, same.Folders[0].Files[0], 0, audio, "same"), http.StatusOK)
	if got := f.get(same.ID); got.Status != "finished" || got.ScanID != nil || got.ScanStatus != nil {
		t.Fatalf("只有相同内容的批次不应触发扫描：%+v", got.BatchInfo)
	}
	recordUploadInterruptionSamples(t, f, base, root, record)

	removedPath, removedID := f.addRoot("removed-library")
	removed := f.create(uploadManifest(removedID, "", "orphan.flac", 4))
	f.put(removed.ID, removed.Folders[0].Files[0], 0, []byte("ab"), "pending")
	mustExec(t, f.app, `DELETE FROM library_roots WHERE id=$1`, removedID)
	response = f.call("DELETE", uploadAPI+"/"+removed.ID, nil)
	cancelled := requireUploadJSON[upload.Batch](t, response, http.StatusOK)
	if cancelled.Status != "cancelled" || cancelled.RootID != nil || cancelled.RootName != nil || cancelled.Folders[0].Files[0].State != "cancelled" {
		t.Fatalf("整批取消或已移除目录的字段异常：%+v", cancelled)
	}
	requireUploadAbsent(t, filepath.Join(removedPath, ".roomusic-staging"))
	record("cancel-batch", response, http.StatusOK)

	const tokenName = "合成下载器"
	_, plain := issueUploadTestToken(t, f.app, f.admin, token.ScopeUpload, tokenName)
	samples.forbid(plain)
	headers := map[string]string{"Authorization": "Bearer " + plain}
	tokenAudio := uploadTestAudio(t, 72, "Token Upload Sample")
	response = uploadRequestWithHeaders(t, f.app, http.MethodPost, uploadAPI,
		uploadManifest(root, "Token Album", "Token Album/01.flac", len(tokenAudio)), headers)
	tokenBatch := requireUploadJSON[upload.Batch](t, response, http.StatusCreated)
	requireUploadTokenName(t, tokenBatch.BatchInfo, tokenName)
	record("create", response, http.StatusCreated)
	tokenFile := tokenBatch.Folders[0].Files[0]
	published := uploadRequestWithHeaders(t, f.app, http.MethodPut, uploadFileURL(tokenBatch.ID, tokenFile.ID)+"?offset=0", tokenAudio, headers)
	if file := requireUploadJSON[upload.File](t, published, http.StatusOK); file.State != "published" {
		t.Fatalf("令牌上传样本应发布文件：%+v", file)
	}
	f.finishedScan(tokenBatch.ID)

	response = f.call("GET", uploadAPI, nil)
	page := requireUploadJSON[upload.RecentPage](t, response, http.StatusOK)
	if page.Pagination.Total != 5 || len(page.Items) != 5 || page.Items[0].ID != tokenBatch.ID || page.Items[0].TrackCount != 1 ||
		page.Items[1].ID != removed.ID || page.Items[1].RootID != nil || page.Items[1].RootName != nil ||
		page.Items[1].LooseCount != 1 || page.Items[1].FolderNames == nil || len(page.Items[1].FolderNames) != 0 ||
		page.Items[4].ID != batch.ID || page.Items[4].LooseCount != 1 || page.Items[4].SkippedCount != 1 || page.Items[4].TrackCount != 1 {
		t.Fatalf("最近上传样本的目录字段或文件计数异常：%+v", page)
	}
	requireUploadTokenName(t, page.Items[0].BatchInfo, tokenName)
	for _, item := range page.Items[1:] {
		requireUploadTokenName(t, item.BatchInfo, "")
	}
	for _, item := range page.Items[1:4] {
		if item.TrackCount != 0 {
			t.Fatalf("未发布音频的批次曲目数应为零：%+v", item)
		}
	}
	record("recent", response, http.StatusOK)
	samples.finish()
}

func recordUploadInterruptionSamples(t *testing.T, f uploadIntegration, base, root string, record func(string, *httptest.ResponseRecorder, int)) {
	t.Helper()
	input := uploadManifest(root, "Interrupted", "Interrupted/01.flac", 6)
	input.Folders = append(input.Folders, upload.FolderInput{Files: []upload.FileInput{{RelativePath: "cancel.flac", Size: 4}}})
	batch := f.create(input)
	batchURL := uploadAPI + "/" + batch.ID
	stage := filepath.Join(base, ".roomusic-staging", batch.ID)
	for _, group := range batch.Folders {
		f.put(batch.ID, group.Files[0], 0, []byte("ab"), "pending")
	}
	response := f.call("DELETE", batchURL+"/folders/"+batch.Folders[1].ID, nil)
	got := requireUploadJSON[upload.Batch](t, response, http.StatusOK)
	if got.Status != "uploading" || got.Folders[1].Status != "cancelled" || got.Folders[1].Files[0].State != "cancelled" {
		t.Fatalf("单组取消异常：%+v", got)
	}
	record("cancel-folder", response, http.StatusOK)
	requireUploadAbsent(t, filepath.Join(stage, batch.Folders[1].ID))
	file := batch.Folders[0].Files[0]
	partial := filepath.Join(stage, batch.Folders[0].ID, file.ID)
	requireUploadBytes(t, partial, []byte("ab"))
	if err := os.Remove(partial); err != nil {
		t.Fatal(err)
	}
	requireAPIError(t, f.chunk(batch.ID, file.ID, 2, []byte("cd")), http.StatusServiceUnavailable, "upload_unwritable")
	response = f.call("GET", batchURL, nil)
	failed := requireUploadJSON[upload.Batch](t, response, http.StatusOK)
	failedFile := failed.Folders[0].Files[0]
	if failed.Status != "uploading" || failed.Folders[0].Status != "failed" || failedFile.State != "failed" || failedFile.Received != 2 ||
		failedFile.Error == nil || *failedFile.Error != "upload_unwritable" {
		t.Fatalf("未记录分块失败：%+v", failed)
	}
	record("batch-failed", response, http.StatusOK)
	writeUploadTestFile(t, partial, []byte("ab"))
	f.put(batch.ID, file, 2, []byte("cd"), "pending")
	requireUploadBytes(t, partial, []byte("abcd"))
	service := upload.New(f.app.database, f.app.app.library)
	mustExec(t, f.app, `UPDATE upload_batches SET updated_at=now()-interval '23 hours' WHERE id=$1`, batch.ID)
	if err := service.Cleanup(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.get(batch.ID); got.Status != "uploading" {
		t.Fatalf("23 小时无进展的批次仍应可续传：%+v", got.BatchInfo)
	}
	requireUploadBytes(t, partial, []byte("abcd"))
	mustExec(t, f.app, `UPDATE upload_batches SET updated_at=now()-interval '25 hours' WHERE id=$1`, batch.ID)
	if err := service.Cleanup(t.Context()); err != nil {
		t.Fatal(err)
	}
	response = f.call("GET", batchURL, nil)
	expired := requireUploadJSON[upload.Batch](t, response, http.StatusOK)
	expiredFile := expired.Folders[0].Files[0]
	if expired.Status != "interrupted" || expired.FinishedAt == nil || expired.ScanID != nil || expiredFile.State != "failed" || expiredFile.Received != 4 ||
		expiredFile.Error == nil || *expiredFile.Error != "upload_interrupted" {
		t.Fatalf("批次未按预期过期：%+v", expired)
	}
	record("batch-interrupted", response, http.StatusOK)
	requireUploadAbsent(t, filepath.Join(base, ".roomusic-staging"))
}

// 样本等候实际监听注册，并固定安静窗口时钟，避免录制过程中改动合成文件触发额外扫描。
type sampleDirectoryWatchClock struct{ now time.Time }

func (clock sampleDirectoryWatchClock) Now() time.Time { return clock.now }

func (sampleDirectoryWatchClock) NewTimer(time.Duration) library.ScanSchedulerTimer {
	return &scheduledScanTestTimer{ticks: make(chan time.Time)}
}

func TestPostgreSQLAPIResponseSamples(t *testing.T) {
	application := newIntegrationTestApplication(t, withTestRenderer(t), WithDirectoryWatchClock(sampleDirectoryWatchClock{now: time.Now()}))
	samples := newAPISampleRecorder(t, application)
	call := func(method, path string, body any, user *integrationTestUser, extraHeaders ...map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		headers := map[string]string{"X-Request-ID": sampleRequestID}
		for _, extra := range extraHeaders {
			for name, value := range extra {
				headers[name] = value
			}
		}
		return application.request(t, method, path, body, user, headers)
	}
	idempotency := func(key string) map[string]string { return map[string]string{"Idempotency-Key": key} }
	login := func(response *httptest.ResponseRecorder) *integrationTestUser {
		t.Helper()
		for _, cookie := range response.Result().Cookies() {
			if cookie.Name == identity.SessionCookieName && cookie.Value != "" {
				samples.forbid(cookie.Value)
				return &integrationTestUser{token: cookie.Value}
			}
		}
		t.Fatalf("login response did not set the session cookie: %s", response.Body.String())
		return nil
	}
	credentials := func(username, password string) map[string]string {
		return map[string]string{"username": username, "password": password}
	}

	// 专用的不存在用户名只触发限速样本，不改变其他样本的账号状态。
	for i := 0; i < 5; i++ {
		requireAPIError(t, call(http.MethodPost, "/api/v1/auth/login", credentials("throttle-sample-missing", "wrong-sample-password"), nil), http.StatusUnauthorized, "invalid_credentials")
	}
	samples.record("errors/too-many-attempts", call(http.MethodPost, "/api/v1/auth/login", credentials("throttle-sample-missing", "wrong-sample-password"), nil), http.StatusTooManyRequests)

	// 初始化与登录。
	samples.record("auth/setup-status-required", call(http.MethodGet, "/api/v1/setup/status", nil, nil), http.StatusOK)
	samples.record("errors/invalid-input", call(http.MethodPost, "/api/v1/setup/admin", credentials("curator", "short"), nil), http.StatusBadRequest)
	samples.record("errors/unauthorized", call(http.MethodGet, "/api/v1/users", nil, nil), http.StatusUnauthorized)
	samples.record("auth/setup-admin-created", call(http.MethodPost, "/api/v1/setup/admin", credentials("curator", sampleAdminPassword), nil), http.StatusCreated)
	samples.record("auth/setup-status-completed", call(http.MethodGet, "/api/v1/setup/status", nil, nil), http.StatusOK)
	samples.record("errors/setup-closed", call(http.MethodPost, "/api/v1/setup/admin", credentials("curator", sampleAdminPassword), nil), http.StatusConflict)
	samples.record("errors/invalid-credentials", call(http.MethodPost, "/api/v1/auth/login", credentials("curator", "wrong-sample-password"), nil), http.StatusUnauthorized)
	samples.record("errors/origin-forbidden", call(http.MethodPost, "/api/v1/auth/login", credentials("curator", sampleAdminPassword), nil, map[string]string{"Origin": "http://untrusted.example"}), http.StatusForbidden)
	loginResponse := call(http.MethodPost, "/api/v1/auth/login", credentials("curator", sampleAdminPassword), nil)
	samples.record("auth/login", loginResponse, http.StatusOK)
	admin := login(loginResponse)
	samples.record("auth/me-admin", call(http.MethodGet, "/api/v1/auth/me", nil, admin), http.StatusOK)

	// 空库状态：没有扫描、没有发行组、没有目录。
	samples.record("scan-schedule/get", call(http.MethodGet, "/api/v1/scan-schedule", nil, admin), http.StatusOK)
	samples.record("scans/active-none", call(http.MethodGet, "/api/v1/scans/active", nil, admin), http.StatusOK)
	samples.record("scans/list-empty", call(http.MethodGet, "/api/v1/scans", nil, admin), http.StatusOK)
	samples.record("errors/invalid-pagination", call(http.MethodGet, "/api/v1/scans?page=0", nil, admin), http.StatusBadRequest)
	samples.record("release-groups/list-empty", call(http.MethodGet, "/api/v1/release-groups?page_size=1", nil, admin), http.StatusOK)
	samples.record("library-roots/list-empty", call(http.MethodGet, "/api/v1/library-roots", nil, admin), http.StatusOK)
	samples.record("library-root-operations/list-empty", call(http.MethodGet, "/api/v1/library-root-operations", nil, admin), http.StatusOK)

	// 成员：新建、重名、停用、重新启用、撤销会话、最后一个管理员。
	samples.record("users/create", call(http.MethodPost, "/api/v1/users", credentials("listener", sampleListenerPassword), admin), http.StatusCreated)
	samples.record("errors/username-taken", call(http.MethodPost, "/api/v1/users", credentials("listener", sampleListenerPassword), admin), http.StatusConflict)
	if response := call(http.MethodPost, "/api/v1/users", credentials("archivist", sampleArchivistPassword), admin); response.Code != http.StatusCreated {
		t.Fatalf("create archivist: HTTP %d: %s", response.Code, response.Body.String())
	}
	userIDs := func() map[string]string {
		t.Helper()
		response := call(http.MethodGet, "/api/v1/users", nil, admin)
		var listing struct {
			Items []struct {
				ID       string `json:"id"`
				Username string `json:"username"`
			} `json:"items"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &listing); err != nil {
			t.Fatalf("decode users: %v: %s", err, response.Body.String())
		}
		ids := map[string]string{}
		for _, item := range listing.Items {
			ids[item.Username] = item.ID
		}
		return ids
	}
	ids := userIDs()
	listener := login(call(http.MethodPost, "/api/v1/auth/login", credentials("listener", sampleListenerPassword), nil))
	samples.record("auth/me-user", call(http.MethodGet, "/api/v1/auth/me", nil, listener), http.StatusOK)
	samples.record("errors/forbidden", call(http.MethodGet, "/api/v1/users", nil, listener), http.StatusForbidden)
	requireAPIError(t, call(http.MethodGet, "/api/v1/library-folders", nil, listener), http.StatusForbidden, "forbidden")
	samples.record("errors/last-admin", call(http.MethodPatch, "/api/v1/users/"+ids["curator"], map[string]bool{"disabled": true}, admin), http.StatusConflict)
	samples.record("users/disable", call(http.MethodPatch, "/api/v1/users/"+ids["archivist"], map[string]bool{"disabled": true}, admin), http.StatusOK)
	samples.record("users/list", call(http.MethodGet, "/api/v1/users", nil, admin), http.StatusOK)
	samples.record("users/enable", call(http.MethodPatch, "/api/v1/users/"+ids["archivist"], map[string]bool{"disabled": false}, admin), http.StatusOK)
	samples.record("users/revoke-sessions", call(http.MethodPost, "/api/v1/users/"+ids["listener"]+"/sessions/revoke", map[string]any{}, admin), http.StatusOK)
	// 只改 archivist 的密码，并在录完后恢复；后续 listener 登录与管理员会话保持原样。
	const (
		sampleChangedPassword = "archivist-changed-secret"
		sampleWrongPassword   = "wrong-current-secret"
		sampleInvalidPassword = "bad-5"
	)
	samples.forbid(sampleChangedPassword)
	samples.forbid(sampleWrongPassword)
	samples.forbid(sampleInvalidPassword)
	archivist := login(call(http.MethodPost, "/api/v1/auth/login", credentials("archivist", sampleArchivistPassword), nil))
	samples.record("errors/current-password-incorrect", call(http.MethodPost, "/api/v1/auth/password", ownPasswordBody(sampleWrongPassword, sampleChangedPassword), archivist), http.StatusForbidden)
	samples.record("errors/invalid-input-password", call(http.MethodPost, "/api/v1/auth/password", ownPasswordBody(sampleArchivistPassword, sampleInvalidPassword), archivist), http.StatusBadRequest)
	samples.record("auth/password-changed", call(http.MethodPost, "/api/v1/auth/password", ownPasswordBody(sampleArchivistPassword, sampleChangedPassword), archivist), http.StatusOK)
	samples.record("errors/self-password-reset", call(http.MethodPost, "/api/v1/users/"+ids["curator"]+"/password", map[string]string{"password": sampleChangedPassword}, admin), http.StatusForbidden)
	samples.record("users/password-reset", call(http.MethodPost, "/api/v1/users/"+ids["archivist"]+"/password", map[string]string{"password": sampleArchivistPassword}, admin), http.StatusOK)

	if response := call(http.MethodGet, "/api/v1/auth/me", nil, listener); response.Code != http.StatusUnauthorized {
		t.Fatalf("revoked member session still works: HTTP %d: %s", response.Code, response.Body.String())
	}
	samples.record("errors/invalid-id-user", call(http.MethodPatch, "/api/v1/users/not-a-uuid", map[string]bool{"disabled": true}, admin), http.StatusBadRequest)
	samples.record("errors/not-found-user", call(http.MethodPost, "/api/v1/users/"+uuid.New()+"/sessions/revoke", map[string]any{}, admin), http.StatusNotFound)

	// 目录与扫描的合成素材：一个有效的 FLAC 与一个损坏文件，都在测试专用的临时根目录里。
	libraryA := createLibraryDirectory(t, application, "classical-a")
	libraryB := createLibraryDirectory(t, application, "classical-b")
	albumDirectory := filepath.Join(libraryA, "album")
	if err := os.MkdirAll(albumDirectory, 0o755); err != nil {
		t.Fatalf("create album directory: %v", err)
	}
	validFLAC := parsertest.FLACWithAudio(t, [16]byte{1, 2, 3}, bytes.Repeat([]byte{7}, 64),
		"TITLE=Prelude No. 1", "ARTIST=Sample Pianist", "ALBUM=Sample Preludes", "ALBUMARTIST=Sample Pianist", "DATE=2001", "TRACKNUMBER=1")
	if err := os.WriteFile(filepath.Join(albumDirectory, "01.flac"), validFLAC, 0o644); err != nil {
		t.Fatalf("write valid FLAC fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(libraryB, "broken.flac"), []byte("this is not a FLAC stream"), 0o644); err != nil {
		t.Fatalf("write corrupt FLAC fixture: %v", err)
	}

	// 目录：新增、非法路径、缺少幂等键、幂等键冲突。
	samples.record("errors/invalid-library-path", call(http.MethodPost, "/api/v1/library-roots", map[string]string{"path": "/definitely/outside/the/allowed/roots"}, admin, idempotency("sample-invalid-path")), http.StatusBadRequest)
	samples.record("errors/invalid-input-missing-idempotency-key", call(http.MethodPost, "/api/v1/library-roots", map[string]string{"path": libraryA}, admin), http.StatusBadRequest)
	createdA := call(http.MethodPost, "/api/v1/library-roots", map[string]string{"path": libraryA}, admin, idempotency("sample-create-a"))
	samples.record("library-roots/create", createdA, http.StatusCreated)
	rootA := decodeJSONMap(t, createdA)["id"].(string)
	samples.record("errors/idempotency-conflict", call(http.MethodPost, "/api/v1/library-roots", map[string]string{"path": libraryB}, admin, idempotency("sample-create-a")), http.StatusConflict)
	createdB := call(http.MethodPost, "/api/v1/library-roots", map[string]string{"path": libraryB}, admin, idempotency("sample-create-b"))
	if createdB.Code != http.StatusCreated {
		t.Fatalf("create second root: HTTP %d: %s", createdB.Code, createdB.Body.String())
	}
	rootB := decodeJSONMap(t, createdB)["id"].(string)

	// 浏览只复用已登记目录；仅这两个成功样本把临时允许路径替换成公开的 /music。
	realAllowedRoot, err := filepath.EvalSymlinks(application.allowedRoot)
	if err != nil {
		t.Fatalf("resolve allowed root for folder samples: %v", err)
	}
	folderPaths := strings.NewReplacer(
		realAllowedRoot, "/music",
		application.allowedRoot, "/music",
		`"`+filepath.Dir(realAllowedRoot)+`"`, `"/"`,
	)
	recordFolderSample := func(name, path string) map[string]any {
		t.Helper()
		response := call(http.MethodGet, path, nil, admin)
		body := folderPaths.Replace(response.Body.String())
		response.Body.Reset()
		response.Body.WriteString(body)
		samples.record(name, response, http.StatusOK)
		return decodeJSONMap(t, response)
	}
	rootListing := recordFolderSample("library-folders/root", "/api/v1/library-folders?path="+url.QueryEscape(application.allowedRoot))
	if rootListing["path"] != "/music" || rootListing["parent"] != "/" || rootListing["can_go_up"] != true || rootListing["selectable"] != true {
		t.Fatalf("folder root sample must represent the selectable allowed root: %v", rootListing)
	}
	registeredA := false
	for _, value := range rootListing["items"].([]any) {
		item := value.(map[string]any)
		if item["path"] == "/music/classical-a" && item["registered"] == true && item["selectable"] == true {
			registeredA = true
		}
	}
	if !registeredA {
		t.Fatalf("folder root must include the registered selectable classical-a directory: %v", rootListing)
	}

	startListing := decodeJSONMap(t, call(http.MethodGet, "/api/v1/library-folders", nil, admin))
	if startListing["path"] != "/" || startListing["parent"] != nil || startListing["selectable"] != false {
		t.Fatalf("folder start must be the non-selectable filesystem root: %v", startListing)
	}
	for _, value := range startListing["items"].([]any) {
		item := value.(map[string]any)
		if filepath.Dir(item["path"].(string)) != "/" || item["selectable"] != true {
			t.Fatalf("folder start must list selectable top-level directories: %v", item)
		}
	}
	childListing := recordFolderSample("library-folders/child", "/api/v1/library-folders?path="+url.QueryEscape(libraryA))
	if childListing["path"] != "/music/classical-a" || childListing["parent"] != "/music" || childListing["can_go_up"] != true || childListing["registered"] != true {
		t.Fatalf("folder child must be registered and allow returning to its parent: %v", childListing)
	}
	invalidFolder := call(http.MethodGet, "/api/v1/library-folders?path=/etc", nil, admin)
	requireAPIError(t, invalidFolder, http.StatusBadRequest, "invalid_library_path")
	samples.record("errors/invalid-library-folder", invalidFolder, http.StatusBadRequest)
	deniedFolder := filepath.Join(t.TempDir(), "unreadable")
	if err := os.Mkdir(deniedFolder, 0000); err != nil {
		t.Fatal(err)
	}
	listFile := filepath.Join(t.TempDir(), "browse_roots")
	writeFnosBrowseRoots(t, listFile, deniedFolder)
	t.Setenv("ROOMUSIC_BROWSE_ROOTS_FILE", listFile)
	samples.record("errors/library-folder-permission-denied", call(http.MethodGet, "/api/v1/library-folders?path="+url.QueryEscape(deniedFolder), nil, admin), http.StatusBadRequest)
	t.Setenv("ROOMUSIC_BROWSE_ROOTS_FILE", "")

	// 第一次扫描：暂时移走一个登记根，真实产生 incomplete；单个坏文件只记诊断。
	// 测试事务先独占 library_roots，worker 读不到目录而停在第一步，
	// 因此“新建（202）”“进行中”“已有扫描（200）”的响应都发生在 running 状态，不依赖时序。
	holder, err := application.database.Begin()
	if err != nil {
		t.Fatalf("begin lock holder: %v", err)
	}
	t.Cleanup(func() { _ = holder.Rollback() })
	if _, err := holder.Exec(`LOCK TABLE library_roots IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatalf("lock library_roots: %v", err)
	}
	started := call(http.MethodPost, "/api/v1/scans", nil, admin)
	samples.record("scans/start-created", started, http.StatusAccepted)
	firstScan := decodeJSONMap(t, started)["id"].(string)
	waitForLockWaiters(t, application.database, 1)
	samples.record("scans/active-running", call(http.MethodGet, "/api/v1/scans/active", nil, admin), http.StatusOK)
	samples.record("scans/get-running", call(http.MethodGet, "/api/v1/scans/"+firstScan, nil, admin), http.StatusOK)
	samples.record("scans/start-existing", call(http.MethodPost, "/api/v1/scans", nil, admin), http.StatusOK)
	samples.record("errors/redo-scan-running", call(http.MethodPost, curationBase+"/redo-runs", map[string]string{"mode": "keep_settled"}, admin, idempotencyHeader(uuid.New())), http.StatusConflict)
	unavailableA := libraryA + "-unavailable"
	if err := os.Rename(libraryA, unavailableA); err != nil {
		t.Fatalf("暂时移走登记根：%v", err)
	}
	if err := holder.Rollback(); err != nil {
		t.Fatalf("release lock holder: %v", err)
	}
	if status := waitForScanToFinish(t, application, firstScan); status != "incomplete" {
		t.Fatalf("根目录不可用时应为 incomplete，实际 %s", status)
	}
	if err := os.Rename(unavailableA, libraryA); err != nil {
		t.Fatalf("恢复登记根：%v", err)
	}
	samples.record("scans/get-incomplete", call(http.MethodGet, "/api/v1/scans/"+firstScan, nil, admin), http.StatusOK)
	samples.record("scans/diagnostics", call(http.MethodGet, "/api/v1/scans/"+firstScan+"/diagnostics", nil, admin), http.StatusOK)

	// 目录：停用、版本冲突、重复登记已停用目录。
	samples.record("library-roots/disable", call(http.MethodPatch, "/api/v1/library-roots/"+rootB, map[string]any{"status": "disabled", "expected_revision": 1}, admin, idempotency("sample-disable-b")), http.StatusOK)
	samples.record("errors/revision-conflict", call(http.MethodPatch, "/api/v1/library-roots/"+rootB, map[string]any{"status": "disabled", "expected_revision": 1}, admin, idempotency("sample-disable-stale")), http.StatusConflict)
	samples.record("library-roots/create-existing-disabled", call(http.MethodPost, "/api/v1/library-roots", map[string]string{"path": libraryB}, admin, idempotency("sample-register-disabled")), http.StatusCreated)

	// 第二次扫描只覆盖启用的目录，成功结束；此后才有发行组。
	second := call(http.MethodPost, "/api/v1/scans", nil, admin)
	if second.Code != http.StatusAccepted {
		t.Fatalf("start second scan: HTTP %d: %s", second.Code, second.Body.String())
	}
	secondScan := decodeJSONMap(t, second)["id"].(string)
	if status := waitForScanToFinish(t, application, secondScan); status != "succeeded" {
		t.Fatalf("second scan should succeed, got %s", status)
	}
	recordRootScanIntervalSamples(t, samples, call, admin, rootA)
	samples.record("scans/get-succeeded", call(http.MethodGet, "/api/v1/scans/"+secondScan, nil, admin), http.StatusOK)
	samples.record("scans/diagnostics-empty", call(http.MethodGet, "/api/v1/scans/"+secondScan+"/diagnostics", nil, admin), http.StatusOK)
	samples.record("release-groups/list-one", call(http.MethodGet, "/api/v1/release-groups?page_size=1", nil, admin), http.StatusOK)
	var releaseID string
	if err := application.database.QueryRow(`SELECT id::text FROM releases`).Scan(&releaseID); err != nil {
		t.Fatalf("read scanned release: %v", err)
	}
	if _, err := application.database.Exec(`INSERT INTO release_artworks(release_id,content_hash,mime_type,width,height,storage_key,source_type)
		VALUES($1::uuid,$2,'image/webp',640,480,'sample-cover.webp','embedded')`, releaseID, strings.Repeat("c", 64)); err != nil {
		t.Fatalf("insert artwork fixture: %v", err)
	}
	refreshFixtureLayers(t, application, releaseID)
	samples.record("release-groups/list-one-with-artwork", call(http.MethodGet, "/api/v1/release-groups?page_size=1", nil, admin), http.StatusOK)

	// 目录恢复与操作记录；再补一条失败记录（当前后端不会写入失败操作，但表允许，界面必须能显示）。
	samples.record("library-roots/restore", call(http.MethodPost, "/api/v1/library-roots/"+rootB+"/restore", map[string]int{"expected_revision": 2}, admin, idempotency("sample-restore-b")), http.StatusOK)
	if _, err := application.database.Exec(`INSERT INTO library_root_operations(id,root_id,actor_id,operation_type,status,idempotency_key,fingerprint,error_code,request_id)
		VALUES($1::uuid,$2::uuid,$3::uuid,'disable','failed','sample-failed-operation','sample-fingerprint','operation_failed','sample-request')`, uuid.New(), rootB, ids["curator"]); err != nil {
		t.Fatalf("insert failed operation fixture: %v", err)
	}
	removedPath := createLibraryDirectory(t, application, "removed-library")
	removedRoot := decodeJSONMap(t, call(http.MethodPost, "/api/v1/library-roots", map[string]string{"path": removedPath}, admin, idempotency("sample-create-removed")))["id"].(string)
	removedURL := "/api/v1/library-roots/" + removedRoot
	requireUploadJSON[map[string]any](t, call(http.MethodPatch, removedURL, map[string]any{"status": "disabled", "expected_revision": 1}, admin, idempotency("sample-disable-removed")), http.StatusOK)
	samples.record("library-roots/remove", call(http.MethodDelete, removedURL, map[string]int{"expected_revision": 2}, admin, idempotency("sample-remove")), http.StatusOK)
	samples.record("library-root-operations/list", call(http.MethodGet, "/api/v1/library-root-operations", nil, admin), http.StatusOK)

	// 直接写入的扫描：失败（带多类诊断）、取消请求中、已取消。真实扫描无法按需产生这些终态。
	failedScan := uuid.New()
	if _, err := application.database.Exec(`INSERT INTO scan_runs(id,status,started_at,finished_at,error_message) VALUES($1::uuid,'failed',NOW()-INTERVAL '5 minutes',NOW()-INTERVAL '4 minutes','scan_failed')`, failedScan); err != nil {
		t.Fatalf("insert failed scan fixture: %v", err)
	}
	for _, diagnostic := range []struct {
		id      int
		kind    string
		path    any
		message string
	}{
		{101, "parse_failure", "disc-1/01.flac", "音频文件解析失败"},
		{102, "permission_error", "disc-2", "无法读取文件"},
		{103, "database_error", nil, "扫描数据库操作失败"},
		{104, "unsupported_format", "extras/cover.dsf", "不支持的音频格式"},
	} {
		if _, err := application.database.Exec(`INSERT INTO scan_diagnostics(id,scan_run_id,relative_path,kind,message) VALUES($1,$2::uuid,$3,$4,$5)`, diagnostic.id, failedScan, diagnostic.path, diagnostic.kind, diagnostic.message); err != nil {
			t.Fatalf("insert diagnostic fixture: %v", err)
		}
	}
	samples.record("scans/get-failed", call(http.MethodGet, "/api/v1/scans/"+failedScan, nil, admin), http.StatusOK)
	samples.record("scans/diagnostics-multiple-kinds", call(http.MethodGet, "/api/v1/scans/"+failedScan+"/diagnostics", nil, admin), http.StatusOK)

	cancelScan := uuid.New()
	if _, err := application.database.Exec(`INSERT INTO scan_runs(id,status,started_at) VALUES($1::uuid,'running',NOW())`, cancelScan); err != nil {
		t.Fatalf("insert running scan fixture: %v", err)
	}
	samples.record("scans/cancel-requested", call(http.MethodPost, "/api/v1/scans/"+cancelScan+"/cancel", map[string]any{}, admin), http.StatusAccepted)
	samples.record("scans/get-cancel-requested", call(http.MethodGet, "/api/v1/scans/"+cancelScan, nil, admin), http.StatusOK)
	samples.record("scans/list", call(http.MethodGet, "/api/v1/scans", nil, admin), http.StatusOK)
	if _, err := application.database.Exec(`UPDATE scan_runs SET status='canceled',finished_at=NOW() WHERE id=$1::uuid`, cancelScan); err != nil {
		t.Fatalf("finish canceled scan fixture: %v", err)
	}
	samples.record("scans/get-canceled", call(http.MethodGet, "/api/v1/scans/"+cancelScan, nil, admin), http.StatusOK)
	samples.record("scans/cancel-already-finished", call(http.MethodPost, "/api/v1/scans/"+cancelScan+"/cancel", map[string]any{}, admin), http.StatusOK)

	// 专辑详情（M1b）：用合成 FLAC 扫描出一张双碟专辑，再记录组、发行版本与管理员证据的详情。放在扫描记录样本之后，
	// 这样新增的扫描与专辑不会改变前面已记录的列表样本。
	recordAlbumDetailSamples(t, application, samples, call, admin, libraryA, libraryB)

	// 通用错误：扫描不存在、标识无效、未知接口、方法不符、数据库不可用的降级响应。
	samples.record("errors/not-found-scan", call(http.MethodGet, "/api/v1/scans/"+uuid.New(), nil, admin), http.StatusNotFound)
	samples.record("errors/invalid-id", call(http.MethodGet, "/api/v1/scans/not-a-uuid", nil, admin), http.StatusBadRequest)
	samples.record("errors/not-found-api", call(http.MethodGet, "/api/v1/missing", nil, admin), http.StatusNotFound)
	samples.record("errors/method-not-allowed", call(http.MethodPut, "/api/v1/users", nil, admin), http.StatusMethodNotAllowed)
	degraded := httptest.NewRecorder()
	degradedRequest := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	degradedRequest.Header.Set("X-Request-ID", sampleRequestID)
	Degraded(testFrontend(), slog.New(slog.NewTextHandler(io.Discard, nil))).ServeHTTP(degraded, degradedRequest)
	samples.record("errors/database-unavailable", degraded, http.StatusServiceUnavailable)

	// 退出：用第二个会话，避免影响上面仍在使用的管理员会话。
	secondAdmin := login(call(http.MethodPost, "/api/v1/auth/login", credentials("curator", sampleAdminPassword), nil))
	samples.record("auth/logout", call(http.MethodPost, "/api/v1/auth/logout", map[string]any{}, secondAdmin), http.StatusOK)

	// 播放历史（阶段 P）：放在最后，用管理员自己的历史。
	recordListeningSamples(t, application, samples, call, admin)
	// 字段修正（M3）：修正会改变这张专辑的有效值，所以放在所有其他样本之后。
	recordCorrectionSamples(t, application, samples, call, admin)
	// 人工归组（M3）：移动合成的 CUE 专辑，放在最后。
	recordGroupChangeSamples(t, application, samples, call, admin)
	// 操作记录与撤销（M3）：汇总上面产生的记录，撤销最后一次移出，放在最后。
	recordOperationSamples(t, application, samples, call, admin)
	// 默认版本（M4）：它改变这张专辑的代表版本，并新增专辑目标的记录，所以放在上面的样本之后，已有样本不受影响。
	recordGroupDefaultSamples(t, application, samples, call, admin)
	recordAudioAnalysisSamples(t, application, samples, call, admin)
	// 改路径样本放在最后，不改变之前的目录、操作记录与扫描样本。
	recordRootRelocateSamples(t, application, samples, call, admin, rootB)

	recordDSDFormatSamples(t, application, samples, call, admin)
	recordTrackCorrectionSamples(t, application, samples, call, admin)
	recordReleaseMergeSamples(t, application, samples, call, admin)
	recordLocalGroupingSample(t, application, samples, call, admin)

	// 每组使用自己的夹具。串行子测试在下一组开始前停止后台任务、关闭连接池并删除 schema。
	groups := []struct {
		name   string
		record func(*testing.T, *apiSampleRecorder)
	}{
		{"similar", func(t *testing.T, samples *apiSampleRecorder) {
			response := call("GET", "/api/v1/similar?type=track&id="+uuid.New(), nil, admin)
			requireAPIError(t, response, 503, "sonic_unavailable")
			samples.record("similar/unavailable", response, 503)
			recordSimilarSamples(t, samples)
		}},
		{"history", recordHistorySamples},
		{"search", recordSearchSamples},
		{"provenance", recordProvenanceSamples},
		{"issue-review", recordIssueReviewSamples},
		{"release-artwork", recordReleaseArtworkSamples},
		{"curation", recordCurationSamples},
		{"redo", recordRedoSamples},
		{"external-curation", recordExternalCurationSamples},
		{"curation-c-links", recordCurationCLinkSamples},
		{"release-match-results", recordReleaseMatchResultSamples},
		{"conflict-external-match", recordConflictExternalMatchSamples},
		{"release-group-fallback", recordReleaseGroupFallbackSamples},
		{"manual-artist-web-search", recordManualArtistWebSearchSamples},
		{"program-match", recordProgramMatchSamples},
		{"match-list-coverage", recordMatchListCoverageSamples},
		{"relaxed-match", recordRelaxedMatchSamples},
		{"album-retry-progress", recordAlbumRetryProgressSample},
		{"model-quota-progress", recordModelQuotaProgressSample},
	}
	completed := 0
	for _, group := range groups {
		if !t.Run(group.name, func(t *testing.T) {
			samples.t = t
			group.record(t, samples)
			completed++
		}) {
			return
		}
	}
	if completed != len(groups) {
		t.Skip("完整比对或重写样本需要运行全部样本组")
	}
	samples.t = t
	samples.finish()
}

func recordRedoSamples(t *testing.T, samples *apiSampleRecorder) {
	t.Helper()
	f := newSchedulerFixture(t, WithCurationModel(false, model.Options{Now: newProgramClock().options().Now}),
		freshTestBackup(t, func(context.Context, backup.Command) error { return nil }))
	f.curationFixture.enable(t)
	samples.forbid(f.admin.token)
	request := func(name, method, path string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		response := f.application.request(t, method, curationBase+path, body, &f.admin, map[string]string{"Idempotency-Key": uuid.New(), "X-Request-ID": sampleRequestID})
		samples.record(name, response, status)
		return response
	}
	release, _ := seedCorrectionRelease(t, f.application, f.rootID, "重扫样本", "合成专辑")
	writeSyntheticTrack(t, filepath.Join(f.application.allowedRoot, "重扫样本文件", "01.flac"), 71,
		"ALBUM=重扫样本专辑", "ARTIST=合成艺人", "TITLE=合成曲目", "TRACKNUMBER=1")
	seedFreshNonRevertible(t, f.curationFixture, 1)
	requireStewardAPIStatus(t, freshReleaseEdit(t, f.curationFixture, release, "重扫前的人工标题"), http.StatusOK)
	projectCorrections(t, f.application, release)
	mustExec(t, f.application, `UPDATE curation_correction_scopes SET status='done',finished_at=now() WHERE $1=ANY(release_ids)`, release)
	for i, resolution := range []string{"undetermined", "kept"} {
		item := judgementRedoRow{id: uuid.New(), kind: "verify_name", target: []string{f.a, f.b}[i], status: "resolved", resolution: resolution, ruleVersion: program.StoredRuleVersion}
		item.insert(t, f.curationFixture, time.Now())
	}
	request("curation/redo-preview-unavailable", "GET", "/redo/preview", nil, 200)
	f.configure(t, &f.admin)
	request("curation/redo-preview", "GET", "/redo/preview", nil, 200)
	request("curation/redo-corrections", "POST", "/corrections/redo", nil, 200)
	request("curation/redo-requery", "POST", "/requery", map[string]string{"scope": "all"}, 200)
	for _, mode := range []string{"unsettled", "all"} {
		request("curation/redo-judgements-"+mode, "POST", "/judgements/redo", map[string]string{"mode": mode}, 200)
	}

	// 暂停第一批撤销，录制带剩余量的 reset 状态。
	gate := freshResetGate(t, f.curationFixture)
	start := request("curation/redo-run-start", "POST", "/redo-runs", map[string]string{"mode": "redo_settled"}, 202)
	id := decodeJSONMap(t, start)["run"].(map[string]any)["id"].(string)
	waitRedoProgress(t, f.curationFixture, id, "running", "reset", func(run *apicontract.RedoRun) bool {
		return redoRemaining(run, 2) && run.BackupName != nil
	})
	request("curation/redo-preview-running", "GET", "/redo/preview", nil, 200)
	request("errors/redo-running", "POST", "/redo-runs", map[string]string{"mode": "keep_settled"}, 409)
	request("curation/progress-redo", "GET", "/progress", nil, 200)
	requireCurationOK(t, gate.Rollback())
	after := waitRedoProgress(t, f.curationFixture, id, "running", "scan", redoReason("等待程序整理完成一轮"))
	requireFreshSplitFailures(t, after, 1)
	request("curation/redo-preview-reset-failures", "GET", "/redo/preview", nil, 200)
	request("curation/redo-run-cancel", "POST", "/redo-runs/"+id+"/cancel", nil, 200)
}

func recordManualArtistWebSearchSamples(t *testing.T, samples *apiSampleRecorder) {
	f := newArtistWebSearchFixture(t, "", false, false, nil)
	artist := f.addArtist(t, "联网样本艺人")
	const base = "curation/artist-web-search/"
	const queue = curationBase + "/artist-web-search"
	single := "/api/v1/artists/" + artist + "/web-search"
	record := func(name, method, path string, status int, code string) {
		t.Helper()
		response := f.application.request(t, method, path, nil, &f.admin, map[string]string{"X-Request-ID": sampleRequestID})
		if code != "" {
			requireAPIError(t, response, status, code)
		}
		samples.record(base+name, response, status)
	}
	record("artist-unconfigured", http.MethodGet, single, 200, "")
	record("queue-idle", http.MethodGet, queue, 200, "")
	f.stewardSettings(t, &f.admin, map[string]any{"search_source": "searxng", "searxng_url": f.endpoint + "/searxng"})
	record("error-model-not-configured", http.MethodPost, queue, 409, "model_not_configured")
	f.stewardSettings(t, &f.admin, map[string]any{
		"endpoint": f.endpoint + "/openai/v1", "protocol": "responses", "model": "mock-model", "search_source": "none",
	})
	record("error-search-unconfigured", http.MethodPost, single, 409, "search_unconfigured")
	f.configureMock(t)
	f.update(t, http.MethodPut, curationBase+"/sources/web_search", map[string]bool{"enabled": false})
	record("error-source-disabled", http.MethodPost, queue, 409, "source_disabled")
	f.update(t, http.MethodPut, curationBase+"/sources/web_search", map[string]bool{"enabled": true})
	record("artist-start", http.MethodPost, single, 202, "")
	record("queue-start", http.MethodPost, queue, 202, "")
	record("queue-stop", http.MethodDelete, queue, 200, "")
	mustExec(t, f.application, `UPDATE curation_settings SET model_daily_token_limit=1000`)
	requireCurationOK(t, f.writer.AddModelUsage(t.Context(), f.clock.options().Now(), 900, 100, 0, 0))
	record("queue-daily-limit", http.MethodPost, queue, 202, "")

	g := newArtistWebSearchFixture(t, "candidates", true, true, nil)
	g.configureMock(t)
	artist = g.addArtist(t, webSearchArtistName)
	item := g.startArtist(t, artist)
	schedulerWait(t, "生成两个接口样本候选", func() bool {
		return countRows(t, g.application, `SELECT count(*) FROM curation_model_exceptions WHERE pending_item_id=$1 AND status='open'`, item.ID) == 2
	})
	state := g.status(t, artist, "waiting_human", 2)
	recordCandidate := func(name, method, path string) {
		t.Helper()
		response := g.application.request(t, method, path, nil, &g.admin, map[string]string{"X-Request-ID": sampleRequestID})
		body := bytes.ReplaceAll(response.Body.Bytes(), []byte(g.endpoint), []byte("https://mock.example"))
		response.Body = bytes.NewBuffer(body)
		samples.record(base+name, response, 200)
	}
	recordCandidate("artist-candidates", http.MethodGet, "/api/v1/artists/"+artist+"/web-search")
	byMBID := map[string]string{}
	for _, candidate := range state.Candidates {
		byMBID[candidate.ExternalID] = candidate.ExceptionID
	}
	recordCandidate("candidate-decline", http.MethodPost, curationBase+"/exceptions/"+byMBID[webSearchSoloMBID]+"/decline")
	recordCandidate("candidate-accept", http.MethodPost, curationBase+"/exceptions/"+byMBID[artistMediaMBID]+"/accept")
}

func recordLocalGroupingSample(t *testing.T, app *integrationTestApplication, samples *apiSampleRecorder, call apiSampleCall, admin *integrationTestUser) {
	t.Helper()
	root := uuid.New()
	mustExec(t, app, `INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'active',1)`, root, filepath.Join(app.allowedRoot, "local-grouping"))
	release, _ := insertGroupedRelease(t, app, root, groupedRelease{title: "Sample Two Sides", artist: "Sample Ensemble", tracks: []string{"present", "present"}})
	const kind = "local_model_grouping"
	operation := uuid.New()
	assignments := []map[string]any{
		{"path": "Two Sides/First/01.flac", "file": "Two Sides/First/01.flac", "album": "sample-album", "disc": 1, "track": 1, "size": 256, "modified": int64(1767225600000000), "root_id": root},
		{"path": "Two Sides/Second/01.flac", "file": "Two Sides/Second/01.flac", "album": "sample-album", "disc": 2, "track": 1, "size": 512, "modified": int64(1767225600000000), "root_id": root},
	}
	dirs := []string{"Two Sides/First", "Two Sides/Second"}
	after := map[string]any{"root_id": root, "directory_key": "sample-directory", "source_digest": "sample-sources",
		"operation_id": operation, "directories": dirs, "assignments": assignments, "other_paths": []string{}}
	afterJSON, err := json.Marshal(after)
	requireCurationOK(t, err)
	assignmentsJSON, err := json.Marshal(assignments)
	requireCurationOK(t, err)
	mustExec(t, app, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,origin)
		SELECT $1,id,$2,'release',$3,$4,'sample-plan',1,2,'{}',$5,jsonb_build_object('operation_id',$1::uuid),$6,
		'{"source":"curation","mode":"local_cleanup"}' FROM users WHERE username='curator'`, operation, kind, release, uuid.New(), afterJSON, sampleRequestID)
	mustExec(t, app, `INSERT INTO local_model_groupings(root_id,directory_key,operation_id,source_digest,directories,assignments,other_paths)
		VALUES($1,'sample-directory',$2,'sample-sources',$3,$4,'{}')`, root, operation, dirs, assignmentsJSON)
	response := call(http.MethodGet, "/api/v1/operations?release_id="+release, nil, admin)
	samples.record("operations/local-model-grouping", response, http.StatusOK)
	items := decodeJSONMap(t, response)["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("模型归组操作列表应有一条记录，实际 %s", response.Body)
	}
	item := items[0].(map[string]any)
	if item["id"] != operation || item["type"] != kind || item["revertible"] != true ||
		item["changes"].(map[string]any)["kind"] != kind {
		t.Fatalf("模型归组记录缺少操作详情：%v", item)
	}
}

func recordReleaseMatchResultSamples(t *testing.T, samples *apiSampleRecorder) {
	t.Helper()
	f := newCurationFixture(t)
	samples.forbid(f.admin.token)
	ctx := t.Context()
	checkedAt := time.Date(2026, 1, 5, 8, 30, 0, 0, time.UTC)
	b := curationBase + "/releases/" + f.b
	samples.record("curation/match-results-empty", f.application.request(t, http.MethodGet, b+"/match-results", nil, &f.admin, nil), http.StatusOK)

	due := checkedAt.Add(90 * 24 * time.Hour)
	requireCurationOK(t, curation.SaveWorkState(ctx, f.application.database, curation.WorkState{
		Subject: "release", TargetID: f.b, RuleVersion: program.MatchRuleVersion, InputDigest: "sample",
		Status: "unmatched", NextAttemptAt: &due,
	}))
	requireCurationOK(t, curation.SaveReleaseMatchResult(ctx, f.application.database, f.b, curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "unmatched", CheckedAt: &checkedAt,
	}))
	samples.recordEmpty("curation/match-recheck", f.application.request(t, http.MethodPost, b+"/recheck", nil, &f.admin, nil), http.StatusAccepted)
	mustExec(t, f.application, `UPDATE releases SET catalog_number='SYN-SHELVED' WHERE id=$1`, f.b)
	refreshFixtureLayers(t, f.application, f.b)
	mustExec(t, f.application, `INSERT INTO curation_pending_items(id,target_type,target_id,kind,status,rule_version,input_digest,evidence,
		model_stop_code,shelved_reason,updated_at) VALUES($1,'release',$2,'release_match','shelved',$3,'sample','{}','no_result','模型没给出结果',$4)`,
		uuid.New(), f.b, program.MatchRuleVersion, checkedAt)
	samples.record("curation/shelved", f.application.request(t, http.MethodGet, curationBase+"/shelved", nil, &f.admin, nil), http.StatusOK)
	keyForRecheck := uuid.New()
	samples.record("curation/recheck", f.application.request(t, http.MethodPost, curationBase+"/recheck", nil, &f.admin, idempotencyHeader(keyForRecheck)), http.StatusOK)
	samples.record("errors/curation-recheck-key-conflict", f.application.request(t, http.MethodPost, curationBase+"/shelved/retry", nil, &f.admin,
		map[string]string{"Idempotency-Key": keyForRecheck, "X-Request-ID": sampleRequestID}), http.StatusConflict)
	samples.record("curation/shelved-retry", f.application.request(t, http.MethodPost, curationBase+"/shelved/retry", nil, &f.admin, idempotencyHeader(uuid.New())), http.StatusOK)

	choiceFixture, matcher, choice, checked := selectionFixture(t)
	app := choiceFixture.application
	admin := &choiceFixture.admin
	path := curationBase + "/releases/" + choiceFixture.a
	samples.forbid(admin.token)
	otherRelease, _ := insertGroupedRelease(t, app, choiceFixture.rootID, groupedRelease{
		title: "合成跨类别冲突发行", artist: "合成艺人", tracks: []string{"present"},
	})
	earlier := checked.Add(-time.Hour)
	requireCurationOK(t, curation.SaveReleaseMatchResult(ctx, app.database, otherRelease, curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "conflict", CheckedAt: &earlier, Reason: "track_count",
		Conflicts: []string{"track_count", "duration_mismatch", "artist_mismatch", "barcode_mismatch", "ambiguous_editions", "insufficient_evidence"},
	}))
	mustExec(t, app, `UPDATE releases SET catalog_number='SYN-CONFLICT' WHERE id=$1`, otherRelease)
	seedCurationListArtwork(t, app, otherRelease)
	conflicts := app.request(t, http.MethodGet, curationBase+"/conflicts", nil, admin, nil)
	results := app.request(t, http.MethodGet, path+"/match-results", nil, admin, nil)
	samples.record("curation/conflicts", conflicts, http.StatusOK)
	samples.record("curation/match-results", results, http.StatusOK)
	assertMatchCandidateProjection(t, app, otherRelease, "items", conflicts, 0)
	assertMatchCandidateProjection(t, app, choiceFixture.a, "items", conflicts, 1)
	assertMatchCandidateProjection(t, app, choiceFixture.a, "results", results, 1)
	recordMatchDismissalSamples(t, samples, choiceFixture, choice)
	key := uuid.New()
	_, err := matcher.SelectMatch(ctx, choiceFixture.a, admin.id, key, choice)
	requireCurationOK(t, err)
	// 用同键重放已由合成上游核实的选择，HTTP 返回真实治理结果。
	samples.record("curation/match-selection", app.request(t, http.MethodPost, path+"/match-selection", choice, admin, idempotencyHeader(key)), http.StatusOK)
	names, err := catalog.NewStore(app.database).MatchNames(ctx, choiceFixture.a)
	requireCurationOK(t, err)
	if len(names) == 0 {
		t.Fatal("挑选样本应包含有效 MusicBrainz 写法")
	}
	samples.record("releases/match-names", app.request(t, http.MethodGet, "/api/v1/releases/"+choiceFixture.a, nil, admin, nil), http.StatusOK)

	const groups = "/api/v1/operations/groups"
	mustExec(t, app, `UPDATE users SET username='合成管理员' WHERE id=$1`, admin.id)
	write := func(in []curation.AdoptName) *httptest.ResponseRecorder {
		return app.request(t, http.MethodPost, path+"/adopt-names", map[string]any{"items": in}, admin,
			map[string]string{"Idempotency-Key": uuid.New(), "X-Request-ID": sampleRequestID})
	}
	item := curation.AdoptName{TargetID: names[0].TargetID, Field: names[0].Field, Basis: names[0].BasisOperationID, Revision: names[0].Revision}
	stale, changed := item, item
	stale.Basis = uuid.New()
	changed.Revision++
	samples.record("errors/adopt-names-stale", write([]curation.AdoptName{stale}), http.StatusConflict)
	samples.record("errors/adopt-names-revision-conflict", write([]curation.AdoptName{changed}), http.StatusConflict)
	samples.record("errors/adopt-names-empty", write([]curation.AdoptName{}), http.StatusBadRequest)
	samples.record("errors/adopt-names-limit", write(make([]curation.AdoptName, 501)), http.StatusBadRequest)
	samples.record("operations/groups-empty", app.request(t, http.MethodGet, groups+"?release_id="+uuid.New(), nil, admin, nil), http.StatusOK)
	samples.record("errors/operation-groups-limit", app.request(t, http.MethodGet, groups+"?limit=51", nil, admin,
		map[string]string{"X-Request-ID": sampleRequestID}), http.StatusBadRequest)
	adopted := write([]curation.AdoptName{item})
	samples.record("curation/adopt-names", adopted, http.StatusOK)
	samples.record("operations/groups-by-release", app.request(t, http.MethodGet, groups+"?release_id="+choiceFixture.a+"&limit=1", nil, admin, nil), http.StatusOK)
	scope := curation.Scope{Kind: "batch", ID: decodeJSONMap(t, adopted)["batch_id"].(string), ReleaseID: choiceFixture.a}
	samples.record("curation/scope-release-reverted", app.request(t, http.MethodPost, curationBase+"/reverts",
		map[string]any{"scope": scope}, admin, idempotencyHeader(uuid.New())), http.StatusOK)
}

func recordRootScanIntervalSamples(t *testing.T, samples *apiSampleRecorder, call apiSampleCall, admin *integrationTestUser, rootID string) {
	t.Helper()
	const base = "/api/v1/library-roots"
	path := base + "/" + rootID + "/scan-interval"
	samples.record("library-roots/scan-interval-put", call(http.MethodPut, path, map[string]int{"poll_interval_minutes": 240}, admin), http.StatusOK)
	invalid := call(http.MethodPut, path, map[string]int{"poll_interval_minutes": 30}, admin)
	requireAPIError(t, invalid, http.StatusBadRequest, "invalid_input")
	samples.record("errors/root-scan-interval-invalid-input", invalid, http.StatusBadRequest)

	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	for {
		response := call(http.MethodGet, base, nil, admin)
		if response.Code != http.StatusOK {
			t.Fatalf("读取目录样本：HTTP %d %s", response.Code, response.Body)
		}
		var listing struct{ Items []library.RootInfo }
		if err := json.Unmarshal(response.Body.Bytes(), &listing); err != nil {
			t.Fatal(err)
		}
		for _, root := range listing.Items {
			if root.ID == rootID && root.RootMonitoring != nil && root.ScanWatchMode != nil {
				samples.record("library-roots/list", response, http.StatusOK)
				return
			}
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatal("扫描完成后仍无目录监听模式")
		}
	}
}

func TestPostgreSQLDiagnosticsAPISamples(t *testing.T) {
	app := newIntegrationTestApplication(t, withPausedScanTimers)
	admin := app.createUser(t, "admin")
	samples := newAPISampleRecorder(t, app)
	samples.scope = "diagnostics"
	samples.forbid(admin.token)
	samples.forbid(diagnosticsCommentURL)
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		return app.request(t, method, path, body, &admin, map[string]string{"X-Request-ID": sampleRequestID})
	}
	now := time.Now().UTC()
	batch := map[string]any{
		"page": map[string]any{
			"page_id": "page-0123456789abcdef", "started_at": now,
			"frontend_build": "index-sample.js", "user_agent": "roomusic-test", "origin": app.origin,
			"environment": map[string]any{},
		},
		"events": []map[string]any{{
			"occurred_at": now, "kind": "error", "route": "/albums",
			"request_id": nil, "status": nil, "data": map[string]string{"name": "TypeError"},
		}},
	}
	if r := call(http.MethodPost, "/api/v1/diagnostics/client-events", batch); r.Code != http.StatusNoContent {
		t.Fatalf("上报诊断事件：HTTP %d %s", r.Code, r.Body)
	}
	r := call("GET", "/api/v1/admin/diagnostics", nil)
	var body map[string]any
	if err := json.Unmarshal(r.Body.Bytes(), &body); err != nil || r.Code != 200 {
		t.Fatalf("读取诊断样本：HTTP %d %s", r.Code, r.Body)
	}
	// 固定易变的宿主机容量、连接池计数与运行时长，保留实际响应的字段。
	status := body["status"].(map[string]any)
	status["uptime_seconds"] = 2
	pool := status["database_pool"].(map[string]any)
	for key := range pool {
		pool[key] = 0
	}
	for _, entry := range body["disks"].([]any) {
		disk := entry.(map[string]any)
		if disk["kind"] == "data" && disk["total_bytes"] != nil && disk["available_bytes"] != nil {
			disk["name"], disk["total_bytes"], disk["available_bytes"] = "data", 1073741824, 536870912
		}
	}
	// 启动和鉴权日志因运行环境而异，样本只选取本次请求实际产生的报错事件。
	for _, field := range []string{"logs", "problem_logs"} {
		var reports []any
		for _, entry := range body[field].([]any) {
			fields := entry.(map[string]any)["fields"].(map[string]any)
			if fields["event"] == "client.event.reported" {
				reports = append(reports, entry)
			}
		}
		body[field] = reports
	}
	// 固定受架构、Go 工具链和部署环境影响的值。
	env := body["features"].(map[string]any)["runtime"].(map[string]any)
	env["os"], env["arch"], env["go_version"] = "linux", "amd64", "go1.25.10"
	env["install"], env["database"] = "container", "external"
	r.Body.Reset()
	if err := json.NewEncoder(r.Body).Encode(body); err != nil {
		t.Fatal(err)
	}
	samples.record("diagnostics/admin", r, 200)
	_, groupID, _ := prepareDiagnosticsRelease(t, app, &admin)
	samples.record("diagnostics/release-group-report", call(http.MethodGet, diagnosticsReleasePath+groupID, nil), http.StatusOK)
	samples.finish()
}

// recordRootRelocateSamples 用独立连接持有扫描锁产生冲突，再释放锁录制成功响应。
func recordRootRelocateSamples(t *testing.T, application *integrationTestApplication, samples *apiSampleRecorder, call apiSampleCall, admin *integrationTestUser, rootID string) {
	t.Helper()
	newPath := createLibraryDirectory(t, application, "classical-relocated")
	var revision int64
	if err := application.database.QueryRow(`SELECT revision FROM library_roots WHERE id=$1::uuid`, rootID).Scan(&revision); err != nil {
		t.Fatalf("读取改路径样本的目录版本：%v", err)
	}
	body := map[string]any{"path": newPath, "expected_revision": revision}
	holder, err := application.database.Conn(context.Background())
	if err != nil {
		t.Fatalf("取得扫描锁独立连接：%v", err)
	}
	defer holder.Close()
	var locked bool
	if err := holder.QueryRowContext(context.Background(), `SELECT pg_try_advisory_lock(1396916558, hashtext(current_schema()))`).Scan(&locked); err != nil || !locked {
		t.Fatalf("持有样本扫描锁：locked=%v，error=%v", locked, err)
	}
	defer func() {
		if locked {
			if _, err := holder.ExecContext(context.Background(), `SELECT pg_advisory_unlock(1396916558, hashtext(current_schema()))`); err != nil {
				t.Errorf("清理样本扫描锁：%v", err)
			}
		}
	}()
	response := call(http.MethodPost, "/api/v1/library-roots/"+rootID+"/relocate", body, admin, map[string]string{"Idempotency-Key": "sample-relocate-root"})
	requireAPIError(t, response, http.StatusConflict, "scan_running")
	samples.record("errors/scan-running", response, http.StatusConflict)
	var unlocked bool
	if err := holder.QueryRowContext(context.Background(), `SELECT pg_advisory_unlock(1396916558, hashtext(current_schema()))`).Scan(&unlocked); err != nil || !unlocked {
		t.Fatalf("释放样本扫描锁：unlocked=%v，error=%v", unlocked, err)
	}
	locked = false
	samples.record("library-roots/relocate", call(http.MethodPost, "/api/v1/library-roots/"+rootID+"/relocate", body, admin, map[string]string{"Idempotency-Key": "sample-relocate-root"}), http.StatusOK)
}

// recordAudioAnalysisSamples 通过固定 ffmpeg 与合成曲目生成真实 done 样本；pending/failed 来自同一张表的实际读取判定。
func recordAudioAnalysisSamples(t *testing.T, application *integrationTestApplication, samples *apiSampleRecorder, call apiSampleCall, admin *integrationTestUser) {
	t.Helper()
	idempotency := func(key string) map[string]string { return map[string]string{"Idempotency-Key": key} }
	store := catalog.NewStore(application.database)
	var activeRoots []struct {
		ID       string
		Revision int64
	}
	rows, err := application.database.Query(`SELECT id::text,revision FROM library_roots WHERE status='active' ORDER BY id`)
	if err != nil {
		t.Fatalf("list active roots for isolated analysis sample: %v", err)
	}
	for rows.Next() {
		var root struct {
			ID       string
			Revision int64
		}
		if err := rows.Scan(&root.ID, &root.Revision); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		activeRoots = append(activeRoots, root)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	for index, root := range activeRoots {
		response := call(http.MethodPatch, "/api/v1/library-roots/"+root.ID, map[string]any{"status": "disabled", "expected_revision": root.Revision}, admin, idempotency(fmt.Sprintf("analysis-disable-%04d", index)))
		if response.Code != http.StatusOK {
			t.Fatalf("disable root for isolated analysis sample: HTTP %d: %s", response.Code, response.Body.String())
		}
	}
	analysisRoot := createLibraryDirectory(t, application, "analysis-samples")
	created := call(http.MethodPost, "/api/v1/library-roots", map[string]string{"path": analysisRoot}, admin, idempotency("analysis-create-root"))
	if created.Code != http.StatusCreated {
		t.Fatalf("register analysis sample root: HTTP %d: %s", created.Code, created.Body.String())
	}
	rootID := decodeJSONMap(t, created)["id"].(string)
	playableFixture, err := os.ReadFile("../../testdata/playback/flac-16-44100.flac")
	if err != nil {
		t.Fatalf("read playable analysis fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(analysisRoot, "01.flac"), playableFixture, 0o644); err != nil {
		t.Fatalf("write playable analysis fixture: %v", err)
	}
	started := call(http.MethodPost, "/api/v1/scans", nil, admin)
	if started.Code != http.StatusAccepted {
		t.Fatalf("start analysis fixture scan: HTTP %d: %s", started.Code, started.Body.String())
	}
	if status := waitForScanToFinish(t, application, decodeJSONMap(t, started)["id"].(string)); status != "succeeded" {
		t.Fatalf("analysis fixture scan should succeed, got %s", status)
	}
	for index, root := range activeRoots {
		response := call(http.MethodPost, "/api/v1/library-roots/"+root.ID+"/restore", map[string]any{"expected_revision": root.Revision + 1}, admin, idempotency(fmt.Sprintf("analysis-restore-%04d", index)))
		if response.Code != http.StatusOK {
			t.Fatalf("restore root after isolated analysis scan: HTTP %d: %s", response.Code, response.Body.String())
		}
	}
	candidates, err := store.ListAnalysisCandidates(context.Background(), analysis.Version, 1000, catalog.AnalysisCandidateFilter{Loudness: true})
	if err != nil {
		t.Fatalf("list audio-analysis sample candidates: %v", err)
	}
	byRelease := make(map[string][]catalog.TrackAnalysisCandidate)
	for _, candidate := range candidates {
		byRelease[candidate.ReleaseID] = append(byRelease[candidate.ReleaseID], candidate)
	}
	releaseIDs := sortedKeys(byRelease)
	var doneCandidate *catalog.TrackAnalysisCandidate
	for _, candidate := range candidates {
		if candidate.RootID == rootID && candidate.RelativePath == "01.flac" && candidate.SourceKind != "cue_virtual" {
			if _, err := os.Stat(filepath.Join(candidate.RootPath, candidate.RelativePath)); err == nil {
				copy := candidate
				doneCandidate = &copy
				break
			}
		}
	}
	if doneCandidate == nil {
		t.Fatal("audio-analysis samples have no readable analysis fixture")
	}
	doneRelease := doneCandidate.ReleaseID
	var failedCandidate, pendingCandidate *catalog.TrackAnalysisCandidate
	for _, releaseID := range releaseIDs {
		items := byRelease[releaseID]
		if releaseID == doneRelease {
			continue
		}
		for i := range items {
			candidate := items[i]
			if failedCandidate == nil {
				failedCandidate = &candidate
			} else if pendingCandidate == nil {
				pendingCandidate = &candidate
				break
			}
		}
		if pendingCandidate != nil {
			break
		}
	}
	if failedCandidate == nil || pendingCandidate == nil {
		t.Fatal("audio-analysis sample fixtures need three release candidates")
	}
	ffmpegPath := os.Getenv("ROOMUSIC_TEST_FFMPEG")
	analyzer, err := analysis.Open(context.Background(), ffmpegPath)
	if err != nil {
		t.Fatalf("open fixed ffmpeg for analysis samples: %v", err)
	}
	var doneID string
	for _, candidate := range byRelease[doneRelease] {
		if candidate.TrackID != doneCandidate.TrackID {
			continue
		}
		file, err := os.Open(filepath.Join(candidate.RootPath, candidate.RelativePath))
		if err != nil {
			continue
		}
		result, analyzeErr := analyzer.Analyze(context.Background(), file, nil, nil)
		_ = file.Close()
		if analyzeErr != nil {
			t.Fatalf("analyze sample track: %v", analyzeErr)
		}
		saved := catalog.TrackAnalysisResult{Status: "done", IntegratedLUFS: result.IntegratedLUFS, TruePeakDBTP: result.TruePeakDBTP,
			LoudnessRangeLU: result.LoudnessRangeLU, SamplePeakDBFS: result.SamplePeakDBFS,
			DurationMS: result.DurationMS, LeadingSilenceMS: result.LeadingSilenceMS, TrailingSilenceMS: result.TrailingSilenceMS, Waveform: result.Waveform}
		if err := store.SaveTrackAnalysis(context.Background(), candidate, analysis.Version, saved); err != nil {
			t.Fatalf("save done analysis sample: %v", err)
		}
		if doneID == "" {
			doneID = candidate.TrackID
		}
	}
	if doneID == "" {
		t.Fatal("could not analyze any sample track")
	}
	invalid, err := os.CreateTemp(t.TempDir(), "invalid-audio-*.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := invalid.Write([]byte("not an audio stream")); err != nil {
		t.Fatal(err)
	}
	if _, err := invalid.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	_, analyzeErr := analyzer.Analyze(context.Background(), invalid, nil, nil)
	_ = invalid.Close()
	var failure *analysis.Failure
	if !errors.As(analyzeErr, &failure) {
		t.Fatalf("invalid fixture analysis error = %v, want ffmpeg failure", analyzeErr)
	}
	failed := catalog.TrackAnalysisResult{Status: "failed", FailureCategory: failure.Category}
	if err := store.SaveTrackAnalysis(context.Background(), *failedCandidate, analysis.Version, failed); err != nil {
		t.Fatalf("save failed analysis sample: %v", err)
	}
	samples.record("tracks/analysis-done", call(http.MethodGet, "/api/v1/tracks/"+doneID+"/analysis", nil, admin), http.StatusOK)
	samples.record("tracks/analysis-pending", call(http.MethodGet, "/api/v1/tracks/"+pendingCandidate.TrackID+"/analysis", nil, admin), http.StatusOK)
	samples.record("tracks/analysis-failed", call(http.MethodGet, "/api/v1/tracks/"+failedCandidate.TrackID+"/analysis", nil, admin), http.StatusOK)
}

// apiSampleCall 是样本测试里发请求的闭包：带固定的请求 ID，把响应交给记录器。
type apiSampleCall func(method, path string, body any, user *integrationTestUser, extraHeaders ...map[string]string) *httptest.ResponseRecorder

// recordAlbumDetailSamples 记录专辑浏览用到的详情接口：一张合成的双碟专辑（厂牌、编号、条码、作词/作曲/编曲/指挥/小提琴署名），
// 既有的单曲专辑，一张 CUE 专辑，管理员的完整证据，把两个版本放进同一个组后的多版本组详情，以及两个 404。
// 素材全部是临时目录里的合成 FLAC，不读取真实音乐。
func recordAlbumDetailSamples(t *testing.T, application *integrationTestApplication, samples *apiSampleRecorder, call apiSampleCall, admin *integrationTestUser, libraryA, libraryB string) {
	t.Helper()
	releaseIDByTitle := func(title string) (releaseID, groupID string) {
		t.Helper()
		if err := application.database.QueryRow(`SELECT id::text,group_id::text FROM releases WHERE title=$1`, title).Scan(&releaseID, &groupID); err != nil {
			t.Fatalf("read release %q: %v", title, err)
		}
		return releaseID, groupID
	}
	// 既有的单曲专辑：大多数字段为空，封面由夹具直接写库绑定；专辑没变时，增量重扫不会改动这张封面。
	singleID, singleGroup := releaseIDByTitle("Sample Preludes")
	samples.record("releases/get-single", call(http.MethodGet, "/api/v1/releases/"+singleID, nil, admin), http.StatusOK)

	// 去掉第一次扫描中跳过的损坏文件，避免这次扫描产生与专辑无关的诊断。
	if err := os.Remove(filepath.Join(libraryB, "broken.flac")); err != nil {
		t.Fatalf("remove corrupt FLAC fixture: %v", err)
	}
	albumDirectory := filepath.Join(libraryA, "double-album")
	if err := os.MkdirAll(albumDirectory, 0o755); err != nil {
		t.Fatalf("create double album directory: %v", err)
	}
	// 每个文件的音频 MD5 不同，内容指纹互不相同。
	shared := []string{
		"ALBUM=Sample Symphonies", "ALBUMARTIST=Sample Orchestra", "DATE=1998",
		"LABEL=Sample Label", "CATALOGNUMBER=SL-0001", "BARCODE=0123456789012", "EDITION=Remastered",
		"LYRICIST=Sample Lyricist", "COMPOSER=Sample Composer", "ARRANGER=Sample Arranger",
		"CONDUCTOR=Sample Conductor", "PERFORMER=Sample Soloist (violin)",
	}
	for _, track := range []struct {
		file     string
		md5      byte
		comments []string
	}{
		// 前两首带内嵌歌词（同步与纯文本），第三首没有：歌词接口的三种响应来自真实扫描。
		{"d1-01.flac", 11, []string{"GENRE=Classical", "TITLE=Allegro", "ARTIST=Sample Orchestra", "DISCNUMBER=1/2", "TRACKNUMBER=1", "LYRICS=" + sampleSyncedLyrics}},
		{"d1-02.flac", 12, []string{"GENRE=Baroque", "TITLE=Andante", "ARTIST=Sample Soloist", "DISCNUMBER=1/2", "TRACKNUMBER=2", "UNSYNCEDLYRICS=" + samplePlainLyrics}},
		{"d2-01.flac", 13, []string{"GENRE=Classical", "TITLE=Finale", "ARTIST=Sample Orchestra", "DISCNUMBER=2/2", "TRACKNUMBER=1"}},
	} {
		content := parsertest.FLACWithAudio(t, [16]byte{track.md5}, bytes.Repeat([]byte{track.md5}, 64), append(append([]string{}, shared...), track.comments...)...)
		if err := os.WriteFile(filepath.Join(albumDirectory, track.file), content, 0o644); err != nil {
			t.Fatalf("write %s: %v", track.file, err)
		}
	}
	// 标签作品专辑：两轨共用作品标签，曲目标题保留完整写法，界面须改显示乐章名。
	workDirectory := filepath.Join(libraryA, "work-album")
	for i, movement := range []string{"I. Prelude", "II. Allemande"} {
		writeSyntheticTrack(t, filepath.Join(workDirectory, fmt.Sprintf("%02d.flac", i+1)), byte(31+i),
			"ALBUM=Sample Cello Suites", "ARTIST=Sample Cellist", "ALBUMARTIST=Sample Cellist",
			"WORK=Cello Suite No. 1 in G major, BWV 1007", "MOVEMENTNAME="+movement,
			fmt.Sprintf("MOVEMENTNUMBER=%d", i+1), fmt.Sprintf("TRACKNUMBER=%d", i+1),
			"TITLE=Cello Suite No. 1 in G major, BWV 1007: "+movement)
	}

	// 外置歌词放在作品曲目旁，不增加署名或改变既有歌词样本。
	if err := os.WriteFile(filepath.Join(workDirectory, "01.lrc"), []byte("[00:01.00]External sample line\n[00:02.50]外置歌词样本"), 0o644); err != nil {
		t.Fatalf("write external lyrics fixture: %v", err)
	}

	// 一张 CUE 专辑：一个整轨 FLAC 加一份 CUE，虚拟曲目的 cue 字段有值（起止帧、秒与 ISRC）。
	cueDirectory := filepath.Join(libraryA, "cue-album")
	if err := os.MkdirAll(cueDirectory, 0o755); err != nil {
		t.Fatalf("create CUE album directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cueDirectory, "image.flac"), parsertest.FLACWithAudio(t, [16]byte{21}, bytes.Repeat([]byte{21}, 64)), 0o644); err != nil {
		t.Fatalf("write CUE image fixture: %v", err)
	}
	cueSheet := strings.Join([]string{
		`TITLE "Sample Cue Album"`,
		`PERFORMER "Sample Cue Artist"`,
		`REM DATE 2005`,
		`FILE "image.flac" FLAC`,
		`  TRACK 01 AUDIO`,
		`    TITLE "Cue One"`,
		`    PERFORMER "Sample Cue Artist"`,
		`    ISRC XXAAA0500001`,
		`    INDEX 01 00:00:00`,
		`  TRACK 02 AUDIO`,
		`    TITLE "Cue Two"`,
		`    PERFORMER "Sample Cue Artist"`,
		`    ISRC XXAAA0500002`,
		`    INDEX 01 02:00:00`,
	}, "\n")
	if err := os.WriteFile(filepath.Join(cueDirectory, "album.cue"), []byte(cueSheet), 0o644); err != nil {
		t.Fatalf("write CUE sheet fixture: %v", err)
	}
	started := call(http.MethodPost, "/api/v1/scans", nil, admin)
	if started.Code != http.StatusAccepted {
		t.Fatalf("start album scan: HTTP %d: %s", started.Code, started.Body.String())
	}
	if status := waitForScanToFinish(t, application, decodeJSONMap(t, started)["id"].(string)); status != "succeeded" {
		t.Fatalf("album scan should succeed, got %s", status)
	}

	doubleID, doubleGroup := releaseIDByTitle("Sample Symphonies")

	samples.record("release-groups/get", call(http.MethodGet, "/api/v1/release-groups/"+doubleGroup, nil, admin), http.StatusOK)
	samples.record("releases/get", call(http.MethodGet, "/api/v1/releases/"+doubleID, nil, admin), http.StatusOK)
	samples.record("releases/evidence", call(http.MethodGet, "/api/v1/releases/"+doubleID+"/evidence", nil, admin), http.StatusOK)
	cueID, _ := releaseIDByTitle("Sample Cue Album")
	samples.record("releases/get-cue", call(http.MethodGet, "/api/v1/releases/"+cueID, nil, admin), http.StatusOK)

	workID, _ := releaseIDByTitle("Sample Cello Suites")
	workResponse := call(http.MethodGet, "/api/v1/releases/"+workID, nil, admin)
	var workDetail catalog.ReleaseDetail
	if err := json.Unmarshal(workResponse.Body.Bytes(), &workDetail); err != nil {
		t.Fatalf("读取作品专辑样本：%v", err)
	}
	if len(workDetail.Media) != 1 || len(workDetail.Media[0].Tracks) != 2 {
		t.Fatalf("作品专辑样本必须有两轨：%+v", workDetail)
	}
	for i, track := range workDetail.Media[0].Tracks {
		if track.Work == nil || track.Work.Index != 1 || track.Work.Title != "Cello Suite No. 1 in G major, BWV 1007" || track.Work.Movement == nil || *track.Work.Movement != []string{"I. Prelude", "II. Allemande"}[i] {
			t.Fatalf("作品专辑样本缺少分组或乐章：%+v", track)
		}
	}
	samples.record("releases/get-work", workResponse, http.StatusOK)

	// M3 之前没有人工归组，多版本的组只能直接写库构造：把双碟专辑并入单曲专辑所在的组。
	if _, err := application.database.Exec(`UPDATE releases SET group_id=$1::uuid WHERE id=$2::uuid`, singleGroup, doubleID); err != nil {
		t.Fatalf("move release into the other group: %v", err)
	}
	if _, err := application.database.Exec(`DELETE FROM release_groups WHERE id=$1::uuid`, doubleGroup); err != nil {
		t.Fatalf("remove the emptied group: %v", err)
	}
	samples.record("release-groups/get-multiple", call(http.MethodGet, "/api/v1/release-groups/"+singleGroup, nil, admin), http.StatusOK)

	samples.record("errors/not-found-release-group", call(http.MethodGet, "/api/v1/release-groups/"+uuid.New(), nil, admin), http.StatusNotFound)
	samples.record("errors/not-found-release", call(http.MethodGet, "/api/v1/releases/"+uuid.New(), nil, admin), http.StatusNotFound)

	recordLyricsSamples(t, application, samples, call, admin)
	recordPlaybackSamples(t, application, samples, call, admin, libraryA, rootIDOf(t, application, libraryA))
}

// recordListeningSamples 记录播放历史接口：空的最近播放、不够门槛的 400、记录一次播放（201）、有数据的最近播放（发行带封面）与清除。
// 素材是 recordAlbumDetailSamples 扫描出的合成 FLAC（240 秒，门槛 120 秒，服务端接受 ≥ 119 秒）。
func recordListeningSamples(t *testing.T, application *integrationTestApplication, samples *apiSampleRecorder, call apiSampleCall, admin *integrationTestUser) {
	t.Helper()
	var trackID, releaseID string
	if err := application.database.QueryRow(`SELECT tracks.id::text, media.release_id::text FROM tracks JOIN media ON media.id=tracks.medium_id
		WHERE tracks.title='Allegro' AND tracks.source_status='present'`).Scan(&trackID, &releaseID); err != nil {
		t.Fatalf("read the track to play: %v", err)
	}
	if _, err := application.database.Exec(`INSERT INTO release_artworks(release_id,content_hash,mime_type,width,height,storage_key,source_type)
		VALUES($1::uuid,$2,'image/webp',640,480,'sample-listening-cover.webp','embedded')`, releaseID, strings.Repeat("d", 64)); err != nil {
		t.Fatalf("insert artwork fixture: %v", err)
	}
	refreshFixtureLayers(t, application, releaseID)
	key := func(suffix string) map[string]string {
		return map[string]string{"Idempotency-Key": "00000000-0000-4000-8000-00000000" + suffix}
	}
	samples.record("listening/recent-releases-empty", call(http.MethodGet, "/api/v1/me/plays/recent-releases", nil, admin), http.StatusOK)
	samples.record("errors/play-too-short", call(http.MethodPost, "/api/v1/me/plays", map[string]any{"track_id": trackID, "played_seconds": 30}, admin, key("0001")), http.StatusBadRequest)
	samples.record("listening/play-recorded", call(http.MethodPost, "/api/v1/me/plays", map[string]any{"track_id": trackID, "played_seconds": 150.5}, admin, key("0002")), http.StatusCreated)
	samples.record("listening/recent-releases", call(http.MethodGet, "/api/v1/me/plays/recent-releases", nil, admin), http.StatusOK)
	samples.record("listening/plays-cleared", call(http.MethodDelete, "/api/v1/me/plays", nil, admin), http.StatusOK)
}

// recordCorrectionSamples 记录发行字段修正接口：修正状态、设值与设空的成功响应、修正后的状态与详情（带字段来源），
// 以及无效修正、没有变化与过期版本三种错误。素材是 recordAlbumDetailSamples 扫描出的合成双碟专辑。
func recordCorrectionSamples(t *testing.T, application *integrationTestApplication, samples *apiSampleRecorder, call apiSampleCall, admin *integrationTestUser) {
	t.Helper()
	var releaseID string
	if err := application.database.QueryRow(`SELECT id::text FROM releases WHERE title='Sample Symphonies'`).Scan(&releaseID); err != nil {
		t.Fatalf("read the release to correct: %v", err)
	}
	path := "/api/v1/releases/" + releaseID + "/corrections"
	key := func(suffix string) map[string]string {
		return map[string]string{"Idempotency-Key": "00000000-0000-4000-8000-00000000" + suffix}
	}
	samples.record("corrections/get", call(http.MethodGet, path, nil, admin), http.StatusOK)
	samples.record("corrections/patched", call(http.MethodPatch, path, map[string]any{"expected_revision": 1, "changes": map[string]any{
		"title": map[string]any{"mode": "set", "value": "Sample Symphonies (corrected)"},
		"year":  map[string]any{"mode": "null"},
		"label": map[string]any{"mode": "set", "value": "Corrected Label"},
		"genre": map[string]any{"mode": "set", "value": []string{"Romantic", "Classical"}},
	}}, admin, key("0101")), http.StatusOK)
	samples.record("corrections/get-corrected", call(http.MethodGet, path, nil, admin), http.StatusOK)
	samples.record("releases/get-corrected", call(http.MethodGet, "/api/v1/releases/"+releaseID, nil, admin), http.StatusOK)
	samples.record("errors/invalid-correction", call(http.MethodPatch, path, map[string]any{"expected_revision": 2, "changes": map[string]any{
		"title": map[string]any{"mode": "null"},
	}}, admin, key("0102")), http.StatusBadRequest)
	samples.record("errors/no-changes", call(http.MethodPatch, path, map[string]any{"expected_revision": 2, "changes": map[string]any{
		"barcode": map[string]any{"mode": "clear"},
	}}, admin, key("0103")), http.StatusBadRequest)
	samples.record("errors/revision-conflict-release", call(http.MethodPatch, path, map[string]any{"expected_revision": 1, "changes": map[string]any{
		"genre": map[string]any{"mode": "set", "value": []string{"Romantic", "Classical"}},
	}}, admin, key("0104")), http.StatusConflict)
}

func recordTrackCorrectionSamples(t *testing.T, application *integrationTestApplication, samples *apiSampleRecorder, call apiSampleCall, admin *integrationTestUser) {
	t.Helper()
	var trackID, releaseID string
	if err := application.database.QueryRow(`SELECT t.id,m.release_id FROM tracks t JOIN media m ON m.id=t.medium_id
		WHERE t.source_status='present' AND t.codec='dsf'`).Scan(&trackID, &releaseID); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/tracks/" + trackID + "/corrections"
	samples.record("tracks/corrections-get", call(http.MethodGet, path, nil, admin), http.StatusOK)
	body := map[string]any{"expected_revision": 1, "changes": map[string]any{
		"title":  map[string]string{"mode": "set", "value": "合成前奏曲"},
		"artist": map[string]string{"mode": "set", "value": "合成演奏者"},
	}}
	samples.record("tracks/corrections-patched", call(http.MethodPatch, path, body, admin, idempotencyHeader(uuid.New())), http.StatusOK)
	samples.record("tracks/get", call(http.MethodGet, "/api/v1/tracks/"+trackID, nil, admin), http.StatusOK)
	samples.record("releases/get-track-corrected", call(http.MethodGet, "/api/v1/releases/"+releaseID, nil, admin), http.StatusOK)
	samples.record("operations/track-correction-list", call(http.MethodGet, "/api/v1/operations?release_id="+releaseID, nil, admin), http.StatusOK)
	samples.record("errors/track-revision-conflict", call(http.MethodPatch, path, body, admin, idempotencyHeader(uuid.New())), http.StatusConflict)
}

// recordGroupChangeSamples 记录人工归组接口：把合成的 CUE 专辑归入单曲专辑所在的组、再移出为独立专辑的成功响应，
// 以及 same_group、already_alone 与 group_not_found 三种错误。
func recordGroupChangeSamples(t *testing.T, application *integrationTestApplication, samples *apiSampleRecorder, call apiSampleCall, admin *integrationTestUser) {
	t.Helper()
	var cueID, targetGroup string
	if err := application.database.QueryRow(`SELECT id::text FROM releases WHERE title='Sample Cue Album'`).Scan(&cueID); err != nil {
		t.Fatalf("read the release to move: %v", err)
	}
	if err := application.database.QueryRow(`SELECT group_id::text FROM releases WHERE title='Sample Preludes'`).Scan(&targetGroup); err != nil {
		t.Fatalf("read the target group: %v", err)
	}
	path := "/api/v1/releases/" + cueID + "/group"
	key := func(suffix string) map[string]string {
		return map[string]string{"Idempotency-Key": "00000000-0000-4000-8000-00000000" + suffix}
	}
	samples.record("group-changes/joined", call(http.MethodPost, path, map[string]any{"expected_revision": 1, "action": "join", "group_id": targetGroup}, admin, key("0201")), http.StatusOK)
	samples.record("errors/same-group", call(http.MethodPost, path, map[string]any{"expected_revision": 2, "action": "join", "group_id": targetGroup}, admin, key("0202")), http.StatusConflict)
	samples.record("group-changes/detached", call(http.MethodPost, path, map[string]any{"expected_revision": 2, "action": "detach"}, admin, key("0203")), http.StatusOK)
	samples.record("errors/already-alone", call(http.MethodPost, path, map[string]any{"expected_revision": 3, "action": "detach"}, admin, key("0204")), http.StatusConflict)
	samples.record("errors/group-not-found", call(http.MethodPost, path, map[string]any{"expected_revision": 3, "action": "join", "group_id": uuid.New()}, admin, key("0205")), http.StatusNotFound)
}

// recordOperationSamples 记录操作记录与撤销接口：撤销最后一次移出的成功响应，已撤销、撤销不能再撤销、之后又有修改与记录不存在
// 四种错误，以及撤销之后的全部记录和按发行筛选的分页。记录来自前面的修正与归组样本。
func recordOperationSamples(t *testing.T, application *integrationTestApplication, samples *apiSampleRecorder, call apiSampleCall, admin *integrationTestUser) {
	t.Helper()
	operationID := func(query string) string {
		t.Helper()
		var id string
		if err := application.database.QueryRow(query).Scan(&id); err != nil {
			t.Fatalf("read operation: %v", err)
		}
		return id
	}
	detachOperation := operationID(`SELECT id::text FROM operations WHERE operation_type='release_group_change' ORDER BY created_at DESC, id DESC LIMIT 1`)
	joinOperation := operationID(`SELECT id::text FROM operations WHERE operation_type='release_group_change' ORDER BY created_at ASC, id ASC LIMIT 1`)
	cueRelease := operationID(`SELECT id::text FROM releases WHERE title='Sample Cue Album'`)
	key := func(suffix string) map[string]string {
		return map[string]string{"Idempotency-Key": "00000000-0000-4000-8000-00000000" + suffix}
	}
	reverted := call(http.MethodPost, revertPath(detachOperation), nil, admin, key("0301"))
	samples.record("operations/reverted", reverted, http.StatusOK)
	revertRecord := decodeJSONMap(t, reverted)["operation_id"].(string)
	samples.record("errors/already-reverted", call(http.MethodPost, revertPath(detachOperation), nil, admin, key("0302")), http.StatusConflict)
	samples.record("errors/not-revertible", call(http.MethodPost, revertPath(revertRecord), nil, admin, key("0303")), http.StatusConflict)
	samples.record("errors/revert-conflict", call(http.MethodPost, revertPath(joinOperation), nil, admin, key("0304")), http.StatusConflict)
	samples.record("errors/not-found-operation", call(http.MethodPost, revertPath(uuid.New()), nil, admin, key("0305")), http.StatusNotFound)
	samples.record("operations/list", call(http.MethodGet, "/api/v1/operations?page_size=10", nil, admin), http.StatusOK)
	samples.record("operations/list-by-release", call(http.MethodGet, "/api/v1/operations?release_id="+cueRelease+"&page_size=2", nil, admin), http.StatusOK)
}

// 用真实整理证据读取生成两种作废记录，供操作列表的样本录制。
func writeAutoInvalidationSampleOperations(t *testing.T, f *curationFixture) {
	t.Helper()
	app := f.application
	track, _ := externalTrack(t, app, f.a)
	f.apply(t, f.a, "fixture-catalog", "", map[string]any{"title": "合成自动发行标题"})
	applyTrackAuto(t, f, trackAutoRequest(track, f.a, "fixture-catalog", "", map[string]any{"title": "合成自动曲目标题"}))
	mustExec(t, app, `UPDATE releases SET title='重扫后的发行标题' WHERE id=$1`, f.a)
	mustExec(t, app, `UPDATE tracks SET title='重扫后的曲目标题' WHERE id=$1`, track)
	refreshFixtureLayers(t, app, f.a)
	_, err := f.writer.LoadCurationEvidence(t.Context(), []string{f.a})
	requireCurationOK(t, err)
}

// recordGroupDefaultSamples 记录默认版本接口：设定默认版本的成功响应、设定后的组详情（带 revision 与 default_release_id）
// 与版本对比，以及不在这张专辑里的版本与过期版本号两种错误；再记录按专辑筛选的操作记录（专辑目标的记录，album 有值、release 为 null）
// 和撤销这次设定的响应（目标是专辑）。素材是前面的归组样本：撤销移出之后，单曲专辑所在的组有三个版本
// （单曲专辑、双碟专辑与 CUE 专辑），默认版本设为不是第一位的双碟专辑；对比里有真实扫描出的格式、人工修正过的字段与没有时长的版本。
func recordGroupDefaultSamples(t *testing.T, application *integrationTestApplication, samples *apiSampleRecorder, call apiSampleCall, admin *integrationTestUser) {
	t.Helper()
	var groupID, doubleID string
	if err := application.database.QueryRow(`SELECT group_id::text, id::text FROM releases WHERE title='Sample Symphonies'`).Scan(&groupID, &doubleID); err != nil {
		t.Fatalf("read the album to give a default version: %v", err)
	}
	path := defaultPath(groupID)
	key := func(suffix string) map[string]string {
		return map[string]string{"Idempotency-Key": "00000000-0000-4000-8000-00000000" + suffix}
	}
	samples.record("group-defaults/set", call(http.MethodPost, path, defaultBody(1, doubleID), admin, key("0401")), http.StatusOK)
	samples.record("release-groups/get-default", call(http.MethodGet, "/api/v1/release-groups/"+groupID, nil, admin), http.StatusOK)
	samples.record("release-groups/comparison", call(http.MethodGet, comparisonPath(groupID), nil, admin), http.StatusOK)
	samples.record("errors/not-in-group", call(http.MethodPost, path, defaultBody(2, uuid.New()), admin, key("0402")), http.StatusConflict)
	samples.record("errors/revision-conflict-group", call(http.MethodPost, path, defaultBody(1, nil), admin, key("0403")), http.StatusConflict)
	samples.record("operations/list-by-group", call(http.MethodGet, "/api/v1/operations?group_id="+groupID+"&page_size=10", nil, admin), http.StatusOK)
	var setOperation string
	if err := application.database.QueryRow(`SELECT id::text FROM operations WHERE operation_type='release_group_default' ORDER BY created_at DESC, id DESC LIMIT 1`).Scan(&setOperation); err != nil {
		t.Fatalf("read the default-version operation: %v", err)
	}
	samples.record("operations/reverted-default", call(http.MethodPost, revertPath(setOperation), nil, admin, key("0404")), http.StatusOK)
}

func recordReleaseArtworkSamples(t *testing.T, samples *apiSampleRecorder) {
	t.Helper()
	app, _, _ := newCurationMockApplication(t, "", newProgramClock())
	admin := app.createUser(t, "admin")
	root := b3Root(t, app)
	id, _ := insertGroupedRelease(t, app, root, groupedRelease{title: "Sleeve", artist: "Sample Quartet", tracks: []string{"present"}})
	testsupport.CompleteAttentionFixture(t, app.database, id)
	base := "/api/v1/releases/" + id
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		return app.request(t, method, path, body, &admin, idempotencyHeader(uuid.New()))
	}
	samples.record("release-issues/artwork-missing", call("GET", base+"/issues", nil), 200)
	const path = "Sleeve/booklet.png"
	requireCurationOK(t, os.MkdirAll(filepath.Join(app.allowedRoot, "Sleeve"), 0755))
	requireCurationOK(t, os.WriteFile(filepath.Join(app.allowedRoot, path), externalFixturePNG(t, 7, 9), 0600))
	mustExec(t, app, `INSERT INTO release_attachments(release_id,relative_path,kind,image_format,width,height) VALUES($1,$2,'image','png',7,9)`, id, path)
	refreshFixtureLayers(t, app, id)
	samples.record("release-issues/artwork-unselected", call("GET", base+"/issues", nil), 200)
	samples.record("release-artwork/attachments", call("GET", base+"/attachments", nil), 200)
	samples.record("release-artwork/set", call("PUT", base+"/artwork", map[string]any{"source": "attachment", "root_id": root, "path": path, "expected_revision": 1}), 200)
	samples.record("release-artwork/upload", imageUpload(t, app, &admin, base+"/artwork/upload", uuid.New(), 2, externalFixturePNG(t, 8, 8)), 200)
	samples.record("release-artwork/clear", call("DELETE", base+"/artwork", map[string]int{"expected_revision": 3}), 200)
	const external = "30000000-0000-4000-8000-000000000001"
	samples.record("release-artwork/external-cover", call("GET", base+"/external-cover?kind=release&provider=coverartarchive&external_id="+external, nil), 200)
}

// recordIssueReviewSamples 记录问题的读取与核对接口：问题列表（待处理、已核对、按类别筛选）与版本的问题（字段、归组冲突与同一目录的
// 另一个版本、缺失曲目；最后一份带已核对的归组与“核对之后又有曲目缺失”），核对归组冲突、核对缺失曲目、取消核对与撤销取消核对的响应，
// 依据已变化、过期版本号与筛选条件无效三种错误，以及这张专辑的操作记录。素材是直接写库的两张同一目录的合成专辑：
// 一张有拿不准的介质类型、归组冲突与一首缺失曲目，另一张只有归组冲突（扫描从不改这些行，与扫描造出的相同；
// 真实重扫见 TestPostgreSQLIssueReviewsSurviveARealRescan）。
func recordIssueReviewSamples(t *testing.T, samples *apiSampleRecorder) {
	t.Helper()
	// 整理中计数覆盖可见曲库；用独立夹具固定它的分母。
	application := newIntegrationTestApplication(t)
	user := application.createUser(t, "admin")
	admin := &user
	mustExec(t, application, `UPDATE users SET username='curator' WHERE id=$1`, user.id)
	samples.forbid(user.token)
	call := func(method, path string, body any, user *integrationTestUser, extra ...map[string]string) *httptest.ResponseRecorder {
		headers := map[string]string{"X-Request-ID": sampleRequestID}
		for _, h := range extra {
			for k, v := range h {
				headers[k] = v
			}
		}
		return application.request(t, method, path, body, user, headers)
	}
	rootID := uuid.New()
	mustExec(t, application, `INSERT INTO library_roots(id,path,status,revision) VALUES($1::uuid,$2,'active',1)`, rootID, filepath.Join(application.allowedRoot, "issues"))
	releaseID, _ := insertGroupedRelease(t, application, rootID, groupedRelease{title: "Sample Split Album", artist: "Sample Quartet", year: 2012, tracks: []string{"present", "missing"}})
	siblingID, _ := insertGroupedRelease(t, application, rootID, groupedRelease{title: "Sample Split Album II", artist: "Sample Quartet", year: 2012, tracks: []string{"present"}})
	insertGroupedRelease(t, application, rootID, groupedRelease{title: "Sample Pending Album", artist: "Sample Quartet", tracks: []string{"present"}})
	mustExec(t, application, `UPDATE releases SET relative_directory='split', edition='Live' WHERE id=$1::uuid OR id=$2::uuid`, releaseID, siblingID)
	mustExec(t, application, `UPDATE releases SET edition=NULL WHERE id=$1::uuid`, siblingID)
	for _, id := range []string{releaseID, siblingID} {
		mustExec(t, application, `INSERT INTO release_grouping_evidence(release_id,candidate_kind,rule_id,source_refs,reason) VALUES($1::uuid,'same_dir_split','organizer_v2','["split/01.flac","split/02.flac"]','same_directory_conflict')`, id)
	}
	mustExec(t, application, `INSERT INTO release_field_decisions(release_id,field_key,selected_value,selected_source,confidence,action,rule_id,candidates,reason)
		VALUES($1::uuid,'media_type',to_jsonb('CD'::text),'tag','medium','uncertain_apply','majority_v1',to_jsonb(ARRAY['CD','Vinyl']::text[]),'inconsistent_candidates')`, releaseID)
	testsupport.CompleteAttentionFixture(t, application.database, releaseID, siblingID)
	totals := call(http.MethodGet, "/api/v1/catalog/totals", nil, admin)
	samples.record("catalog/totals", totals, http.StatusOK)
	requireExternalJSON(t, totals.Body.Bytes(), catalog.LibraryTotals{Total: 3, Attention: 2})
	samples.record("release-issues/list", call(http.MethodGet, "/api/v1/release-issues", nil, admin), http.StatusOK)
	samples.record("release-issues/get", call(http.MethodGet, "/api/v1/releases/"+releaseID+"/issues", nil, admin), http.StatusOK)
	samples.record("errors/invalid-filter", call(http.MethodGet, "/api/v1/release-issues?status=ignored", nil, admin), http.StatusBadRequest)
	store := governance.NewStore(application.database)
	token := func(issue string) string {
		t.Helper()
		token, err := store.LoadIssueBasisToken(context.Background(), releaseID, issue)
		if err != nil || token == "" {
			t.Fatalf("load the %s basis token: %q, %v", issue, token, err)
		}
		return token
	}
	path := issueReviewPath(releaseID)
	key := func(suffix string) map[string]string {
		return map[string]string{"Idempotency-Key": "00000000-0000-4000-8000-00000000" + suffix}
	}
	samples.record("issue-reviews/reviewed", call(http.MethodPost, path, reviewBody(1, "grouping", token("grouping")), admin, key("0501")), http.StatusOK)
	samples.record("errors/issue-changed", call(http.MethodPost, path, reviewBody(2, "missing_tracks", strings.Repeat("0", 64)), admin, key("0502")), http.StatusConflict)
	if response := call(http.MethodPost, path, reviewBody(2, "missing_tracks", token("missing_tracks")), admin, key("0503")); response.Code != http.StatusOK {
		t.Fatalf("review the missing tracks: HTTP %d: %s", response.Code, response.Body.String())
	}
	unreviewed := call(http.MethodPost, path, unreviewBody(3, "grouping"), admin, key("0504"))
	samples.record("issue-reviews/unreviewed", unreviewed, http.StatusOK)
	samples.record("errors/revision-conflict-issue", call(http.MethodPost, path, unreviewBody(3, "missing_tracks"), admin, key("0505")), http.StatusConflict)
	samples.record("operations/reverted-issue-review", call(http.MethodPost, revertPath(decodeJSONMap(t, unreviewed)["operation_id"].(string)), nil, admin, key("0506")), http.StatusOK)
	samples.record("operations/list-issue-reviews", call(http.MethodGet, "/api/v1/operations?release_id="+releaseID+"&page_size=10", nil, admin), http.StatusOK)
	// 核对之后又有一首曲目缺失：缺失曲目回到待处理，核对行仍在。
	mustExec(t, application, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
		SELECT $2::uuid, media.id, 3, 'Sample Split Album track 3', 'Sample Quartet', 1, $3::uuid, 'split/03.flac', 'missing', NOW(), 'physical' FROM media WHERE media.release_id=$1::uuid`, releaseID, uuid.New(), rootID)
	mustExec(t, application, `UPDATE release_field_decisions SET candidate_track_counts='[1,0]' WHERE release_id=$1 AND field_key='media_type'`, releaseID)
	scanID := uuid.New()
	mustExec(t, application, `INSERT INTO scan_runs(id,status,started_at) VALUES($1,'succeeded',now())`, scanID)
	mustExec(t, application, `INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
        SELECT t.id,$2,'artist','filename_fallback',true,t.artist FROM tracks t JOIN media m ON m.id=t.medium_id
        WHERE m.release_id=$1 AND t.source_status='present'`, releaseID, scanID)
	testsupport.CompleteAttentionFixture(t, application.database, releaseID)
	samples.record("release-issues/get-reviewed", call(http.MethodGet, "/api/v1/releases/"+releaseID+"/issues", nil, admin), http.StatusOK)
	samples.record("release-issues/list-reviewed", call(http.MethodGet, "/api/v1/release-issues?status=reviewed", nil, admin), http.StatusOK)
	samples.record("release-issues/list-missing-tracks", call(http.MethodGet, "/api/v1/release-issues?category=missing_tracks&page_size=1", nil, admin), http.StatusOK)
	seedUnidentifiedMetadataIssue(t, application, releaseID)
	seedShelvedMetadataIssue(t, application, releaseID)
	mustExec(t, application, `UPDATE releases SET album_artist='Various Artists' WHERE id=$1`, releaseID)
	mustExec(t, application, `INSERT INTO release_field_decisions(release_id,field_key,selected_value,selected_source,confidence,action,rule_id,candidates)
		SELECT $1,field,'"Various Artists"','artist_distribution','high','auto_apply','album_artist_roster_v1',
			'["Sample Quartet / Sample Soloist"]' FROM unnest(ARRAY['artist','album_artist']) field`, releaseID)
	refreshFixtureLayers(t, application, releaseID)
	detailPath := "/api/v1/releases/" + releaseID + "/issues"
	samples.record("release-issues/get-unidentified-and-shelved", call(http.MethodGet, detailPath, nil, admin), http.StatusOK)
	samples.record("release-issues/list-unidentified", call(http.MethodGet, "/api/v1/release-issues?category=unidentified", nil, admin), http.StatusOK)
	samples.record("release-issues/list-correction-shelved", call(http.MethodGet, "/api/v1/release-issues?category=correction_shelved", nil, admin), http.StatusOK)
	samples.record("release-issues/error-stale-unidentified", call(http.MethodPost, path,
		reviewBody(5, "unidentified", strings.Repeat("0", 64)), admin, key("0507")), http.StatusConflict)
	samples.record("release-issues/review-unidentified", call(http.MethodPost, path,
		reviewBody(5, "unidentified", token("unidentified")), admin, key("0508")), http.StatusOK)
	samples.record("release-issues/review-correction-shelved", call(http.MethodPost, path,
		reviewBody(6, "correction_shelved", token("correction_shelved")), admin, key("0509")), http.StatusOK)
	samples.record("release-issues/get-unidentified-and-shelved-reviewed", call(http.MethodGet, detailPath, nil, admin), http.StatusOK)
	samples.record("release-issues/list-unidentified-reviewed", call(http.MethodGet, "/api/v1/release-issues?status=reviewed&category=unidentified", nil, admin), http.StatusOK)
	samples.record("release-issues/list-correction-shelved-reviewed", call(http.MethodGet, "/api/v1/release-issues?status=reviewed&category=correction_shelved", nil, admin), http.StatusOK)
	samples.record("release-issues/error-revision-correction-shelved", call(http.MethodPost, path,
		unreviewBody(6, "correction_shelved"), admin, key("0510")), http.StatusConflict)
	samples.recordEmpty("release-issues/recheck-unidentified", call(http.MethodPost,
		curationBase+"/releases/"+releaseID+"/recheck", nil, admin), http.StatusAccepted)
	samples.record("release-issues/retry-correction-shelved", call(http.MethodPost,
		curationBase+"/releases/"+releaseID+"/correction", nil, admin, key("0511")), http.StatusOK)
}

// 合并使用独立的合成发行，撤销后从来源发行读取双方的修改记录。
func recordReleaseMergeSamples(t *testing.T, application *integrationTestApplication, samples *apiSampleRecorder, call apiSampleCall, admin *integrationTestUser) {
	t.Helper()
	rootID := uuid.New()
	mustExec(t, application, `INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'active',1)`, rootID, filepath.Join(application.allowedRoot, "release-merge"))
	release := func(title string) string {
		id, _ := insertGroupedRelease(t, application, rootID, groupedRelease{title: title, artist: "Sample Quartet", tracks: []string{"present"}})
		return id
	}
	target, source, other := release("Quartet Disc One"), release("Quartet Disc Two"), release("Other Release")
	preview := func(a, b string) *httptest.ResponseRecorder {
		return call(http.MethodGet, "/api/v1/releases/"+a+"/merge-preview?source="+b, nil, admin)
	}
	merge := func(token string) *httptest.ResponseRecorder {
		return call(http.MethodPost, "/api/v1/releases/"+target+"/merge", map[string]string{"source_release_id": source, "token": token}, admin, map[string]string{"Idempotency-Key": uuid.New()})
	}
	response := preview(target, source)
	samples.record("releases/merge-preview", response, http.StatusOK)
	samples.record("errors/merge-changed", merge(strings.Repeat("0", 64)), http.StatusConflict)
	samples.record("releases/merged", merge(decodeJSONMap(t, response)["token"].(string)), http.StatusOK)
	samples.record("errors/release-merged", preview(target, source), http.StatusConflict)
	samples.record("errors/merge-chain", preview(other, target), http.StatusConflict)
	var operationID string
	if err := application.database.QueryRow(`SELECT operation_id FROM release_merges WHERE source_release_id=$1`, source).Scan(&operationID); err != nil {
		t.Fatal(err)
	}
	reverted := call(http.MethodPost, revertPath(operationID), nil, admin, map[string]string{"Idempotency-Key": uuid.New()})
	if reverted.Code != http.StatusOK {
		t.Fatalf("撤销合并返回 %d %s", reverted.Code, reverted.Body.String())
	}
	samples.record("operations/release-merge-reverted", call(http.MethodGet, "/api/v1/operations?release_id="+source, nil, admin), http.StatusOK)
	mustExec(t, application, `WITH discs AS (
		INSERT INTO media(id, release_id, position, title)
		SELECT gen_random_uuid(), $1, n, 'Medium' FROM generate_series(2,256) n RETURNING id,position)
		INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,source_kind,observed_at)
		SELECT gen_random_uuid(),id,1,'Track','Sample Quartet',position,$2,'large/'||position||'.flac','present','physical',now() FROM discs`, target, rootID)
	samples.record("errors/release-too-large", preview(target, source), http.StatusConflict)
}

// 样本里的内嵌歌词：同步歌词带元标签、间奏（空行）、同一时间戳的双语两行与一行多个时间戳；纯文本歌词带分段。
const (
	sampleSyncedLyrics = "[ti:Allegro]\n[ar:Sample Orchestra]\n[00:00.00]\n[00:12.34]First line of the sample\n[00:15.00]Second line of the sample\n[00:15.00]样本的第二行\n[00:20.50][00:40.50]Chorus line"
	samplePlainLyrics  = "First verse, line one\nFirst verse, line two\n\nSecond verse, line one"
)

// recordLyricsSamples 记录歌词接口：内嵌同步歌词、纯文本、外置歌词与没有歌词。素材是 recordAlbumDetailSamples 扫描出的合成 FLAC。
func recordLyricsSamples(t *testing.T, application *integrationTestApplication, samples *apiSampleRecorder, call apiSampleCall, admin *integrationTestUser) {
	t.Helper()
	for sample, title := range map[string]string{"tracks/lyrics-synced": "Allegro", "tracks/lyrics-plain": "Andante", "tracks/lyrics-none": "Finale", "tracks/lyrics-external": "Cello Suite No. 1 in G major, BWV 1007: I. Prelude"} {
		var trackID string
		if err := application.database.QueryRow(`SELECT id::text FROM tracks WHERE title=$1 AND source_status='present'`, title).Scan(&trackID); err != nil {
			t.Fatalf("read track %q: %v", title, err)
		}
		samples.record(sample, call(http.MethodGet, "/api/v1/tracks/"+trackID+"/lyrics", nil, admin), http.StatusOK)
	}
}

// rootIDOf 返回按路径登记的根目录 ID。
func rootIDOf(t *testing.T, application *integrationTestApplication, path string) string {
	t.Helper()
	var rootID string
	if err := application.database.QueryRow(`SELECT id::text FROM library_roots WHERE path=$1`, path).Scan(&rootID); err != nil {
		t.Fatalf("read root id: %v", err)
	}
	return rootID
}

// recordPlaybackSamples 记录播放接口：可渲染格式表、播放预检，以及各个 409 与 416。素材是上面扫描出的合成 FLAC，
// 预检的大小因此是确定的；每个故障都在记录之后立即复原（改回文件名与修改时间、重新启用目录），不影响其他样本。
func recordPlaybackSamples(t *testing.T, application *integrationTestApplication, samples *apiSampleRecorder, call apiSampleCall, admin *integrationTestUser, library, rootID string) {
	t.Helper()
	trackID := func(query string, args ...any) string {
		t.Helper()
		var id string
		if err := application.database.QueryRow(query, args...).Scan(&id); err != nil {
			t.Fatalf("read track: %v", err)
		}
		return id
	}
	playable := trackID(`SELECT id::text FROM tracks WHERE title='Allegro' AND source_status='present'`)
	cue := trackID(`SELECT id::text FROM tracks WHERE title='Cue One' AND source_kind='cue_virtual'`)

	samples.record("playback/formats", call(http.MethodGet, "/api/v1/playback/formats", nil, admin), http.StatusOK)
	samples.record("tracks/playback", call(http.MethodGet, "/api/v1/tracks/"+playable+"/playback", nil, admin), http.StatusOK)
	samples.record("errors/not-found-track", call(http.MethodGet, "/api/v1/tracks/"+uuid.New()+"/playback", nil, admin), http.StatusNotFound)
	samples.record("errors/not-directly-playable", call(http.MethodGet, "/api/v1/tracks/"+cue+"/playback", nil, admin), http.StatusConflict)
	samples.record("errors/range-not-satisfiable", call(http.MethodGet, "/api/v1/tracks/"+playable+"/audio", nil, admin, map[string]string{"Range": "bytes=999999-"}), http.StatusRequestedRangeNotSatisfiable)

	file := filepath.Join(library, "double-album", "d1-01.flac")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatalf("stat playable fixture: %v", err)
	}
	if err := os.Rename(file, file+".moved"); err != nil {
		t.Fatalf("hide playable fixture: %v", err)
	}
	samples.record("errors/source-unavailable", call(http.MethodGet, "/api/v1/tracks/"+playable+"/playback", nil, admin), http.StatusConflict)
	if err := os.Rename(file+".moved", file); err != nil {
		t.Fatalf("restore playable fixture: %v", err)
	}
	if err := os.Chtimes(file, info.ModTime().Add(time.Second), info.ModTime().Add(time.Second)); err != nil {
		t.Fatalf("touch playable fixture: %v", err)
	}
	samples.record("errors/source-changed", call(http.MethodGet, "/api/v1/tracks/"+playable+"/playback", nil, admin), http.StatusConflict)
	if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
		t.Fatalf("restore modification time: %v", err)
	}

	if _, err := application.database.Exec(`UPDATE library_roots SET status='disabled' WHERE id=$1::uuid`, rootID); err != nil {
		t.Fatalf("disable root: %v", err)
	}
	samples.record("errors/root-disabled", call(http.MethodGet, "/api/v1/tracks/"+playable+"/playback", nil, admin), http.StatusConflict)
	if _, err := application.database.Exec(`UPDATE library_roots SET status='active' WHERE id=$1::uuid`, rootID); err != nil {
		t.Fatalf("restore root: %v", err)
	}
	if response := call(http.MethodGet, "/api/v1/tracks/"+playable+"/playback", nil, admin); response.Code != http.StatusOK {
		t.Fatalf("the playable fixture did not recover: HTTP %d: %s", response.Code, response.Body.String())
	}
}

// waitForScanToFinish 等扫描离开 running，再等 worker 退出：worker 在写入终态之后才释放扫描互斥并清除运行标记，
// 不等它退出，紧接着的下一次启动可能看到残留的“已有扫描”。
func waitForScanToFinish(t *testing.T, application *integrationTestApplication, scanID string) string {
	t.Helper()
	const timeout = 60 * time.Second
	deadline := time.Now().Add(timeout)
	var status string
	for {
		if err := application.database.QueryRow(`SELECT status FROM scan_runs WHERE id=$1::uuid`, scanID).Scan(&status); err != nil {
			t.Fatalf("read scan status: %v", err)
		}
		if status != "running" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("scan %s did not finish", scanID)
		}
		time.Sleep(20 * time.Millisecond)
	}
	waitContext, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := application.app.WaitForScans(waitContext); err != nil {
		t.Fatalf("wait for scan worker: %v", err)
	}
	return status
}

type apiSampleRecorder struct {
	// scope 非空时仅管理对应子目录；扫描反馈的独立样本不互相覆盖。
	scope     string
	t         *testing.T
	samples   map[string][]byte
	forbidden []string
}

func newAPISampleRecorder(t *testing.T, application *integrationTestApplication) *apiSampleRecorder {
	t.Helper()
	return &apiSampleRecorder{
		t:       t,
		samples: map[string][]byte{},
		// 样本不得包含服务器路径、凭据、会话令牌与 Cookie 名。
		forbidden: []string{
			application.allowedRoot, os.TempDir(), identity.SessionCookieName, "password",
			sampleAdminPassword, sampleListenerPassword, sampleArchivistPassword,
		},
	}
}

// forbid 把运行期产生的敏感值（会话令牌）加入禁止出现在样本里的清单。
func (recorder *apiSampleRecorder) forbid(value string) {
	recorder.forbidden = append(recorder.forbidden, value)
}

func (recorder *apiSampleRecorder) record(name string, response *httptest.ResponseRecorder, wantStatus int, firstUUIDs ...string) {
	t := recorder.t
	t.Helper()
	if response.Code != wantStatus {
		t.Fatalf("sample %s: expected HTTP %d, got %d: %s", name, wantStatus, response.Code, response.Body.String())
	}
	if response.Code == http.StatusNoContent {
		recorder.recordEmpty(name, response, wantStatus)
		return
	}
	if contentType := response.Header().Get("Content-Type"); contentType != "application/json" {
		t.Fatalf("sample %s: expected Content-Type application/json, got %q", name, contentType)
	}
	if _, exists := recorder.samples[name]; exists {
		t.Fatalf("sample %s was recorded twice", name)
	}
	body := response.Body.String()
	encoded := encodeAPISample(t, name, response.Code, response.Body.Bytes(), firstUUIDs...)
	for _, secret := range recorder.forbidden {
		// 上传目标公开合成根路径。样本只保留归一化后的路径，其他敏感值仍检查原始响应。
		checked := body
		if name == "library-uploads/targets" && filepath.IsAbs(secret) {
			checked = string(encoded)
		}
		if apiSampleContainsSecret(checked, secret) {
			t.Fatalf("sample %s contains a forbidden value %q: %s", name, secret, body)
		}
	}
	recorder.samples[name] = encoded
}

func (recorder *apiSampleRecorder) recordEmpty(name string, response *httptest.ResponseRecorder, wantStatus int) {
	t := recorder.t
	t.Helper()
	if response.Code != wantStatus || response.Body.Len() != 0 {
		t.Fatalf("样本 %s 应为 HTTP %d 空响应，得到 %d：%s", name, wantStatus, response.Code, response.Body)
	}
	if _, exists := recorder.samples[name]; exists {
		t.Fatalf("样本 %s 重复录制", name)
	}
	recorder.samples[name] = encodeAPISample(t, name, response.Code, []byte("null"))
}

// apiSampleContainsSecret 仅豁免新增接口公开的四个合同标识；密码字段、哈希与凭据仍禁止录入。
func apiSampleContainsSecret(body, secret string) bool {
	if secret == "password" {
		for _, identifier := range []string{`"password_changed"`, `"password_reset"`, `"current_password_incorrect"`, `"self_password_reset"`} {
			body = strings.ReplaceAll(body, identifier, "")
		}
	}
	return strings.Contains(body, secret)
}

func TestAPISamplesPasswordRedaction(t *testing.T) {
	for _, tc := range []struct {
		name, body, secret string
		want               bool
	}{
		{"改密响应", `{"password_changed":true}`, "password", false},
		{"重置响应", `{"password_reset":true}`, "password", false},
		{"当前密码错误码", `{"error":{"code":"current_password_incorrect"}}`, "password", false},
		{"重置自己错误码", `{"error":{"code":"self_password_reset"}}`, "password", false},
		{"密码字段", `{"password":"secret"}`, "password", true},
		{"新密码字段", `{"new_password":"secret"}`, "password", true},
		{"当前密码字段", `{"current_password":"secret"}`, "password", true},
		{"密码哈希字段", `{"password_hash":"hash"}`, "password", true},
		{"包含公开标识也不放过密码", `{"password_changed":true,"password":"secret"}`, "password", true},
		{"凭据值", `{"message":"archivist-changed-secret"}`, "archivist-changed-secret", true},
		{"会话令牌", `{"token":"a1b2c3"}`, "a1b2c3", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := apiSampleContainsSecret(tc.body, tc.secret); got != tc.want {
				t.Fatalf("脱敏检测 = %v，期望 %v", got, tc.want)
			}
		})
	}
}

// finish 只维护当前 recorder 的样本；默认集不覆盖 personal 与 scan-feedback 的独立样本。
func (recorder *apiSampleRecorder) finish() {
	t := recorder.t
	t.Helper()
	if os.Getenv(updateAPISamplesEnv) == "1" {
		if err := filepath.WalkDir(apiSamplesDirectory, func(path string, entry fs.DirEntry, walkErr error) error {
			if os.IsNotExist(walkErr) {
				return nil
			}
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				return nil
			}
			relative, err := filepath.Rel(apiSamplesDirectory, path)
			if err != nil {
				return err
			}
			if !recorder.ownsSample(filepath.ToSlash(relative)) {
				return nil
			}
			return os.Remove(path)
		}); err != nil {
			t.Fatalf("clear sample directory: %v", err)
		}
		for name, content := range recorder.samples {
			path := sampleFilePath(name)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("create sample directory: %v", err)
			}
			if err := os.WriteFile(path, content, 0o644); err != nil {
				t.Fatalf("write sample %s: %v", name, err)
			}
		}
		t.Logf("已重写 %d 个 API 样本；请检查 git diff，并同步前端 decoder 与契约测试", len(recorder.samples))
		return
	}

	committed := map[string][]byte{}
	walkErr := filepath.WalkDir(apiSamplesDirectory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, relErr := filepath.Rel(apiSamplesDirectory, path)
		if relErr != nil {
			return relErr
		}
		if !recorder.ownsSample(filepath.ToSlash(relative)) {
			return nil
		}
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		committed[strings.TrimSuffix(filepath.ToSlash(relative), ".json")] = content
		return nil
	})
	if walkErr != nil && !os.IsNotExist(walkErr) {
		t.Fatalf("read committed samples: %v", walkErr)
	}

	var problems []string
	for _, name := range sortedKeys(recorder.samples) {
		expected, exists := committed[name]
		switch {
		case !exists:
			problems = append(problems, fmt.Sprintf("缺少样本文件 %s", sampleFilePath(name)))
		case !bytes.Equal(expected, recorder.samples[name]):
			problems = append(problems, fmt.Sprintf("样本 %s 与当前响应不一致：%s", sampleFilePath(name), firstDifference(expected, recorder.samples[name])))
		}
	}
	for _, name := range sortedKeys(committed) {
		if _, produced := recorder.samples[name]; !produced {
			problems = append(problems, fmt.Sprintf("多余的样本文件 %s（本次测试没有产出）", sampleFilePath(name)))
		}
	}
	if len(problems) > 0 {
		t.Fatalf("API 响应样本与提交的文件不一致：\n  %s\n如果这是有意的合同变更，请运行 %s=1 ./scripts/test-integration.sh 重写样本，并同步前端 decoder 与契约测试。",
			strings.Join(problems, "\n  "), updateAPISamplesEnv)
	}
}

// ownsSample 同时保留 personal 的目录/错误前缀隔离与扫描反馈的子目录隔离。
func (recorder *apiSampleRecorder) ownsSample(name string) bool {
	switch name {
	case "tracks/list.json", "tracks/list-page-2.json", "tracks/queue-list.json", "tracks/queue-random.json":
		return recorder.scope == libraryTracksSampleScope
	}
	if name == "audio-analysis/progress.json" || name == "audio-analysis/progress-running-eta.json" {
		return recorder.scope == audioAnalysisProgressSamples
	}
	if strings.HasPrefix(name, "audio-analysis/settings-") || name == "audio-analysis/progress-paused.json" || name == "audio-analysis/progress-off.json" {
		return recorder.scope == audioAnalysisSamples
	}
	if strings.HasPrefix(name, "background/queues-loudness-") {
		return recorder.scope == backgroundLoudnessSamples
	}
	for _, scope := range []string{bilingualDescriptionSamples, pluginMediaCandidates, pluginMediaIssues, inboxRemovedSamples, inboxSamples, inboxSourceSamples, "recommendations", "diagnostics", "update-check", "sonos", "background", "tag-writeback"} {
		if strings.HasPrefix(name, scope+"/") {
			return recorder.scope == scope
		}
	}
	if strings.HasPrefix(name, "curation/settings-") || name == "curation/redo-run-layer-skipped.json" {
		return recorder.scope == "curation-layer-settings"
	}
	if strings.HasPrefix(name, identSamples+"/") {
		return recorder.scope == identSamples
	}
	if strings.HasPrefix(name, sourceOrderSamples+"/") {
		return recorder.scope == sourceOrderSamples
	}
	if isClaimAPISample(name) {
		return recorder.scope == "release-claims"
	}
	if name == emptyScanInvalidationSample+".json" {
		return recorder.scope == emptyScanInvalidationSample
	}
	if name == "operations/model-correction.json" || name == "operations/model-correction-withdrawal.json" ||
		name == "operations/release-description.json" || name == "operations/release-description-reverted.json" ||
		strings.HasPrefix(name, "curation/corrections-") || strings.HasPrefix(name, "curation/progress-correction") {
		return recorder.scope == "model-correction-operations"
	}
	if strings.HasPrefix(name, "steward/tokens/") {
		return recorder.scope == "steward/tokens"
	}
	if strings.HasPrefix(name, stewardReferencesSamples+"/") {
		return recorder.scope == stewardReferencesSamples
	}
	if strings.HasPrefix(name, "steward/") {
		return recorder.scope == "steward"
	}
	if strings.HasPrefix(name, "dsp/") {
		return recorder.scope == "dsp"
	}
	if strings.HasPrefix(name, "insights/") {
		return recorder.scope == "insights"
	}
	if strings.HasPrefix(name, "scrobbling/") {
		return recorder.scope == "scrobbling"
	}
	if strings.HasPrefix(name, "library-uploads/") {
		return recorder.scope == "library-uploads"
	}
	if name == pluginInvalidManifestSample+".json" {
		return recorder.scope == pluginInvalidManifestSample
	}
	if strings.HasPrefix(name, fileIDPluginSamples+"/") {
		return recorder.scope == fileIDPluginSamples
	}
	if strings.HasPrefix(name, fileIDCurationSamples+"/") {
		return recorder.scope == strings.TrimSuffix(name, ".json")
	}
	if strings.HasPrefix(name, pluginAlbumSamples+"/") {
		return recorder.scope == pluginAlbumSamples
	}
	if strings.HasPrefix(name, "plugins/") {
		return recorder.scope == "plugins"
	}
	if strings.HasPrefix(name, "upnp/") {
		return recorder.scope == "upnp"
	}
	if name == "playback-zones/requests/group-add-airplay-member.json" || name == "playback-zones/responses/group-add-airplay-member.json" {
		return recorder.scope == "airplay-group"
	}
	if strings.HasPrefix(name, "playback-zones/") {
		return recorder.scope == "playback-zones"
	}
	if strings.HasPrefix(name, "subsonic/") {
		return recorder.scope == "subsonic"
	}
	if isSystemAPISample(name) {
		return recorder.scope == "system"
	}
	if strings.HasPrefix(name, "artists/adjudication/") {
		return recorder.scope == "artists/adjudication"
	}
	if recorder.scope == "artist-increment" {
		return isArtistAPISample(name)
	}
	if recorder.scope != "" {
		return strings.HasPrefix(name, recorder.scope+"/")
	}
	return !strings.HasPrefix(name, "scan-feedback/") && !isPersonalAPISample(name) && !isArtistAPISample(name)
}

// 两套独立样本加入后，比较和重写都必须使用相同的所有权边界。
func TestAPISampleRecorderOwnership(t *testing.T) {
	libraryTracks := &apiSampleRecorder{scope: libraryTracksSampleScope}
	ordinary := &apiSampleRecorder{}
	for _, name := range []string{"description", "description-null", "bio", "bio-null", "release-detail"} {
		path := bilingualDescriptionSamples + "/" + name + ".json"
		if !(&apiSampleRecorder{scope: bilingualDescriptionSamples}).ownsSample(path) || ordinary.ownsSample(path) {
			t.Errorf("双语介绍样本的归属错误：%s", path)
		}
	}
	for _, name := range []string{"tracks/list.json", "tracks/list-page-2.json", "tracks/queue-list.json", "tracks/queue-random.json"} {
		if !libraryTracks.ownsSample(name) || ordinary.ownsSample(name) {
			t.Errorf("全库歌曲样本 %s 的归属错误", name)
		}
	}
	if libraryTracks.ownsSample("tracks/get.json") || !ordinary.ownsSample("tracks/get.json") {
		t.Error("曲目详情样本应由原有样本套件管理")
	}
	for _, name := range []string{"audio-analysis/settings-enabled.json", "audio-analysis/settings-error-sonic-disabled.json", "audio-analysis/progress-paused.json", "audio-analysis/progress-off.json"} {
		if !(&apiSampleRecorder{scope: audioAnalysisSamples}).ownsSample(name) || (&apiSampleRecorder{}).ownsSample(name) {
			t.Errorf("音频分析设置样本的所有权错误：%s", name)
		}
	}
	for _, name := range []string{"audio-analysis/progress.json", "audio-analysis/progress-running-eta.json"} {
		if !(&apiSampleRecorder{scope: audioAnalysisProgressSamples}).ownsSample(name) ||
			(&apiSampleRecorder{scope: audioAnalysisSamples}).ownsSample(name) || (&apiSampleRecorder{}).ownsSample(name) {
			t.Errorf("音频分析进度样本的所有权错误：%s", name)
		}
	}
	order := sourceOrderSamples + "/default.json"
	if !(&apiSampleRecorder{scope: sourceOrderSamples}).ownsSample(order) ||
		(&apiSampleRecorder{}).ownsSample(order) ||
		(&apiSampleRecorder{scope: sourceOrderSamples}).ownsSample("curation/sources.json") {
		t.Error("来源先后样本只由独立录制器维护")
	}
	for _, sample := range []struct {
		name     string
		ordinary bool
		feedback bool
	}{
		{"playback-zones/responses/snapshot.json", false, false},
		{"playback-zones/responses/snapshot-subsonic-device.json", false, false},
		{"system/backups.json", false, false},
		{"errors/backup-busy.json", false, false},
		{"system/backup-upload-started.json", false, false},
		{"errors/backup-restore-restore-pending.json", false, false},
		{emptyScanInvalidationSample + ".json", false, false},
		{"release-groups/list.json", true, false},
		{"release-artwork/attachments.json", true, false},
		{"release-artwork/set.json", true, false},
		{"release-artwork/upload.json", true, false},
		{"release-artwork/clear.json", true, false},
		{"release-artwork/external-cover.json", true, false},

		{inboxSamples + "/open.json", false, false},
		{inboxSourceSamples + "/match-results.json", false, false},
		{inboxRemovedSamples + "/matched.json", false, false},
		{"scans/active.json", true, false},
		{"library-roots/scan-interval-put.json", true, false},
		{"library-uploads/targets.json", false, false},
		{"errors/root-scan-interval-invalid-input.json", true, false},
		{"errors/not-found-api.json", true, false},
		{"favorites/list.json", false, false},
		{"ratings/track-put.json", false, false},
		{"errors/rating-invalid-rating.json", false, false},
		{"errors/rating-invalid-sort.json", false, false},
		{"playlists/list.json", false, false},
		{"errors/personal-not-found.json", false, false},
		{"scan-feedback/report-ready.json", false, true},
		{"steward/references/full.json", false, false},
		{"steward/tokens/create.json", false, false},
		{"steward/conversation.json", false, false},
		{"subsonic/me-ready.json", false, false},
		{"subsonic/me-needs-confirmation.json", false, false},
		{"subsonic/me-put.json", false, false},
		{"subsonic/errors/jukebox-zone-not-found.json", false, false},
	} {
		t.Run(sample.name, func(t *testing.T) {
			references := &apiSampleRecorder{scope: stewardReferencesSamples}
			isReference := strings.HasPrefix(sample.name, stewardReferencesSamples+"/")
			if got := references.ownsSample(sample.name); got != isReference {
				t.Errorf("引用样本所有权 = %v，期望 %v", got, isReference)
			}
			if isReference && (&apiSampleRecorder{scope: "steward"}).ownsSample(sample.name) {
				t.Error("管家通用样本集不应接管引用样本")
			}
			zones := &apiSampleRecorder{scope: "playback-zones"}
			if got := zones.ownsSample(sample.name); got != strings.HasPrefix(sample.name, "playback-zones/") {
				t.Errorf("播放区样本所有权 = %v", got)
			}
			system := &apiSampleRecorder{scope: "system"}
			if got := system.ownsSample(sample.name); got != isSystemAPISample(sample.name) {
				t.Errorf("系统样本所有权 = %v", got)
			}
			subsonic := &apiSampleRecorder{scope: "subsonic"}
			if got := subsonic.ownsSample(sample.name); got != strings.HasPrefix(sample.name, "subsonic/") {
				t.Errorf("Subsonic 样本所有权 = %v", got)
			}
			ordinary := &apiSampleRecorder{}
			feedback := &apiSampleRecorder{scope: "scan-feedback"}
			if got := ordinary.ownsSample(sample.name); got != sample.ordinary {
				t.Errorf("默认样本所有权 = %v，期望 %v", got, sample.ordinary)
			}
			if got := feedback.ownsSample(sample.name); got != sample.feedback {
				t.Errorf("扫描反馈样本所有权 = %v，期望 %v", got, sample.feedback)
			}
			invalidation := &apiSampleRecorder{scope: emptyScanInvalidationSample}
			if got := invalidation.ownsSample(sample.name); got != (sample.name == emptyScanInvalidationSample+".json") {
				t.Errorf("旧作废样本所有权 = %v", got)
			}
		})
	}
}

func sampleFilePath(name string) string {
	return filepath.Join(apiSamplesDirectory, filepath.FromSlash(name)+".json")
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func firstDifference(committed, actual []byte) string {
	committedLines := strings.Split(string(committed), "\n")
	actualLines := strings.Split(string(actual), "\n")
	for index := 0; index < len(committedLines) || index < len(actualLines); index++ {
		var left, right string
		if index < len(committedLines) {
			left = committedLines[index]
		}
		if index < len(actualLines) {
			right = actualLines[index]
		}
		if left != right {
			return fmt.Sprintf("第 %d 行，提交的是 %q，当前是 %q", index+1, strings.TrimSpace(left), strings.TrimSpace(right))
		}
	}
	return "内容相同"
}

var (
	// sampleUUIDPattern 匹配字符串中出现的每一个 UUID，包括嵌在路径里的（例如播放预检的音频地址）。
	sampleUUIDPattern = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
	sampleTimePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$`)
	// sampleDigestPattern 匹配整个字符串是 SHA-256 十六进制摘要的值（问题的依据令牌）：依据含 UUID 与时间，摘要每次运行都不同。
	sampleDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// encodeAPISample 把响应写成 {"status":…, "body":…}：用 UseNumber 保留数字原样，规范化 UUID、时间与依据令牌，
// 按键排序、两空格缩进、末尾换行，使重复运行得到完全相同的字节。
func encodeAPISample(t *testing.T, name string, status int, body []byte, firstUUIDs ...string) []byte {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var parsed any
	if err := decoder.Decode(&parsed); err != nil {
		t.Fatalf("sample %s: response is not JSON: %v: %s", name, err, body)
	}
	if _, err := decoder.Token(); err != io.EOF {
		t.Fatalf("sample %s: response has trailing data: %s", name, body)
	}
	if name == "system/backup-upload-started" {
		// 上传会话使用随机、不透明的 Base32 ID。
		parsed.(map[string]any)["id"] = "AAAAAAAAAAAAAAAAAAAAAAAAAA"
	}
	normalizeUploadSample(name, parsed)
	if name == "errors/library-folder-permission-denied" {
		details := parsed.(map[string]any)["error"].(map[string]any)["details"].(map[string]any)
		details["uid"], details["gid"] = "1000", "1000"
	}
	normalizePluginFileIDSample(name, parsed)
	normalizer := newSampleNormalizer()
	for _, id := range firstUUIDs {
		normalizer.collect(id)
	}
	normalizer.collect(parsed)
	normalizer.finalize()
	var output bytes.Buffer
	encoder := json.NewEncoder(&output)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(map[string]any{"status": status, "body": normalizer.replace(parsed)}); err != nil {
		t.Fatalf("sample %s: encode: %v", name, err)
	}
	return output.Bytes()
}

func normalizePluginFileIDSample(name string, body any) {
	digest := strings.Repeat("a", 64)
	switch name {
	case fileIDPluginSamples + "/preview":
		preview := body.(map[string]any)
		preview["preview_token"] = "synthetic-file-id-preview-token"
		preview["sha256"] = digest
	case fileIDPluginSamples + "/list":
		for _, item := range body.(map[string]any)["items"].([]any) {
			item.(map[string]any)["sha256"] = digest
		}
	}
}

func normalizeUploadSample(name string, body any) {
	if !strings.HasPrefix(name, "library-uploads/") {
		return
	}
	fields, _ := body.(map[string]any)
	items, _ := fields["items"].([]any)
	for _, item := range items {
		row, _ := item.(map[string]any)
		if name == "library-uploads/targets" {
			if path, ok := row["path"].(string); ok && filepath.IsAbs(path) {
				row["path"] = "/music/" + filepath.Base(path)
			}
			if available, ok := row["available_bytes"].(json.Number); ok {
				if size, err := available.Int64(); err == nil && size > 0 {
					row["available_bytes"] = json.Number("8589934592")
				}
			}
		}
		normalizeUploadBatchTimes(row)
	}
	normalizeUploadBatchTimes(fields)
}

func normalizeUploadBatchTimes(batch map[string]any) {
	// 结束批次时在同一语句取两次时间，归一化该语句内的时差。
	if finished, ok := batch["finished_at"].(string); ok {
		if _, ok := batch["updated_at"].(string); ok {
			batch["updated_at"] = finished
		}
	}
}

// sampleNormalizer 把随机 UUID 替换为按首次出现顺序编号的固定值，把时间替换为按先后顺序逐秒递增的固定值：
// 相同的值得到相同的替换，先后关系保留，具体的随机值与墙钟时间不进入样本。
type sampleNormalizer struct {
	uuidOrder []string
	uuids     map[string]string
	instants  map[int64]string
	digests   map[string]string
}

func newSampleNormalizer() *sampleNormalizer {
	return &sampleNormalizer{uuids: map[string]string{}, instants: map[int64]string{}, digests: map[string]string{}}
}

func (normalizer *sampleNormalizer) collect(value any) {
	switch typed := value.(type) {
	case map[string]any:
		for _, key := range sortedKeys(typed) {
			if len(key) == 36 && sampleUUIDPattern.MatchString(key) {
				normalizer.collect(key)
			}
			normalizer.collect(typed[key])
		}
	case []any:
		for _, item := range typed {
			normalizer.collect(item)
		}
	case string:
		for _, found := range sampleUUIDPattern.FindAllString(typed, -1) {
			lower := strings.ToLower(found)
			if _, seen := normalizer.uuids[lower]; !seen {
				normalizer.uuids[lower] = ""
				normalizer.uuidOrder = append(normalizer.uuidOrder, lower)
			}
		}
		if sampleTimePattern.MatchString(typed) {
			if parsed, err := time.Parse(time.RFC3339Nano, typed); err == nil {
				normalizer.instants[parsed.UnixNano()] = ""
			}
		}
		if sampleDigestPattern.MatchString(typed) {
			if _, seen := normalizer.digests[typed]; !seen {
				normalizer.digests[typed] = fmt.Sprintf("%064d", len(normalizer.digests)+1)
			}
		}
	}
}

func (normalizer *sampleNormalizer) finalize() {
	for index, original := range normalizer.uuidOrder {
		normalizer.uuids[original] = fmt.Sprintf("00000000-0000-4000-8000-%012d", index+1)
	}
	instants := make([]int64, 0, len(normalizer.instants))
	for instant := range normalizer.instants {
		instants = append(instants, instant)
	}
	sort.Slice(instants, func(left, right int) bool { return instants[left] < instants[right] })
	base := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	for rank, instant := range instants {
		normalizer.instants[instant] = base.Add(time.Duration(rank) * time.Second).Format("2006-01-02T15:04:05Z")
	}
}

func (normalizer *sampleNormalizer) replace(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, item := range typed {
			if normalized, exists := normalizer.uuids[strings.ToLower(key)]; exists {
				key = normalized
			}
			result[key] = normalizer.replace(item)
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for index, item := range typed {
			result[index] = normalizer.replace(item)
		}
		return result
	case string:
		if sampleTimePattern.MatchString(typed) {
			if parsed, err := time.Parse(time.RFC3339Nano, typed); err == nil {
				return normalizer.instants[parsed.UnixNano()]
			}
		}
		if digest, isDigest := normalizer.digests[typed]; isDigest {
			return digest
		}
		return sampleUUIDPattern.ReplaceAllStringFunc(typed, func(found string) string {
			return normalizer.uuids[strings.ToLower(found)]
		})
	}
	return value
}

// isPersonalAPISample 将独立样本套件隔离，更新旧样本不能删除新能力的证据。
func isPersonalAPISample(name string) bool {
	return strings.HasPrefix(name, "favorites/") || strings.HasPrefix(name, "ratings/") ||
		strings.HasPrefix(name, "playlists/") || strings.HasPrefix(name, "errors/personal-") ||
		strings.HasPrefix(name, "errors/rating-")
}

func recordProvenanceSamples(t *testing.T, samples *apiSampleRecorder) {
	t.Helper()
	f := newConfiguredCorrectionGroupFixture(t)
	const directory = "合成专辑 (黑胶版)"
	release, track := seedCorrectionRelease(t, f.application, f.rootID, directory, "合成专辑 (黑胶版)")
	mustExec(t, f.application, `UPDATE tracks SET scan_tags='{"comments":[{"key":"COMMENT","value":"黑胶版"}]}' WHERE id=$1`, track)
	projectCorrections(t, f.application, release)
	run, item := claimCorrection(t, f.writer)
	completeCorrection(t, f, run, f.batch(t, "model"), item, curation.FillField{Target: release, Field: "edition", Value: "黑胶版", Source: curation.FillCitation{File: item.Releases[0].Files[0].ID, Tag: "COMMENT", Quote: "黑胶版"}})
	f.apply(t, release, "musicbrainz", "", map[string]any{"label": "合成唱片", "edition": "外部版本", "barcode": "1234567890123"})
	mustExec(t, f.application, `WITH snap AS (INSERT INTO external_snapshots(source,entity_type,entity_id,request,body,fetched_at)
 VALUES('musicbrainz','release',$2,'/synthetic',jsonb_build_object('label','合成唱片','barcode','1234567890123','disambiguation','外部版本'),now()) RETURNING id)
 UPDATE release_external_values SET snapshot_id=snap.id FROM snap WHERE release_id=$1 AND source='musicbrainz'`, release, uuid.New())
	mustExec(t, f.application, `UPDATE releases SET barcode='9876543210123' WHERE id=$1`, release)
	_, revision, _ := f.state(t, release)
	f.correct(t, release, int(revision), map[string]any{"year": setChange(1998)})
	samples.record("releases/get-provenance", f.application.request(t, http.MethodGet, "/api/v1/releases/"+release, nil, &f.ordinary, nil), http.StatusOK)
	samples.record("releases/evidence-provenance", f.application.request(t, http.MethodGet, "/api/v1/releases/"+release+"/evidence", nil, &f.admin, nil), http.StatusOK)
}
