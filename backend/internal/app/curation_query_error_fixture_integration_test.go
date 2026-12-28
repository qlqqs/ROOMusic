package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/coverartarchive"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

// 假来源对一张专辑名字查询的回答。没有登记的专辑按夹具目录回答，目录只有插件的 identTitle。
const (
	answerNone     = "没有这张"
	answerBroken   = "返回的内容无效"
	answerFailing  = "只有这张的请求失败"
	answerLimited  = "限流"
	answerMatch    = "有一张对得上"
	answerConflict = "两张分不出"
	answerGroup    = "同一组的两版" // 只有 MusicBrainz 用
)

// lookupAnswers 让 MusicBrainz 和档案插件按来源与专辑名回答，用例据此走出各种识别状态。
type lookupAnswers struct {
	mu       sync.Mutex
	answers  map[[2]string]string
	requests map[[2]string]int
	editions map[string]map[string]any
	hold     map[[2]string]chan struct{} // 查询这张专辑的请求停在这里，直到用例放行
	entered  chan string
}

func (a *lookupAnswers) set(source, title, answer string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.answers[[2]string{source, title}] = answer
}

// lookups 返回按名字查这张专辑的请求数。
func (a *lookupAnswers) lookups(source, title string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.requests[[2]string{source, title}]
}

func musicBrainzEdition(title string) map[string]any {
	artist := []any{map[string]any{"name": identArtist, "artist": map[string]any{"id": "10000000-0000-4000-8000-00000000aaaa", "name": identArtist}}}
	id, group := uuid.New(), uuid.New()
	tracks := make([]any, len(identSongs))
	for i, song := range identSongs {
		length := (180 + i) * 1000
		tracks[i] = map[string]any{"id": uuid.New(), "position": i + 1, "number": fmt.Sprint(i + 1), "title": song, "length": length,
			"recording": map[string]any{"id": uuid.New(), "title": song, "length": length}}
	}
	return map[string]any{"id": id, "title": title, "status": "Official", "date": "2020-01-01", "score": 100, "track-count": len(tracks), "artist-credit": artist,
		"release-group": map[string]any{"id": group, "title": title, "primary-type": "Album", "first-release-date": "2020-01-01", "artist-credit": artist},
		"media":         []any{map[string]any{"position": 1, "format": "CD", "track-count": len(tracks), "tracks": tracks}}}
}

// edition 登记一张可以按编号读取的 MusicBrainz 发行，供粘贴编号使用。
func (a *lookupAnswers) edition(title string) string {
	release := musicBrainzEdition(title)
	a.mu.Lock()
	defer a.mu.Unlock()
	id := release["id"].(string)
	a.editions[id] = release
	return id
}

