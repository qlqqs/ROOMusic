package app

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/plugins"
	"github.com/qlqq/roomusic/backend/internal/plugins/runtime/runtimetest"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

const pluginAlbumSamples = "plugins/album"

func TestPostgreSQLPluginAlbumSourcesAndSamples(t *testing.T) {
	const other = "album-fixture"
	const nested = "plugin:track-nested-demo"
	const albumTitle = "潮线以北"
	const otherSearch = `{"total":3,"items":[
		{"external_id":"album-12","title":"潮线以北","artists":["纸屿"],"source_url":"https://fixture.example.org/albums/12"},
		{"external_id":"bad","title":"潮线以北","artists":["纸屿"],"source_url":"https://fixture.example.org/albums/bad","release_date":"June 2024"},
		{"external_id":"album-01","title":"潮线以北","artists":["纸屿"],"source_url":"https://fixture.example.org/albums/1"}
	]}`
	mock, err := upstreammock.New(upstreammock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/plugins/"+other+"/main/search" && r.URL.Query().Get("title") == albumTitle {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, otherSearch)
			return
		}
		mock.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	h := newPluginTestHost(t, server.URL)
	h.allowedRoot = h.dataDirectory
	ctx := curation.WithManualSourceActor(t.Context(), h.admin.id)
	nm, nw := examplePluginFiles(t, "track-nested-demo")
	h.install(t, nm, nw, sources.TrackSearch, sources.AlbumSearch, sources.AlbumTracks)
	h.enable(t, nested, true)
	om := plugins.Manifest{ID: other, Name: "示例专辑源", Author: "ROOMusic", Version: "1.0.0", ABI: plugins.ABIVersion,
		Upstreams: []plugins.Upstream{{ID: "main", BaseURL: "https://fixture.example.org"}}}
	ow := runtimetest.Build(t, filepath.Join(h.dataDirectory, "plugins"), "../../plugins/examples/lyrics-demo", "../plugins/testdata/album_response.go")
	h.install(t, om, ow, sources.AlbumSearch, sources.AlbumTracks)
	h.enable(t, "plugin:"+other, true)
	for _, cap := range []sources.Capability{sources.AlbumSearch, sources.AlbumTracks} {
		if ids := h.gate.PluginIDs(cap); !slices.Equal(ids, []string{nested, "plugin:" + other}) {
			t.Fatalf("%s 来源应保留登记顺序，实际 %v", cap, ids)
		}
	}
	samples := newAPISampleRecorder(t, h.integrationTestApplication)
	samples.scope = pluginAlbumSamples
	samples.forbid(h.admin.token)
	samples.record(pluginAlbumSamples+"/list", h.call(t, http.MethodGet, pluginAPIBase, nil, http.StatusOK), http.StatusOK)
	query := sources.AlbumQuery{Title: albumTitle, Artist: "纸屿"}
	for _, tc := range []struct {
		id   string
		want []string
	}{
		{nested, []string{"album-12"}},
		{"plugin:" + other, []string{"album-12", "album-01"}},
	} {
		finder, ok := h.gate.AlbumFinder(tc.id)
		if !ok {
			t.Fatalf("未登记 %s 的专辑能力", tc.id)
		}
		found, err := finder.SearchAlbums(ctx, query)
		if err != nil || len(found.Items) != len(tc.want) {
			t.Fatalf("%s 查询同名专辑结果为 %+v，错误 %v", tc.id, found, err)
		}
		for i, item := range found.Items {
			if item.Source != tc.id || item.ExternalID != tc.want[i] || item.Title != albumTitle {
				t.Errorf("%s 第 %d 个候选为 %+v，预期编号 %s", tc.id, i, item, tc.want[i])
			}
		}
	}
	samples.record(pluginAlbumSamples+"/dropped-items", h.call(t, http.MethodGet, pluginAPIBase, nil, http.StatusOK), http.StatusOK)
	samples.finish()

	finder, ok := h.gate.AlbumFinder(nested)
	if !ok {
		t.Fatal("未登记专辑档案的曲表能力")
	}
	release, err := sources.ReadAlbum(ctx, finder, "album-12", 2)
	if err != nil || !release.Complete || release.ID != "album-12" || release.TotalTracks != 12 ||
		release.SourceURL != "https://catalog.example.org/albums/album-12" || len(release.Media) != 2 {
		t.Fatalf("两页双碟曲表合并有误，实际 %+v，错误 %v", release, err)
	}
	for i, disc := range release.Media {
		if disc.Position != i+1 || disc.TrackCount != 6 || len(disc.Tracks) != 6 {
			t.Fatalf("第 %d 碟数量或位置有误：%+v", i+1, disc)
		}
		for j, row := range disc.Tracks {
			if row.Position != j+1 || row.ID == "" || len(row.Artists) == 0 {
				t.Errorf("第 %d 碟第 %d 首的编号、位置或署名缺失：%+v", i+1, j+1, row)
			}
		}
	}
	track := release.Media[0].Tracks[2]
	if release.Media[0].Format != "Vinyl" || release.Media[1].Format != "CD" || len(release.Media[1].DiscIDs) != 1 ||
		track.ID != "42" || track.Title != "潮汐信箱" || track.LengthMS == nil || *track.LengthMS != 180427 ||
		track.RecordingID == "" || len(track.Works) == 0 || len(track.LyricRefs) == 0 {
		t.Errorf("曲表应保留载体与曲目资料，实际 %+v，第二碟光盘编号 %v", track, release.Media[1].DiscIDs)
	}
}

