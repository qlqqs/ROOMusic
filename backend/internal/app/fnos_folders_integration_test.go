package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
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
	for _, tc := range []struct{ name, file, deployment string }{
		{name: "普通部署"},
		{name: "飞牛部署", file: filepath.Join(app.allowedRoot, "browse_roots"), deployment: "fnos"},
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
