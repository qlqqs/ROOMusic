package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
)

// artworkDatabase 只回答会话校验与封面关联两种查询，并分别计数。covers 是有关联的封面（ID → MIME 类型）。
type artworkDatabase struct {
	signedIn          bool
	covers            map[string]string
	sessions, lookups int
}

func (d *artworkDatabase) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *artworkDatabase) Driver() driver.Driver                        { return nil }
func (*artworkDatabase) Prepare(string) (driver.Stmt, error)            { return nil, errors.New("unused") }
func (*artworkDatabase) Begin() (driver.Tx, error)                      { return nil, errors.New("unused") }
func (*artworkDatabase) Close() error                                   { return nil }
func (d *artworkDatabase) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.Contains(query, "FROM sessions"):
		d.sessions++
		if d.signedIn {
			return &artworkRows{row: []driver.Value{"00000000-0000-4000-8000-000000000001", "listener", "user", nil}}, nil
		}
		return &artworkRows{}, nil
	case strings.Contains(query, "FROM release_artworks"):
		d.lookups++
		id := args[0].Value.(string)
		if mime, ok := d.covers[id]; ok {
			return &artworkRows{row: []driver.Value{id, mime}}, nil
		}
		return &artworkRows{}, nil
	}
	return nil, errors.New("unexpected query " + query)
}

type artworkRows struct{ row []driver.Value }

func (r *artworkRows) Columns() []string { return make([]string, len(r.row)) }
func (*artworkRows) Close() error        { return nil }
func (r *artworkRows) Next(dest []driver.Value) error {
	if r.row == nil {
		return io.EOF
	}
	copy(dest, r.row)
	r.row = nil
	return nil
}

type artworkFixture struct {
	database *artworkDatabase
	mux      *http.ServeMux
	store    *artwork.Store
	files    string
}

// newArtworkFixture 准备已登录的接口与两张封面：1100×550 的透明 PNG 和 80×40 的 GIF。
func newArtworkFixture(t *testing.T) (f artworkFixture, cover []byte, animated []byte) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 1100, 550))
	for x := range 1100 {
		for y := range 550 {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 90, A: uint8(x / 5)})
		}
	}
	var encoded, moving bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&moving, image.NewGray(image.Rect(0, 0, 80, 40)), nil); err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	f = artworkFixture{
		database: &artworkDatabase{signedIn: true, covers: map[string]string{"cover.png": "image/png", "moving.gif": "image/gif", "gone.png": "image/png"}},
		mux:      http.NewServeMux(), store: artwork.NewStore(directory), files: filepath.Join(directory, "artwork"),
	}
	if err := os.Mkdir(f.files, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"cover.png": encoded.Bytes(), "moving.gif": moving.Bytes()} {
		if err := os.WriteFile(filepath.Join(f.files, name), data, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	db := sql.OpenDB(f.database)
	t.Cleanup(func() { _ = db.Close() })
	New(db, identity.NewGuardWithSameHost(db), directory, nil).Register(f.mux)
	return f, encoded.Bytes(), moving.Bytes()
}

func (f artworkFixture) get(path, ifNoneMatch string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/api/v1/artworks/"+path, nil)
	request.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "synthetic-session-token"})
	if ifNoneMatch != "" {
		request.Header.Set("If-None-Match", ifNoneMatch)
	}
	response := httptest.NewRecorder()
	f.mux.ServeHTTP(response, request)
	return response
}

func requireArtwork(t *testing.T, response *httptest.ResponseRecorder, tag, mime string, data []byte) {
	t.Helper()
	if response.Code != http.StatusOK || !bytes.Equal(response.Body.Bytes(), data) {
		t.Fatalf("HTTP %d，%d 字节，期望 200 与 %d 字节", response.Code, response.Body.Len(), len(data))
	}
	if got := response.Header().Get("Content-Type"); got != mime {
		t.Errorf("Content-Type = %q，期望 %q", got, mime)
	}
	requireArtworkValidator(t, response, tag)
}

func requireArtworkValidator(t *testing.T, response *httptest.ResponseRecorder, tag string) {
	t.Helper()
	if got := response.Header().Get("ETag"); got != `"`+tag+`"` {
		t.Errorf("ETag = %s，期望 %q", got, tag)
	}
	if got := response.Header().Get("Cache-Control"); got != "private, no-cache" {
		t.Errorf("Cache-Control = %q", got)
	}
}

func requireArtworkUnchanged(t *testing.T, response *httptest.ResponseRecorder, tag string) {
	t.Helper()
	if response.Code != http.StatusNotModified || response.Body.Len() != 0 {
		t.Fatalf("HTTP %d，%d 字节，期望没有正文的 304", response.Code, response.Body.Len())
	}
	requireArtworkValidator(t, response, tag)
}

func requireArtworkError(t *testing.T, response *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var envelope httpserver.APIError
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil || response.Code != status || envelope.Error.Code != code {
		t.Fatalf("HTTP %d %s，期望 %d %s", response.Code, response.Body, status, code)
	}
	if response.Header().Get("ETag") != "" || response.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("错误响应带了封面的缓存头：%v", response.Header())
	}
}

