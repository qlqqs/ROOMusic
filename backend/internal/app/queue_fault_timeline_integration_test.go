package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/plugins/runtime/runtimetest"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/coverartarchive"
	"github.com/qlqq/roomusic/backend/internal/sources/lrclib"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

// 本文件让本地假服务真实返回 500、429 或插件的“稍后再试”，按程序时钟走完整条时间线，
// 核对哪些失败算到专辑头上、每个窗口发几个请求、什么时候再试。

type faultRequest struct {
	at     time.Duration
	album  string
	failed bool
}

// faultTimeline 记下每个请求发生的时刻和专辑。核对来源会重发最近一次成功的请求，所以坏专辑自己的请求都是它自己的尝试。
type faultTimeline struct {
	clock   *programClock
	app     *integrationTestApplication
	subject string
	start   int64
	ids     map[string]string
	delay   time.Duration

	mu   sync.Mutex
	sent []faultRequest
}

func (f *faultTimeline) at() time.Duration { return time.Duration(f.clock.now.Load() - f.start) }

func (f *faultTimeline) record(album string, failed bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, faultRequest{f.at(), album, failed})
}

// attempts 是一张专辑出站的时刻，同一时刻只列一次。
func (f *faultTimeline) attempts(album string) []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	var at []time.Duration
	for _, r := range f.sent {
		if r.album == album && (len(at) == 0 || at[len(at)-1] != r.at) {
			at = append(at, r.at)
		}
	}
	return at
}

// between 按时刻归拢 [from, to) 内的请求。
func (f *faultTimeline) between(from, to time.Duration) (times []time.Duration, requests [][]faultRequest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.sent {
		if r.at < from || r.at >= to {
			continue
		}
		if len(times) == 0 || times[len(times)-1] != r.at {
			times, requests = append(times, r.at), append(requests, nil)
		}
		requests[len(requests)-1] = append(requests[len(requests)-1], r)
	}
	return times, requests
}

// until 推进到 end。工作者只剩固定轮询时直接跳到下一个到期时间，不空转。
func (f *faultTimeline) until(t *testing.T, end time.Duration) {
	t.Helper()
	for f.at() < end {
		d := f.delay
		if d >= time.Minute {
			now := time.Unix(0, f.clock.now.Load()).UTC()
			var next *time.Time
			requireCurationOK(t, f.app.database.QueryRow(`SELECT min(next_attempt_at) FROM curation_work_states WHERE next_attempt_at>$1`, now).Scan(&next))
			d = end
			if next != nil {
				d = max(next.Sub(now), time.Minute)
			}
		}
		f.delay = f.clock.advance(t, min(max(d, time.Millisecond), end-f.at()))
	}
}

func (f *faultTimeline) requeue(t *testing.T, albums string) {
	t.Helper()
	for _, album := range albums {
		mustExec(t, f.app, `UPDATE curation_work_states SET needs_work=true,status='pending' WHERE subject=$1 AND target_id=$2`, f.subject, f.ids[string(album)])
	}
	f.delay = 0
}

// faultState 是一张专辑的计次。插件的计次与重试记在它的游标上。
type faultState struct {
	status, kind, reason string
	failures             int
	since, next          time.Duration
}

func (f *faultTimeline) state(t *testing.T, album string) faultState {
	t.Helper()
	var s faultState
	var since, next *time.Time
	requireCurationOK(t, f.app.database.QueryRow(`SELECT s.status,coalesce(retry->>'kind',''),coalesce(retry->>'reason',''),
 greatest(s.retry_count,coalesce((cursor->>'failures')::int,0)),(retry->>'since')::timestamptz,s.next_attempt_at
 FROM curation_work_states s
 LEFT JOIN LATERAL (SELECT value cursor FROM jsonb_each(s.result->'plugins') LIMIT 1) p ON true
 CROSS JOIN LATERAL (SELECT coalesce(cursor->'retry',s.result->'retry') retry) r
 WHERE s.subject=$1 AND s.target_id=$2`, f.subject, f.ids[album]).Scan(&s.status, &s.kind, &s.reason, &s.failures, &since, &next))
	offset := func(at *time.Time) time.Duration {
		if at == nil {
			return -1
		}
		return time.Duration(at.UnixNano() - f.start)
	}
	s.since, s.next = offset(since), offset(next)
	return s
}

