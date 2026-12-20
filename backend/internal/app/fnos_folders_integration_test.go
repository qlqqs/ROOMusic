package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/playback"
)

func TestPostgreSQLFnosBrowseRootsHTTP(t *testing.T) {
	t.Setenv("ROOMUSIC_BROWSE_ROOTS_FILE", "")
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	base, err := filepath.EvalSymlinks(app.allowedRoot)
	if err != nil {
		t.Fatal(err)
	}
	request := func(path string) library.FolderListing {
		t.Helper()
		response := app.request(t, http.MethodGet, "/api/v1/library-folders?path="+url.QueryEscape(path), nil, &admin, nil)
		var listing library.FolderListing
		if response.Code != http.StatusOK || !strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("浏览响应 %d：%s", response.Code, response.Body)
		}
		if err := json.Unmarshal(response.Body.Bytes(), &listing); err != nil {
			t.Fatal(err)
		}
		if listing.Path != "/" || listing.Selectable || listing.CanGoUp || listing.Parent != nil || listing.Items == nil {
			t.Fatalf("根列表状态错误：%+v", listing)
		}
		return listing
	}

	mounts := request("/")
	for _, item := range mounts.Items {
		if item.Path != "/"+item.Name {
			t.Fatalf("未配置时首层应显示挂载点名称：%+v", item)
		}
	}
	share := filepath.Join(base, "Music Share")
	authorized := filepath.Join(base, "Authorized Folder")
	for _, path := range []string{share, authorized} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	listFile := filepath.Join(base, "browse_roots")
	t.Setenv("ROOMUSIC_BROWSE_ROOTS_FILE", listFile)
	if got := request("/"); len(got.Items) != 0 || got.Truncated {
		t.Fatalf("列表文件缺失时应返回空列表：%+v", got)
	}
	write := func(lines ...string) {
		t.Helper()
		if err := os.WriteFile(listFile, []byte(strings.Join(lines, "\n")), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("", "relative", share, authorized+"/", filepath.Join(base, "missing"))
	want := []library.FolderItem{{Name: share, Path: share, Selectable: true}}
	if got := request("/"); !reflect.DeepEqual(got.Items, want) || got.Truncated {
		t.Fatalf("预期仅列出共享目录，实际 %+v", got)
	}
	write(authorized)
	want = []library.FolderItem{{Name: authorized, Path: authorized, Selectable: true}}
	if got := request("/"); !reflect.DeepEqual(got.Items, want) || got.Truncated {
		t.Fatalf("修改授权列表后应在下一次请求生效，实际 %+v", got)
	}

	paths := []string{authorized}
	for index := range 2000 {
		path := filepath.Join(base, fmt.Sprintf("folder-%04d", index))
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	write(paths...)
	got := request("/")
	if !got.Truncated || len(got.Items) != 2000 || got.Items[0] != want[0] || got.Items[1999].Path != paths[1999] {
		t.Fatalf("首层应截断到 2000 个条目，实际条目数 %d，truncated = %t", len(got.Items), got.Truncated)
	}
	t.Setenv("ROOMUSIC_BROWSE_ROOTS_FILE", "")
	if got := request("/"); !reflect.DeepEqual(got, mounts) {
		t.Fatalf("取消配置后应恢复挂载点列表，实际 %+v，预期 %+v", got, mounts)
	}
}

func TestPostgreSQLFnosFolderPermissionHTTP(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("此用例需要普通用户触发读取目录权限错误")
	}
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	denied := filepath.Join(app.allowedRoot, "unreadable")
	if err := os.Mkdir(denied, 0000); err != nil {
		t.Fatal(err)
	}
	listFile := filepath.Join(app.allowedRoot, "browse_roots")
	writeFnosBrowseRoots(t, listFile, app.allowedRoot)
	for _, tc := range []struct{ name, file, deployment string }{
		{name: "普通部署"},
		{name: "飞牛部署", file: listFile, deployment: "fnos"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ROOMUSIC_BROWSE_ROOTS_FILE", tc.file)
			response := app.request(t, http.MethodGet, "/api/v1/library-folders?path="+url.QueryEscape(denied), nil, &admin, nil)
			requireAPIError(t, response, http.StatusBadRequest, "library_folder_permission_denied")
			var body httpserver.APIError
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{"uid": strconv.Itoa(os.Geteuid()), "gid": strconv.Itoa(os.Getegid())}
			if tc.deployment != "" {
				want["deployment"] = tc.deployment
			}
			if !reflect.DeepEqual(body.Error.Details, want) {
				t.Fatalf("权限错误 details = %v，预期 %v", body.Error.Details, want)
			}
		})
	}
}

