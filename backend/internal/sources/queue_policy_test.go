package sources_test

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

type queueHTTPFixture struct {
	t        *testing.T
	mock     *upstreammock.Server
	now      time.Time
	policy   *sources.QueuePolicy
	requests map[string][]time.Time
	after    func(*http.Response)
	// status 非空时不走 mock，按请求返回状态码和空对象；0 表示连接断开。
	status func(*http.Request) int
}

func newQueueHTTPFixture(t *testing.T) *queueHTTPFixture {
	t.Helper()
	mock, err := upstreammock.New(upstreammock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	f := &queueHTTPFixture{t: t, mock: mock, now: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), requests: make(map[string][]time.Time)}
	f.policy = sources.NewQueuePolicy(func() time.Time { return f.now })
	return f
}

func (f *queueHTTPFixture) scenario(source, name string, seconds int) {
	f.t.Helper()
	body := fmt.Sprintf(`{"scenario":%q,"retry_after":%d}`, name, seconds)
	out := httptest.NewRecorder()
	f.mock.ServeHTTP(out, httptest.NewRequest(http.MethodPut, "/_mock/scenarios/"+source, strings.NewReader(body)))
	if out.Code != http.StatusOK {
		f.t.Fatalf("设置来源情景 HTTP %d：%s", out.Code, out.Body)
	}
}

func (f *queueHTTPFixture) requester(id string, interval time.Duration) *sources.Requester {
	now := func() time.Time { return f.now }
	after := func(d time.Duration) <-chan time.Time {
		// 界面调用的许可超时定时器独立于本测试主动推进的发送时钟。
		if d == 10*time.Second {
			return nil
		}
		f.now = f.now.Add(d)
		ch := make(chan time.Time, 1)
		ch <- f.now
		return ch
	}
	return sources.NewRequester(sources.Declaration{ID: id}, sources.Options{
		Now: now, After: after, Limiter: sources.NewLimiter(interval, now, after), DataDirectory: f.t.TempDir(),
		NewClient: func(egress.Options) (*http.Client, error) {
			return &http.Client{Transport: mockRoundTripper(func(r *http.Request) (*http.Response, error) {
				f.requests[id] = append(f.requests[id], f.now)
				out := httptest.NewRecorder()
				if f.status != nil {
					code := f.status(r)
					if code == 0 {
						return nil, errors.New("连接断开")
					}
					out.Header().Set("Content-Type", "application/json")
					out.WriteHeader(code)
					fmt.Fprint(out, `{}`)
					return out.Result(), nil
				}
				f.mock.ServeHTTP(out, r)
				resp := out.Result()
				if f.after != nil {
					f.after(resp)
				}
				return resp, nil
			})}, nil
		},
	})
}

func queueGET(ctx context.Context, r *sources.Requester, path string) error {
	return r.GetJSON(ctx, "http://mock.invalid"+path, func(body []byte) (bool, bool) {
		return false, len(body) > 0 && body[0] == '{'
	})
}

func requireQueuePause(t *testing.T, err error, id string, until time.Time) {
	t.Helper()
	var pause *sources.QueuePause
	if !errors.As(err, &pause) || pause.Source != id || pause.Reason != "rate_limited" || !pause.RetryAt.Equal(until) {
		t.Fatalf("来源 %s 应等至 %s，错误 %v，暂停 %+v", id, until, err, pause)
	}
}