func (f *faultTimeline) want(t *testing.T, album string, want faultState) {
	t.Helper()
	if got := f.state(t, album); got != want {
		t.Errorf("%s 时专辑 %s 为 %+v，期望 %+v", f.at(), album, got, want)
	}
}

// settled 核对专辑已经正常落下“没有匹配”，没有留下失败计次。
func (f *faultTimeline) settled(t *testing.T, albums string) {
	t.Helper()
	for _, album := range albums {
		if got := f.state(t, string(album)); got.status != "unmatched" || got.kind != "" || got.failures != 0 {
			t.Errorf("%s 时专辑 %c 应已正常处理完，实际 %+v", f.at(), album, got)
		}
	}
}

func (f *faultTimeline) wantAttempts(t *testing.T, album string, want ...time.Duration) {
	t.Helper()
	if got := f.attempts(album); !slices.Equal(got, want) {
		t.Errorf("专辑 %s 在 %v 尝试，期望 %v", album, got, want)
	}
}

// wantOutage 核对来源断开期间每个窗口只试一项、最多再核对一次，间隔照常加长，谁都不计次。
// 对象轮换：前几个窗口试的专辑互不相同。
func (f *faultTimeline) wantOutage(t *testing.T, from time.Duration, waiting string, checked bool, probes ...time.Duration) {
	t.Helper()
	times, requests := f.between(from, f.at()+1)
	for i := range times {
		times[i] = times[i].Truncate(time.Second) // 重新排队后推进一毫秒唤醒工作者
	}
	if !slices.Equal(times, probes) {
		t.Fatalf("断开期间在 %v 试探，期望 %v", times, probes)
	}
	most := 1
	if checked {
		most = 2
	}
	tried := map[string]bool{}
	for i, window := range requests {
		if len(window) != most || !window[0].failed || !strings.Contains(waiting, window[0].album) {
			t.Errorf("%s 的窗口发了 %+v，期望一个试探、核对 %t", times[i], window, checked)
		}
		if i < len(waiting) {
			tried[window[0].album] = true
		}
	}
	if want := min(len(waiting), len(probes)); len(tried) != want {
		t.Errorf("前 %d 个窗口只试了 %v，应轮换对象", want, tried)
	}
	for _, album := range waiting {
		if got := f.state(t, string(album)); got.status != "try_later" || got.kind != "source" || got.failures != 0 {
			t.Errorf("来源断开不该算到专辑 %c 头上：%+v", album, got)
		}
	}
}

