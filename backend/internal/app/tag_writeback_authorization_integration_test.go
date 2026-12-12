package app

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
	"github.com/qlqq/roomusic/backend/internal/steward/token"
)

func TestPostgreSQLTagWritebackAuthorization(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin, member := app.createUser(t, "admin"), app.createUser(t, "user")
	dir := createLibraryDirectory(t, app, "写入目录")
	id := createRoot(t, app, admin, dir, "writeback-root")
	other := createRoot(t, app, admin, createLibraryDirectory(t, app, "其他目录"), "other-root")
	const base = "/api/v1/library-roots"
	path := base + "/" + id + "/tag-writeback"
	assertEnabled := func(want bool) {
		t.Helper()
		response := app.request(t, http.MethodGet, base, nil, &admin, nil)
		items := decodeJSONMap(t, response)["items"].([]any)
		if len(items) != 2 {
			t.Fatalf("目录数 %d", len(items))
		}
		for _, raw := range items {
			item := raw.(map[string]any)
			if item["tag_writeback_enabled"] != (want && item["id"] == id) {
				t.Fatalf("目录授权错误 %v", item)
			}
		}
	}
	assertEnabled(false)
	for _, body := range []string{`{}`, `{"enabled":null}`, `{"enabled":1}`, `{"enabled":"true"}`, `{"enabled":true,"enabled":false}`, `{"enabled":true,"extra":0}`, `{"enabled":true}{}`} {
		requireAPIError(t, personalRaw(app, http.MethodPut, path, body, &admin, nil), 400, "invalid_input")
	}
	valid := json.RawMessage(`{"enabled":true}`)
	requireAPIError(t, app.request(t, http.MethodPut, path, valid, nil, nil), 401, "unauthorized")
	requireAPIError(t, app.request(t, http.MethodPut, path, valid, &member, nil), 403, "forbidden")
	requireAPIError(t, app.request(t, http.MethodPut, path, valid, &admin, map[string]string{"Origin": "https://other.example"}), 403, "origin_forbidden")
	_, bearer, err := token.NewStore(app.database, nil).Issue(t.Context(), admin.id, token.IssueInput{Name: "合成读写令牌", Scope: token.ScopeReadWrite})
	if err != nil {
		t.Fatal(err)
	}
	requireAPIError(t, app.request(t, http.MethodPut, path, valid, nil, map[string]string{"Authorization": "Bearer " + bearer}), 401, "unauthorized")
	if apitools.ClassifyRoute(http.MethodPut, path, "PUT /api/v1/library-roots/{id}/tag-writeback").Exclusion == "" {
		t.Fatal("管家通用接口允许设置授权")
	}
	assertEnabled(false)
	for _, enabled := range []bool{true, false} {
		response := app.request(t, http.MethodPut, path, map[string]bool{"enabled": enabled}, &admin, nil)
		if response.Code != 200 || decodeJSONMap(t, response)["enabled"] != enabled {
			t.Fatalf("授权 HTTP %d %s", response.Code, response.Body.String())
		}
		assertEnabled(enabled)
	}
	mustExec(t, app, `UPDATE library_roots SET status='disabled' WHERE id=$1`, other)
	requireAPIError(t, app.request(t, http.MethodPut, base+"/"+other+"/tag-writeback", valid, &admin, nil), 409, "root_disabled")
	if err := os.Chmod(dir, 0555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	if writable, _, _ := library.ProbeTarget(dir); writable {
		mustExec(t, app, `UPDATE library_roots SET path=path||'/unwritable' WHERE id=$1`, id)
	}
	requireAPIError(t, app.request(t, http.MethodPut, path, valid, &admin, nil), 409, "root_unwritable")
	assertEnabled(false)
}