func TestQueueHTTPBackoffAndRecovery(t *testing.T) {
	for _, tc := range []struct{ id, path, scenario string }{
		{"musicbrainz", "/musicbrainz/ws/2/release/" + mockReleaseID, "unavailable"},
		{"lrclib", "/lrclib/api/get?track_name=潮汐信箱&artist_name=纸屿&album_name=潮线以北&duration=180", "rate_limited"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			f := newQueueHTTPFixture(t)
			r := f.requester(tc.id, time.Second)
			ctx := f.policy.Context(t.Context(), sources.QueueNormal, nil)
			if err := queueGET(ctx, r, tc.path); err != nil {
				t.Fatal(err)
			}
			path := tc.path
			separator := "?"
			if strings.Contains(path, "?") {
				separator = "&"
			}
			if err := queueGET(ctx, r, path+separator+"fixture=baseline"); err != nil {
				t.Fatal(err)
			}
			success := f.requests[tc.id]
			if len(success) != 2 || success[1].Sub(success[0]) != time.Second {
				t.Fatalf("无故障时两次出站间隔应为 1s，实际 %v", success)
			}
			f.scenario(tc.id, tc.scenario, 0)
			path += separator + "fixture=uncached"
			for i, seconds := range []int{5, 10, 20, 40, 80, 160, 180, 180} {
				before := len(f.requests[tc.id])
				err := queueGET(ctx, r, path)
				until := f.now.Add(time.Duration(seconds) * time.Second)
				requireQueuePause(t, err, tc.id, until)
				sent := f.requests[tc.id][before:]
				if len(sent) != 5 {
					t.Fatalf("第 %d 轮出站 %d 次，期望 5 次", i+1, len(sent))
				}
				for j := 1; j < len(sent); j++ {
					if gap := sent[j].Sub(sent[j-1]); gap != time.Second {
						t.Fatalf("第 %d 轮第 %d 次相邻出站间隔 %v，期望 1s", i+1, j+1, gap)
					}
				}
				f.now = until.Add(-time.Nanosecond)
				requireQueuePause(t, queueGET(ctx, r, path), tc.id, until)
				if err := queueGET(ctx, r, tc.path); err != nil {
					t.Fatalf("暂停期间应可读缓存：%v", err)
				}
				if len(f.requests[tc.id]) != before+5 || !f.policy.HasFailure(tc.id) || len(f.policy.RecoveredSources()) != 0 {
					t.Fatal("暂停期间有额外出站，或缓存命中提前清除了暂停")
				}
				f.now = until
			}
			f.scenario(tc.id, "not_found", 0)
			before := len(f.requests[tc.id])
			if err := queueGET(ctx, r, path); !errors.Is(err, sources.ErrNotFound) {
				t.Fatalf("恢复探测应收到正常 404，实际 %v", err)
			}
			if len(f.requests[tc.id]) != before+1 || f.policy.HasFailure(tc.id) ||
				!slices.Equal(f.policy.RecoveredSources(), []string{tc.id}) {
				t.Fatal("真实 404 应清除失败级别并通知恢复")
			}
			f.scenario(tc.id, tc.scenario, 0)
			err := queueGET(ctx, r, path+"&fixture=after-recovery")
			requireQueuePause(t, err, tc.id, f.now.Add(5*time.Second))
		})
	}
}

func TestQueueHTTPRetryAfter(t *testing.T) {
	const id = "musicbrainz"
	const path = "/musicbrainz/ws/2/release/" + mockReleaseID
	for _, tc := range []struct {
		name, header string
		offset       time.Duration
		delays       []time.Duration
		pause        time.Duration
	}{
		{"missing", "", 0, []time.Duration{0, 300 * time.Millisecond, 900 * time.Millisecond, 2100 * time.Millisecond, 4500 * time.Millisecond}, 5 * time.Second},
		{"short", "2", 0, []time.Duration{0, 2 * time.Second, 4 * time.Second, 6 * time.Second, 8 * time.Second}, 5 * time.Second},
		{"ten-second-budget", "4", 0, []time.Duration{0, 4 * time.Second, 8 * time.Second}, 5 * time.Second},
		{"long-seconds", "241", 0, []time.Duration{0}, 241 * time.Second},
		{"long-date", "", 275 * time.Second, []time.Duration{0}, 275 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newQueueHTTPFixture(t)
			start := f.now
			f.scenario(id, "unavailable", 0)
			f.after = func(resp *http.Response) {
				resp.Header.Del("Retry-After")
				if tc.header != "" {
					resp.Header.Set("Retry-After", tc.header)
				}
				if tc.offset > 0 {
					resp.Header.Set("Retry-After", start.Add(tc.offset).Format(http.TimeFormat))
				}
			}
			r := f.requester(id, 0)
			ctx := f.policy.Context(t.Context(), sources.QueueNormal, nil)
			err := queueGET(ctx, r, path)
			requireQueuePause(t, err, id, f.now.Add(tc.pause))
			var elapsed []time.Duration
			for _, at := range f.requests[id] {
				elapsed = append(elapsed, at.Sub(start))
			}
			if !slices.Equal(elapsed, tc.delays) {
				t.Fatalf("出站时刻 %v，期望 %v", elapsed, tc.delays)
			}
		})
	}
}

