package plugins

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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
			got.Title != want.Title || got.Artist != want.Artist || got.DurationSeconds != duration || got.Unverified {
			t.Errorf("歌词核对字段应来自回显，实际 %+v，回显 %+v，错误 %v", got, got.Echo, err)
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

// scriptedPlugin 的每次调用由上游响应决定怎样结束，见 testdata/scripted.go。
type scriptedPlugin struct {
	*Source
	now    time.Time
	policy *sources.QueuePolicy
	mu     sync.Mutex
	reply  string
	status int
	hits   int
}

const scriptedSource = "plugin:validation"

func newScriptedPlugin(t *testing.T) *scriptedPlugin {
	t.Helper()
	f := &scriptedPlugin{now: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), status: http.StatusOK}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.hits++
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "60") // 限流时不在请求内重试
		w.WriteHeader(f.status)
		fmt.Fprintf(w, `{"mode":%q}`, f.reply)
	}))
	t.Cleanup(server.Close)
	f.Source = fixtureSource(t, "testdata/scripted.go", server.URL, sources.AlbumSearch, sources.AlbumTracks)
	f.policy = sources.NewQueuePolicy(func() time.Time { return f.now })
	return f
}

func (f *scriptedPlugin) answer(status int, reply string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.reply = status, reply
}

func (f *scriptedPlugin) outbound() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

// search 相当于处理一张专辑，暂停由调用方按返回的错误登记。
func (f *scriptedPlugin) search(t *testing.T, title string) error {
	t.Helper()
	_, err := f.SearchAlbums(f.policy.Context(t.Context(), sources.QueueNormal, nil), sources.AlbumQuery{Title: title})
	return err
}

func (f *scriptedPlugin) pause(t *testing.T, want time.Duration) {
	t.Helper()
	pause := f.policy.Unavailable(f.policy.Context(t.Context(), sources.QueueNormal, nil), scriptedSource)
	if got := pause.RetryAt.Sub(f.now); got != want {
		t.Fatalf("插件暂停 %s，期望 %s", got, want)
	}
	f.now = pause.RetryAt
}

func TestPluginRecoveryFollowsWholeCall(t *testing.T) {
	f := newScriptedPlugin(t)
	f.pause(t, 5*time.Second)
	f.answer(http.StatusOK, "busy")
	if err := f.search(t, "甲"); !errors.Is(err, sources.ErrTryLater) || !f.policy.HasFailure(scriptedSource) {
		t.Fatalf("上游 200 而插件要求稍后再试，不算恢复，错误 %v", err)
	}
	f.pause(t, 10*time.Second)
	f.answer(http.StatusOK, "none")
	if err := f.search(t, "甲"); !errors.Is(err, sources.ErrNotFound) || f.policy.HasFailure(scriptedSource) {
		t.Fatalf("明确没有匹配的调用说明插件正常，错误 %v", err)
	}
	f.pause(t, 5*time.Second)
	hits := f.outbound()
	if err := f.search(t, "甲"); !errors.Is(err, sources.ErrNotFound) || f.outbound() != hits || !f.policy.HasFailure(scriptedSource) {
		t.Fatalf("只用缓存得出的结果说明不了上游恢复，出站 %d 次，错误 %v", f.outbound()-hits, err)
	}
	check := func(when string, want bool) {
		t.Helper()
		hits := f.outbound()
		works, known := f.policy.Works(sources.WithBackground(t.Context(), nil), scriptedSource)
		if works != want || !known || f.outbound() != hits+1 {
			t.Fatalf("%s：核对得到 works=%t known=%t，出站 %d 次；期望 works=%t、真的请求一次", when, works, known, f.outbound()-hits, want)
		}
	}
	f.answer(http.StatusOK, "busy")
	check("插件仍要求稍后再试", false)
	f.answer(http.StatusServiceUnavailable, "none")
	check("上游 503", false)
	f.answer(http.StatusOK, "none")
	check("整次调用成功", true)
	if f.policy.HasFailure(scriptedSource) {
		t.Fatal("核对成功应按插件恢复处理")
	}

	// 上游请求失败记在插件名下，不记在带校验和的上游标识下。
	f.answer(http.StatusServiceUnavailable, "none")
	if err := f.search(t, "乙"); !errors.Is(err, sources.ErrTryLater) {
		t.Fatalf("上游 503 时插件返回 2，得到 %v", err)
	}
	if all, _ := f.policy.Unrecovered(); !slices.Equal(all, []string{scriptedSource}) {
		t.Fatalf("未恢复的来源应只有插件自己，得到 %v", all)
	}
}