func TestPostgreSQLPluginAlbumLyricsCacheLifecycle(t *testing.T) {
	mock, err := upstreammock.New(upstreammock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(mock)
	t.Cleanup(server.Close)
	h := newPluginTestHost(t, server.URL)
	ctx := curation.WithManualSourceActor(t.Context(), h.admin.id)
	m, old := examplePluginFiles(t, "lyrics-demo", "-ldflags", "-X main.echoLyrics=off")
	_, current := demoPluginFiles(t)
	if bytes.Equal(old, current) {
		t.Fatal("有回显与无回显应为两个不同的 Wasm 文件")
	}
	id := "plugin:" + m.ID
	install := func(wasm []byte) sources.LyricsFinder {
		t.Helper()
		h.install(t, m, wasm, sources.LyricsLookup, sources.ArtistBioLookup)
		h.enable(t, id, true)
		finder, ok := h.gate.LyricsFinder(id)
		if !ok {
			t.Fatal("宿主未登记歌词能力")
		}
		return finder
	}
	q := sources.LyricsQuery{Title: "查询标题", Artist: "查询艺人", TrackID: "demo-track-tide", LyricsID: "demo-tide"}
	duration := float64(180)
	echo := &sources.LyricsEcho{Title: "潮汐信箱", Artist: "纸屿", TrackID: "demo-track-tide", DurationSeconds: &duration}
	check := func(finder sources.LyricsFinder, want *sources.LyricsEcho) {
		t.Helper()
		got, err := finder.LyricsFor(ctx, q)
		if err != nil || got.ID != "demo-tide" || got.Plain != "海岸的灯亮了\n潮汐寄来一封信" || !reflect.DeepEqual(got.Echo, want) {
			t.Fatalf("歌词或回显有误，实际 %+v，回显 %+v，预期 %+v，错误 %v", got, got.Echo, want, err)
		}
	}

	legacy := install(old)
	check(legacy, nil)
	m.Version = "2.0.0"
	modern := install(current)
	check(modern, echo)
	if _, err := legacy.LyricsFor(ctx, q); !errors.Is(err, sources.ErrNotFound) {
		t.Fatalf("替换后旧注册仍可调用，错误 %v", err)
	}

	path := filepath.Join(h.dataDirectory, "plugins", m.ID, "plugin.wasm")
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := modern.LyricsFor(ctx, q); !errors.Is(err, sources.ErrNotFound) {
		t.Fatalf("缓存已热时文件哈希变化也应拒绝调用，错误 %v", err)
	}
	if listed := h.call(t, http.MethodGet, pluginAPIBase, nil, http.StatusOK); !bytes.Contains(listed.Body.Bytes(), []byte(`"disabled_reason":"hash_changed"`)) {
		t.Fatalf("文件哈希变化应在列表中标记停用，实际 %s", listed.Body)
	}
	check(install(old), nil)

	h.call(t, http.MethodDelete, pluginAPIBase+"/"+m.ID, nil, http.StatusNoContent)
	if _, ok := h.gate.LyricsFinder(id); ok {
		t.Fatal("删除后仍能取用歌词能力")
	}
	check(install(current), echo)
}
