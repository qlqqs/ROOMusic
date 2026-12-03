package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

const itunesSearchPath = "/plugins/itunes-demo/main/search"

func TestPostgreSQLPluginItunes(t *testing.T) {
	const (
		sourceID = "plugin:itunes-demo"
		albumID  = "jp:910002"
		title    = "折霧年表"
		artist   = "霧線郵差"
		albumURL = "https://music.apple.com/jp/album/910002"
		coverURL = "https://is1-ssl.mzstatic.com/image/thumb/Music/910002/1200x1200bb.png"
	)
	mock, err := upstreammock.New(upstreammock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var countries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 模拟上游日志隐藏查询值，在测试服务器上单独记录商店代码。
		if r.URL.Path == itunesSearchPath {
			mu.Lock()
			countries = append(countries, r.URL.Query().Get("country"))
			mu.Unlock()
		}
		mock.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	h := newPluginTestHost(t, server.URL)
	manifest, wasm := examplePluginFiles(t, "itunes")
	h.install(t, manifest, wasm, sources.CoverArt, sources.TrackSearch, sources.AlbumSearch, sources.AlbumTracks, sources.FileIDLookup)
	h.enable(t, sourceID, true)
	ctx := curation.WithManualSourceActor(t.Context(), h.admin.id)
	albums, ok := h.gate.AlbumFinder(sourceID)
	if !ok {
		t.Fatal("宿主未登记 iTunes 专辑能力")
	}

	t.Run("album_search", func(t *testing.T) {
		for _, tc := range []struct {
			title, artist, id, date, genre, url string
			tracks                              int
		}{
			{"云尺手记", "雾线邮差", "tw:910001", "2022-06-03", "Folk", "https://music.apple.com/tw/album/910001", 2},
			{title, artist, albumID, "2024-09-05", "Alternative", albumURL, 4},
		} {
			found, err := albums.SearchAlbums(ctx, sources.AlbumQuery{Title: tc.title, Artist: tc.artist})
			if err != nil || found.Total != 1 || len(found.Items) != 1 {
				t.Fatalf("查询 %q 返回 %+v，错误 %v", tc.title, found, err)
			}
			item := found.Items[0]
			if item.Source != sourceID || item.ExternalID != tc.id || item.Title != tc.title || !slices.Equal(item.Artists, []string{tc.artist}) ||
				item.SourceURL != tc.url || item.TotalTracks != tc.tracks || item.ReleaseDate != tc.date || item.Release == nil ||
				!slices.Equal(item.Release.Genres, []string{tc.genre}) || len(item.Release.Labels) != 0 {
				t.Errorf("查询 %q 得到的专辑资料有误：%+v，发行资料 %+v", tc.title, item, item.Release)
			}
		}
		mu.Lock()
		got := slices.Clone(countries)
		mu.Unlock()
		if want := []string{"tw", "tw", "jp"}; !slices.Equal(got, want) {
			t.Errorf("两次专辑搜索依序请求商店 %v，期望 %v", got, want)
		}
		requests := itunesMockRequests(t, mock)
		if len(requests) != len(got) {
			t.Fatalf("模拟上游记录了 %d 次请求，服务器收到 %d 次搜索", len(requests), len(got))
		}
		for _, request := range requests {
			if request.Path != itunesSearchPath || request.Status != http.StatusOK {
				t.Errorf("专辑搜索的上游记录有误：%+v", request)
			}
		}
	})

	t.Run("album_tracks", func(t *testing.T) {
		release, err := sources.ReadAlbum(ctx, albums, albumID, 4)
		if err != nil || !release.Complete || release.ID != albumID || release.SourceURL != albumURL ||
			release.TotalTracks != 4 || len(release.Media) != 2 {
			t.Fatalf("双碟发行有误：%+v，错误 %v", release, err)
		}
		want := [2][2]struct {
			id, title  string
			durationMS int64
		}{
			{{"920003", "潮針", 192308}, {"920004", "風向背面", 205714}},
			{{"920005", "倒置航標", 238691}, {"920006", "收起霧燈", 154062}},
		}
		for i, disc := range release.Media {
			if disc.Position != i+1 || disc.TrackCount != len(want[i]) || len(disc.Tracks) != len(want[i]) {
				t.Fatalf("第 %d 碟位置或曲数有误：%+v", i+1, disc)
			}
			for j, track := range disc.Tracks {
				row := want[i][j]
				var durationMS int64
				if track.LengthMS != nil {
					durationMS = *track.LengthMS
				}
				if track.ID != row.id || track.Title != row.title || track.Position != j+1 || durationMS != row.durationMS {
					t.Errorf("第 %d 碟第 %d 首为 %q %q、位置 %d、%d 毫秒，期望 %+v", i+1, j+1, track.ID, track.Title, track.Position, durationMS, row)
				}
			}
		}
	})

	t.Run("track_search", func(t *testing.T) {
		const trackTitle = "倒置航標"
		found, err := h.gate.SearchTracks(ctx, sourceID, sources.TrackSearchQuery{Title: trackTitle, Artist: artist})
		if err != nil || found.Total != 1 || len(found.Items) != 1 {
			t.Fatalf("曲目搜索返回 %+v，错误 %v", found, err)
		}
		item := found.Items[0]
		if item.Source != sourceID || item.ExternalID != "920005" || item.Title != trackTitle || !slices.Equal(item.Artists, []string{artist}) ||
			item.AlbumID != albumID || item.Album != title || item.SourceURL != albumURL+"?i=920005" ||
			item.DiscNumber != 2 || item.TrackNumber != 1 || item.DurationMS != 238691 {
			t.Errorf("曲目候选有误：%+v", item)
		}
	})

	t.Run("cover_art", func(t *testing.T) {
		covers, ok := h.gate.CoverFinder(sourceID)
		if !ok {
			t.Fatal("宿主未登记 iTunes 封面能力")
		}
		cover, err := covers.FrontCover(ctx, sources.CoverTarget{AlbumID: albumID})
		if err != nil {
			t.Fatal(err)
		}
		wantEcho := sources.CoverEcho{AlbumID: albumID, Title: title, Artist: artist}
		if cover.Image.URL != coverURL || !cover.Image.Front || cover.Image.Echo == nil || *cover.Image.Echo != wantEcho {
			t.Errorf("大图地址或回显有误：%+v，回显 %+v", cover.Image, cover.Image.Echo)
		}
		wantData, err := os.ReadFile("../upstreammock/testdata/cover.png")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(cover.Data, wantData) {
			t.Errorf("下载的合成封面为 %d 字节，期望与 %d 字节的测试夹具一致", len(cover.Data), len(wantData))
		}
	})

	t.Run("no_match", func(t *testing.T) {
		found, err := albums.SearchAlbums(ctx, sources.AlbumQuery{Title: "Missing Demo Album"})
		if !errors.Is(err, sources.ErrNotFound) || len(found.Items) != 0 {
			t.Errorf("空搜索应返回无匹配，实际 %+v，错误 %v", found, err)
		}
		checkItunesSearchStatus(t, mock, http.StatusOK)
	})

	t.Run("rate_limited", func(t *testing.T) {
		res := httptest.NewRecorder()
		mock.ServeHTTP(res, httptest.NewRequest(http.MethodPut, "/_mock/scenarios/plugins", strings.NewReader(`{"scenario":"rate_limited"}`)))
		if res.Code != http.StatusOK {
			t.Fatalf("设置模拟限流情景：HTTP %d %s", res.Code, res.Body)
		}
		found, err := albums.SearchAlbums(ctx, sources.AlbumQuery{Title: "Rate Limited Demo Album"})
		if !errors.Is(err, sources.ErrTryLater) || len(found.Items) != 0 {
			t.Errorf("HTTP 429 应返回稍后再试，实际 %+v，错误 %v", found, err)
		}
		checkItunesSearchStatus(t, mock, http.StatusTooManyRequests)
	})
}

type itunesMockRequest struct {
	Path   string
	Status int
}

func itunesMockRequests(t *testing.T, mock *upstreammock.Server) []itunesMockRequest {
	t.Helper()
	res := httptest.NewRecorder()
	mock.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/_mock/requests?service=plugins", nil))
	var requests []itunesMockRequest
	if err := json.Unmarshal(res.Body.Bytes(), &requests); res.Code != http.StatusOK || err != nil {
		t.Fatalf("读取模拟请求记录：HTTP %d %s，错误 %v", res.Code, res.Body, err)
	}
	return requests
}

func checkItunesSearchStatus(t *testing.T, mock *upstreammock.Server, status int) {
	t.Helper()
	requests := itunesMockRequests(t, mock)
	if len(requests) == 0 || requests[0].Path != itunesSearchPath || requests[0].Status != status {
		t.Errorf("最近一条模拟请求应为 %s HTTP %d，实际记录 %+v", itunesSearchPath, status, requests)
	}
}
