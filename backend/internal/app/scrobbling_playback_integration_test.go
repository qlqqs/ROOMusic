package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/secret"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/scrobbling"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

func TestPostgreSQLScrobblingZoneEnqueue(t *testing.T) {
	f := newZonesSampleFixture(t)
	f.exec(t, `INSERT INTO scrobble_accounts(user_id,service,credential,remote_username)
		VALUES($1,'lastfm','fixture-ciphertext','fixture'),($1,'listenbrainz','fixture-ciphertext','fixture')`, f.user.id)
	advance := newScrobbleZoneVisit(t, f)
	advance(11, true)
	assertScrobbleEnqueued(t, f.database, f.user.id, f.tracks[0], time.Time{}, []string{"lastfm", "listenbrainz"})
}

func newScrobbleZoneVisit(t *testing.T, f *zonesSampleFixture) func(int, bool) {
	t.Helper()
	c := zonesSampleCalls{t: t, f: f}
	device := c.device("")
	output := c.claim("", device.Device.DeviceID, false, nil)
	events := f.events(t, output.SessionID)
	events.wait(t, func(frame zonesSampleFrame) bool { return frame.Event == "snapshot" })
	result := c.command("", device.Zone.ZoneID, map[string]any{"command": "play_tracks", "track_ids": f.tracks[:1], "start_index": 0})
	c.report("", output.SessionID, "status", "playing", &result.Zone.Stream.Seq, 0, nil)
	sessions := f.renderer.Sessions()
	session := sessions[len(sessions)-1]
	last := 0
	return func(seconds int, recorded bool) {
		t.Helper()
		f.clock.Advance(time.Duration(seconds-last) * time.Second)
		f.emit(t, session, zones.Event{Kind: "time", EntryID: result.Zone.Current.EntryID, Seconds: float64(seconds), At: f.clock.Now()})
		last = seconds
		if recorded {
			events.zone(t, device.Zone.ZoneID, func(z zones.Zone) bool { return z.Event != nil && z.Event.Kind == "play_recorded" })
			return
		}
		// 后续渲染事件可用作进度处理完成的顺序屏障。
		f.emit(t, session, zones.Event{Kind: "signal", Signal: map[string]any{"test_barrier": seconds}})
		events.zone(t, device.Zone.ZoneID, func(z zones.Zone) bool {
			signal, _ := z.Signal.(map[string]any)
			return signal["test_barrier"] == float64(seconds)
		})
	}
}

