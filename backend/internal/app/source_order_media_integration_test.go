package app

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/coverartarchive"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

func TestPostgreSQLSourceOrderMedia(t *testing.T) {
	if os.Getenv("ROOMUSIC_TEST_DATABASE_URL") == "" {
		t.Skip("需要隔离 PostgreSQL")
	}
	manifest, wasm := demoPluginFiles(t)
	const releaseMBID = "30000000-0000-4000-8000-000000000001"
	for _, tc := range []struct {
		name          string
		lrclibMissing bool
		pluginFirst   bool
		lyricsSource  string
		lyricsText    string
		requests      []string
	}{
		// 原先先问内置源，命中就停，未命中才向插件查询。三组都使用同一发行和曲目。
		{"默认内置命中", false, false, "lrclib", "把潮声折进信封", []string{"lrclib"}},
		{"默认内置未命中", true, false, demoPluginSource, "潮汐寄来一封信", []string{"lrclib", demoPluginSource}},
		{"调整为插件优先", false, true, demoPluginSource, "潮汐寄来一封信", []string{demoPluginSource}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := upstreammock.Options{}
			if tc.lrclibMissing {
				opts.Scenarios = map[string]string{"lrclib": "not_found"}
			}
			mock, err := upstreammock.New(opts)
			requireCurationOK(t, err)
			var mu sync.Mutex
			var lyricsRequests []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var source string
				switch {
				case strings.HasPrefix(r.URL.Path, "/lrclib/"):
					source = "lrclib"
				case strings.HasPrefix(r.URL.Path, "/plugins/lyrics-demo/main/lyrics"):
					source = demoPluginSource
				}
				if source != "" {
					mu.Lock()
					lyricsRequests = append(lyricsRequests, source)
					mu.Unlock()
				}
				mock.ServeHTTP(w, r)
			}))
			t.Cleanup(server.Close)
			clock := newProgramClock()
			unlimited := func() *sources.Limiter { return sources.NewLimiter(0, nil, nil) }
			app := newConfiguredIntegrationTestApplication(t, slog.New(slog.NewTextHandler(io.Discard, nil)),
				config.Server{UpstreamMockURL: server.URL}, WithCurationProgram(true, clock.options()), WithCurationSources(
					sources.Options{Limiter: unlimited()},
					coverartarchive.Options{Limiter: unlimited(), ManifestLimiter: unlimited()},
					sources.Options{Limiter: unlimited()},
				))
			clock.wait(t)
			h := &pluginTestHost{integrationTestApplication: app, admin: app.createUser(t, "admin")}
			h.install(t, manifest, wasm, sources.LyricsLookup, sources.ArtistBioLookup)
			h.enable(t, demoPluginSource, true)
			if tc.pluginFirst {
				r := h.call(t, "GET", sourceOrderAPI, nil, 200)
				order := readSourceOrder(t, r, sources.LyricsLookup)
				h.call(t, "PUT", sourceOrderAPI+"/lyrics", sourceOrderWrite{order.Version, []string{demoPluginSource, "lrclib"}}, 200)
			}

			root, track, second := uuid.New(), uuid.New(), uuid.New()
			mustExec(t, app, `INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'active',1)`, root, app.allowedRoot)
			release, _ := insertGroupedRelease(t, app, root, groupedRelease{title: "潮线以北", artist: "纸屿",
				tracks: []string{"present", "present"}, trackIDs: []string{track, second}})
			mustExec(t, app, `UPDATE tracks SET title='潮汐信箱',duration_seconds=180 WHERE id=$1`, track)
			mustExec(t, app, `UPDATE tracks SET title='细雨码头',duration_seconds=192,lyrics='本地歌词',lyrics_source='vorbis_lyrics' WHERE id=$1`, second)
			programTag(t, app, track, "mb_release", releaseMBID)
			refreshFixtureLayers(t, app, release)
			b3Enable(t, app, h.admin)
			clock.advance(t, time.Minute)

			mu.Lock()
			calls := slices.Compact(slices.Clone(lyricsRequests))
			mu.Unlock()
			if !slices.Equal(calls, tc.requests) {
				t.Errorf("歌词实际查询顺序 %v，期望 %v", calls, tc.requests)
			}
			if got := programString(t, app, `SELECT source FROM release_external_artworks WHERE release_id=$1`, release); got != "coverartarchive" {
				t.Errorf("封面来源 %q，期望 Cover Art Archive", got)
			}
			if got := programString(t, app, `SELECT source FROM track_external_lyrics WHERE track_id=$1`, track); got != tc.lyricsSource {
				t.Errorf("歌词来源 %q，期望 %q", got, tc.lyricsSource)
			}
			r := h.call(t, "GET", "/api/v1/tracks/"+track+"/lyrics", nil, 200)
			if !strings.Contains(r.Body.String(), tc.lyricsText) {
				t.Errorf("歌词 API 未返回 %q：%s", tc.lyricsText, r.Body)
			}
		})
	}
}
