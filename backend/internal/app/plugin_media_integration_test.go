package app

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/plugins"
	"github.com/qlqq/roomusic/backend/internal/plugins/runtime/runtimetest"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

const (
	pluginMediaCandidates = "curation/plugin-media/candidates"
	pluginMediaIssues     = "curation/plugin-media/issues"
	mediaCover            = "plugin:media-cover"
	mediaCoverLookup      = "/plugins/media-cover/main/cover"
	mediaCoverFile        = "/plugins/media-cover/main/cover.png"
	mediaNestedFile       = "/plugins/track-nested-demo/main/covers/album-12.jpg"
	mediaLyricsLookup     = "/plugins/lyrics-demo/main/lyrics"
)

type mediaFixture struct {
	*identificationFixture
	mu       sync.Mutex
	requests []*url.URL
}

func newMediaFixture(t *testing.T, respond func(http.ResponseWriter, *http.Request) bool) *mediaFixture {
	t.Helper()
	return newLoggedMediaFixture(t, slog.New(slog.NewTextHandler(io.Discard, nil)), respond)
}

func newLoggedMediaFixture(t *testing.T, logger *slog.Logger, respond func(http.ResponseWriter, *http.Request) bool) *mediaFixture {
	t.Helper()
	mock, err := upstreammock.New(upstreammock.Options{})
	requireCurationOK(t, err)
	png, err := os.ReadFile("../upstreammock/testdata/cover.png")
	requireCurationOK(t, err)
	f := &mediaFixture{}
	f.identificationFixture = newLoggedPluginProgramFixture(t, logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.URL)
		f.mu.Unlock()
		if respond != nil && respond(w, r) {
			return
		}
		switch r.URL.Path {
		case mediaCoverFile, mediaNestedFile:
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png)
		default:
			mock.ServeHTTP(w, r)
		}
	}))
	return f
}

func (f *mediaFixture) queries(path string) []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []url.Values
	for _, u := range f.requests {
		if u.Path == path {
			out = append(out, u.Query())
		}
	}
	return out
}

func (f *mediaFixture) lyricsPlugin(t *testing.T, echo bool) {
	t.Helper()
	var flags []string
	if !echo {
		flags = []string{"-ldflags", "-X main.echoLyrics=off"}
	}
	m, wasm := examplePluginFiles(t, "lyrics-demo", flags...)
	f.install(t, m, wasm, sources.LyricsLookup, sources.ArtistBioLookup)
	f.enable(t, demoPluginSource, true)
}

func (f *mediaFixture) coverPlugin(t *testing.T) {
	t.Helper()
	wasm := runtimetest.Build(t, filepath.Join(f.dataDirectory, "plugins"), "../../plugins/examples/lyrics-demo", "../plugins/testdata/media_cover.go")
	m := plugins.Manifest{ID: "media-cover", Name: "合成封面源", Author: "ROOMusic", Version: "1.0.0", ABI: plugins.ABIVersion,
		Upstreams: []plugins.Upstream{{ID: "main", BaseURL: "https://images.example.org"}}}
	f.install(t, m, wasm, sources.CoverArt)
	f.enable(t, mediaCover, true)
}

func (f *mediaFixture) oneTrack(t *testing.T, album, song, artist string) (string, string) {
	t.Helper()
	track := uuid.New()
	id, _ := insertGroupedRelease(t, f.integrationTestApplication, f.root, groupedRelease{title: album, artist: artist, tracks: []string{"present"}, trackIDs: []string{track}})
	mustExec(t, f.integrationTestApplication, `UPDATE tracks SET title=$2,duration_seconds=180 WHERE id=$1`, track, song)
	refreshFixtureLayers(t, f.integrationTestApplication, id)
	return id, track
}