func TestPluginDiscardsUnusedResponses(t *testing.T) {
	f := newScriptedPlugin(t)
	for _, tc := range []struct {
		reply string
		err   error
		keep  bool
	}{
		{"busy", sources.ErrTryLater, false},
		{"bad", sources.ErrInvalidResponse, false},
		{"none", sources.ErrNotFound, true},
	} {
		t.Run(tc.reply, func(t *testing.T) {
			call := func(when string, want error, outbound int) {
				t.Helper()
				hits := f.outbound()
				if err := f.search(t, "专辑"+tc.reply); !errors.Is(err, want) || f.outbound()-hits != outbound {
					t.Fatalf("%s：错误 %v、出站 %d 次；期望 %v、%d 次", when, err, f.outbound()-hits, want, outbound)
				}
			}
			f.answer(http.StatusOK, tc.reply)
			// 先直接请求一次，相当于以前留在缓存里的同类响应。
			if _, err := f.get(t.Context(), f.upstreams["main"], "albums/find", map[string]string{"name": "专辑" + tc.reply}, "application/json"); err != nil {
				t.Fatal(err)
			}
			call("读到原有缓存", tc.err, 0)
			f.answer(http.StatusOK, "none")
			if tc.keep {
				call("有结论的响应继续用缓存", tc.err, 0)
				return
			}
			call("没用上的响应不留缓存，上游恢复后当次就成功", sources.ErrNotFound, 1)
			call("成功的响应留在缓存", sources.ErrNotFound, 0)
		})
	}
}

func TestPluginImageDiscardsNonImage(t *testing.T) {
	png, err := os.ReadFile("../upstreammock/testdata/cover.png")
	if err != nil {
		t.Fatal(err)
	}
	hits, broken := 0, true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		if broken {
			fmt.Fprint(w, "<html>暂时不可用</html>")
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Write(png)
	}))
	defer server.Close()
	p := fixtureSource(t, "testdata/images.go", server.URL, sources.CoverArt)
	for i, want := range []int{1, 2, 2} {
		broken = i == 0
		data, err := p.DownloadImage(t.Context(), "https://fixture.invalid/catalog/cover.png")
		if err != nil || hits != want || bytes.Equal(data, png) == broken {
			t.Fatalf("第 %d 次下载：共出站 %d 次，期望 %d；得到 %d 字节，错误 %v", i+1, hits, want, len(data), err)
		}
	}
}

// 这两例要等真实的 10 秒时限，并行跑。
func TestPluginCallTimeLimit(t *testing.T) {
	t.Run("超时保留已经拿到的响应", func(t *testing.T) {
		t.Parallel()
		f := newScriptedPlugin(t)
		f.answer(http.StatusOK, "slow")
		if err := f.search(t, "甲"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("插件不返回时应超时，得到 %v", err)
		}
		_, err := f.get(t.Context(), f.upstreams["main"], "albums/find", map[string]string{"name": "甲"}, "application/json")
		if err != nil || f.outbound() != 1 {
			t.Fatalf("超时前拿到的响应应留在缓存，共出站 %d 次，错误 %v", f.outbound(), err)
		}
	})
	t.Run("等候来源限速不计入", func(t *testing.T) {
		t.Parallel()
		f := newScriptedPlugin(t)
		f.Manifest.Upstreams[0].MinIntervalMS = 11000
		f.initEndpoints()
		f.answer(http.StatusOK, "twice")
		if err := f.search(t, "甲"); !errors.Is(err, sources.ErrNotFound) || f.outbound() != 2 {
			t.Fatalf("两次上游请求间隔 11 秒，排队不应算超时；出站 %d 次，错误 %v", f.outbound(), err)
		}
	})
}

// 字段不合格的结果与返回值无效一样：不留缓存，也不算来源恢复。
func TestPluginDiscardsInvalidFields(t *testing.T) {
	credit := `"source_url":"https://fixture.invalid/1","external_id":"1"`
	for _, tc := range []struct {
		name, bad, good string
		capability      sources.Capability
		call            func(context.Context, *Source) error
	}{
		{"空歌词", `{"kind":"plain","text":"",` + credit + `}`, `{"kind":"plain","text":"歌词",` + credit + `}`, sources.LyricsLookup,
			func(ctx context.Context, p *Source) error {
				_, err := p.LyricsFor(ctx, sources.LyricsQuery{Title: "歌"})
				return err
			}},
		{"没有正文的简介", `{"text":"","lang":"zh",` + credit + `}`, `{"text":"简介","lang":"zh",` + credit + `}`, sources.ArtistBioLookup,
			func(ctx context.Context, p *Source) error {
				_, err := p.ArtistBio(ctx, sources.ArtistLinks{Name: "艺人"}, "zh")
				return err
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hits, body := 0, tc.bad
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits++
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, body)
			}))
			defer server.Close()
			p := fixtureSource(t, "../../plugins/examples/lyrics-demo/main.go", server.URL, tc.capability)
			now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
			policy := sources.NewQueuePolicy(func() time.Time { return now })
			ctx := policy.Context(t.Context(), sources.QueueNormal, nil)
			now = policy.Unavailable(ctx, "plugin:"+p.Manifest.ID).RetryAt
			if err := tc.call(ctx, p); !errors.Is(err, sources.ErrInvalidResponse) || !policy.HasFailure("plugin:"+p.Manifest.ID) {
				t.Fatalf("坏结果的错误为 %v，来源仍在失败 %t", err, policy.HasFailure("plugin:"+p.Manifest.ID))
			}
			body = tc.good
			if err := tc.call(ctx, p); err != nil || hits != 2 || policy.HasFailure("plugin:"+p.Manifest.ID) {
				t.Fatalf("恢复后共出站 %d 次、错误 %v、来源仍在失败 %t", hits, err, policy.HasFailure("plugin:"+p.Manifest.ID))
			}
		})
	}
}