func TestPostgreSQLFnosAuthorizedFoldersHTTP(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	root := createLibraryDirectory(t, app, "music")
	child := createLibraryDirectory(t, app, "music/album")
	outside := createLibraryDirectory(t, app, "music-other")
	destination := createLibraryDirectory(t, app, "destination")
	listFile := filepath.Join(app.allowedRoot, "browse_roots")
	t.Setenv("ROOMUSIC_BROWSE_ROOTS_FILE", listFile)
	writeFnosBrowseRoots(t, listFile, root, destination)

	browse := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		return app.request(t, http.MethodGet, "/api/v1/library-folders?path="+url.QueryEscape(path), nil, &admin, nil)
	}
	requireAPIError(t, browse(outside), http.StatusBadRequest, "invalid_library_path")
	for _, entry := range []struct{ path, parent string }{{root, "/"}, {child, root}} {
		response := browse(entry.path)
		if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("浏览 %q 得到 %d：%s", entry.path, response.Code, response.Body)
		}
		var listing library.FolderListing
		if err := json.Unmarshal(response.Body.Bytes(), &listing); err != nil {
			t.Fatal(err)
		}
		if listing.Path != entry.path || listing.Parent == nil || *listing.Parent != entry.parent || !listing.CanGoUp || listing.Deployment != "fnos" {
			t.Fatalf("浏览 %q 应允许返回 %q，实际 %+v", entry.path, entry.parent, listing)
		}
	}

	rejected := app.request(t, http.MethodPost, "/api/v1/library-roots", map[string]string{"path": outside}, &admin, idempotencyHeader("register-outside"))
	requireAPIError(t, rejected, http.StatusBadRequest, "invalid_library_path")
	rootID := createRoot(t, app, admin, root, "register-authorized")
	requireAPIError(t, relocateRootRequest(t, app, admin, rootID, outside, 1, "relocate-outside"), http.StatusBadRequest, "invalid_library_path")
	moved := relocateRootRequest(t, app, admin, rootID, destination, 1, "relocate-authorized")
	requireRelocatedRoot(t, moved, rootID, destination, "active", 2, []string{})
}

func TestPostgreSQLFnosAuthorizationRevokedAndRestoredHTTP(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	root := createLibraryDirectory(t, app, "music")
	other := createLibraryDirectory(t, app, "other")
	listFile := filepath.Join(app.allowedRoot, "browse_roots")
	t.Setenv("ROOMUSIC_BROWSE_ROOTS_FILE", listFile)
	writeFnosBrowseRoots(t, listFile, root, other)
	rootID := createRoot(t, app, admin, root, "register-playable")
	const trackName = "song.flac"
	audio := streamFixtureBytes(t, "flac-16-44100.flac")
	if err := os.WriteFile(filepath.Join(root, trackName), audio, 0600); err != nil {
		t.Fatal(err)
	}
	scanTheLibrary(t, app, &admin)
	var trackID string
	if err := app.database.QueryRow(`SELECT id::text FROM tracks WHERE source_root_id=$1 AND relative_path=$2`, rootID, trackName).Scan(&trackID); err != nil {
		t.Fatalf("读取扫描入库的曲目：%v", err)
	}
	// 播放区与 Subsonic 共用播放服务的来源核对，授权名单由 library 按同一环境变量读取。
	sources := playback.NewService(app.database, nil)
	assertAudio := func() {
		t.Helper()
		opened, err := sources.OpenSource(t.Context(), trackID)
		if err != nil {
			t.Fatalf("打开源音频：%v", err)
		}
		defer opened.File.Close()
		got, err := io.ReadAll(opened.File)
		if err != nil || !bytes.Equal(got, audio) {
			t.Fatalf("读到 %d 字节（错误 %v），预期完整源音频", len(got), err)
		}
	}
	assertAudio()

	writeFnosBrowseRoots(t, listFile, other)
	started := app.request(t, http.MethodPost, "/api/v1/scans", nil, &admin, nil)
	if started.Code != http.StatusAccepted {
		t.Fatalf("撤销授权后启动扫描返回 %d：%s", started.Code, started.Body)
	}
	scanID := decodeJSONMap(t, started)["id"].(string)
	if status := waitForScanToFinish(t, app, scanID); status != "incomplete" {
		t.Fatalf("撤销授权后扫描状态 = %q，预期 incomplete", status)
	}
	diagnostics := app.request(t, http.MethodGet, "/api/v1/scans/"+scanID+"/diagnostics", nil, &admin, nil)
	if diagnostics.Code != http.StatusOK {
		t.Fatalf("读取扫描诊断返回 %d：%s", diagnostics.Code, diagnostics.Body)
	}
	var report struct {
		Items []struct{ Kind string }
	}
	if err := json.Unmarshal(diagnostics.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	unavailable := false
	for _, item := range report.Items {
		if item.Kind == "root_unavailable" {
			unavailable = true
			break
		}
	}
	if !unavailable {
		t.Fatalf("扫描诊断缺少 root_unavailable：%s", diagnostics.Body)
	}
	if opened, err := sources.OpenSource(t.Context(), trackID); !errors.Is(err, playback.ErrSourceUnavailable) {
		if opened != nil {
			opened.File.Close()
		}
		t.Fatalf("撤销授权后打开源音频：%v，预期 ErrSourceUnavailable", err)
	}

	writeFnosBrowseRoots(t, listFile, root, other)
	assertAudio()
	scanTheLibrary(t, app, &admin)
}

func writeFnosBrowseRoots(t *testing.T, file string, roots ...string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(strings.Join(roots, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}
