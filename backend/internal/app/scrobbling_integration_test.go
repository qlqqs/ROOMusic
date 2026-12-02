package app

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/scrobbling"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

const (
	scrobblingMemberPath = "/api/v1/me/scrobbling"
	scrobblingKeyPath    = "/api/v1/admin/scrobbling/lastfm-key"
	fixtureLastFMKey     = "fixture-application-A123"
	fixtureLastFMSecret  = "fixture-shared-S456"
)

type scrobblingLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *scrobblingLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *scrobblingLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func newScrobblingMock(t *testing.T, wrap func(http.Handler) http.Handler) *httptest.Server {
	t.Helper()
	mock, err := upstreammock.New(upstreammock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var handler http.Handler = mock
	if wrap != nil {
		handler = wrap(handler)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func scrobblingCall(t *testing.T, app *integrationTestApplication, user *integrationTestUser, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return app.request(t, method, path, body, user, idempotencyHeader(uuid.New()))
}

func scrobblingDecode[T any](t *testing.T, response *httptest.ResponseRecorder) T {
	t.Helper()
	if response.Code != 200 {
		t.Fatalf("HTTP %d：%s", response.Code, response.Body)
	}
	var result T
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func scrobblingSetKey(t *testing.T, app *integrationTestApplication, admin *integrationTestUser, key, secret string) *httptest.ResponseRecorder {
	t.Helper()
	return scrobblingCall(t, app, admin, "PUT", scrobblingKeyPath, map[string]string{"api_key": key, "shared_secret": secret})
}

func scrobblingCallback(t *testing.T, response *httptest.ResponseRecorder) *url.URL {
	t.Helper()
	auth := scrobblingDecode[struct{ URL string }](t, response)
	client := &http.Client{
		Transport:     &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       5 * time.Second,
	}
	defer client.CloseIdleConnections()
	r, err := client.Get(auth.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusFound {
		t.Fatalf("Last.fm 授权回应 HTTP %d", r.StatusCode)
	}
	callback, err := r.Location()
	if err != nil {
		t.Fatal(err)
	}
	if callback.Host != "roomusic.test" || callback.Path != "/settings/account" || callback.Query().Get("lastfm") != "callback" {
		t.Fatalf("Last.fm 回调的主机、路径或标志不符")
	}
	return callback
}

func scrobblingState(t *testing.T, app *integrationTestApplication, user *integrationTestUser) scrobbling.Status {
	t.Helper()
	return scrobblingDecode[scrobbling.Status](t, scrobblingCall(t, app, user, "GET", scrobblingMemberPath, nil))
}

func requireScrobblingConnected(t *testing.T, status scrobbling.AccountStatus, remote string) {
	t.Helper()
	if !status.Connected || status.State != "active" || status.RemoteUsername == nil || *status.RemoteUsername != remote {
		t.Fatalf("连接状态 %+v，期望 active/%s", status, remote)
	}
}

func TestPostgreSQLScrobblingLastFMAuthorizationAndKeys(t *testing.T) {
	var exchanges atomic.Int32
	server := newScrobblingMock(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/lastfm/2.0/" && r.PostFormValue("method") == "auth.getSession" {
				exchanges.Add(1)
			}
			next.ServeHTTP(w, r)
		})
	})
	logs := &scrobblingLog{}
	app := newConfiguredIntegrationTestApplication(t, slog.New(slog.NewJSONHandler(logs, nil)), config.Server{UpstreamMockURL: server.URL})
	admin, member, other := app.createUser(t, "admin"), app.createUser(t, "user"), app.createUser(t, "user")
	authorize := func(who *integrationTestUser) *httptest.ResponseRecorder {
		return scrobblingCall(t, app, who, "POST", scrobblingMemberPath+"/lastfm/authorize", nil)
	}
	requireAPIError(t, authorize(&member), 409, "lastfm_unavailable")
	if a := scrobblingState(t, app, &member)[scrobbling.LastFM].Available; a == nil || *a {
		t.Fatal("没有应用密钥时 Last.fm 应不可用")
	}
	keyResponse := scrobblingSetKey(t, app, &admin, fixtureLastFMKey, fixtureLastFMSecret)
	want := scrobbling.KeyStatus{Source: "custom", APILastFour: "A123", SecretLastFour: "S456"}
	if got := scrobblingDecode[scrobbling.KeyStatus](t, keyResponse); got != want {
		t.Fatalf("密钥来源与尾号 %+v，期望 %+v", got, want)
	}
	keyRead := scrobblingCall(t, app, &admin, "GET", scrobblingKeyPath, nil)
	if got := scrobblingDecode[scrobbling.KeyStatus](t, keyRead); got != want {
		t.Fatalf("查询密钥来源与尾号 %+v，期望 %+v", got, want)
	}
	if got := scrobblingCall(t, app, &member, "GET", scrobblingKeyPath, nil).Code; got != 403 {
		t.Fatalf("普通成员查管理员密钥返回 HTTP %d，期望 403", got)
	}

	auth := authorize(&member)
	callback := scrobblingCallback(t, auth)
	state, token := callback.Query().Get("state"), callback.Query().Get("token")
	exp, mac, _ := strings.Cut(state, ".")
	expires, err := strconv.ParseInt(exp, 10, 64)
	if left := time.Until(time.Unix(expires, 0)); err != nil || left < 9*time.Minute || left > 10*time.Minute {
		t.Fatalf("state 剩余有效期 %v", left)
	}
	expired := strconv.FormatInt(time.Now().Add(-time.Minute).Unix(), 10)
	macBytes, err := newInstanceSecrets(app.dataDirectory).Sign(member.id, "scrobble.lastfm.state", []byte(expired+"."+fixtureLastFMKey))
	if err != nil {
		t.Fatal(err)
	}
	expiredState := expired + "." + base64.RawURLEncoding.EncodeToString(macBytes)
	decoded, err := base64.RawURLEncoding.DecodeString(mac)
	if err != nil || len(decoded) == 0 {
		t.Fatal("没有有效的 state 签名")
	}
	decoded[0] ^= 1
	tampered := exp + "." + base64.RawURLEncoding.EncodeToString(decoded)
	complete := func(user *integrationTestUser, state string, key string) *httptest.ResponseRecorder {
		return app.request(t, "POST", scrobblingMemberPath+"/lastfm/complete", map[string]string{"state": state, "token": token}, user, idempotencyHeader(key))
	}
	for _, tc := range []struct {
		name, state string
		user        *integrationTestUser
	}{{"tampered", tampered, &member}, {"expired", expiredState, &member}, {"other-member", state, &other}} {
		t.Run(tc.name, func(t *testing.T) {
			requireAPIError(t, complete(tc.user, tc.state, uuid.New()), 400, "invalid_state")
		})
	}
	if exchanges.Load() != 0 {
		t.Fatal("无效 state 发起了上游兑换")
	}
	key := uuid.New()
	connected := complete(&member, state, key)
	requireScrobblingConnected(t, scrobblingDecode[scrobbling.Status](t, connected)[scrobbling.LastFM], "mock-lastfm")
	replayed := complete(&member, state, key)
	if replayed.Code != 200 || replayed.Body.String() != connected.Body.String() || exchanges.Load() != 1 {
		t.Fatal("同键同体未重放相同结果，或重复兑换了授权")
	}
	requireAPIError(t, complete(&member, tampered, key), 409, "idempotency_conflict")
	assertScrobblingCredential(t, app, &member, scrobbling.LastFM, "mock-session-key")

	replaced := scrobblingSetKey(t, app, &admin, "fixture-replacement-B123", "fixture-replacement-T456")
	if got := scrobblingDecode[scrobbling.KeyStatus](t, replaced); got != (scrobbling.KeyStatus{Source: "custom", APILastFour: "B123", SecretLastFour: "T456"}) {
		t.Fatalf("更换应用密钥后的状态 %+v", got)
	}
	requireScrobblingReauth(t, scrobblingState(t, app, &member)[scrobbling.LastFM])
	t.Run("replay-after-key-change", func(t *testing.T) {
		response := complete(&member, state, key)
		sameBody := bytes.Equal(response.Body.Bytes(), connected.Body.Bytes())
		if response.Code != connected.Code || !sameBody {
			t.Fatalf("更换应用密钥后未重放首次 complete 响应：状态码 %d，期望 %d，正文相同=%t", response.Code, connected.Code, sameBody)
		}
		if exchanges.Load() != 1 {
			t.Fatal("重放在更换应用密钥后重新兑换了授权")
		}
		requireScrobblingReauth(t, scrobblingState(t, app, &member)[scrobbling.LastFM])
	})
	newCallback := scrobblingCallback(t, authorize(&member))
	requireScrobblingConnected(t, scrobblingDecode[scrobbling.Status](t, complete(&member, newCallback.Query().Get("state"), uuid.New()))[scrobbling.LastFM], "mock-lastfm")
	cleared := scrobblingCall(t, app, &admin, "DELETE", scrobblingKeyPath, nil)
	if got := scrobblingDecode[scrobbling.KeyStatus](t, cleared); got != (scrobbling.KeyStatus{Source: "missing"}) {
		t.Fatalf("清除应用密钥后的状态 %+v", got)
	}
	requireScrobblingReauth(t, scrobblingState(t, app, &member)[scrobbling.LastFM])
	requireAPIError(t, authorize(&member), 409, "lastfm_unavailable")
	for _, response := range []*httptest.ResponseRecorder{keyResponse, keyRead, connected, replayed, replaced, cleared} {
		requireScrobblingRedacted(t, response.Body.String(), fixtureLastFMKey, fixtureLastFMSecret, "mock-session-key", token, "fixture-replacement-B123", "fixture-replacement-T456")
	}
	requireScrobblingRedacted(t, auth.Body.String(), fixtureLastFMSecret, "mock-session-key", token)
	requireScrobblingRedacted(t, logs.String(), fixtureLastFMKey, fixtureLastFMSecret, "mock-session-key", token, "fixture-replacement-B123", "fixture-replacement-T456")
}

func requireScrobblingReauth(t *testing.T, status scrobbling.AccountStatus) {
	t.Helper()
	if !status.Connected || status.State != "reauth_required" || status.LastError == nil || *status.LastError != "app_key_changed" {
		t.Fatalf("密钥变更后需要重新连接，实际状态 %+v", status)
	}
}

func requireScrobblingRedacted(t *testing.T, content string, credentials ...string) {
	t.Helper()
	for i, value := range credentials {
		if value == "" || strings.Contains(content, value) {
			t.Errorf("第 %d 项测试凭据未脱敏或夹具无效", i+1)
		}
	}
}

func assertScrobblingCredential(t *testing.T, app *integrationTestApplication, user *integrationTestUser, service, want string) {
	t.Helper()
	var blob []byte
	if err := app.database.QueryRowContext(t.Context(), `SELECT credential FROM scrobble_accounts WHERE user_id=$1 AND service=$2`, user.id, service).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	requireScrobblingRedacted(t, string(blob), want)
	got, err := newInstanceSecrets(app.dataDirectory).Open(user.id, "scrobble."+service, blob)
	if err != nil || string(got) != want {
		t.Fatal("加密保存的凭据不能按所属成员和用途解开")
	}
	if _, err := newInstanceSecrets(app.dataDirectory).Open(uuid.New(), "scrobble."+service, blob); err == nil {
		t.Fatal("其他成员可以解开凭据")
	}
}

func TestPostgreSQLScrobblingListenBrainzConnection(t *testing.T) {
	var calls atomic.Int32
	submissions := make(chan []int64, 4)
	server := newScrobblingMock(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/listenbrainz/1/validate-token" {
				calls.Add(1)
			}
			if r.URL.Path == "/listenbrainz/1/submit-listens" {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				var submit struct {
					Payload []struct {
						At int64 `json:"listened_at"`
					} `json:"payload"`
				}
				if err := json.Unmarshal(body, &submit); err != nil {
					t.Error(err)
					return
				}
				var starts []int64
				for _, item := range submit.Payload {
					starts = append(starts, item.At)
				}
				submissions <- starts
				r.Body = io.NopCloser(bytes.NewReader(body))
			}
			next.ServeHTTP(w, r)
		})
	})
	logs := &scrobblingLog{}
	app := newConfiguredIntegrationTestApplication(t, slog.New(slog.NewJSONHandler(logs, nil)), config.Server{UpstreamMockURL: server.URL})
	member, other := app.createUser(t, "user"), app.createUser(t, "user")
	const token = "fixture-listenbrainz-credential"
	connect := func(token, base string) *httptest.ResponseRecorder {
		return scrobblingCall(t, app, &member, "PUT", scrobblingMemberPath+"/listenbrainz", map[string]string{"token": token, "base_url": base})
	}
	denied := connect(token, server.URL+"/listenbrainz")
	requireAPIError(t, denied, 403, "address_not_allowed")
	if calls.Load() != 0 {
		t.Fatal("拒绝的内网地址收到了验证请求")
	}
	invalid := connect("invalid", "")
	requireAPIError(t, invalid, 400, "invalid_credential")
	if got := scrobblingState(t, app, &member)[scrobbling.ListenBrainz]; got.Connected {
		t.Fatal("无效凭据创建了连接")
	}
	valid := connect(token, "")
	status := scrobblingDecode[scrobbling.Status](t, valid)[scrobbling.ListenBrainz]
	requireScrobblingConnected(t, status, "mock-listener")
	if status.BaseURL == nil || *status.BaseURL != "https://api.listenbrainz.org" {
		t.Fatal("默认 ListenBrainz 地址不符")
	}
	if scrobblingState(t, app, &other)[scrobbling.ListenBrainz].Connected {
		t.Fatal("另一成员看到了此连接")
	}
	assertScrobblingCredential(t, app, &member, scrobbling.ListenBrainz, token)

	lib := createPlaybackLibrary(t, app)
	track := lib.addTrack(t, app, playbackTrackSpec{relative: "scrobble-disconnect.flac", content: flacBytes(4096)})
	// 在计次事务内延后发送，使断开时确定有一条未提交记录。
	tx, err := app.database.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(t.Context(), `INSERT INTO play_history(user_id,track_id,idempotency_key,played_seconds,played_at,started_at)
		VALUES($1,$2,$3,60,now(),now()-interval '1 minute')`, member.id, track, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(t.Context(), `UPDATE scrobble_queue SET next_attempt_at=now()+interval '1 day'`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := scrobblingState(t, app, &member)[scrobbling.ListenBrainz].Pending; got != 1 {
		t.Fatalf("断开前待发数 %d，期望 1", got)
	}
	disconnected := scrobblingCall(t, app, &member, "DELETE", scrobblingMemberPath+"/listenbrainz", nil)
	if got := scrobblingDecode[scrobbling.Status](t, disconnected)[scrobbling.ListenBrainz]; got.Connected || got.Pending != 0 {
		t.Fatalf("断开后连接状态 %+v", got)
	}
	if got := countRows(t, app, `SELECT count(*) FROM scrobble_accounts`); got != 0 {
		t.Fatalf("断开后仍有 %d 条凭据", got)
	}
	if got := countRows(t, app, `SELECT count(*) FROM scrobble_queue`); got != 0 {
		t.Fatalf("断开后仍有 %d 行待发", got)
	}
	reconnected := connect("fixture-new-listener", "")
	if got := scrobblingDecode[scrobbling.Status](t, reconnected)[scrobbling.ListenBrainz]; !got.Connected || got.Pending != 0 || got.PendingHistory != 1 {
		t.Fatalf("重新连接后状态 %+v", got)
	}
	if got := countRows(t, app, `SELECT count(*) FROM play_history`); got != 1 {
		t.Fatalf("原播放历史行数 %d，期望 1", got)
	}
	newStart := time.Now().UTC().Truncate(time.Second).Add(-5 * time.Second)
	mustExec(t, app, `INSERT INTO play_history(user_id,track_id,idempotency_key,played_seconds,played_at,started_at)
		VALUES($1,$2,$3,60,now(),$4)`, member.id, track, uuid.New(), newStart)
	var previous int64
	if err := app.database.QueryRow(`SELECT floor(extract(epoch FROM min(started_at)))::bigint FROM play_history WHERE user_id=$1`, member.id).Scan(&previous); err != nil {
		t.Fatal(err)
	}
	want := map[int64]bool{previous: true, newStart.Unix(): true}
	for range 2 {
		select {
		case got := <-submissions:
			if len(got) != 1 || !want[got[0]] {
				t.Fatalf("重连后的补发或实时记录不符：%v", got)
			}
			delete(want, got[0])
		case <-time.After(20 * time.Second):
			t.Fatal("重连后的补发和实时记录未全部送出")
		}
	}
	for _, response := range []*httptest.ResponseRecorder{denied, invalid, valid, disconnected, reconnected} {
		requireScrobblingRedacted(t, response.Body.String(), token, "fixture-new-listener")
	}
	requireScrobblingRedacted(t, logs.String(), token, "fixture-new-listener")
}