func TestQueueHTTPShortRetrySucceeds(t *testing.T) {
	const id = "musicbrainz"
	const path = "/musicbrainz/ws/2/release/" + mockReleaseID
	for _, background := range []bool{false, true} {
		t.Run(fmt.Sprintf("background=%t", background), func(t *testing.T) {
			f := newQueueHTTPFixture(t)
			f.scenario(id, "unavailable", 2)
			f.after = func(resp *http.Response) {
				if resp.StatusCode == http.StatusServiceUnavailable {
					f.scenario(id, "ok", 0)
				}
			}
			r := f.requester(id, time.Second)
			ctx := t.Context()
			if background {
				ctx = f.policy.Context(ctx, sources.QueueNormal, nil)
			}
			if err := queueGET(ctx, r, path); err != nil {
				t.Fatal(err)
			}
			got := f.requests[id]
			if len(got) != 2 || got[1].Sub(got[0]) != 2*time.Second || f.policy.HasFailure(id) {
				t.Fatalf("应按 Retry-After 等 2s 后单次重试成功，出站 %v，来源等待 %t", got, f.policy.HasFailure(id))
			}
		})
	}
}

// checkFixture 用一个可以逐条指定状态码的来源，记下每次出站的路径与密钥。
type checkFixture struct {
	*queueHTTPFixture
	r    *sources.Requester
	sent []string
	code map[string]int
}

const checkSource = "musicbrainz"

func newCheckFixture(t *testing.T) *checkFixture {
	t.Helper()
	f := &checkFixture{queueHTTPFixture: newQueueHTTPFixture(t), code: map[string]int{}}
	f.status = func(r *http.Request) int {
		f.sent = append(f.sent, r.Method+" "+r.URL.RequestURI())
		if code, ok := f.code[r.URL.Path]; ok {
			return code
		}
		return http.StatusOK
	}
	f.r = f.requester(checkSource, 0)
	return f
}

// attempt 相当于处理一项工作：同一个返回值里的请求算同一次工作。
func (f *checkFixture) attempt() context.Context {
	return f.policy.Context(f.t.Context(), sources.QueueNormal, nil)
}

func (f *checkFixture) get(ctx context.Context, path string) error { return queueGET(ctx, f.r, path) }

func (f *checkFixture) ok(path string) {
	f.t.Helper()
	if err := f.get(f.attempt(), path); err != nil {
		f.t.Fatalf("%s 应成功：%v", path, err)
	}
}

// broken 发一次必然失败的请求，返回它引起的暂停。
func (f *checkFixture) broken(ctx context.Context) *sources.QueuePause {
	f.t.Helper()
	f.code["/broken"] = http.StatusInternalServerError
	var pause *sources.QueuePause
	if err := f.get(ctx, "/broken"); !errors.As(err, &pause) {
		f.t.Fatalf("500 应让来源暂停，得到 %v", err)
	}
	return pause
}

func (f *checkFixture) works() (bool, bool) {
	return f.policy.Works(sources.WithBackground(f.t.Context(), nil), checkSource)
}

func TestQueueSourceCheckRepeatsLastSuccess(t *testing.T) {
	f := newCheckFixture(t)
	f.ok("/first")
	f.ok("/second?q=1")
	f.ok("/first") // 命中缓存，不算一次成功的请求
	f.broken(f.attempt())
	f.sent = nil
	// 核对时这条请求返回 404：既要真的出站，也不能把 404 写回缓存。
	f.code["/second"] = http.StatusNotFound
	permits := 0
	ctx := sources.WithRequestPermit(sources.WithBackground(t.Context(), nil), func(context.Context) error { permits++; return nil })
	if works, known := f.policy.Works(ctx, checkSource); !works || !known {
		t.Fatalf("404 说明来源正常，得到 works=%t known=%t", works, known)
	}
	if !slices.Equal(f.sent, []string{"GET /second?q=1"}) || permits != 0 {
		t.Fatalf("应只重发最近一次成功的请求且不占本项额度，出站 %v，占用 %d 次", f.sent, permits)
	}
	if f.policy.HasFailure(checkSource) || !slices.Equal(f.policy.RecoveredSources(), []string{checkSource}) {
		t.Fatal("核对成功应按来源恢复处理")
	}
	f.ok("/second?q=1")
	if len(f.sent) != 1 {
		t.Fatalf("核对不应改写缓存，之后又出站 %v", f.sent)
	}
}

