package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/library/upload"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/steward/token"
)

const uploadTokenAPI = "/api/v1/me/steward/tokens"

func TestPostgreSQLAdminMusicUploadBearer(t *testing.T) {
	f := newUploadIntegration(t)
	base, root := f.addRoot("token-library")
	const title = "Bearer Upload"
	audio := uploadTestAudio(t, 71, title)
	for _, scope := range []token.Scope{token.ScopeUpload, token.ScopeReadWrite} {
		t.Run(string(scope), func(t *testing.T) {
			name := "合成上传令牌 " + string(scope)
			id, plain := issueUploadTestToken(t, f.app, f.admin, scope, name)
			headers := map[string]string{"Authorization": "Bearer " + plain}
			call := func(method, path string, body any) *httptest.ResponseRecorder {
				t.Helper()
				return uploadRequestWithHeaders(t, f.app, method, path, body, headers)
			}

			targets := requireUploadJSON[uploadTargets](t, call(http.MethodGet, uploadAPI+"/targets", nil), http.StatusOK)
			if len(targets.Items) != 1 || targets.Items[0].RootID != root || !targets.Items[0].Writable {
				t.Fatalf("令牌应能读取可写上传目标：%+v", targets.Items)
			}
			folder := string(scope)
			relative := folder + "/01.flac"
			manifest := uploadManifest(root, folder, relative, len(audio))
			created := requireUploadJSON[upload.Batch](t, call(http.MethodPost, uploadAPI, manifest), http.StatusCreated)
			requireUploadTokenName(t, created.BatchInfo, name)
			if count := countRows(t, f.app, "SELECT count(*) FROM upload_batches WHERE id=$1 AND token_id=$2 AND created_by=$3", created.ID, id, f.admin.id); count != 1 {
				t.Fatal("批次应记录令牌标识与令牌所属管理员")
			}
			file := created.Folders[0].Files[0]
			url := uploadFileURL(created.ID, file.ID)
			first := requireUploadJSON[upload.File](t, call(http.MethodPut, url+"?offset=0", audio[:10]), http.StatusOK)
			if first.State != "pending" || first.Received != 10 {
				t.Fatalf("首块应接收 10 字节：%+v", first)
			}
			requireUploadAbsent(t, filepath.Join(base, relative))
			conflict := call(http.MethodPut, url+"?offset=0", audio[10:])
			requireAPIError(t, conflict, http.StatusConflict, "offset_conflict")
			offset := requireUploadJSON[httpserver.APIError](t, conflict, http.StatusConflict).Error.Details["offset"]
			if offset != "10" {
				t.Fatalf("续传偏移应为 10，得到 %q", offset)
			}
			last := requireUploadJSON[upload.File](t, call(http.MethodPut, url+"?offset="+offset, audio[10:]), http.StatusOK)
			if last.State != "published" || last.Received != int64(len(audio)) {
				t.Fatalf("末块应发布完整文件：%+v", last)
			}
			requireUploadBytes(t, filepath.Join(base, relative), audio)

			batchURL := uploadAPI + "/" + created.ID
			finished := requireUploadJSON[upload.Batch](t, call(http.MethodGet, batchURL, nil), http.StatusOK)
			if finished.Status != "finished" || finished.ScanID == nil || finished.Folders[0].Files[0].State != "published" {
				t.Fatalf("应取得已发布并关联扫描的批次：%+v", finished)
			}
			requireUploadTokenName(t, finished.BatchInfo, name)
			if status := waitForScanToFinish(t, f.app, *finished.ScanID); status != "succeeded" {
				t.Fatalf("上传扫描状态为 %q，期望 succeeded", status)
			}
			finished = requireUploadJSON[upload.Batch](t, call(http.MethodGet, batchURL, nil), http.StatusOK)
			if finished.ScanStatus == nil || *finished.ScanStatus != "succeeded" {
				t.Fatalf("批次应返回成功的扫描状态：%+v", finished.BatchInfo)
			}
			if count := countRows(t, f.app, "SELECT count(*) FROM tracks WHERE source_root_id=$1 AND relative_path=$2 AND title=$3 AND source_status='present'", root, relative, title); count != 1 {
				t.Fatalf("上传曲目应已入库，得到 %d 首", count)
			}
			recent := requireUploadJSON[upload.RecentPage](t, call(http.MethodGet, uploadAPI, nil), http.StatusOK)
			if len(recent.Items) == 0 || recent.Items[0].ID != created.ID || recent.Items[0].TrackCount != 1 {
				t.Fatalf("最近上传应返回刚完成的令牌批次：%+v", recent.Items)
			}
			requireUploadTokenName(t, recent.Items[0].BatchInfo, name)

			revoked := f.call(http.MethodDelete, uploadTokenAPI+"/"+id, nil)
			if revoked.Code != http.StatusNoContent {
				t.Fatalf("吊销令牌得到 HTTP %d，期望 204", revoked.Code)
			}
			requireUploadBearerChallenge(t, call(http.MethodGet, batchURL, nil))
			requireUploadTokenName(t, f.get(created.ID).BatchInfo, name)
			recent = requireUploadJSON[upload.RecentPage](t, f.call(http.MethodGet, uploadAPI, nil), http.StatusOK)
			if len(recent.Items) == 0 || recent.Items[0].ID != created.ID {
				t.Fatalf("吊销后最近上传应保留该批次：%+v", recent.Items)
			}
			requireUploadTokenName(t, recent.Items[0].BatchInfo, name)
		})
	}
}

