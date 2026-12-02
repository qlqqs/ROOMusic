package app

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

func TestPostgreSQLScrobblingAPISamples(t *testing.T) {
	mock, err := upstreammock.New(upstreammock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(mock)
	defer server.Close()
	app := newConfiguredIntegrationTestApplication(t, nil, config.Server{UpstreamMockURL: server.URL})
	user := app.createUser(t, "admin")
	rec := newAPISampleRecorder(t, app)
	rec.scope = "scrobbling"
	const public = "sample-application-1234"
	const shared = "sample-shared-5678"
	const token = "sample-listener-token"
	for _, s := range []string{public, shared, token, "mock-session-key"} {
		rec.forbid(s)
	}
	const base = "/api/v1/me/scrobbling"
	const keys = "/api/v1/admin/scrobbling/lastfm-key"
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		return app.request(t, method, path, body, &user, map[string]string{"X-Request-ID": sampleRequestID, "Idempotency-Key": uuid.New()})
	}
	record := func(name, method, path string, body any) {
		rec.record("scrobbling/"+name, call(method, path, body), 200)
	}
	recordError := func(name, code string, response *httptest.ResponseRecorder, status int) {
		t.Helper()
		requireAPIError(t, response, status, code)
		rec.record("scrobbling/errors/"+name, response, status)
	}
	record("unavailable", "GET", base, nil)
	record("key-missing", "GET", keys, nil)
	recordError("lastfm-unavailable", "lastfm_unavailable", call("POST", base+"/lastfm/authorize", nil), 409)
	record("key-custom", "PUT", keys, map[string]string{"api_key": public, "shared_secret": shared})
	record("disconnected", "GET", base, nil)
	auth := call("POST", base+"/lastfm/authorize", nil)
	var response struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(auth.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	location, err := url.Parse(response.URL)
	if err != nil {
		t.Fatal(err)
	}
	callback, err := url.Parse(location.Query().Get("cb"))
	if err != nil {
		t.Fatal(err)
	}
	state := callback.Query().Get("state")
	// 样本规范化模拟端口、应用标识和实例签名，后续兑换仍用实际签发的 state。
	cb := callback.Query()
	cb.Set("state", "sample-state")
	callback.RawQuery = cb.Encode()
	location.Scheme, location.Host, location.Path = "https", "www.last.fm", "/api/auth/"
	location.RawQuery = url.Values{"api_key": {"example"}, "cb": {callback.String()}}.Encode()
	auth.Body.Reset()
	if err = json.NewEncoder(auth.Body).Encode(map[string]string{"url": location.String()}); err != nil {
		t.Fatal(err)
	}
	rec.record("scrobbling/authorize", auth, 200)
	recordError("invalid-state", "invalid_state", call("POST", base+"/lastfm/complete", map[string]string{"token": "mock-authorized", "state": "invalid-state"}), 400)
	record("lastfm-complete", "POST", base+"/lastfm/complete", map[string]string{"token": "mock-authorized", "state": state})
	lib := createPlaybackLibrary(t, app)
	track := lib.addTrack(t, app, playbackTrackSpec{relative: "scrobbling.flac", content: flacBytes(4096)})
	recordSent := func(service string) {
		t.Helper()
		requirePlayRecorded(t, postPlay(t, app, &user, uuid.New(), track, 240))
		deadline := time.Now().Add(30 * time.Second)
		for {
			var sent bool
			if err := app.database.QueryRow(`SELECT last_sent_at IS NOT NULL AND NOT EXISTS(SELECT FROM scrobble_queue WHERE account_id=a.id)
				AND NOT EXISTS(SELECT FROM scrobble_love_queue WHERE account_id=a.id)
				AND NOT EXISTS(SELECT FROM scrobble_playlist_queue WHERE account_id=a.id)
				FROM scrobble_accounts a WHERE user_id=$1 AND service=$2`, user.id, service).Scan(&sent); err != nil {
				t.Fatal(err)
			}
			if sent {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("未取得 %s 首次发送后的状态样本", service)
			}
			time.Sleep(50 * time.Millisecond)
		}
		record(service+"-sent", "GET", base, nil)
	}
	recordSent("lastfm")
	// 暂停新连接的派发，依次录下有待发项、变更公开设置、恢复派发后的稳定状态。
	mustExec(t, app, `ALTER TABLE scrobble_accounts ALTER COLUMN next_attempt_at SET DEFAULT 'infinity'`)
	mustExec(t, app, `UPDATE scrobble_accounts SET next_attempt_at='infinity' WHERE service='lastfm'`)
	mustExec(t, app, `INSERT INTO favorite_tracks(user_id,track_id) VALUES($1,$2)`, user.id, track)
	mustExec(t, app, `INSERT INTO personal_playlists(id,user_id,name) VALUES(gen_random_uuid(),$1,'样本歌单')`, user.id)
	mustExec(t, app, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
		VALUES(gen_random_uuid(),'musicbrainz','track',$1,'10000000-0000-4000-8000-000000000001','exact','high')`, track)
	record("connected", "PUT", base+"/listenbrainz", map[string]string{"token": token})
	record("playlists-public", "PUT", base+"/listenbrainz/settings", map[string]bool{"playlists_public": true})
	record("key-cleared", "DELETE", keys, nil)
	record("reauth-required", "GET", base, nil)
	mustExec(t, app, `UPDATE scrobble_accounts SET next_attempt_at=now() WHERE service='listenbrainz'`)
	recordSent("listenbrainz")
	record("disconnect", "DELETE", base+"/listenbrainz", nil)
	recordError("not-connected", "not_connected", call("PUT", base+"/listenbrainz/settings", map[string]bool{"playlists_public": true}), 409)
	recordError("invalid-credential", "invalid_credential", call("PUT", base+"/listenbrainz", map[string]string{"token": "invalid"}), 400)
	recordError("invalid-input", "invalid_input", call("PUT", base+"/listenbrainz", map[string]string{"token": ""}), 400)
	member := app.createUser(t, "user")
	memberHeaders := idempotencyHeader(uuid.New())
	memberHeaders["X-Request-ID"] = sampleRequestID
	recordError("address-not-allowed", "address_not_allowed", app.request(t, "PUT", base+"/listenbrainz",
		map[string]string{"token": token, "base_url": server.URL + "/listenbrainz"}, &member, memberHeaders), 403)
	replayHeaders := idempotencyHeader(uuid.New())
	replayHeaders["X-Request-ID"] = sampleRequestID
	first := app.request(t, "DELETE", base+"/listenbrainz", nil, &user, replayHeaders)
	if first.Code != 200 {
		t.Fatalf("写入幂等收据失败：%d", first.Code)
	}
	recordError("idempotency-conflict", "idempotency_conflict", app.request(t, "PUT", base+"/listenbrainz",
		map[string]string{"token": token}, &user, replayHeaders), 409)
	rec.finish()
}
