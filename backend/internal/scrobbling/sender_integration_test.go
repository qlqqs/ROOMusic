package scrobbling

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/secret"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

type scrobbleRequest struct {
	form url.Values
	body submission
}

type senderFixture struct {
	*Sender
	mock        *upstreammock.Server
	requests    chan scrobbleRequest
	user, track string
}

func newSenderFixture(t *testing.T) *senderFixture {
	t.Helper()
	return newSenderFixtureWithUpstream(t, nil)
}

func newSenderFixtureWithUpstream(t *testing.T, wrap func(http.Handler) http.Handler) *senderFixture {
	t.Helper()
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "roomusic_scrobble_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	mock, err := upstreammock.New(upstreammock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	f := &senderFixture{mock: mock, requests: make(chan scrobbleRequest, 16), user: uuid.New(), track: uuid.New()}
	var upstream http.Handler = mock
	if wrap != nil {
		upstream = wrap(upstream)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lastfm/2.0/" {
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			if r.PostForm.Get("method") == "track.scrobble" {
				form := cloneScrobbleForm(r.PostForm)
				form.Del("api_key")
				form.Del("api_sig")
				form.Del("sk")
				f.requests <- scrobbleRequest{form: form}
			}
		} else if r.URL.Path == "/listenbrainz/1/submit-listens" {
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				return
			}
			var data submission
			if err := json.Unmarshal(raw, &data); err != nil {
				t.Error(err)
				return
			}
			f.requests <- scrobbleRequest{body: data}
			for _, item := range data.Payload {
				var entry listen
				if err := json.Unmarshal(item, &entry); err != nil {
					t.Error(err)
					return
				}
				if entry.Track.Title == "Rejected recording" {
					http.Error(w, "invalid listen", http.StatusBadRequest)
					return
				}
			}
			r.Body = io.NopCloser(bytes.NewReader(raw))
		}
		upstream.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	store := secret.New(filepath.Join(t.TempDir(), "instance.key"))
	f.Sender = NewSender(New(db, store, testHTTPClient(server.Client()), server.URL, slog.New(slog.NewTextHandler(io.Discard, nil))))
	f.exec(t, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'fixture','test-only','admin')`, f.user)
	f.seedTrack(t, f.track, "Source title")
	return f
}

func cloneScrobbleForm(in url.Values) url.Values {
	out := make(url.Values, len(in))
	for key, values := range in {
		out[key] = append([]string(nil), values...)
	}
	return out
}

func (f *senderFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := f.db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (f *senderFixture) seedTrack(t *testing.T, id, title string) {
	t.Helper()
	root, group, release, medium := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f.exec(t, `INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'active',1)`, root, "/synthetic/"+root)
	f.exec(t, `INSERT INTO release_groups(id) VALUES($1)`, group)
	f.exec(t, `INSERT INTO releases(id,group_id,title,artist,album_artist) VALUES($1,$2,'Source album','Release artist','Album artist')`, release, group)
	f.exec(t, `INSERT INTO media(id,release_id,position) VALUES($1,$2,1)`, medium, release)
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at,duration_seconds)
		VALUES($1,$2,7,$3,'Track artist',$4,'track.flac',now(),123.456)`, id, medium, title, root)
	if id != f.track {
		testsupport.RefreshFieldLayers(t, f.db, release)
		return
	}
	operation, editor := uuid.New(), uuid.New()
	f.exec(t, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'fixture-editor','test-only','admin')`, editor)
	f.exec(t, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
		VALUES ($1,$2,'release_correction','release',$3,gen_random_uuid(),'fixture',1,2,'{}','{}','{}','fixture')`, operation, editor, release)
	f.exec(t, `INSERT INTO track_corrections(track_id,field,mode,value,operation_id) VALUES($1,'title','set','"Display track"',$2)`, id, operation)
	f.exec(t, `INSERT INTO release_corrections(release_id,field,mode,value,operation_id) VALUES($1,'title','set','"Display album"',$2)`, release, operation)
	f.exec(t, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
		VALUES(gen_random_uuid(),'musicbrainz','track',$1,'10000000-0000-4000-8000-000000000001','exact','high'),
		(gen_random_uuid(),'musicbrainz','release',$2,'20000000-0000-4000-8000-000000000002','exact','high')`, id, release)
	testsupport.RefreshFieldLayers(t, f.db, release)
}

func (f *senderFixture) change(t *testing.T, c Change) {
	t.Helper()
	if err := f.Apply(t.Context(), f.user, "admin", uuid.New(), c); err != nil {
		t.Fatalf("%s: %v", c.Action, err)
	}
}

func (f *senderFixture) connect(t *testing.T, service string) {
	t.Helper()
	if service == ListenBrainz {
		f.change(t, Change{Action: "connect", Token: "synthetic-listener"})
		return
	}
	f.change(t, Change{Action: "set_key", APIKey: "synthetic-public", SharedSecret: "synthetic-private"})
	f.connectLastFM(t, "mock-authorized")
}

func (f *senderFixture) connectLastFM(t *testing.T, token string) {
	t.Helper()
	auth, err := f.Authorize(t.Context(), f.user, "http://roomusic.test")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(auth)
	if err != nil {
		t.Fatal(err)
	}
	cb, err := url.Parse(parsed.Query().Get("cb"))
	if err != nil {
		t.Fatal(err)
	}
	f.change(t, Change{Action: "complete", Token: token, State: cb.Query().Get("state")})
}

func (f *senderFixture) scenario(t *testing.T, service, body string) {
	t.Helper()
	r := httptest.NewRequest("PUT", "/_mock/scenarios/"+service, strings.NewReader(body))
	w := httptest.NewRecorder()
	f.mock.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("模拟情景设置失败：%d %s", w.Code, w.Body)
	}
}

func (f *senderFixture) seedPlays(t *testing.T, id string, start time.Time, n int) {
	t.Helper()
	f.exec(t, `INSERT INTO play_history(user_id,track_id,idempotency_key,played_seconds,played_at,started_at)
		SELECT $1,$2,gen_random_uuid(),60,$3::timestamptz+(i+60)*interval '1 second',$3::timestamptz+i*interval '1 second'
		FROM generate_series(0,$4-1) AS i`, f.user, id, start, n)
}

func (f *senderFixture) batch(t *testing.T, want bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	got, err := f.sendBatch(ctx)
	if err != nil || got != want {
		t.Fatalf("处理批次：more=%v err=%v，期望 more=%v", got, err, want)
	}
}

func (f *senderFixture) request(t *testing.T) scrobbleRequest {
	t.Helper()
	select {
	case got := <-f.requests:
		return got
	default:
		t.Fatal("没有捕获到提交请求")
		return scrobbleRequest{}
	}
}

func (f *senderFixture) noRequests(t *testing.T) {
	t.Helper()
	if len(f.requests) != 0 {
		t.Fatalf("捕获到 %d 个额外提交请求", len(f.requests))
	}
}

func (f *senderFixture) status(t *testing.T, service string) AccountStatus {
	t.Helper()
	status, err := f.Status(t.Context(), f.user)
	if err != nil {
		t.Fatal(err)
	}
	return status[service]
}

func TestPostgreSQLScrobblingLastFMBatches(t *testing.T) {
	f := newSenderFixture(t)
	f.connect(t, LastFM)
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	f.seedPlays(t, f.track, start, 51)
	f.scenario(t, LastFM, `{"scenario":"ignored"}`)
	f.batch(t, true)
	form := f.request(t).form
	assertLastFMForm(t, form, start, 50)
	if s := f.status(t, LastFM); s.Pending != 1 || s.LastSentAt == nil {
		t.Fatalf("忽略一条且其余成功后状态 %+v", s)
	}
	f.scenario(t, LastFM, `{"scenario":"ok"}`)
	f.batch(t, true)
	assertLastFMForm(t, f.request(t).form, start.Add(50*time.Second), 1)
	if s := f.status(t, LastFM); s.Pending != 0 {
		t.Fatalf("第二批后状态 %+v", s)
	}
	f.batch(t, false)
	f.noRequests(t)
}

func assertLastFMForm(t *testing.T, form url.Values, start time.Time, count int) {
	t.Helper()
	for i := range count {
		suffix := fmt.Sprintf("[%d]", i)
		for k, want := range map[string]string{
			"timestamp": strconv.FormatInt(start.Add(time.Duration(i)*time.Second).Unix(), 10),
			"track":     "Display track", "artist": "Track artist", "album": "Display album", "albumArtist": "Album artist",
			"duration": "123", "trackNumber": "7", "mbid": "10000000-0000-4000-8000-000000000001",
		} {
			if got := form.Get(k + suffix); got != want {
				t.Fatalf("Last.fm %s%s = %q，期望 %q", k, suffix, got, want)
			}
		}
	}
	if form.Has(fmt.Sprintf("track[%d]", count)) {
		t.Fatalf("Last.fm 超过预期的 %d 条记录", count)
	}
}

func TestPostgreSQLScrobblingListenBrainzBatches(t *testing.T) {
	f := newSenderFixture(t)
	f.connect(t, ListenBrainz)
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	f.seedPlays(t, f.track, start, 1001)
	for _, b := range []struct {
		kind          string
		count, offset int
	}{{"import", 1000, 0}, {"single", 1, 1000}} {
		f.batch(t, true)
		req := f.request(t).body
		if req.Type != b.kind || len(req.Payload) != b.count {
			t.Fatalf("ListenBrainz 类型=%s 条数=%d，期望 %s/%d", req.Type, len(req.Payload), b.kind, b.count)
		}
		for i, raw := range req.Payload {
			var item listen
			if err := json.Unmarshal(raw, &item); err != nil {
				t.Fatal(err)
			}
			want := metadata{"Track artist", "Display track", "Display album", additionalInfo{
				"10000000-0000-4000-8000-000000000001", "20000000-0000-4000-8000-000000000002",
				123456, 7, "ROOMusic", item.Track.Info.Version, "Album artist",
			}}
			if item.At == nil || *item.At != start.Unix()+int64(b.offset+i) || item.Track != want || item.Track.Info.Version == "" {
				t.Fatalf("第 %d 条元数据或时间不符：%s", i, raw)
			}
		}
	}
	if s := f.status(t, ListenBrainz); s.Pending != 0 || s.LastSentAt == nil {
		t.Fatalf("两批提交完成后状态 %+v", s)
	}
	f.batch(t, false)
	f.noRequests(t)
}

func TestPostgreSQLScrobblingSenderRecovery(t *testing.T) {
	for _, service := range []string{LastFM, ListenBrainz} {
		t.Run(service, func(t *testing.T) {
			f := newSenderFixture(t)
			f.connect(t, service)
			f.seedPlays(t, f.track, time.Now().Add(-time.Hour), 1)
			f.scenario(t, service, `{"scenario":"invalid_credential"}`)
			f.batch(t, true)
			f.request(t)
			if s := f.status(t, service); s.State != "reauth_required" || s.Pending != 1 || s.LastError == nil || *s.LastError != "invalid_credential" {
				t.Fatalf("授权失效后状态 %+v", s)
			}
			f.batch(t, false)
			f.noRequests(t)
			f.scenario(t, service, `{"scenario":"ok"}`)
			f.connect(t, service)
			f.scenario(t, service, `{"scenario":"unavailable","retry_after":2}`)
			before := time.Now()
			f.batch(t, true)
			f.request(t)
			f.checkBackoff(t, before, 1, 2, 1)
			if s := f.status(t, service); s.State != "active" || s.Pending != 1 || s.LastError == nil || *s.LastError != "upstream_unavailable" {
				t.Fatalf("暂时失败后状态 %+v", s)
			}
			f.batch(t, false)
			f.noRequests(t)
			f.scenario(t, service, `{"scenario":"ok"}`)
			wait := time.NewTimer(2100 * time.Millisecond)
			defer wait.Stop()
			<-wait.C
			f.batch(t, true)
			f.request(t)
			if s := f.status(t, service); s.Pending != 0 || s.LastError != nil || s.LastSentAt == nil {
				t.Fatalf("重授权和暂时故障恢复后状态 %+v", s)
			}
		})
	}
}

func (f *senderFixture) checkBackoff(t *testing.T, before time.Time, attempts, delay, count int) {
	t.Helper()
	var gotCount int
	interval := time.Duration(delay) * time.Second
	if err := f.db.QueryRowContext(t.Context(), `SELECT count(*) FROM scrobble_queue
		WHERE attempts=$1 AND next_attempt_at BETWEEN $2 AND $3`,
		attempts, before.Add(interval-time.Millisecond), time.Now().Add(interval)).Scan(&gotCount); err != nil || gotCount != count {
		t.Fatalf("尝试 %d 后退避 %d 秒的行数 %d，期望 %d，查询错误 %v", attempts, delay, gotCount, count, err)
	}
}

func TestPostgreSQLScrobblingListenBrainzBadBatch(t *testing.T) {
	f := newSenderFixture(t)
	f.connect(t, ListenBrainz)
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	bad := uuid.New()
	f.seedTrack(t, bad, "Rejected recording")
	f.seedPlays(t, bad, start, 1)
	f.seedPlays(t, f.track, start.Add(time.Second), 3)
	f.exec(t, `UPDATE scrobble_queue SET attempts=2,next_attempt_at=$1`, start)

	const badTitle, goodTitle = "Rejected recording", "Display track"
	for _, step := range []struct {
		kind    string
		titles  []string
		offset  int
		pending int64
	}{
		{"import", []string{badTitle, goodTitle, goodTitle, goodTitle}, 0, 4},
		{"import", []string{badTitle, goodTitle}, 0, 4},
		{"single", []string{badTitle}, 0, 3},
		{"import", []string{goodTitle, goodTitle, goodTitle}, 1, 0},
	} {
		f.batch(t, true)
		req := f.request(t).body
		titles := make([]string, len(req.Payload))
		for i, raw := range req.Payload {
			var item listen
			if err := json.Unmarshal(raw, &item); err != nil {
				t.Fatal(err)
			}
			if want := start.Unix() + int64(step.offset+i); item.At == nil || *item.At != want {
				t.Fatalf("第 %d 条提交记录的开始时间错误，期望 %d", i+1, want)
			}
			titles[i] = item.Track.Title
		}
		if req.Type != step.kind || !slices.Equal(titles, step.titles) {
			t.Fatalf("提交 %s %v，期望 %s %v", req.Type, titles, step.kind, step.titles)
		}
		var unchanged int64
		err := f.db.QueryRowContext(t.Context(), `SELECT count(*) FROM scrobble_queue
			WHERE attempts=2 AND next_attempt_at=$1`, start).Scan(&unchanged)
		if err != nil || unchanged != step.pending {
			t.Fatalf("保留原尝试次数和到期时间的记录 %d 条，期望 %d 条，查询错误 %v", unchanged, step.pending, err)
		}
		if s := f.status(t, ListenBrainz); s.Pending != step.pending || s.LastError != nil || (s.LastSentAt != nil) != (step.pending == 0) {
			t.Fatalf("提交 %s %v 后状态 %+v", req.Type, titles, s)
		}
	}
	// 这里只检查拒收和播放重试；已送达记录的异步回查独立排期。
	f.exec(t, `UPDATE scrobble_msid_queue SET next_attempt_at=now()+interval '1 day'`)
	f.batch(t, false)
	f.noRequests(t)

	f.seedPlays(t, f.track, start.Add(4*time.Second), 1)
	f.scenario(t, ListenBrainz, `{"scenario":"not_found"}`)
	for _, retry := range []struct{ previous, delay int }{{0, 30}, {1, 60}, {2, 120}, {10, 3600}} {
		f.exec(t, `UPDATE scrobble_queue SET attempts=$1,next_attempt_at=now()`, retry.previous)
		before := time.Now()
		f.batch(t, true)
		if req := f.request(t).body; req.Type != "single" || len(req.Payload) != 1 {
			t.Fatalf("404 情景的提交类型或条数不符：%s/%d", req.Type, len(req.Payload))
		}
		f.checkBackoff(t, before, retry.previous+1, retry.delay, 1)
		if s := f.status(t, ListenBrainz); s.State != "active" || s.Pending != 1 || s.LastError == nil || *s.LastError != "upstream_unavailable" {
			t.Fatalf("404 后应保留待发记录并退避，实际状态 %+v", s)
		}
		f.batch(t, false)
		f.noRequests(t)
	}
}

func TestPostgreSQLScrobblingPausedQueueExpires(t *testing.T) {
	f := newSenderFixture(t)
	f.connect(t, LastFM)
	f.seedPlays(t, f.track, time.Now().Add(-time.Hour), 1)
	f.exec(t, `UPDATE scrobble_accounts SET state='reauth_required'`)
	f.exec(t, `UPDATE play_history SET started_at=now()-interval '14 days 1 second'`)
	f.drain(t.Context())
	if s := f.status(t, LastFM); s.State != "reauth_required" || s.Pending != 0 {
		t.Fatalf("暂停连接上的过期记录未清理：%+v", s)
	}
	f.noRequests(t)
}

func TestPostgreSQLScrobblingQueueCascades(t *testing.T) {
	f := newSenderFixture(t)
	f.connect(t, ListenBrainz)
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	f.seedPlays(t, f.track, start, 2)
	if s := f.status(t, ListenBrainz); s.Pending != 2 {
		t.Fatalf("删除历史前状态 %+v", s)
	}
	f.exec(t, `DELETE FROM play_history WHERE user_id=$1 AND started_at=$2`, f.user, start)
	if s := f.status(t, ListenBrainz); !s.Connected || s.Pending != 1 {
		t.Fatalf("删除单条历史后状态 %+v，连接与另一条队列应保留", s)
	}
	f.exec(t, `DELETE FROM users WHERE id=$1`, f.user)
	var empty bool
	if err := f.db.QueryRowContext(t.Context(), `SELECT
		NOT EXISTS (SELECT 1 FROM scrobble_accounts) AND
		NOT EXISTS (SELECT 1 FROM scrobble_queue) AND
		NOT EXISTS (SELECT 1 FROM scrobble_receipts) AND
		NOT EXISTS (SELECT 1 FROM play_history)`).Scan(&empty); err != nil || !empty {
		t.Fatalf("删除成员后还存在相关行：empty=%t err=%v", empty, err)
	}
	f.batch(t, false)
	f.noRequests(t)
}

func TestPostgreSQLScrobblingBundledLastFMKey(t *testing.T) {
	oldAPI, oldSecret := bundledAPIKey, bundledSharedSecret
	t.Cleanup(func() { bundledAPIKey, bundledSharedSecret = oldAPI, oldSecret })
	bundledAPIKey, bundledSharedSecret = "fixture-bundled-B123", "fixture-bundled-S456"
	f := newSenderFixture(t)
	bundled := KeyStatus{"bundled", "B123", "S456"}
	assertKey := func(want KeyStatus) {
		t.Helper()
		if got, err := f.Keys(t.Context()); err != nil || got != want {
			t.Fatalf("密钥状态 %+v / %v，期望 %+v", got, err, want)
		}
	}
	assertKey(bundled)
	f.change(t, Change{Action: "set_key", APIKey: "fixture-custom-A321", SharedSecret: "fixture-custom-S654"})
	assertKey(KeyStatus{"custom", "A321", "S654"})
	f.change(t, Change{Action: "clear_key"})
	assertKey(bundled)
}
