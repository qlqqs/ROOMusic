package plugins

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/sources"
)

func fixtureSource(t *testing.T, file, mock string, caps ...sources.Capability) *Source {
	t.Helper()
	engine, dir := pluginTestEngine(t)
	wasm := buildPluginFixture(t, dir, file)
	st := &Store{dir: filepath.Join(dir, "plugins"), engine: engine, mock: mock, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	m := Manifest{
		ID: "validation", Name: "返回值校验夹具", Author: "ROOMusic", Version: "1", ABI: ABIVersion,
		Upstreams: []Upstream{{ID: "main", BaseURL: "https://fixture.invalid/catalog"}},
	}
	raw := fixtureJSON(t, m)
	p := &Source{Metadata: Metadata{Manifest: m, Capabilities: caps}, store: st, wasmHash: checksum(wasm), manifestHash: checksum(raw)}
	st.installed = []*Source{p}
	p.initEndpoints()
	base := filepath.Join(st.dir, m.ID)
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"manifest.json": raw, "plugin.wasm": wasm} {
		if err := os.WriteFile(filepath.Join(base, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestPluginImagesRequireDeclaredUpstream(t *testing.T) {
	p := fixtureSource(t, "testdata/images.go", "", sources.CoverArt, sources.ArtistImageLookup)
	target := sources.CoverTarget{Kind: "release", ID: "release-42", Title: "潮线以北", Artist: "纸屿"}
	if covers, err := p.Covers(t.Context(), target); !errors.Is(err, sources.ErrInvalidResponse) || len(covers) != 0 {
		t.Fatalf("未声明上游的封面应被拒绝，实际 %v，错误 %v", covers, err)
	}
	artist := sources.ArtistLinks{MBID: "artist-7", Name: "纸屿", WikidataID: "Q7"}
	if image, err := p.ArtistImage(t.Context(), artist); !errors.Is(err, sources.ErrInvalidResponse) || image.ID != "" {
		t.Fatalf("未声明上游的艺人图片应被拒绝，标识 %q，错误 %v", image.ID, err)
	}
}

func TestPluginSourceValidatesResults(t *testing.T) {
	const goodURL = "https://fixture.invalid/catalog"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result map[string]any
		switch r.URL.Path {
		case "/plugins/validation/main/lyrics":
			result = map[string]any{"kind": "plain", "text": "第一行\n第二行", "source_url": goodURL, "external_id": "fixture-lyrics"}
			switch r.URL.Query().Get("title") {
			case "non_http":
				result["source_url"] = "file:///fixture"
			case "long_url":
				result["source_url"] = goodURL + "/" + strings.Repeat("a", 2048)
			case "long_text":
				result["text"] = strings.Repeat("a", (64<<10)+1)
			case "many_lines":
				result["text"] = strings.Repeat("a\n", 2001)
			case "long_id":
				result["external_id"] = strings.Repeat("词", 129)
			case "multibyte_id":
				result["external_id"] = strings.Repeat("词", 100)
			case "100字曲目":
				result["track_id"] = strings.Repeat("曲", 100)
			case "129字曲目":
				result["track_id"] = strings.Repeat("曲", 129)
			case "回显测试":
				if r.URL.Query().Get("track_id") != "请求曲目" || r.URL.Query().Get("lyrics_id") != "请求歌词" {
					http.NotFound(w, r)
					return
				}
				result["title"] = " 潮汐信箱 "
				result["artist"] = " 纸屿 "
				result["duration_seconds"] = 180.25
				result["track_id"] = "回显曲目"
			}
		case "/plugins/validation/main/artist_bio":
			result = map[string]any{
				"text": "<p><b>" + strings.Repeat("潮", 4010) + "</b>[27]</p><p>第二段</p>",
				"lang": "zh", "source_url": goodURL, "external_id": "fixture-bio",
			}
			switch r.URL.Query().Get("mbid") {
			case "non_http":
				result["source_url"] = "file:///fixture"
			case "long_id":
				result["external_id"] = strings.Repeat("人", 129)
			case "multibyte_id":
				result["external_id"] = strings.Repeat("人", 100)
			}
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(fixtureJSON(t, result))
	}))
	defer server.Close()

	p := fixtureSource(t, "../../plugins/examples/lyrics-demo/main.go", server.URL, sources.LyricsLookup, sources.ArtistBioLookup)

	t.Run("echo_id_length", func(t *testing.T) {
		got, err := p.LyricsFor(t.Context(), sources.LyricsQuery{Title: "100字曲目"})
		if err != nil || got.Echo == nil || got.Echo.TrackID != strings.Repeat("曲", 100) || got.Plain != "第一行\n第二行" {
			t.Fatalf("100 个汉字的曲目编号应原样回显，实际 %+v，回显 %+v，错误 %v", got, got.Echo, err)
		}
		got, err = p.LyricsFor(t.Context(), sources.LyricsQuery{Title: "129字曲目"})
		if !errors.Is(err, sources.ErrInvalidResponse) || got != (sources.Lyrics{}) {
			t.Errorf("129 字符的曲目编号应使整条歌词无效，实际 %+v，错误 %v", got, err)
		}
	})
	t.Run("lyrics", func(t *testing.T) {
		for _, title := range []string{"non_http", "long_url", "long_text", "many_lines", "long_id"} {
			t.Run(title, func(t *testing.T) {
				got, err := p.LyricsFor(t.Context(), sources.LyricsQuery{Title: title})
				if !errors.Is(err, sources.ErrInvalidResponse) || got != (sources.Lyrics{}) {
					t.Errorf("无效歌词应被拒绝，标识 %q，错误 %v", got.ID, err)
				}
			})
		}
		got, err := p.LyricsFor(t.Context(), sources.LyricsQuery{Title: "multibyte_id"})
		if err != nil || got.ID != strings.Repeat("词", 100) || got.Plain != "第一行\n第二行" || got.Echo != nil {
			t.Errorf("有效歌词无法读取 %+v，错误 %v", got, err)
		}
		query := sources.LyricsQuery{Title: "回显测试", Artist: "请求艺人", DurationSeconds: 181, TrackID: "请求曲目", LyricsID: "请求歌词"}
		got, err = p.LyricsFor(t.Context(), query)
		duration := 180.25
		want := &sources.LyricsEcho{Title: " 潮汐信箱 ", Artist: " 纸屿 ", TrackID: "回显曲目", DurationSeconds: &duration}
		if err != nil || !reflect.DeepEqual(got.Echo, want) || got.Plain != "第一行\n第二行" ||
			got.Title != query.Title || got.Artist != query.Artist || got.DurationSeconds != float64(query.DurationSeconds) {
			t.Errorf("歌词与回显应独立保留，实际 %+v，回显 %+v，错误 %v", got, got.Echo, err)
		}
	})
	t.Run("artist_bio", func(t *testing.T) {
		if got, err := p.ArtistBio(t.Context(), sources.ArtistLinks{MBID: "non_http"}, "zh"); !errors.Is(err, sources.ErrInvalidResponse) || got.Text != "" {
			t.Errorf("非 HTTP(S) 来源的简介应被拒绝，标识 %q，错误 %v", got.ID, err)
		}
		if got, err := p.ArtistBio(t.Context(), sources.ArtistLinks{MBID: "long_id"}, "zh"); !errors.Is(err, sources.ErrInvalidResponse) || got != (sources.ArtistBio{}) {
			t.Errorf("129 字符的简介编号应使整条结果无效，标识 %q，错误 %v", got.ID, err)
		}
		got, err := p.ArtistBio(t.Context(), sources.ArtistLinks{MBID: "multibyte_id"}, "zh")
		if err != nil || got.ID != strings.Repeat("人", 100) || got.Text != strings.Repeat("潮", 4000) || got.Source != "plugin:validation" || got.SourceURL != goodURL {
			t.Errorf("简介编号、纯文本或来源有误，标识 %q，长度 %d，来源 %q，错误 %v", got.ID, len([]rune(got.Text)), got.Source, err)
		}
	})
}

func TestPluginCoverEcho(t *testing.T) {
	p := fixtureSource(t, "testdata/images.go", "", sources.CoverArt)
	p.Manifest.Upstreams[0].BaseURL = "https://images.example.org/art"
	p.initEndpoints()
	target := sources.CoverTarget{Kind: "release", ID: "release-42", Title: "潮线以北", Artist: "纸屿"}
	t.Run("echo_id_length", func(t *testing.T) {
		target := target
		target.AlbumID = "100字专辑"
		got, err := p.Covers(t.Context(), target)
		if err != nil || len(got) != 1 || got[0].Echo == nil || got[0].Echo.AlbumID != strings.Repeat("辑", 100) {
			t.Fatalf("100 个汉字的专辑编号应原样回显，实际 %+v，错误 %v", got, err)
		}
		target.AlbumID = "129字专辑"
		got, err = p.Covers(t.Context(), target)
		if !errors.Is(err, sources.ErrInvalidResponse) || len(got) != 0 {
			t.Errorf("129 字符的专辑编号应使整条封面无效，实际 %+v，错误 %v", got, err)
		}
	})
	for _, tc := range []struct {
		name, albumID string
		echo          *sources.CoverEcho
	}{
		{name: "旧结果"},
		{name: "带回显", albumID: "请求专辑", echo: &sources.CoverEcho{Title: " 潮线以北 ", Artist: " 纸屿 ", AlbumID: "回显专辑"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target.AlbumID = tc.albumID
			got, err := p.Covers(t.Context(), target)
			if err != nil || len(got) != 1 || got[0].URL != "https://images.example.org/art/cover.png" ||
				!got[0].Front || !reflect.DeepEqual(got[0].Echo, tc.echo) {
				t.Errorf("封面和可选回显有误，实际 %+v，预期回显 %+v，错误 %v", got, tc.echo, err)
			}
		})
	}
}