// newReleaseFaultTimeline 建好专辑、启动程序并走完第一轮。serve 按时刻和专辑决定 MusicBrainz 的状态码。
// albums 按处理次序给出。坏专辑不排第一：来源还没成功过时无从核对，它的失败先算来源断开。
func newReleaseFaultTimeline(t *testing.T, albums string, serve func(at time.Duration, album string) int) (*faultTimeline, *programFixture) {
	t.Helper()
	f := newProgramFixture(t)
	mustExec(t, f.application, `UPDATE tracks SET source_status='missing'`)
	line := &faultTimeline{clock: f.clock, app: f.application, subject: "release", start: f.clock.now.Load(), ids: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		album := "?"
		if _, title, ok := strings.Cut(r.URL.Query().Get("query"), "TITLE"); ok {
			album = title[:1]
		}
		code := serve(line.at(), album)
		line.record(album, code != http.StatusOK)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		fmt.Fprint(w, `{"count":0,"offset":0,"releases":[],"artists":[],"release-groups":[],"recordings":[]}`)
	}))
	t.Cleanup(server.Close)
	mb := musicbrainz.New(sources.Options{
		BaseURL: server.URL + "/ws/2", MockHost: sources.NewMockHost(server.URL),
		NewClient: func(egress.Options) (*http.Client, error) { return server.Client(), nil },
		Limiter:   sources.NewLimiter(0, nil, nil),
		After: func(time.Duration) <-chan time.Time {
			ready := make(chan time.Time, 1)
			ready <- time.Now()
			return ready
		},
	})
	f.gate = curation.NewSources(f.application.database, curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Releases: mb, Recordings: mb},
		curation.SourceRegistration{Declaration: lrclib.Declaration(), Lyrics: f.source},
		curation.SourceRegistration{Declaration: coverartarchive.Declaration(), Covers: f.source}).WithScanCheck(f.scanCheck)
	var order []string
	for _, album := range albums {
		id, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{title: "TITLE" + string(album), artist: "ART" + string(album), tracks: []string{"present", "present"}})
		line.ids[string(album)], order = id, append(order, id)
	}
	queueOrder(t, f.application, order...)
	mustExec(t, f.application, `UPDATE releases SET curation_confirmed=true`)
	f.enable(t)
	f.start(t)
	line.delay = f.clock.wait(t)
	return line, f
}

func failing(albums string, code int) func(time.Duration, string) int {
	return func(_ time.Duration, album string) int {
		if strings.Contains(albums, album) {
			return code
		}
		return http.StatusOK
	}
}

