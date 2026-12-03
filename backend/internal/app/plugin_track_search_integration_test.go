package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	curationapi "github.com/qlqq/roomusic/backend/internal/curation/httpapi"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/plugins"
	pluginapi "github.com/qlqq/roomusic/backend/internal/plugins/httpapi"
	"github.com/qlqq/roomusic/backend/internal/plugins/runtime/runtimetest"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

type pluginTestHost struct {
	*integrationTestApplication
	admin         integrationTestUser
	gate          *curation.Sources
	store         *plugins.Store
	registrations []curation.SourceRegistration
	mock          string
}

func newPluginTestHost(t *testing.T, mock string) *pluginTestHost {
	t.Helper()
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "plugin_host_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	app := &integrationTestApplication{database: db, dataDirectory: t.TempDir(), origin: "http://roomusic.test"}
	h := &pluginTestHost{integrationTestApplication: app, admin: app.createUser(t, "admin"), mock: mock}
	h.open(t)
	t.Cleanup(func() { h.store.Close() })
	return h
}

func (h *pluginTestHost) open(t *testing.T) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h.gate = curation.NewSources(h.database)
	store, err := plugins.Open(t.Context(), h.database, h.dataDirectory, h.mock, logger, h.gate.Keys, func(installed []*plugins.Source) {
		h.registrations = pluginRegistrations(installed)
		h.gate.ReplacePlugins(h.registrations)
	})
	if err != nil {
		t.Fatal(err)
	}
	h.store = store
	mux := http.NewServeMux()
	guard := identity.NewGuardWithSameHost(h.database)
	pluginapi.Register(mux, guard, store)
	curationapi.New(curation.NewWriter(h.database, h.dataDirectory, logger), nil, h.gate, nil, nil, nil, nil, curation.RuleVersions{}, guard, logger).Register(mux)
	h.handler = mux
}

func (h *pluginTestHost) call(t *testing.T, method, path string, body any, status int) *httptest.ResponseRecorder {
	t.Helper()
	r := h.request(t, method, path, body, &h.admin, nil)
	if r.Code != status {
		t.Fatalf("%s %s：HTTP %d %s", method, path, r.Code, r.Body)
	}
	return r
}

func (h *pluginTestHost) install(t *testing.T, manifest plugins.Manifest, wasm []byte, caps ...sources.Capability) *httptest.ResponseRecorder {
	t.Helper()
	r := previewPluginRequest(t, h.integrationTestApplication, h.admin, demoPluginArchive(t, manifest, wasm))
	var preview plugins.Preview
	if err := json.Unmarshal(r.Body.Bytes(), &preview); err != nil || r.Code != 200 || preview.Token == "" || !slices.Equal(preview.Capabilities, caps) {
		t.Fatalf("预检 %s：HTTP %d %s，错误 %v", manifest.ID, r.Code, r.Body, err)
	}
	installed := h.call(t, "POST", pluginAPIBase, map[string]string{"preview_token": preview.Token}, 201)
	var item plugins.Item
	if err := json.Unmarshal(installed.Body.Bytes(), &item); err != nil || item.Enabled || item.SHA256 != preview.SHA256 || item.Manifest.Version != manifest.Version {
		t.Fatalf("安装后的版本或初始开关有误：%s，错误 %v", installed.Body, err)
	}
	return r
}

func (h *pluginTestHost) enable(t *testing.T, id string, enabled bool) *httptest.ResponseRecorder {
	t.Helper()
	return h.call(t, "PUT", curationBase+"/sources/"+id, map[string]bool{"enabled": enabled}, 200)
}

func requirePluginGateError(t *testing.T, err error, code string) {
	t.Helper()
	var failure *operations.Failure
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("需要错误 %s，实际 %v", code, err)
	}
}