func TestQueueSourceCheckOutcome(t *testing.T) {
	for _, tc := range []struct {
		name  string
		code  int
		works bool
	}{
		{"200", http.StatusOK, true},
		{"204", http.StatusNoContent, true},
		{"404", http.StatusNotFound, true},
		{"429", http.StatusTooManyRequests, false},
		{"500", http.StatusInternalServerError, false},
		{"503", http.StatusServiceUnavailable, false},
		{"断开", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCheckFixture(t)
			f.ok("/good")
			pause := f.broken(f.attempt())
			f.sent = nil
			f.code["/good"] = tc.code
			works, known := f.works()
			if works != tc.works || !known || len(f.sent) != 1 {
				t.Fatalf("核对得到 works=%t known=%t，出站 %v；期望 works=%t、只发一次", works, known, f.sent, tc.works)
			}
			if tc.works {
				return
			}
			if now := f.policy.Pause(checkSource); now == nil || !now.RetryAt.Equal(pause.RetryAt) || now.Reason != "source_unavailable" {
				t.Fatalf("核对失败不应改动暂停窗口：之前 %+v，之后 %+v", pause, now)
			}
			// 窗口过后再失败一次应是第二级 10 秒；核对也计级的话会是 20 秒。
			f.now = pause.RetryAt
			if next := f.broken(f.attempt()); next.RetryAt.Sub(f.now) != 10*time.Second {
				t.Fatalf("核对失败加长了退避：下一个窗口 %s，期望 10 秒", next.RetryAt.Sub(f.now))
			}
		})
	}
}

func TestQueueSourceCheckReadsKeyAgain(t *testing.T) {
	key := "old"
	ok := func([]byte) (bool, bool) { return false, true }
	for _, tc := range []struct {
		name string
		send func(*checkFixture) error
		want string
	}{
		{"请求地址", func(f *checkFixture) error {
			return f.r.GetAuthenticatedJSON(f.attempt(), "http://mock.invalid/signed", func(_ context.Context, u *url.URL) (map[string]string, error) {
				u.RawQuery = "key=" + key
				return nil, nil
			}, "api_key", ok)
		}, "GET /signed?key="},
		{"表单", func(f *checkFixture) error {
			return f.r.PostForm(f.attempt(), "http://mock.invalid/form", "input", func(context.Context) (url.Values, error) {
				return url.Values{"key": {key}}, nil
			}, func(int, []byte) (bool, bool, error) { return false, false, nil })
		}, "POST /form "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key = "old"
			f := newCheckFixture(t)
			status := f.status
			f.status = func(r *http.Request) int {
				code := status(r)
				if r.Method == http.MethodPost {
					body, err := gzip.NewReader(r.Body)
					if err != nil {
						t.Error(err)
						return code
					}
					raw, _ := io.ReadAll(body)
					f.sent[len(f.sent)-1] += " " + strings.TrimPrefix(string(raw), "key=")
				}
				return code
			}
			if err := tc.send(f); err != nil {
				t.Fatal(err)
			}
			f.broken(f.attempt())
			f.sent, key = nil, "new"
			if works, known := f.works(); !works || !known || !slices.Equal(f.sent, []string{tc.want + "new"}) {
				t.Fatalf("核对应在出站前重新取密钥：works=%t known=%t 出站 %v", works, known, f.sent)
			}
		})
	}
}

func TestQueueSourceCheckWithoutRequest(t *testing.T) {
	f := newCheckFixture(t)
	unknown := func(when string) {
		t.Helper()
		f.sent = nil
		if works, known := f.works(); works || known || len(f.sent) != 0 {
			t.Fatalf("%s：没有可核对的请求，得到 works=%t known=%t，出站 %v", when, works, known, f.sent)
		}
	}
	pause := f.broken(f.attempt())
	unknown("启动后第一次就失败")
	f.now = pause.RetryAt
	if _, _, err := f.r.GetBytes(f.attempt(), "http://mock.invalid/cover.png", "image/*", 1<<10); err != nil {
		t.Fatal(err)
	}
	if f.policy.HasFailure(checkSource) {
		t.Fatal("图片下载成功也说明来源恢复")
	}
	f.broken(f.attempt())
	unknown("只成功下载过图片")
}