func assertScrobbleEnqueued(t *testing.T, db *sql.DB, user, track string, at time.Time, want []string) {
	t.Helper()
	var startFilter any
	if !at.IsZero() {
		startFilter = at
	}
	rows, err := db.QueryContext(t.Context(), `
		SELECT p.id, p.played_at, p.started_at, p.played_seconds, coalesce(a.service,'')
		FROM play_history p LEFT JOIN scrobble_queue q ON q.play_id=p.id LEFT JOIN scrobble_accounts a ON a.id=q.account_id
		WHERE p.user_id=$1 AND p.track_id=$2 AND ($3::timestamptz IS NULL OR p.started_at=$3)
		ORDER BY a.service`, user, track, startFilter)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	var id string
	for rows.Next() {
		var current, service string
		var played, started time.Time
		var seconds float64
		if err := rows.Scan(&current, &played, &started, &seconds, &service); err != nil {
			t.Fatal(err)
		}
		if id != "" && id != current {
			t.Fatal("同一次播放计入了多条历史")
		}
		id = current
		if at.IsZero() {
			if seconds != 11 || played.Sub(started) != 11*time.Second {
				t.Fatalf("播放区开始与计次时间相差 %s，计次秒数 %v", played.Sub(started), seconds)
			}
		} else if !played.Equal(at) || !started.Equal(at) {
			t.Fatalf("Subsonic 开始或计次时间未使用客户端时间 %v", at)
		}
		if service != "" {
			got = append(got, service)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if id == "" || !reflect.DeepEqual(got, want) {
		t.Fatalf("计次是否存在=%t，队列服务=%v，期望 %v", id != "", got, want)
	}
}

func newSubsonicScrobblingFixture(t *testing.T, server *httptest.Server) (*integrationTestApplication, integrationTestUser, string) {
	t.Helper()
	app := newConfiguredIntegrationTestApplication(t, nil, config.Server{UpstreamMockURL: server.URL})
	admin := setupSubsonicAdmin(t, app)
	setSubsonicEnabled(t, app, &admin, true)
	library := createPlaybackLibrary(t, app)
	id := library.addTrack(t, app, playbackTrackSpec{relative: "subsonic-scrobble.flac", content: flacBytes(4096)})
	mustExec(t, app, "UPDATE tracks SET duration_seconds=20 WHERE id=$1", id)
	return app, admin, id
}

func scrobbleSubsonic(app *integrationTestApplication, id string, at time.Time, submit bool) *httptest.ResponseRecorder {
	p := subsonicParameters(subsonicAdmin, subsonicPassword, "token")
	p.Set("id", id)
	p.Set("submission", strconv.FormatBool(submit))
	p.Set("time", strconv.FormatInt(at.UnixMilli(), 10))
	return requestSubsonic(app, "GET", "scrobble", p)
}

func lockScrobblingAccounts(t *testing.T, app *integrationTestApplication, user string) *sql.Tx {
	t.Helper()
	// 发送器跳过锁住的连接行，触发器仍可取得 KEY SHARE。
	tx, err := app.database.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	if _, err := tx.ExecContext(t.Context(), `SELECT id FROM scrobble_accounts WHERE user_id=$1 FOR NO KEY UPDATE`, user); err != nil {
		t.Fatal(err)
	}
	return tx
}

func TestPostgreSQLScrobblingSubsonicEnqueue(t *testing.T) {
	server := newScrobblingMock(t, nil)
	app, admin, track := newSubsonicScrobblingFixture(t, server)
	start := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Minute)
	requireSubsonicOK(t, scrobbleSubsonic(app, track, start, true))
	assertScrobbleEnqueued(t, app.database, admin.id, track, start, nil)

	scrobblingDecode[scrobbling.KeyStatus](t, scrobblingSetKey(t, app, &admin, fixtureLastFMKey, fixtureLastFMSecret))
	cb := scrobblingCallback(t, scrobblingCall(t, app, &admin, "POST", scrobblingMemberPath+"/lastfm/authorize", nil)).Query()
	last := scrobblingCall(t, app, &admin, "POST", scrobblingMemberPath+"/lastfm/complete", map[string]string{"token": cb.Get("token"), "state": cb.Get("state")})
	requireScrobblingConnected(t, scrobblingDecode[scrobbling.Status](t, last)[scrobbling.LastFM], "mock-lastfm")
	brainz := scrobblingCall(t, app, &admin, "PUT", scrobblingMemberPath+"/listenbrainz", map[string]string{"token": "fixture-listener"})
	requireScrobblingConnected(t, scrobblingDecode[scrobbling.Status](t, brainz)[scrobbling.ListenBrainz], "mock-listener")
	for _, service := range []string{"lastfm", "listenbrainz"} {
		var covered bool
		if err := app.database.QueryRow(`SELECT EXISTS(SELECT FROM scrobble_queue q JOIN scrobble_accounts a ON a.id=q.account_id
			WHERE a.user_id=$1 AND a.service=$2 AND q.history) OR EXISTS(SELECT FROM scrobble_delivered WHERE user_id=$1 AND service=$2)`, admin.id, service).Scan(&covered); err != nil || !covered {
			t.Fatalf("连接后缺少 %s 的历史补发或送达记录：%v", service, err)
		}
	}
	locked := lockScrobblingAccounts(t, app, admin.id)
	dual := start.Add(time.Second)
	requireSubsonicOK(t, scrobbleSubsonic(app, track, dual, true))
	requireSubsonicOK(t, scrobbleSubsonic(app, track, dual, true))
	assertScrobbleEnqueued(t, app.database, admin.id, track, dual, []string{"lastfm", "listenbrainz"})
	stale := start.Add(-15 * 24 * time.Hour)
	requireSubsonicOK(t, scrobbleSubsonic(app, track, stale, true))
	assertScrobbleEnqueued(t, app.database, admin.id, track, stale, nil)
	if err := locked.Commit(); err != nil {
		t.Fatal(err)
	}

	cleared := scrobblingCall(t, app, &admin, "DELETE", scrobblingKeyPath, nil)
	scrobblingDecode[scrobbling.KeyStatus](t, cleared)
	requireScrobblingReauth(t, scrobblingState(t, app, &admin)[scrobbling.LastFM])
	lockScrobblingAccounts(t, app, admin.id)
	activeOnly := start.Add(2 * time.Second)
	requireSubsonicOK(t, scrobbleSubsonic(app, track, activeOnly, true))
	assertScrobbleEnqueued(t, app.database, admin.id, track, activeOnly, []string{"listenbrainz"})
}

type stalledScrobblingMock struct {
	server  *httptest.Server
	started chan struct{}
	failed  chan struct{}
	release chan struct{}
	once    sync.Once
	playing atomic.Int32
}

func newStalledScrobblingMock(t *testing.T) *stalledScrobblingMock {
	t.Helper()
	f := &stalledScrobblingMock{started: make(chan struct{}), failed: make(chan struct{}), release: make(chan struct{})}
	f.server = newScrobblingMock(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/listenbrainz/1/submit-listens" {
				raw, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				var req struct {
					Type    string `json:"listen_type"`
					Payload []struct {
						At *int64 `json:"listened_at"`
					}
				}
				if err := json.Unmarshal(raw, &req); err != nil {
					t.Error(err)
					return
				}
				if req.Type == "playing_now" {
					if len(req.Payload) != 1 || req.Payload[0].At != nil {
						t.Error("正在播放提交应包含一个条目且无计次时间")
					}
					if f.playing.Add(1) == 1 {
						close(f.started)
						select {
						case <-r.Context().Done():
						case <-f.release:
							http.Error(w, "synthetic unavailable", http.StatusServiceUnavailable)
						}
						close(f.failed)
						return
					}
				}
				r.Body = io.NopCloser(bytes.NewReader(raw))
			}
			next.ServeHTTP(w, r)
		})
	})
	t.Cleanup(f.resume)
	return f
}