func TestPostgreSQLPluginTrackSearch(t *testing.T) {
	mock, err := upstreammock.New(upstreammock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	const flat = "plugin:track-flat-demo"
	const nested = "plugin:track-nested-demo"
	var flatRequests, nestedRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/plugins/track-flat-demo/"):
			flatRequests.Add(1)
		case strings.HasPrefix(r.URL.Path, "/plugins/track-nested-demo/"):
			nestedRequests.Add(1)
		}
		mock.ServeHTTP(w, r)
	}))
	defer server.Close()
	h := newPluginTestHost(t, server.URL)
	ctx := curation.WithManualSourceActor(t.Context(), h.admin.id)
	q := sources.TrackSearchQuery{Title: "潮汐信箱", Artist: "纸屿"}
	fm, fw := examplePluginFiles(t, "track-flat-demo")
	preview := h.install(t, fm, fw, sources.TrackSearch)
	requirePluginSample(t, "track-search-preview", preview)
	requirePluginSample(t, "track-search-list", h.call(t, "GET", pluginAPIBase, nil, 200))
	_, err = h.gate.SearchTracks(ctx, flat, q)
	requirePluginGateError(t, err, "source_disabled")
	requirePluginSample(t, "track-search-source", h.enable(t, flat, true))
	nm, nw := examplePluginFiles(t, "track-nested-demo")
	h.install(t, nm, nw, sources.TrackSearch, sources.AlbumSearch, sources.AlbumTracks)
	h.enable(t, nested, true)
	if ids := h.gate.PluginIDs(sources.TrackSearch); !slices.Equal(ids, []string{flat, nested}) {
		t.Fatalf("曲目来源 %v", ids)
	}
	_, err = h.gate.SearchTracks(t.Context(), flat, q)
	requirePluginGateError(t, err, "curation_disabled")
	for _, id := range []string{flat, nested} {
		t.Run(id, func(t *testing.T) {
			got, err := h.gate.SearchTracks(ctx, id, q)
			if err != nil || len(got.Items) != 2 || got.Total != 2 {
				t.Fatalf("版次查询返回 %d/%d 项，错误 %v", len(got.Items), got.Total, err)
			}
			a, b := got.Items[0], got.Items[1]
			if a.Source != id || b.Source != id || a.ExternalID != "42" || b.ExternalID == a.ExternalID ||
				a.Album != "潮线以北" || a.TrackNumber != 3 || b.Album != "十年选集" || b.TrackNumber != 8 || a.AlbumID == b.AlbumID {
				t.Fatalf("候选身份或顺序有误：%s/%s %s #%d，%s/%s %s #%d", a.Source, a.ExternalID, a.Album, a.TrackNumber, b.Source, b.ExternalID, b.Album, b.TrackNumber)
			}
			if id == flat {
				if a.DurationSeconds != 180 || a.DurationMS != 0 || a.Release != nil || a.Recording != nil || a.Raw != nil || got.TotalKnown == nil || *got.TotalKnown {
					t.Fatalf("稀疏资料的精度或可选值有误：%+v，总数是否已知 %v", a, got.TotalKnown)
				}
				return
			}
			if a.ReleaseDate != "2024-06" || a.DurationMS != 180427 || a.Recording == nil || a.Recording.DurationMS != 182040 ||
				a.Release == nil || a.Release.Compilation == nil || *a.Release.Compilation || len(a.Release.Labels) != 2 {
				t.Fatalf("丰富候选的发行月份、时长或合辑标记有误：%+v", a)
			}
			labels := a.Release.Labels
			if labels[0].Name != "河岸唱片" || labels[0].CatalogNumber != "HA-001" || labels[1].Name != "回声厂牌" || labels[1].CatalogNumber != "EC-17" {
				t.Errorf("厂牌和目录号未对应：%+v", labels)
			}
		})
	}
	if flatRequests.Load() != 1 || nestedRequests.Load() != 1 {
		t.Fatalf("预检安装、关闭整理和各查询一次后，上游请求数为 %d/%d", flatRequests.Load(), nestedRequests.Load())
	}
	h.enable(t, flat, false)
	q.Album = "十年选集"
	_, err = h.gate.SearchTracks(ctx, flat, q)
	requirePluginGateError(t, err, "source_disabled")
	available, err := h.gate.SearchTracks(ctx, nested, q)
	if err != nil || len(available.Items) != 1 || available.Items[0].TrackNumber != 8 || flatRequests.Load() != 1 || nestedRequests.Load() != 2 {
		t.Fatalf("停用后甲乙请求数 %d/%d，可用候选 %d，错误 %v", flatRequests.Load(), nestedRequests.Load(), len(available.Items), err)
	}

	// 保留替换前的注册快照，启用新版后也不能让旧版继续执行。
	stale := curation.NewSources(h.database)
	stale.ReplacePlugins(h.registrations)
	fm.Version = "2.0.0"
	fm.Keys = []plugins.Key{{Name: "catalog_key", Upstream: "main", Inject: plugins.Injection{In: "header", Name: "X-Catalog-Key"}}}
	h.install(t, fm, fw, sources.TrackSearch)
	h.enable(t, flat, true)
	_, err = h.gate.SearchTracks(ctx, flat, q)
	requirePluginGateError(t, err, "source_disabled")
	_, err = stale.SearchTracks(ctx, flat, q)
	if !errors.Is(err, sources.ErrNotFound) || flatRequests.Load() != 1 {
		t.Fatalf("替换后旧版请求数 %d，错误 %v", flatRequests.Load(), err)
	}
	for _, id := range []string{flat, nested} {
		h.call(t, "DELETE", pluginAPIBase+"/"+strings.TrimPrefix(id, "plugin:"), nil, 204)
		_, err := h.gate.SearchTracks(ctx, id, q)
		if !errors.Is(err, sources.ErrUnavailable) {
			t.Fatalf("卸载后 %s 仍可查，错误 %v", id, err)
		}
	}
}

