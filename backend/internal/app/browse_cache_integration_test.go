package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/steward/token"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

// webAlbums 依次返回网页专辑页的标题，以及分页里的总数。
func webAlbums(t *testing.T, f *subsonicBrowseFixture) ([]string, int64) {
	t.Helper()
	var page releaseGroupListResponse
	getJSON(t, f.app, &f.admin, "/api/v1/release-groups?page_size=100", &page)
	var titles []string
	for _, item := range page.Items {
		titles = append(titles, item.Representative.Title)
	}
	return titles, page.Pagination.Total
}

func recentAlbums(t *testing.T, f *subsonicBrowseFixture) []string {
	t.Helper()
	var page releaseGroupListResponse
	getJSON(t, f.app, &f.admin, "/api/v1/release-groups/recently-added", &page)
	var titles []string
	for _, item := range page.Items {
		titles = append(titles, item.Representative.Title)
	}
	return titles
}

func subsonicAlbums(t *testing.T, f *subsonicBrowseFixture) []string {
	t.Helper()
	list := subsonicBrowseResult[protocol.AlbumList](t, f, "json", "getAlbumList2", "albumList2", "type", "alphabeticalByName", "size", "50")
	var titles []string
	for _, album := range list.Albums {
		titles = append(titles, album.Name)
	}
	return titles
}

func subsonicArtists(t *testing.T, f *subsonicBrowseFixture) []string {
	t.Helper()
	var names []string
	for _, index := range subsonicBrowseResult[protocol.Artists](t, f, "json", "getArtists", "artists").Indexes {
		for _, artist := range index.Artists {
			names = append(names, artist.Name)
		}
	}
	return names
}

// 小曲库写入后的第一次读取就要拿到新数据，用例里没有任何等待。每个入口都单独在一次写入之后第一个读取。
func TestPostgreSQLBrowseCacheReadAfterWrite(t *testing.T) {
	f := newSubsonicBrowseFixture(t)
	f.publish(t)
	entries := []struct {
		name, blue string
		read       func() []string
	}{
		{"网页专辑页", subsonicBlue, func() []string {
			titles, total := webAlbums(t, f)
			if int(total) != len(titles) {
				t.Errorf("总数 %d，列出 %d 张", total, len(titles))
			}
			return titles
		}},
		{"最近新增", subsonicBlue, func() []string { return recentAlbums(t, f) }},
		{"getAlbumList2", subsonicBlue, func() []string { return subsonicAlbums(t, f) }},
		{"getArtists", "Cedar Band", func() []string { return subsonicArtists(t, f) }},
	}
	for _, entry := range entries {
		if got := entry.read(); len(got) != 4 || !slices.Contains(got, entry.blue) {
			t.Fatalf("%s首次读取 %v", entry.name, got)
		}
	}

	const setStatus = `UPDATE tracks SET source_status=$2 WHERE id=$1`
	for _, entry := range entries {
		mustExec(t, f.app, setStatus, f.tracks["Blue Song"], "missing")
		if got := entry.read(); len(got) != 3 || slices.Contains(got, entry.blue) {
			t.Errorf("隐藏专辑后%s得到 %v", entry.name, got)
		}
		mustExec(t, f.app, setStatus, f.tracks["Blue Song"], "present")
		if got := entry.read(); len(got) != 4 || !slices.Contains(got, entry.blue) {
			t.Errorf("恢复专辑后%s得到 %v", entry.name, got)
		}
	}

	// 改标题会改变顺序，两个按标题排序的入口都要换到新位置。
	rename := func(title string) {
		t.Helper()
		mustExec(t, f.app, `UPDATE releases SET title=$2 WHERE id=$1`, f.albums[subsonicMaple].release, title)
		refreshFixtureLayers(t, f.app, f.albums[subsonicMaple].release)
	}
	rename("Aardvark Record")
	if got, _ := webAlbums(t, f); !slices.Equal(got, []string{"Aardvark Record", subsonicCue, subsonicBlue, subsonicZebra}) {
		t.Errorf("改标题后网页专辑页得到 %v", got)
	}
	rename("Zz Record")
	if got := subsonicAlbums(t, f); !slices.Equal(got, []string{subsonicCue, subsonicBlue, subsonicZebra, "Zz Record"}) {
		t.Errorf("改标题后 getAlbumList2 得到 %v", got)
	}

	// 扫描新增：每次扫描后换一个入口先读。
	for i, entry := range entries {
		title, artist := fmt.Sprintf("Fresh Record %d", i), fmt.Sprintf("Fresh Artist %d", i)
		writeSyntheticTrack(t, filepath.Join(f.app.allowedRoot, "subsonic-browse", fmt.Sprintf("fresh-%d", i), "01.flac"), byte(40+i),
			"TITLE=Fresh Song", "ALBUM="+title, "ARTIST="+artist, "ALBUMARTIST="+artist, "TRACKNUMBER=1")
		runScan(t, f.app, &f.admin)
		want := title
		if entry.name == "getArtists" {
			want = artist
		}
		if got := entry.read(); len(got) != 5+i || !slices.Contains(got, want) {
			t.Errorf("扫描新增后%s得到 %v，期望包含 %s", entry.name, got, want)
		}
	}
	if got := recentAlbums(t, f); len(got) != 8 || got[0] != "Fresh Record 3" {
		t.Errorf("最近新增得到 %v", got)
	}
}