func (f *stalledScrobblingMock) resume() { f.once.Do(func() { close(f.release) }) }

func waitScrobblingSignal(t *testing.T, signal <-chan struct{}, description string) {
	t.Helper()
	timer := time.NewTimer(4 * time.Second)
	defer timer.Stop()
	select {
	case <-signal:
	case <-timer.C:
		t.Fatalf("等待%s超时", description)
	}
}

type countedScrobblingNotifier struct {
	*scrobbling.Sender
	calls atomic.Int32
}

func (n *countedScrobblingNotifier) NowPlaying(ctx context.Context, user, track string) {
	n.calls.Add(1)
	n.Sender.NowPlaying(ctx, user, track)
}

func TestPostgreSQLScrobblingZoneNowPlaying(t *testing.T) {
	upstream := newStalledScrobblingMock(t)
	defer upstream.resume()
	var notifier *countedScrobblingNotifier
	f := newZonesSampleFixtureWithNotifier(t, func(db *sql.DB) zones.NowPlayingNotifier {
		store := secret.New(filepath.Join(t.TempDir(), "instance.key"))
		s := scrobbling.New(db, store, func(context.Context, *sql.Tx, string) (*http.Client, error) {
			return upstream.server.Client(), nil
		}, upstream.server.URL, slog.New(slog.NewTextHandler(io.Discard, nil)))
		notifier = &countedScrobblingNotifier{Sender: scrobbling.NewSender(s)}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); notifier.Run(ctx) }()
		t.Cleanup(func() { cancel(); waitScrobblingSignal(t, done, "发送器退出") })
		return notifier
	})
	testsupport.RefreshFieldLayers(t, f.database, f.release)
	if err := notifier.Apply(t.Context(), f.user.id, "user", uuid.New(), scrobbling.Change{Action: "connect", Token: "fixture-listener"}); err != nil {
		t.Fatal(err)
	}
	advance := newScrobbleZoneVisit(t, f)
	advance(1, false)
	waitScrobblingSignal(t, upstream.started, "播放区上游请求挂起")
	if got := countRows(t, f.integrationTestApplication, "SELECT count(*) FROM play_history"); got != 0 {
		t.Fatalf("正在播放产生了 %d 行历史", got)
	}
	advance(5, false)
	advance(11, true)
	if got := countRows(t, f.integrationTestApplication, "SELECT count(*) FROM play_history"); got != 1 {
		t.Fatalf("上游挂起期间，播放区计次行数 %d，期望 1", got)
	}
	advance(12, false)
	if calls := notifier.calls.Load(); calls != 1 {
		t.Fatalf("一次访问触发了 %d 次正在播放通知", calls)
	}
	upstream.resume()
	waitScrobblingSignal(t, upstream.failed, "播放区上游结束故障响应")
	secondVisit := newScrobbleZoneVisit(t, f)
	secondVisit(1, false)
	if calls := notifier.calls.Load(); calls != 2 {
		t.Fatalf("同一首歌的两次访问触发了 %d 次正在播放通知", calls)
	}
	schedulerWait(t, "第二次播放区访问发出通知", func() bool { return upstream.playing.Load() >= 2 })
	if count := upstream.playing.Load(); count != 2 {
		t.Fatalf("两个访问收到了 %d 个上游正在播放请求", count)
	}
}