func TestArtworkResourceServesEveryThumbnailSize(t *testing.T) {
	f, cover, animated := newArtworkFixture(t)
	for _, size := range []int{64, 128, 256, 512, 1024} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			response := f.get("cover.png?size="+strconv.Itoa(size), "")
			_, want, err := f.store.Thumbnail(t.Context(), artwork.Resource{ID: "cover.png", MIMEType: "image/png"}, size)
			if err != nil {
				t.Fatal(err)
			}
			requireArtwork(t, response, "cover.png-"+strconv.Itoa(size), "image/png", want)
			img, err := png.Decode(response.Body)
			if err != nil || img.Bounds().Size() != (image.Point{X: size, Y: size / 2}) {
				t.Errorf("期望 %d×%d 的 PNG，得到 %v", size, size/2, err)
			}
		})
	}
	// 不带 size 与改前一致：原图的字节与类型，校验值是资源 ID 本身。
	requireArtwork(t, f.get("cover.png", ""), "cover.png", "image/png", cover)
	// GIF 带档位时仍是原图（保留动画），校验值照样区分档位。
	requireArtwork(t, f.get("moving.gif?size=64", ""), "moving.gif-64", "image/gif", animated)
}

func TestArtworkResourceRejectsOtherSizes(t *testing.T) {
	f, _, _ := newArtworkFixture(t)
	for _, query := range []string{
		"size=", "size", "size=0", "size=-64", "size=1", "size=63", "size=65", "size=300", "size=1025", "size=2048", "size=abc", "size=128.0", "size=128px",
		"size=99999999999999999999", "size=128&size=128", "size=128&size=512", "size=128&size=",
	} {
		// 先于资源是否存在与校验值：不存在的封面、匹配的标签都不改变答复。
		for _, id := range []string{"cover.png", "missing.png"} {
			requireArtworkError(t, f.get(id+"?"+query, "*"), http.StatusBadRequest, "invalid_size")
		}
	}
	if f.database.lookups != 0 {
		t.Errorf("无效的尺寸仍查了 %d 次封面", f.database.lookups)
	}
	f.database.signedIn = false
	for _, query := range []string{"size=300", "size=128", ""} {
		requireArtworkError(t, f.get("cover.png?"+query, "*"), http.StatusUnauthorized, "unauthorized")
	}
}

func TestArtworkResourceAnswersNotModifiedWithoutLookup(t *testing.T) {
	f, cover, _ := newArtworkFixture(t)
	step := func(lookups int) {
		t.Helper()
		if f.database.lookups != lookups {
			t.Fatalf("共查了 %d 次封面，期望 %d 次", f.database.lookups, lookups)
		}
	}
	// 进程刚启动：没有记录，匹配的标签也要先查一次封面。
	requireArtworkUnchanged(t, f.get("cover.png?size=128", `"cover.png-128"`), "cover.png-128")
	step(1)
	// 之后同一封面的任何一档、任何匹配写法都不再查封面，会话每次都校验。
	sessions := f.database.sessions
	for _, tc := range []struct{ path, ifNoneMatch, tag string }{
		{"cover.png?size=128", `"cover.png-128"`, "cover.png-128"},
		{"cover.png?size=512", `W/"cover.png-512"`, "cover.png-512"},
		{"cover.png?size=512", `"other", "cover.png-512"`, "cover.png-512"},
		{"cover.png?size=64", "*", "cover.png-64"},
		{"cover.png", `"cover.png"`, "cover.png"},
	} {
		requireArtworkUnchanged(t, f.get(tc.path, tc.ifNoneMatch), tc.tag)
	}
	step(1)
	if got := f.database.sessions - sessions; got != 5 {
		t.Errorf("5 次请求校验了 %d 次会话", got)
	}
	// 别的档位或原图的标签不匹配，走正常的 200。
	requireArtwork(t, f.get("cover.png", `"cover.png-128"`), "cover.png", "image/png", cover)
	if response := f.get("cover.png?size=128", `"cover.png", "cover.png-512"`); response.Code != http.StatusOK {
		t.Errorf("其他档位的标签得到 HTTP %d", response.Code)
	}
	step(3)
	// 会话失效后，记得的封面也不再答复 304。
	f.database.signedIn = false
	requireArtworkError(t, f.get("cover.png?size=128", `"cover.png-128"`), http.StatusUnauthorized, "unauthorized")
	step(3)
}

func TestArtworkResourceReportsMissingCovers(t *testing.T) {
	f, _, _ := newArtworkFixture(t)
	for _, tc := range []struct{ path, ifNoneMatch string }{
		{"missing.png", ""}, {"missing.png?size=128", ""},
		{"missing.png", `"missing.png"`}, {"missing.png?size=128", `"missing.png-128"`}, {"missing.png?size=128", "*"},
		// 有关联但文件不见了。
		{"gone.png", ""}, {"gone.png?size=128", ""},
	} {
		requireArtworkError(t, f.get(tc.path, tc.ifNoneMatch), http.StatusNotFound, "not_found")
	}
	// 文件不见了但浏览器已有这一版：不读文件，仍是 304。
	requireArtworkUnchanged(t, f.get("gone.png?size=128", `"gone.png-128"`), "gone.png-128")
}