func TestPostgreSQLPluginImages(t *testing.T) {
	const id = "plugin:image-fixture"
	const prefix = "/plugins/image-fixture/main/"
	var requests atomic.Int32
	images := http.FileServer(http.Dir("../upstreammock/testdata"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.StripPrefix(prefix, images).ServeHTTP(w, r)
	}))
	defer server.Close()
	h := newPluginTestHost(t, server.URL)
	wasm := runtimetest.Build(t, filepath.Join(h.dataDirectory, "plugins"), "../../plugins/examples/lyrics-demo", "../plugins/testdata/images.go")
	manifest := plugins.Manifest{ID: "image-fixture", Name: "测试图片源", Author: "ROOMusic", Version: "1", ABI: plugins.ABIVersion,
		Upstreams: []plugins.Upstream{{ID: "main", BaseURL: "https://images.example.org/art"}}}
	h.install(t, manifest, wasm, sources.CoverArt, sources.ArtistImageLookup)
	h.enable(t, id, true)
	h.store.Close()
	h.open(t)
	ctx := curation.WithManualSourceActor(t.Context(), h.admin.id)
	covers, ok := h.gate.CoverFinder(id)
	if !ok {
		t.Fatal("宿主重新打开后没有登记封面能力")
	}
	artists, ok := h.gate.ArtistImageFinder(id)
	if !ok {
		t.Fatal("宿主重新打开后没有登记艺人图片能力")
	}
	target := sources.CoverTarget{Kind: "release", ID: "release-42", Title: "潮线以北", Artist: "纸屿"}
	links := sources.ArtistLinks{MBID: "artist-7", Name: "纸屿", WikidataID: "Q7"}
	cover, err := covers.FrontCover(ctx, target)
	if err != nil || !cover.Image.Front || cover.Image.URL != "https://images.example.org/art/cover.png" {
		t.Fatalf("封面结果有误 %+v，错误 %v", cover.Image, err)
	}
	artist, err := artists.ArtistImage(ctx, links)
	if err != nil || artist.Source != id || artist.ID != "portrait-7" || artist.Author != "纸屿" {
		t.Fatalf("艺人图片结果有误 %+v，错误 %v", artist.Attribution, err)
	}
	for name, got := range map[string][]byte{"cover.png": cover.Data, "artist-portrait.png": artist.Data} {
		want, err := os.ReadFile(filepath.Join("../upstreammock/testdata", name))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("合成图片 %s 读回 %d 字节，预期 %d，错误 %v", name, len(got), len(want), err)
		}
	}
	h.enable(t, id, false)
	_, err = covers.FrontCover(ctx, target)
	requirePluginGateError(t, err, "source_disabled")
	_, err = artists.ArtistImage(ctx, links)
	requirePluginGateError(t, err, "source_disabled")
	if requests.Load() != 2 {
		t.Errorf("两种图片各下载一次，停用后应为零次，实际共 %d 次", requests.Load())
	}
}

func TestPostgreSQLPluginTrackSearchQueued(t *testing.T) {
	var outbound atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		outbound.Add(1)
		http.NotFound(w, r)
	}))
	defer server.Close()
	h := newPluginTestHost(t, server.URL)
	m, wasm := examplePluginFiles(t, "track-flat-demo")
	h.install(t, m, wasm, sources.TrackSearch)
	id := "plugin:" + m.ID
	h.enable(t, id, true)

	type stage struct {
		checks  int
		stopAt  int
		reached chan struct{}
	}
	type stageKey struct{}
	release := make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	ctx, cancel := context.WithTimeout(curation.WithManualSourceActor(t.Context(), h.admin.id), 8*time.Second)
	defer cancel()
	var workers sync.WaitGroup
	defer func() { resume(); workers.Wait() }()
	h.gate.WithScanCheck(func(ctx context.Context) (bool, error) {
		s := ctx.Value(stageKey{}).(*stage)
		s.checks++
		if s.checks == s.stopAt {
			close(s.reached)
			if s.stopAt == 2 {
				select {
				case <-release:
				case <-ctx.Done():
					return false, ctx.Err()
				}
			}
		}
		return false, nil
	})
	start := func(title string, stopAt int) <-chan error {
		t.Helper()
		s := &stage{stopAt: stopAt, reached: make(chan struct{})}
		done := make(chan error, 1)
		workers.Go(func() {
			_, err := h.gate.SearchTracks(context.WithValue(ctx, stageKey{}, s), id, sources.TrackSearchQuery{Title: title})
			done <- err
		})
		select {
		case <-s.reached:
		case err := <-done:
			t.Fatalf("查询 %s 提前返回：%v", title, err)
		case <-ctx.Done():
			t.Fatalf("等待查询 %s 的许可检查：%v", title, ctx.Err())
		}
		return done
	}
	// 首次检查在注册入口；两个调用在拿到执行名额后的复核处停住。
	start("占位甲", 2)
	start("占位乙", 2)
	waiting := start("等待中的查询", 1)
	h.enable(t, id, false)
	resume()
	requirePluginGateError(t, <-waiting, "source_disabled")
	workers.Wait()
	if got := outbound.Load(); got != 0 {
		t.Errorf("等待期间停用后收到 %d 次上游请求", got)
	}
}