func TestPostgreSQLScrobblingSubsonicNowPlaying(t *testing.T) {
	upstream := newStalledScrobblingMock(t)
	defer upstream.resume()
	app, admin, track := newSubsonicScrobblingFixture(t, upstream.server)
	connected := scrobblingCall(t, app, &admin, "PUT", scrobblingMemberPath+"/listenbrainz", map[string]string{"token": "fixture-listener"})
	requireScrobblingConnected(t, scrobblingDecode[scrobbling.Status](t, connected)[scrobbling.ListenBrainz], "mock-listener")
	at := time.Now().UTC().Truncate(time.Millisecond)
	nowPlaying := make(chan *httptest.ResponseRecorder, 1)
	go func() { nowPlaying <- scrobbleSubsonic(app, track, at, false) }()
	waitScrobblingSignal(t, upstream.started, "Subsonic 上游请求挂起")
	requireSubsonicOK(t, waitScrobblingResponse(t, nowPlaying))
	if n := countRows(t, app, "SELECT count(*) FROM play_history"); n != 0 {
		t.Fatalf("submission=false 产生了 %d 行历史", n)
	}
	p := subsonicParameters(subsonicAdmin, subsonicPassword, "token")
	local := subsonicBrowseJSON[protocol.NowPlaying](t, requestSubsonic(app, "GET", "getNowPlaying", p), "nowPlaying")
	if len(local.Entries) != 1 || local.Entries[0].ID != track {
		t.Fatal("挂起的外发请求影响了本地正在播放")
	}
	submitted := make(chan *httptest.ResponseRecorder, 1)
	go func() { submitted <- scrobbleSubsonic(app, track, at, true) }()
	requireSubsonicOK(t, waitScrobblingResponse(t, submitted))
	assertScrobbleEnqueued(t, app.database, admin.id, track, at, []string{"listenbrainz"})
	upstream.resume()
	waitScrobblingSignal(t, upstream.failed, "Subsonic 上游结束故障响应")
	schedulerWait(t, "上游故障后的 Subsonic 计次送达", func() bool {
		s := scrobblingState(t, app, &admin)[scrobbling.ListenBrainz]
		return s.Pending == 0 && s.LastSentAt != nil
	})
	if got := upstream.playing.Load(); got != 1 {
		t.Fatalf("一次 Subsonic 正在播放收到 %d 个上游请求", got)
	}
}

func waitScrobblingResponse(t *testing.T, result <-chan *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case response := <-result:
		return response
	case <-timer.C:
		t.Fatal("上游挂起期间 Subsonic 响应阻塞")
		return nil
	}
}