func TestQueuePauseCaused(t *testing.T) {
	f := newCheckFixture(t)
	caused := func(ctx context.Context, path string) bool {
		t.Helper()
		var pause *sources.QueuePause
		if err := f.get(ctx, path); !errors.As(err, &pause) {
			t.Fatalf("%s 应碰上暂停，得到 %v", path, err)
		}
		return pause.Caused
	}
	first, other := f.attempt(), f.attempt()
	if !f.broken(first).Caused || !caused(first, "/later") {
		t.Error("自己的请求开的窗口，本次之内一直算自己引起的")
	}
	if caused(other, "/later") {
		t.Error("碰上别的请求开的窗口不算自己引起的")
	}
	// 别的请求重开窗口以后，先前那次工作再碰上，也不算它引起的。
	f.now = f.policy.Pause(checkSource).RetryAt
	f.broken(other)
	if caused(first, "/later") {
		t.Error("窗口已经被别的请求重开，不应再算到先前那次头上")
	}
}

func TestQueueUnrecoveredSources(t *testing.T) {
	f := newCheckFixture(t)
	pause := f.broken(f.attempt())
	f.policy.RestorePause(sources.QueuePause{Source: "lrclib", Reason: "rate_limited", RetryAt: f.now.Add(time.Minute)})
	check := func(when string, all, expired []string, next time.Time) {
		t.Helper()
		gotAll, gotExpired := f.policy.Unrecovered()
		if !slices.Equal(gotAll, all) || !slices.Equal(gotExpired, expired) || !f.policy.NextRetry().Equal(next) {
			t.Fatalf("%s：未恢复 %v、可试探 %v、最早到期 %s；期望 %v、%v、%s", when, gotAll, gotExpired, f.policy.NextRetry(), all, expired, next)
		}
	}
	check("两个窗口都没到期", []string{"lrclib", checkSource}, nil, pause.RetryAt)
	f.now = pause.RetryAt
	check("一个窗口过了还没成功过", []string{"lrclib", checkSource}, []string{checkSource}, pause.RetryAt.Add(55*time.Second))
	f.policy.Abandon("lrclib")
	check("停用的来源不再等", []string{checkSource}, []string{checkSource}, time.Time{})
	if got := f.policy.RecoveredSources(); !slices.Equal(got, []string{"lrclib"}) {
		t.Fatalf("停用的来源要按恢复通知，等它的工作才会重新排队，得到 %v", got)
	}
	f.ok("/good")
	check("真实成功后恢复", nil, nil, time.Time{})
}

func TestQueueLimiterWaitExcluded(t *testing.T) {
	f := newQueueHTTPFixture(t)
	f.status = func(*http.Request) int { return http.StatusOK }
	r := f.requester(checkSource, 3*time.Second)
	var waited time.Duration
	open := 0
	ctx := sources.WithLimiterWait(f.policy.Context(t.Context(), sources.QueueNormal, nil), func() func() {
		started := f.now
		open++
		return func() { open--; waited += f.now.Sub(started) }
	})
	f.status = func(*http.Request) int {
		if open != 0 {
			t.Error("请求发出时还在算等待")
		}
		return http.StatusOK
	}
	for _, path := range []string{"/a", "/b"} {
		if err := queueGET(ctx, r, path); err != nil {
			t.Fatal(err)
		}
	}
	if waited != 3*time.Second {
		t.Fatalf("第二条请求等了限速间隔 3 秒，回调算出 %s", waited)
	}
	// 限流后按 Retry-After 等的时间也不算请求方的用时。
	waited = 0
	limited := true
	f.status = func(*http.Request) int {
		if limited {
			limited = false
			return http.StatusTooManyRequests
		}
		return http.StatusOK
	}
	before := f.now
	if err := queueGET(ctx, r, "/c"); err != nil {
		t.Fatal(err)
	}
	if waited == 0 || waited != f.now.Sub(before) {
		t.Fatalf("限流重试共等 %s，回调算出 %s", f.now.Sub(before), waited)
	}
}