func TestPostgreSQLAdminMusicUploadBearerAuthorization(t *testing.T) {
	f := newUploadIntegration(t)
	_, root := f.addRoot("auth-library")
	member := f.app.createUser(t, "user")
	_, read := issueUploadTestToken(t, f.app, f.admin, token.ScopeRead, "只读")
	_, memberWrite := issueUploadTestToken(t, f.app, member, token.ScopeReadWrite, "成员读写")
	expiredID, expired := issueUploadTestToken(t, f.app, f.admin, token.ScopeUpload, "已过期")
	mustExec(t, f.app, "UPDATE steward_access_tokens SET expires_at=now()-interval '1 second' WHERE id=$1", expiredID)
	_, adminUpload := issueUploadTestToken(t, f.app, f.admin, token.ScopeUpload, "仅上传")

	for _, tc := range []struct{ name, plain string }{
		{"admin-read", read},
		{"member-read-write", memberWrite},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := uploadRequestWithHeaders(t, f.app, http.MethodGet, uploadAPI+"/targets", nil,
				map[string]string{"Authorization": "Bearer " + tc.plain})
			requireAPIError(t, response, http.StatusForbidden, "forbidden")
		})
	}
	for _, tc := range []struct{ name, authorization string }{
		{"empty-authorization", ""},
		{"missing-token", "Bearer"},
		{"wrong-scheme", "Basic synthetic"},
		{"unknown-token", "Bearer " + token.Generate()},
		{"expired-token", "Bearer " + expired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 有效的管理员会话不能替代 Authorization 头里的无效令牌。
			response := uploadRequestWithHeaders(t, f.app, http.MethodGet, uploadAPI+"/targets", nil, map[string]string{
				"Authorization": tc.authorization,
				"Cookie":        (&http.Cookie{Name: identity.SessionCookieName, Value: f.admin.token}).String(),
			})
			requireUploadBearerChallenge(t, response)
		})
	}
	for _, endpoint := range []struct{ method, path string }{
		{http.MethodGet, uploadAPI + "/targets"},
		{http.MethodPost, "/api/v1/mcp"},
	} {
		response := uploadRequestWithHeaders(t, f.app, endpoint.method, endpoint.path, nil, map[string]string{
			"Authorization": "Bearer " + adminUpload,
			"Origin":        "http://untrusted.invalid",
		})
		requireAPIError(t, response, http.StatusForbidden, "origin_forbidden")
	}

	manifest := uploadManifest(root, "", "web.flac", 4)
	cookie := (&http.Cookie{Name: identity.SessionCookieName, Value: f.admin.token}).String()
	for _, tc := range []struct{ origin, code string }{
		{"", "origin_required"},
		{"http://untrusted.invalid", "origin_forbidden"},
	} {
		headers := map[string]string{"Cookie": cookie}
		if tc.origin != "" {
			headers["Origin"] = tc.origin
		}
		response := uploadRequestWithHeaders(t, f.app, http.MethodPost, uploadAPI, manifest, headers)
		requireAPIError(t, response, http.StatusForbidden, tc.code)
	}
	created := f.create(manifest)
	requireUploadTokenName(t, created.BatchInfo, "")
	requireUploadTokenName(t, f.get(created.ID).BatchInfo, "")
	recent := requireUploadJSON[upload.RecentPage](t, f.call(http.MethodGet, uploadAPI, nil), http.StatusOK)
	if len(recent.Items) != 1 || recent.Items[0].ID != created.ID {
		t.Fatalf("最近上传应只有同源会话创建的批次：%+v", recent.Items)
	}
	requireUploadTokenName(t, recent.Items[0].BatchInfo, "")
}