func (f *mediaFixture) link(t *testing.T, source, kind, id, external string) {
	t.Helper()
	mustExec(t, f.integrationTestApplication, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
 VALUES(gen_random_uuid(),$1,$2,$3,$4,'search','strong')`, source, kind, id, external)
}

func TestPostgreSQLPluginMediaByID(t *testing.T) {
	f := newMediaFixture(t, nil)
	m, wasm := examplePluginFiles(t, "itunes")
	f.install(t, m, wasm, sources.CoverArt, sources.TrackSearch, sources.AlbumSearch, sources.AlbumTracks, sources.FileIDLookup)
	f.enable(t, "plugin:"+m.ID, true)
	f.lyricsPlugin(t, true)
	id, track := f.oneTrack(t, "合成专辑名", "合成曲名", "合成艺人名")
	f.link(t, "plugin:"+m.ID, "release", id, "jp:910002")
	f.link(t, demoPluginSource, "release", id, "demo-album")
	f.link(t, demoPluginSource, "track", track, "demo-track-tide")
	mustExec(t, f.integrationTestApplication, `INSERT INTO external_snapshots(source,entity_type,entity_id,request,body,fetched_at)
 VALUES($1,'release','demo-album','album_tracks','{"Media":[{"Tracks":[{"ID":"demo-track-tide","lyric_refs":[{"external_id":"demo-tide"}]}]}]}',now())`, demoPluginSource)
	f.run(t)
	f.count(t, 1, `SELECT count(*) FROM release_external_artworks WHERE release_id=$1 AND source=$2 AND unverified_plugin_version IS NULL`, id, "plugin:"+m.ID)
	f.count(t, 1, `SELECT count(*) FROM track_external_lyrics WHERE track_id=$1 AND source=$2 AND external_id='demo-tide' AND lyrics LIKE '%潮汐%' AND unverified_plugin_version IS NULL`, track, demoPluginSource)
	f.count(t, 0, `SELECT count(*) FROM catalog_attention_items WHERE release_id=$1 AND kind='plugin_unverified'`, id)
	if q := f.queries("/plugins/itunes-demo/main/lookup"); !slices.ContainsFunc(q, func(v url.Values) bool {
		return v.Get("id") == "910002" && v.Get("country") == "jp" && v.Get("entity") != "song"
	}) {
		t.Errorf("未按插件专辑编号查封面，查询为 %v", q)
	}
	if q := f.queries(mediaLyricsLookup); len(q) != 1 || q[0].Get("track_id") != "demo-track-tide" || q[0].Get("lyrics_id") != "demo-tide" {
		t.Errorf("预期直接按歌词编号查询，实际 %v", q)
	}
}

func TestPostgreSQLPluginMediaNoLink(t *testing.T) {
	f := newMediaFixture(t, nil)
	f.coverPlugin(t)
	f.enable(t, "coverartarchive", true)
	id, _ := f.oneTrack(t, "未收录专辑", "合成曲目", "合成艺人")
	f.run(t)
	f.count(t, 0, `SELECT count(*) FROM external_links WHERE object_id=$1`, id)
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range f.requests {
		if strings.HasPrefix(u.Path, "/coverartarchive/") || strings.HasPrefix(u.Path, "/plugins/media-cover/") {
			t.Errorf("未对应的专辑发出了封面请求 %s", u)
		}
	}
}

func TestPostgreSQLPluginMediaNameEcho(t *testing.T) {
	for _, match := range []bool{true, false} {
		name := "mismatch"
		if match {
			name = "match"
		}
		t.Run(name, func(t *testing.T) {
			f := newMediaFixture(t, func(w http.ResponseWriter, r *http.Request) bool {
				who := "纸屿"
				if !match {
					who = "另一位艺人"
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case mediaCoverLookup:
					_ = json.NewEncoder(w).Encode(map[string]any{"url": "https://images.example.org/cover.png", "title": "潮线以北", "artist": who})
				case mediaLyricsLookup:
					_ = json.NewEncoder(w).Encode(map[string]any{"kind": "plain", "text": "合成歌词", "source_url": "https://lyrics.example.org/api/song", "external_id": "by-name", "title": "潮汐信箱", "artist": who, "duration_seconds": 180})
				default:
					return false
				}
				return true
			})
			f.lyricsPlugin(t, true)
			f.coverPlugin(t)
			id, track := f.oneTrack(t, "潮线以北", "潮汐信箱", "纸屿")
			f.link(t, identFirst, "release", id, "no-jacket")
			f.run(t)
			want := 0
			if match {
				want = 1
			}
			if len(f.queries(mediaCoverLookup)) == 0 || len(f.queries(mediaLyricsLookup)) == 0 {
				t.Fatal("未向封面和歌词插件查询")
			}
			f.count(t, want, `SELECT count(*) FROM release_external_artworks WHERE release_id=$1 AND source=$2`, id, mediaCover)
			f.count(t, want, `SELECT count(*) FROM track_external_lyrics WHERE track_id=$1 AND source=$2 AND lyrics='合成歌词'`, track, demoPluginSource)
			f.count(t, 0, `SELECT count(*) FROM catalog_attention_items WHERE release_id=$1 AND kind='plugin_unverified'`, id)
		})
	}
}

func TestPostgreSQLPluginMediaReviewSamplesAndRevert(t *testing.T) {
	f := newMediaFixture(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != mediaCoverLookup {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"url":"https://images.example.org/cover.png"}`))
		return true
	})
	f.lyricsPlugin(t, false)
	f.coverPlugin(t)
	id, track := f.oneTrack(t, "潮线以北", "潮汐信箱", "纸屿")
	f.link(t, identFirst, "release", id, "no-jacket")
	mustExec(t, f.integrationTestApplication, `UPDATE users SET username=$2 WHERE id=$1`, f.admin.id, inboxUsername)
	f.run(t)
	samples := newAPISampleRecorder(t, f.integrationTestApplication)
	samples.scope = pluginMediaIssues
	samples.forbid(f.admin.token)
	detail := func() governance.ReleaseIssues {
		t.Helper()
		var issues governance.ReleaseIssues
		getJSON(t, f.integrationTestApplication, &f.admin, "/api/v1/releases/"+id+"/issues", &issues)
		return issues
	}
	list := func(status string, want int, save bool) {
		t.Helper()
		r := f.call(t, "GET", "/api/v1/release-issues?category=plugin_unverified&status="+status, nil, 200)
		var p struct {
			Items      []governance.IssueListItem
			Summary    governance.IssueSummary
			Pagination struct{ Total int64 }
		}
		requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &p))
		if len(p.Items) != min(1, want) || p.Pagination.Total != int64(min(1, want)) {
			t.Fatalf("%s 筛选得到 %+v", status, p)
		}
		count := p.Summary.Open.PluginUnverified
		if status == "reviewed" {
			count = p.Summary.Reviewed.PluginUnverified
		}
		if count != int64(min(1, want)) {
			t.Errorf("%s 筛选汇总 %d", status, count)
		}
		if want > 0 {
			item := p.Items[0]
			counts := item.Open
			if status == "reviewed" {
				counts = item.Reviewed
			}
			var problems []struct {
				Kind     string
				Reviewed bool
			}
			requireCurationOK(t, json.Unmarshal(item.Issues, &problems))
			if item.Release.ID != id || counts.PluginUnverified != int64(want) || len(problems) != want {
				t.Errorf("%s 条目计数或问题有误 %+v", status, item)
			}
			for _, problem := range problems {
				if problem.Kind != "plugin_unverified" || problem.Reviewed != (status == "reviewed") {
					t.Errorf("筛选包含其他问题 %+v", problem)
				}
			}
		}
		if save {
			samples.record(pluginMediaIssues+"/list-"+status, r, 200)
			samples.record(pluginMediaIssues+"/detail-"+status, f.call(t, "GET", "/api/v1/releases/"+id+"/issues", nil, 200), 200)
		}
	}
	list("open", 2, true)
	page, response := readInbox(t, f.integrationTestApplication, &f.admin, "?category=fields")
	requireInboxKeys(t, page, "release:"+id)
	if open := page.Items[0].Open; open == nil || open.Fields != 2 || open.Plugin != 2 || page.Summary["open"]["fields"] != 1 {
		t.Fatalf("插件资料应计入字段及插件子计数：%+v", page)
	}
	samples.record(pluginMediaIssues+"/inbox-open-fields", response, 200)
	list("reviewed", 0, false)
	ops := map[string]string{}
	for _, key := range []string{"plugin_unverified:artwork", "plugin_unverified:" + track + ":lyrics"} {
		issues := detail()
		i := slices.IndexFunc(issues.Fields, func(field governance.FieldIssue) bool { return field.Issue == key })
		if i < 0 {
			t.Fatalf("缺少 %s：%+v", key, issues.Fields)
		}
		field := issues.Fields[i]
		var evidence struct {
			Source      string
			OperationID string `json:"operation_id"`
			ExternalID  string `json:"external_id"`
			Version     string `json:"plugin_version"`
		}
		requireCurationOK(t, json.Unmarshal(field.Evidence, &evidence))
		if !field.Reviewable || field.Status != "open" || field.Basis == nil || evidence.Version == "" || evidence.ExternalID == "" || !uuid.Valid(evidence.OperationID) {
			t.Fatalf("缺少核对依据 %+v", field)
		}
		var plugin struct {
			Source     string
			SourceName string `json:"source_name"`
			ExternalID string `json:"external_id"`
		}
		requireCurationOK(t, json.Unmarshal(field.Plugin, &plugin))
		name := programString(t, f.integrationTestApplication,
			`SELECT manifest->>'name' FROM source_plugins WHERE 'plugin:'||id=$1`, evidence.Source)
		if plugin.Source != evidence.Source || plugin.SourceName == "" || plugin.SourceName != name || plugin.ExternalID != evidence.ExternalID {
			t.Fatalf("插件资料=%+v，依据=%+v，插件名=%q", plugin, evidence, name)
		}
		if field.Field == "lyrics" && (field.TrackID == nil || *field.TrackID != track || field.TrackTitle == nil || *field.TrackTitle != "潮汐信箱") {
			t.Fatalf("歌词问题缺少曲目信息：%+v", field)
		}
		ops[evidence.Source] = evidence.OperationID
		r := f.request(t, "POST", issueReviewPath(id), reviewBody(issues.Revision, key, *field.Basis), &f.admin, idempotencyHeader(uuid.New()))
		if r.Code != 200 {
			t.Fatalf("核对 %s：%d %s", key, r.Code, r.Body)
		}
	}
	list("open", 0, false)
	list("reviewed", 2, true)
	for _, field := range detail().Fields {
		if field.Review == nil {
			t.Fatalf("已核对问题缺少记录：%+v", field)
		}
		requireInboxActor(t, field.Review.By, "user", f.admin.id, "")
	}
	samples.finish()
	f.count(t, 1, `SELECT count(*) FROM release_external_artworks WHERE release_id=$1 AND source=$2`, id, mediaCover)
	f.count(t, 1, `SELECT count(*) FROM track_external_lyrics WHERE track_id=$1 AND lyrics LIKE '%潮汐%'`, track)
	fix := cMatchFixture(f.integrationTestApplication, f.admin)
	r := fix.revert(t, &f.admin, ops[mediaCover], uuid.New())
	if r.Code != 200 {
		t.Fatalf("撤销封面：%d %s", r.Code, r.Body)
	}
	list("reviewed", 1, false)
	f.count(t, 0, `SELECT count(*) FROM release_external_artworks WHERE release_id=$1`, id)
	out := fix.scope(t, curation.Scope{Kind: "provider", Provider: demoPluginSource}, "", uuid.New(), "revert-plugin-media")
	if out.Reverted != 1 || len(out.Skipped) != 0 {
		t.Fatalf("按歌词来源整批撤销：%+v", out)
	}
	f.count(t, 0, `SELECT count(*) FROM track_external_lyrics WHERE track_id=$1`, track)
	list("open", 0, false)
	list("reviewed", 0, false)
}