func (a *lookupAnswers) serve(w http.ResponseWriter, r *http.Request) bool {
	source, title := "", ""
	switch path := r.URL.Path; {
	case strings.HasPrefix(path, "/musicbrainz/ws/2/release/"):
		a.mu.Lock()
		release := a.editions[strings.TrimPrefix(path, "/musicbrainz/ws/2/release/")]
		a.mu.Unlock()
		if release == nil {
			return false
		}
		writeLookupJSON(w, release)
		return true
	case path == "/musicbrainz/ws/2/release":
		source = apicontract.MusicBrainz
	case strings.HasPrefix(path, "/plugins/") && strings.HasSuffix(path, "/by-name"):
		id, _, _ := strings.Cut(strings.TrimPrefix(path, "/plugins/"), "/")
		source, title = "plugin:"+id, r.URL.Query().Get("name")
	default:
		return false
	}
	a.mu.Lock()
	if source == apicontract.MusicBrainz {
		query := r.URL.Query().Get("query")
		for key := range a.answers {
			if key[0] == source && strings.Contains(query, key[1]) {
				title = key[1]
			}
		}
	}
	key := [2]string{source, title}
	answer := a.answers[key]
	a.requests[key]++
	hold := a.hold[key]
	var found []any
	if count := map[string]int{answerMatch: 1, answerConflict: 2, answerGroup: 2}[answer]; source == apicontract.MusicBrainz && count > 0 {
		for _, release := range a.editions {
			if release["title"] == title && len(found) < count {
				found = append(found, release)
			}
		}
		for len(found) < count {
			release := musicBrainzEdition(title)
			if answer == answerGroup && len(found) > 0 {
				release["release-group"] = found[0].(map[string]any)["release-group"]
			}
			a.editions[release["id"].(string)] = release
			found = append(found, release)
		}
	}
	a.mu.Unlock()
	if hold != nil {
		a.entered <- title
		select {
		case <-hold:
		case <-r.Context().Done():
			return true
		}
	}
	switch answer {
	case answerNone:
		if source != apicontract.MusicBrainz {
			http.NotFound(w, r)
			return true
		}
		writeLookupJSON(w, map[string]any{"count": 0, "offset": 0, "releases": []any{}})
	case answerBroken:
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"releases":`)
	case answerFailing:
		w.WriteHeader(http.StatusBadGateway)
	case answerLimited:
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(http.StatusTooManyRequests)
	default:
		if source != apicontract.MusicBrainz {
			return false // 交给夹具里的档案插件目录
		}
		if found == nil {
			found = []any{}
		}
		writeLookupJSON(w, map[string]any{"count": len(found), "offset": 0, "releases": found})
	}
	return true
}

func writeLookupJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(body)
}

// lookupFixture 在真实的整理程序上走识别：MusicBrainz 启用，程序时钟不早于数据库时间。
type lookupFixture struct {
	*identificationFixture
	*lookupAnswers
}

func newLookupFixture(t *testing.T, plugins ...string) *lookupFixture {
	t.Helper()
	builtin, err := upstreammock.New(upstreammock.Options{})
	requireCurationOK(t, err)
	answers := &lookupAnswers{answers: map[[2]string]string{}, requests: map[[2]string]int{}, editions: map[string]map[string]any{},
		hold: map[[2]string]chan struct{}{}, entered: make(chan string, 1)}
	catalog := &identificationUpstream{builtin: builtin, groups: []string{"lookup-group"}, pageSize: len(identSongs), status: map[string]int{}}
	f := newPluginProgramFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !answers.serve(w, r) {
			catalog.ServeHTTP(w, r)
		}
	}), WithIndexRefreshGap(0), WithCurationSources(sources.Options{Limiter: sources.NewLimiter(0, nil, nil)}, coverartarchive.Options{}, sources.Options{}))
	f.mock = catalog
	// 数据库的时间只到微秒。时钟带着更细的零头停在到期那一刻，工作者会认为还差一点而反复空转。
	f.clock.now.Store(time.Now().Add(time.Second).Truncate(time.Microsecond).UnixNano())
	for _, plugin := range plugins {
		f.addPlugin(t, plugin, "1.0.0")
	}
	f.enable(t, apicontract.MusicBrainz, true)
	return &lookupFixture{f, answers}
}

// album 放一张曲目齐全的专辑，answers 是各来源对它的回答，写作 来源、回答 交替。
func (f *lookupFixture) album(t *testing.T, title string, answers ...string) string {
	t.Helper()
	for i := 0; i < len(answers); i += 2 {
		f.set(answers[i], title, answers[i+1])
	}
	id, _ := f.release(t, title, false)
	return id
}

// unnamed 放一张没有艺人名和编号的专辑，本地线索不足以查询。
func (f *lookupFixture) unnamed(t *testing.T, title string) string {
	t.Helper()
	id := f.album(t, title)
	mustExec(t, f.integrationTestApplication, `UPDATE releases SET artist='',album_artist='' WHERE id=$1`, id)
	mustExec(t, f.integrationTestApplication, `UPDATE tracks SET artist='' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, id)
	refreshFixtureLayers(t, f.integrationTestApplication, id)
	return id
}

// settle 先走一轮盘点，再按程序自己的等待时间推进，直到各行都到达期望的状态。
func (f *lookupFixture) settle(t *testing.T, subject string, want map[string]string) {
	t.Helper()
	d := f.clock.advance(t, 7*time.Hour)
	f.follow(t, d, subject, want)
}