func TestPostgreSQLAdminMusicUploadBearerSharesMCPThrottle(t *testing.T) {
	f := newUploadIntegration(t)
	_, valid := issueUploadTestToken(t, f.app, f.admin, token.ScopeReadWrite, "合成读写")
	invalid := "Bearer " + token.Generate()
	uploads := func(authorization string) *httptest.ResponseRecorder {
		return uploadRequestWithHeaders(t, f.app, http.MethodGet, uploadAPI+"/targets", nil, map[string]string{"Authorization": authorization})
	}
	mcp := func(authorization string) *httptest.ResponseRecorder {
		return uploadRequestWithHeaders(t, f.app, http.MethodPost, "/api/v1/mcp", map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{},
		}, map[string]string{
			"Authorization":        authorization,
			"Accept":               "application/json, text/event-stream",
			"MCP-Protocol-Version": "2025-11-25",
		})
	}
	for range 14 {
		requireUploadBearerChallenge(t, uploads(invalid))
		requireUploadBearerChallenge(t, mcp(invalid))
	}
	requireUploadBearerChallenge(t, uploads(invalid))
	requireAPIError(t, mcp(invalid), http.StatusTooManyRequests, "too_many_attempts")
	for _, response := range []*httptest.ResponseRecorder{uploads("Bearer " + valid), mcp("Bearer " + valid)} {
		requireAPIError(t, response, http.StatusTooManyRequests, "too_many_attempts")
		seconds, err := strconv.Atoi(response.Header().Get("Retry-After"))
		if err != nil || seconds < 1 || seconds > 60 {
			t.Fatalf("Retry-After 应在 1–60 秒内，得到 %q", response.Header().Get("Retry-After"))
		}
	}
}

func issueUploadTestToken(t *testing.T, app *integrationTestApplication, user integrationTestUser, scope token.Scope, name string) (id, plaintext string) {
	t.Helper()
	response := app.request(t, http.MethodPost, uploadTokenAPI, map[string]any{"name": name, "scope": scope}, &user, nil)
	issued := requireUploadJSON[struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}](t, response, http.StatusCreated)
	if issued.ID == "" || issued.Token == "" {
		t.Fatal("签发响应缺少令牌标识或明文")
	}
	return issued.ID, issued.Token
}

func uploadRequestWithHeaders(t *testing.T, app *integrationTestApplication, method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	var contentType string
	switch payload := body.(type) {
	case nil:
	case []byte:
		reader, contentType = bytes.NewReader(payload), "application/octet-stream"
	default:
		data, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		reader, contentType = bytes.NewReader(data), "application/json"
	}
	request := httptest.NewRequest(method, path, reader)
	request.Host = "roomusic.test"
	request.Header.Set("X-Request-ID", sampleRequestID)
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	app.handler.ServeHTTP(response, request)
	return response
}

func requireUploadBearerChallenge(t *testing.T, response *httptest.ResponseRecorder) {
	t.Helper()
	requireAPIError(t, response, http.StatusUnauthorized, "unauthorized")
	if got := response.Header().Get("WWW-Authenticate"); got != "Bearer" {
		t.Fatalf("WWW-Authenticate 应为 Bearer，得到 %q", got)
	}
}

func requireUploadTokenName(t *testing.T, batch upload.BatchInfo, want string) {
	t.Helper()
	if want == "" {
		if batch.TokenName != nil {
			t.Fatalf("会话批次的 token_name 应为 null，得到 %q", *batch.TokenName)
		}
		return
	}
	if batch.TokenName == nil || *batch.TokenName != want {
		t.Fatalf("token_name 应为 %q，批次为 %+v", want, batch)
	}
}