func outage(from, to time.Duration) func(time.Duration, string) int {
	return func(at time.Duration, _ string) int {
		if at >= from && at < to {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	}
}

const minutes, days = time.Minute, 24 * time.Hour

var sourceOutageProbes = []time.Duration{minutes, minutes + 5*time.Second, minutes + 15*time.Second, minutes + 35*time.Second,
	2*minutes + 15*time.Second, 3*minutes + 35*time.Second, 6*minutes + 15*time.Second, 9*minutes + 15*time.Second}

func TestPostgreSQLQueueFaultyAlbum(t *testing.T) {
	const failed = http.StatusInternalServerError
	own := func(status string, failures int, since, next time.Duration) faultState {
		return faultState{status, "album", "request_failed", failures, since, next}
	}
	t.Run("一张一直失败", func(t *testing.T) {
		t.Parallel()
		bad := failing("A", failed)
		f, _ := newReleaseFaultTimeline(t, "BACD", func(at time.Duration, album string) int {
			if at >= 2*days {
				return http.StatusOK
			}
			return bad(at, album)
		})
		// 其余三张在同一轮处理完；此后只剩坏的这一张，照样按它自己的错误计次。
		f.settled(t, "BCD")
		f.want(t, "A", own("try_later", 1, 0, 10*minutes))
		f.until(t, 10*minutes)
		f.want(t, "A", own("try_later", 2, 0, 30*minutes))
		f.until(t, 30*minutes)
		f.want(t, "A", own("query_error", 3, 0, days+30*minutes))
		f.until(t, days+30*minutes)
		f.want(t, "A", own("query_error", 4, 0, 2*days+30*minutes))
		f.wantAttempts(t, "A", 0, 10*minutes, 30*minutes, days+30*minutes)
		for _, at := range []time.Duration{10 * minutes, 30 * minutes, days + 30*minutes} {
			if _, sent := f.between(at, at+1); len(sent) != 1 || len(sent[0]) != 2 || !sent[0][0].failed || sent[0][1].failed {
				t.Errorf("%s 应只有一次尝试和一次核对，实际 %+v", at, sent)
			}
		}
		f.until(t, 2*days+30*minutes)
		f.settled(t, "A")
	})
	t.Run("两张都一直失败", func(t *testing.T) {
		t.Parallel()
		f, _ := newReleaseFaultTimeline(t, "CABD", failing("AB", failed))
		f.settled(t, "CD")
		f.until(t, days+30*minutes)
		for _, album := range []string{"A", "B"} {
			f.wantAttempts(t, album, 0, 10*minutes, 30*minutes, days+30*minutes)
			f.want(t, album, own("query_error", 4, 0, 2*days+30*minutes))
		}
	})
	t.Run("限流与失败交替", func(t *testing.T) {
		t.Parallel()
		// 每五分钟轮换一次，前五分钟是限流。
		f, _ := newReleaseFaultTimeline(t, "BACD", func(at time.Duration, album string) int {
			switch {
			case album != "A":
				return http.StatusOK
			case at/(5*minutes)%2 == 0:
				return http.StatusTooManyRequests
			}
			return failed
		})
		f.until(t, 5*minutes)
		f.settled(t, "BCD")
		if got := f.state(t, "A"); got.kind != "source" || got.reason != "rate_limited" || got.failures != 0 {
			t.Errorf("限流不算专辑的错：%+v", got)
		}
		// 限流从不核对：其余专辑处理完以后只有 A 自己的请求。
		if _, sent := f.between(minutes, 5*minutes); len(sent) == 0 || slices.ContainsFunc(sent, func(window []faultRequest) bool {
			return slices.ContainsFunc(window, func(r faultRequest) bool { return r.album != "A" })
		}) {
			t.Errorf("限流时不应核对来源，实际 %+v", sent)
		}
		f.until(t, 10*minutes)
		first := f.state(t, "A")
		if first.kind != "album" || first.reason != "request_failed" || first.failures != 1 || first.next < 15*minutes {
			t.Errorf("轮到 500 才计第一次：%+v", first)
		}
	})
	t.Run("重启前算过本项的接着计次", func(t *testing.T) {
		t.Parallel()
		f, program := newReleaseFaultTimeline(t, "BACD", failing("A", failed))
		f.until(t, 5*minutes)
		f.restart(t, program)
		f.until(t, 30*minutes)
		// 重启后还没有成功过的请求可以核对，沿用上次的判断。
		f.wantAttempts(t, "A", 0, 10*minutes, 30*minutes)
		f.want(t, "A", own("query_error", 3, 0, days+30*minutes))
	})
	t.Run("重启前没算过的不计", func(t *testing.T) {
		t.Parallel()
		f, program := newReleaseFaultTimeline(t, "AD", func(at time.Duration, album string) int {
			if album == "A" || at < 8*minutes {
				return failed
			}
			return http.StatusOK
		})
		f.until(t, 4*minutes)
		f.restart(t, program)
		paused := f.at()
		f.until(t, 8*minutes-time.Second)
		for _, album := range []string{"A", "D"} {
			if got := f.state(t, album); got.kind != "source" || got.failures != 0 {
				t.Errorf("启动以来没成功过，不能算到专辑 %s 头上：%+v", album, got)
			}
		}
		// 等待行恢复了暂停：重启后不会马上出站，等原来的窗口到期。
		times, _ := f.between(paused, 8*minutes)
		if slices.Contains(times, paused) {
			t.Errorf("重启后没有恢复暂停窗口，在 %v 出站", times)
		}
		f.until(t, 20*minutes)
		f.settled(t, "D")
		if got := f.state(t, "A"); got.kind != "album" || got.failures != 1 {
			t.Errorf("来源恢复后坏专辑才开始计次：%+v", got)
		}
	})
}

// restart 停掉工作者再起一个，内存里的暂停和可核对的请求都没了。
func (f *faultTimeline) restart(t *testing.T, program *programFixture) {
	t.Helper()
	program.stop()
	<-program.done
	program.start(t)
	f.delay = f.clock.wait(t)
}

func TestPostgreSQLQueueSourceOutage(t *testing.T) {
	t.Run("全部重新排队", func(t *testing.T) {
		t.Parallel()
		f, _ := newReleaseFaultTimeline(t, "ABCD", outage(minutes, 11*minutes))
		f.settled(t, "ABCD")
		f.until(t, minutes)
		f.requeue(t, "ABCD")
		f.until(t, 11*minutes)
		f.wantOutage(t, minutes, "ABCD", true, sourceOutageProbes...)
		// 第九个窗口的试探成功，等待的全部立即到期并处理完。
		f.until(t, 12*minutes+16*time.Second)
		f.settled(t, "ABCD")
	})
	t.Run("只剩一张好专辑", func(t *testing.T) {
		t.Parallel()
		f, _ := newReleaseFaultTimeline(t, "ABCD", outage(minutes, 11*minutes))
		f.until(t, minutes)
		f.requeue(t, "A")
		f.until(t, 11*minutes)
		f.wantOutage(t, minutes, "A", true, sourceOutageProbes...)
		f.until(t, 12*minutes+16*time.Second)
		f.settled(t, "ABCD")
	})
	t.Run("查询出错到期时断开", func(t *testing.T) {
		t.Parallel()
		f, _ := newReleaseFaultTimeline(t, "BACD", func(at time.Duration, album string) int {
			if album == "A" && at < 2*time.Hour || at >= days && at < days+2*time.Hour {
				return http.StatusInternalServerError
			}
			return http.StatusOK
		})
		f.until(t, days+30*minutes)
		f.want(t, "A", faultState{"query_error", "source", "source_unavailable", 3, 0, 2*days + 30*minutes})
		f.until(t, days+time.Hour)
		f.requeue(t, "B")
		f.until(t, days+2*time.Hour-time.Second)
		f.wantAttempts(t, "A", 0, 10*minutes, 30*minutes, days+30*minutes)
		f.want(t, "A", faultState{"query_error", "source", "source_unavailable", 3, 0, 2*days + 30*minutes})
		if got := f.state(t, "B"); got.status != "try_later" || got.kind != "source" || got.failures != 0 {
			t.Errorf("断开期间应由排队的 B 试探：%+v", got)
		}
		// B 试探成功的那一刻，A 马上再查，不等到第二天。
		f.until(t, days+2*time.Hour+5*minutes)
		f.settled(t, "AB")
	})
}

// newPluginFaultTimeline 用响应决定结果的插件，见 plugins/testdata/scripted.go。
func newPluginFaultTimeline(t *testing.T, serve func(at time.Duration, album string) string) (*faultTimeline, *identificationFixture) {
	t.Helper()
	line := &faultTimeline{subject: "plugin_release", ids: map[string]string{}}
	f := newPluginProgramFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/plugins/") {
			http.NotFound(w, r)
			return
		}
		album := strings.TrimPrefix(r.URL.Query().Get("name"), "TITLE")
		reply := serve(line.at(), album)
		line.record(album, reply != "none")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"mode":%q}`, reply)
	}))
	line.clock, line.app, line.start = f.clock, f.integrationTestApplication, f.clock.now.Load()
	m, _ := examplePluginFiles(t, "track-nested-demo")
	m.Upstreams[0].MinIntervalMS = 0
	wasm := runtimetest.Build(t, t.TempDir(), "../../plugins/examples/track-nested-demo", "../plugins/testdata/scripted.go")
	f.install(t, m, wasm, sources.AlbumSearch, sources.AlbumTracks)
	f.enable(t, identFirst, true)
	line.add(t, f, "BACD")
	return line, f
}

// add 按处理次序加入专辑。
func (f *faultTimeline) add(t *testing.T, plugin *identificationFixture, albums string) {
	t.Helper()
	var order []string
	for _, album := range albums {
		id, _ := plugin.release(t, "TITLE"+string(album), false)
		f.ids[string(album)], order = id, append(order, id)
	}
	queueOrder(t, f.app, order...)
}

func TestPostgreSQLQueueFaultyPlugin(t *testing.T) {
	replies := func(albums, reply string, until time.Duration) func(time.Duration, string) string {
		return func(at time.Duration, album string) string {
			if strings.Contains(albums, album) && at < until {
				return reply
			}
			return "none"
		}
	}
	t.Run("全部要求稍后再试", func(t *testing.T) {
		t.Parallel()
		f, _ := newPluginFaultTimeline(t, replies("ABCD", "busy", 6*minutes))
		f.until(t, 6*minutes)
		// 上游一直是 200，插件仍不可用：间隔照常加长，谁都不计次；启动以来没成功过，没有可核对的调用。
		probes := []time.Duration{0}
		for _, wait := range []time.Duration{5, 10, 20, 40, 80, 160} {
			probes = append(probes, probes[len(probes)-1]+wait*time.Second)
		}
		times, _ := f.between(0, 6*minutes)
		start := times[0]
		for i := range probes {
			probes[i] += start.Truncate(time.Second)
		}
		f.wantOutage(t, 0, "ABCD", false, probes...)
		// 坏响应没有留在缓存里，下一次试探就读到恢复后的内容，等待的全部处理完。
		f.until(t, start+8*minutes+15*time.Second)
		f.settled(t, "ABCD")
	})
	t.Run("只对一张要求稍后再试", func(t *testing.T) {
		t.Parallel()
		f, _ := newPluginFaultTimeline(t, replies("A", "busy", days))
		f.until(t, minutes)
		f.settled(t, "BCD")
		start := f.attempts("A")[0]
		f.until(t, start+30*minutes)
		f.want(t, "A", faultState{"query_error", "album", "request_failed", 3, start, start + days + 30*minutes})
		f.until(t, start+days+30*minutes)
		f.settled(t, "A")
		f.wantAttempts(t, "A", start, start+10*minutes, start+30*minutes, start+days+30*minutes)
	})
	t.Run("坏响应隔天再试", func(t *testing.T) {
		t.Parallel()
		f, _ := newPluginFaultTimeline(t, replies("A", "bad", days))
		f.until(t, minutes)
		f.settled(t, "BCD")
		start := f.attempts("A")[0]
		f.want(t, "A", faultState{"query_error", "album", "invalid_response", 3, start, start + days})
		f.until(t, start+days)
		f.settled(t, "A")
		f.wantAttempts(t, "A", start, start+days)
	})
	// 每次超时要等满真实的 10 秒，只走到第一次计次。
	t.Run("只对一张超时", func(t *testing.T) {
		t.Parallel()
		f, _ := newPluginFaultTimeline(t, replies("A", "slow", days))
		f.until(t, minutes)
		f.settled(t, "BCD")
		start := f.attempts("A")[0]
		f.want(t, "A", faultState{"try_later", "album", "request_failed", 1, start, start + 10*minutes})
	})
}

// 之前成功过的插件整体不可用：每个窗口的试探之后，把上次成功的调用重做一遍，确认不是这一张的问题。
func TestPostgreSQLQueueFaultyPluginAfterSuccess(t *testing.T) {
	const down = 7*time.Hour + minutes
	f, plugin := newPluginFaultTimeline(t, func(at time.Duration, _ string) string {
		if at >= 2*minutes && at < down+6*minutes {
			return "busy"
		}
		return "none"
	})
	f.until(t, minutes)
	f.settled(t, "ABCD")
	f.add(t, plugin, "EFGH")
	f.delay = f.clock.advance(t, down-f.at()) // 新专辑在下一次完整盘点时排进插件队列
	f.until(t, down+6*minutes)
	probes := []time.Duration{down}
	for _, wait := range []time.Duration{5, 10, 20, 40, 80, 160} {
		probes = append(probes, probes[len(probes)-1]+wait*time.Second)
	}
	f.wantOutage(t, down, "EFGH", true, probes...)
	f.until(t, down+8*minutes+15*time.Second)
	f.settled(t, "EFGH")
}