func (f *lookupFixture) follow(t *testing.T, d time.Duration, subject string, want map[string]string) {
	t.Helper()
	var got map[string]string
	for range 60 {
		got = f.statuses(t, subject, want)
		if len(got) == 0 {
			return
		}
		d = f.clock.advance(t, min(max(d, time.Second), 30*time.Minute))
	}
	t.Fatalf("%s 没有走到期望的状态，仍不同的有 %v，期望 %v", subject, got, want)
}

func (f *lookupFixture) statuses(t *testing.T, subject string, want map[string]string) map[string]string {
	t.Helper()
	different := map[string]string{}
	for id, status := range want {
		if got := b3WorkState(t, f.integrationTestApplication, subject, id).Status; got != status {
			different[id] = got
		}
	}
	return different
}

// forget 清掉来源的响应缓存，下一次查询重新请求假来源。
func (f *lookupFixture) forget(t *testing.T) {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(f.dataDirectory, "sources", "cache", "*"))
	requireCurationOK(t, err)
	for _, dir := range dirs {
		requireCurationOK(t, os.RemoveAll(dir))
	}
}

// backdate 把插件的查询快照记成数据库此刻取得的。程序时钟推进得比数据库快，
// 不这样做，管理员随后要求的重查会被当成早于快照。
func (f *lookupFixture) backdate(t *testing.T) {
	t.Helper()
	mustExec(t, f.integrationTestApplication, `UPDATE external_snapshots SET fetched_at=least(fetched_at,now())`)
}

func (f *lookupFixture) details(t *testing.T, id string) curation.MatchDetails {
	t.Helper()
	var details curation.MatchDetails
	getJSON(t, f.integrationTestApplication, &f.admin, curationBase+"/releases/"+id+"/match-results", &details)
	return details
}

func matchSource(t *testing.T, details curation.MatchDetails, source string) curation.MatchSource {
	t.Helper()
	i := slices.IndexFunc(details.Sources, func(s curation.MatchSource) bool { return s.ID == source })
	if i < 0 {
		t.Fatalf("来源对照缺少 %s：%+v", source, details.Sources)
	}
	return details.Sources[i]
}

// conclusion 返回来源结论的状态，没有结论时为空。
func conclusion(details curation.MatchDetails, source string) string {
	for _, r := range details.Results {
		if r.Source == source {
			return r.Status
		}
	}
	return ""
}

func (f *lookupFixture) post(t *testing.T, id, action string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return f.request(t, http.MethodPost, curationBase+"/releases/"+id+"/"+action, body, &f.admin, idempotencyHeader(uuid.New()))
}

// dismiss 从网页入口确认整张专辑都不匹配，返回操作编号。
func (f *lookupFixture) dismiss(t *testing.T, id string) string {
	t.Helper()
	return unmatchedDismissalReceipt(t, f.post(t, id, "match-dismissal", map[string]string{"scope": "release", "reason": "合成来源里没有这张"}))
}

func (f *lookupFixture) undo(t *testing.T, operation string) {
	t.Helper()
	requireStewardAPIStatus(t, f.request(t, http.MethodPost, revertPath(operation), nil, &f.admin, idempotencyHeader(uuid.New())), http.StatusOK)
}

// sourceQueue 读取待处理的外部来源，同时核对数目。
func (f *lookupFixture) sourceQueue(t *testing.T) map[string]string {
	t.Helper()
	page, response := readInbox(t, f.integrationTestApplication, &f.admin, "?category=source")
	states := map[string]string{}
	for _, item := range page.Items {
		states[strings.TrimPrefix(item.Key, "release:")] = item.Open.Source.State
	}
	if len(states) != len(page.Items) || page.Summary["open"]["source"] != len(page.Items) || page.Pagination.Total != len(page.Items) {
		t.Fatalf("外部来源的数目与列表不一致：%s", response.Body)
	}
	return states
}

// progress 直接读曲库页的统计，不经过接口的 5 秒缓存。
func (f *lookupFixture) progress(t *testing.T) curation.ReleaseProgress {
	t.Helper()
	progress, err := curation.NewWriter(f.database, f.dataDirectory, nil).Progress(t.Context(), program.MatchRuleVersion, nil)
	requireCurationOK(t, err)
	return progress.Releases
}
