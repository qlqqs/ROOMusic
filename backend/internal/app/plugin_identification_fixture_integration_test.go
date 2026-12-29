package app

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

const (
	identFirst   = "plugin:track-nested-demo"
	identSecond  = "plugin:second-archive"
	identTitle   = "合成发行手记"
	identArtist  = "合成室内乐团"
	identSamples = "curation/plugin-identification"
)

var identSongs = []string{"渡口", "风标", "山脊", "归途"}

// 内置模拟服务处理 MB 等请求。档案插件的测试目录可以返回同组多版、分页曲表和逐来源的错误。
type identificationUpstream struct {
	builtin            http.Handler
	mu                 sync.Mutex
	calls              []string
	status             map[string]int
	groups             []string
	pageSize           int
	albumOffset        int
	unavailableTracks  int
	trackPositions     []int
	nameSearchAnyCount bool
	matchMusicBrainz   bool
	observeNameSearch  func(*http.Request)
}

func (m *identificationUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/plugins/") {
		m.builtin.ServeHTTP(w, r)
		return
	}
	source, path, albumRequest := strings.Cut(strings.TrimPrefix(r.URL.Path, "/plugins/"), "/main/albums/")
	if !albumRequest {
		http.NotFound(w, r)
		return
	}
	source = "plugin:" + source
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, source+"/"+path)
	if code := m.status[source]; code != 0 {
		w.WriteHeader(code)
		return
	}
	type obj = map[string]any
	q := r.URL.Query()
	title, artist, songs := identTitle, identArtist, identSongs
	seconds := func(i int) int { return 180 + i }
	if m.matchMusicBrainz {
		title, artist = fileIDMBAlbum, fileIDMBArtist
		songs = []string{fileIDMBTracks[0].title, fileIDMBTracks[1].title}
		seconds = func(i int) int { return int(fileIDMBTracks[i].seconds) }
	}
	credits := []obj{{"name": artist}}
	declaredTracks := len(songs) + m.unavailableTracks
	album := func(i int) obj {
		return obj{"code": fmt.Sprintf("album-%d", i+1+m.albumOffset), "name": title, "albumCredits": credits, "issued": "2024-08", "trackCount": declaredTracks,
			"jacket": "https://catalog.example.org/front.jpg",
			"pressing": obj{"genres": []string{"Folk"}, "group": obj{"id": m.groups[i], "title": title, "primary_type": "Album"},
				"barcodes": []string{"0012345678905"}, "imprints": []obj{{"name": "外部厂牌", "catalog": "SYN-24"}}}}
	}
	song := func(i int) obj {
		position := i + 1
		if m.trackPositions != nil {
			position = m.trackPositions[i]
		}
		return obj{"number": 41 + i, "index": position, "disc": 1, "name": songs[i], "performers": credits,
			"page": fmt.Sprintf("https://catalog.example.org/songs/%d", 41+i), "playback": obj{"milliseconds": seconds(i) * 1000}}
	}
	var body obj
	switch path {
	case "by-name":
		if m.observeNameSearch != nil {
			m.observeNameSearch(r)
		}
		var rows []obj
		if q.Get("name") == title && q.Get("credited") == artist &&
			(m.nameSearchAnyCount || q.Get("track_count") == strconv.Itoa(len(songs))) {
			for i := range m.groups {
				rows = append(rows, album(i))
			}
		}
		if len(rows) == 0 {
			http.NotFound(w, r)
			return
		}
		body = obj{"count": len(rows), "albums": rows}
	case "search":
		var rows []obj
		i := slices.Index(songs, q.Get("name"))
		if i >= 0 && q.Get("duration_s") == strconv.Itoa(seconds(i)) && q.Get("credited") == artist {
			for j := range m.groups {
				rows = append(rows, obj{"album": album(j), "songs": []obj{song(i)}})
			}
		}
		body = obj{"count": len(rows), "albums": rows}
	case "tracks":
		index, err := strconv.Atoi(strings.TrimPrefix(q.Get("code"), "album-"))
		index -= m.albumOffset
		if err != nil || index < 1 || index > len(m.groups) {
			http.NotFound(w, r)
			return
		}
		start := 0
		if q.Get("cursor") != "" {
			start, err = strconv.Atoi(q.Get("cursor"))
			if err != nil || start < 0 || start >= len(songs) {
				http.NotFound(w, r)
				return
			}
		}
		end := min(start+m.pageSize, len(songs))
		var rows []obj
		for i := start; i < end; i++ {
			rows = append(rows, song(i))
		}
		cursor := ""
		if end < len(songs) {
			cursor = strconv.Itoa(end)
		}
		body = obj{"album": album(index - 1), "discCount": 1, "trackCount": declaredTracks, "cursor": cursor, "complete": cursor == "" && m.unavailableTracks == 0,
			"discs": []obj{{"position": 1, "track_count": declaredTracks, "songs": rows}}}
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

type identificationFixture struct {
	*pluginTestHost
	clock *programClock
	mock  *identificationUpstream
	root  string
}

func newIdentificationFixture(t *testing.T, groups ...string) *identificationFixture {
	t.Helper()
	mock, err := upstreammock.New(upstreammock.Options{})
	requireCurationOK(t, err)
	upstream := &identificationUpstream{builtin: mock, groups: groups, pageSize: len(identSongs), status: map[string]int{}}
	f := newPluginProgramFixture(t, upstream, WithIndexRefreshGap(0))
	f.mock = upstream
	f.addPlugin(t, identFirst, "1.0.0")
	return f
}

func newPluginProgramFixture(t *testing.T, upstream http.Handler, options ...Option) *identificationFixture {
	t.Helper()
	return newLoggedPluginProgramFixture(t, slog.New(slog.NewTextHandler(io.Discard, nil)), upstream, options...)
}

func newLoggedPluginProgramFixture(t *testing.T, logger *slog.Logger, upstream http.Handler, options ...Option) *identificationFixture {
	t.Helper()
	server := httptest.NewServer(upstream)
	t.Cleanup(server.Close)
	clock := newProgramClock()
	options = append(options, WithCurationProgram(true, clock.options()))
	app := newConfiguredIntegrationTestApplication(t, logger, config.Server{UpstreamMockURL: server.URL}, options...)
	clock.wait(t)
	f := &identificationFixture{pluginTestHost: &pluginTestHost{integrationTestApplication: app, admin: app.createUser(t, "admin")}, clock: clock, root: uuid.New()}
	mustExec(t, app, `INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'active',1)`, f.root, app.allowedRoot)
	for _, id := range []string{"musicbrainz", "coverartarchive", "lrclib"} {
		f.enable(t, id, false)
	}
	f.call(t, "PUT", curationBase+"/settings", enabledCurationSettings(nil), 200)
	return f
}

func (f *identificationFixture) addPlugin(t *testing.T, source, version string) {
	t.Helper()
	m, wasm := examplePluginFiles(t, "track-nested-demo")
	m.ID, m.Version = strings.TrimPrefix(source, "plugin:"), version
	if source == identSecond {
		m.Name = "第二档案源"
	}
	f.install(t, m, wasm, sources.TrackSearch, sources.AlbumSearch, sources.AlbumTracks)
	f.enable(t, source, true)
}

func (f *identificationFixture) release(t *testing.T, title string, single bool) (string, string) {
	t.Helper()
	n := len(identSongs)
	if single {
		n = 1
	}
	status := make([]string, n)
	for i := range status {
		status[i] = "present"
	}
	id, group := insertGroupedRelease(t, f.integrationTestApplication, f.root, groupedRelease{title: title, artist: identArtist, tracks: status})
	for i := range n {
		mustExec(t, f.integrationTestApplication, `UPDATE tracks SET title=$3,artist=$4,duration_seconds=$5 WHERE medium_id IN(SELECT id FROM media WHERE release_id=$1) AND position=$2`, id, i+1, identSongs[i], identArtist, 180+i)
	}
	mustExec(t, f.integrationTestApplication, `UPDATE releases SET label='原有厂牌',album_artist=$2 WHERE id=$1`, id, identArtist)
	if single {
		mustExec(t, f.integrationTestApplication, `UPDATE releases SET candidate_kind='loose_unknown' WHERE id=$1`, id)
	}
	refreshFixtureLayers(t, f.integrationTestApplication, id)
	return id, group
}

func (f *identificationFixture) run(t *testing.T) { t.Helper(); f.clock.advance(t, 7*time.Hour) }

func (f *identificationFixture) wantCalls(t *testing.T, want ...string) {
	t.Helper()
	f.mock.mu.Lock()
	defer f.mock.mu.Unlock()
	if !slices.Equal(f.mock.calls, want) {
		t.Errorf("上游请求 %v，期望 %v", f.mock.calls, want)
	}
}

func (f *identificationFixture) result(t *testing.T, id, source, status string) curation.ReleaseMatchResult {
	t.Helper()
	var data struct{ Results []curation.ReleaseMatchResult }
	getJSON(t, f.integrationTestApplication, &f.admin, curationBase+"/releases/"+id+"/match-results", &data)
	for _, row := range data.Results {
		if row.Source == source && row.Status == status {
			return row
		}
	}
	t.Fatalf("发行 %s 缺少 %s 的 %s 结论，实际 %+v，队列 %s", id, source, status, data.Results, programString(t, f.integrationTestApplication, `SELECT coalesce(jsonb_agg(jsonb_build_array(subject,status,result))::text,'[]') FROM curation_work_states WHERE target_id=$1`, id))
	return curation.ReleaseMatchResult{}
}

func (f *identificationFixture) count(t *testing.T, want int, sql string, args ...any) {
	t.Helper()
	if got := countRows(t, f.integrationTestApplication, sql, args...); got != want {
		t.Errorf("%s 参数 %v 得到 %d，期望 %d", sql, args, got, want)
	}
}