// browseBuildTrace 统计整库重建的次数；重建语句是唯一一条打包全部曲目 ID 的查询。
type browseBuildTrace struct{ library atomic.Int32 }

func (p *browseBuildTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if strings.Contains(q.SQL, "representatives AS") && strings.Contains(q.SQL, "string_agg(uuid_send(t.id)") {
		p.library.Add(1)
	}
	return ctx
}
func (*browseBuildTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// 网页、Subsonic、管家工具共用一份缓存：一次目录版本只重建一次；停机后停在同一份旧缓存上。
func TestPostgreSQLBrowseCacheSharedAcrossEntrypoints(t *testing.T) {
	f := newSubsonicBrowseFixture(t)
	f.publish(t)
	trace := &browseBuildTrace{}
	conn, err := f.app.database.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var cfg *pgx.ConnConfig
	if err := conn.Raw(func(raw any) error {
		cfg = raw.(*stdlib.Conn).Conn().Config()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	cfg.Tracer = trace
	traced := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { traced.Close() })
	lifecycle, stop := context.WithCancel(context.Background())
	application := New(lifecycle, config.Server{DataDirectory: f.app.dataDirectory}, traced, testFrontend(),
		slog.New(slog.NewTextHandler(io.Discard, nil)), withPausedScanTimers, func(o *options) {
			o.pauseCatalogMaintenance, o.disableProgram, o.disableModel = true, true, true
		})
	t.Cleanup(func() {
		stop()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, join := range []func(context.Context) error{application.ShutdownSteward, application.WaitForZones, application.WaitForScanScheduler,
			application.WaitForScans, application.WaitForAnalysis, application.WaitForCurationProgram, application.WaitForCatalogMaintenance} {
			if err := join(ctx); err != nil {
				t.Error(err)
			}
		}
	})
	f.app.handler = application.Handler()

	_, plaintext := issueUploadTestToken(t, f.app, f.admin, token.ScopeRead, "合成只读令牌")
	steward := func() string {
		t.Helper()
		response := uploadRequestWithHeaders(t, f.app, http.MethodPost, "/api/v1/mcp", map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "list_albums", "arguments": map[string]any{}},
		}, map[string]string{
			"Authorization": "Bearer " + plaintext, "Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2025-11-25",
		})
		if response.Code != http.StatusOK || strings.Contains(response.Body.String(), `"isError":true`) {
			t.Fatalf("管家 list_albums：HTTP %d %s", response.Code, response.Body)
		}
		return response.Body.String()
	}
	readAll := func(name string, total int, builds int32) {
		t.Helper()
		if _, got := webAlbums(t, f); int(got) != total {
			t.Errorf("%s：网页总数 %d，期望 %d", name, got, total)
		}
		recentAlbums(t, f)
		subsonicAlbums(t, f)
		if body := steward(); !strings.Contains(body, fmt.Sprintf(`\"total\":%d`, total)) {
			t.Errorf("%s：管家列表总数不是 %d：%s", name, total, body)
		}
		if got := trace.library.Load(); got != builds {
			t.Errorf("%s：整库重建了 %d 次，期望 %d 次", name, got, builds)
		}
	}
	readAll("首次读取", 4, 1)
	readAll("目录未变", 4, 1)
	mustExec(t, f.app, `UPDATE tracks SET source_status='missing' WHERE id=$1`, f.tracks["Blue Song"])
	readAll("写入之后", 3, 2)

	// 停机后不再重建：立即用旧缓存，而不是等到一秒截止。Subsonic 此时因播放区已关闭而拒绝请求，不在这里核对。
	stop()
	mustExec(t, f.app, `UPDATE tracks SET source_status='present' WHERE id=$1`, f.tracks["Blue Song"])
	start := time.Now()
	if _, got := webAlbums(t, f); got != 3 {
		t.Errorf("停机后网页总数 %d，期望旧缓存的 3", got)
	}
	if body := steward(); !strings.Contains(body, `\"total\":3`) {
		t.Errorf("停机后管家列表总数不是 3：%s", body)
	}
	if waited := time.Since(start); waited >= time.Second {
		t.Errorf("停机后两次读取用了 %v，不应等待重建", waited)
	}
	if got := trace.library.Load(); got != 2 {
		t.Errorf("停机后整库重建了 %d 次，期望仍为 2 次", got)
	}
}
