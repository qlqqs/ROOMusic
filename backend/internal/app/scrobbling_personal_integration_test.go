package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/personal"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/scrobbling"
)

type scrobblingLoveCall struct {
	service, method, recording, artist, title string
	score                                     int
}

func TestPostgreSQLScrobblingFavoriteSources(t *testing.T) {
	requests := make(chan scrobblingLoveCall, 24)
	server := newScrobblingMock(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var call scrobblingLoveCall
			switch r.URL.Path {
			case "/listenbrainz/1/feedback/recording-feedback":
				var body struct {
					Recording string `json:"recording_mbid"`
					Score     *int   `json:"score"`
				}
				raw, err := io.ReadAll(r.Body)
				if err != nil || json.Unmarshal(raw, &body) != nil || body.Score == nil {
					http.Error(w, "invalid feedback", http.StatusBadRequest)
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(raw))
				call = scrobblingLoveCall{service: scrobbling.ListenBrainz, recording: body.Recording, score: *body.Score}
			case "/lastfm/2.0/":
				if err := r.ParseForm(); err != nil {
					http.Error(w, "invalid form", http.StatusBadRequest)
					return
				}
				method := r.PostForm.Get("method")
				if method == "track.love" || method == "track.unlove" {
					call = scrobblingLoveCall{service: scrobbling.LastFM, method: method, artist: r.PostForm.Get("artist"), title: r.PostForm.Get("track")}
				}
			}
			next.ServeHTTP(w, r)
			if call.service != "" {
				select {
				case requests <- call:
				case <-r.Context().Done():
				}
			}
		})
	})
	app := newConfiguredIntegrationTestApplication(t, nil, config.Server{UpstreamMockURL: server.URL})
	admin := setupSubsonicAdmin(t, app)
	setSubsonicEnabled(t, app, &admin, true)
	f := newPersonalFixtureForUser(t, app, admin, 4)
	mbids := make([]string, len(f.tracks))
	for i, track := range f.tracks {
		mbids[i] = addScrobblingRecording(t, f, i)
		mustExec(t, app, `UPDATE tracks SET artist='Fixture performing artist' WHERE id=$1`, track)
		refreshFixtureLayers(t, app, f.releases[i])
	}
	scrobblingDecode[scrobbling.KeyStatus](t, scrobblingSetKey(t, app, &admin, fixtureLastFMKey, fixtureLastFMSecret))
	callback := scrobblingCallback(t, scrobblingCall(t, app, &admin, "POST", scrobblingMemberPath+"/lastfm/authorize", nil)).Query()
	last := scrobblingCall(t, app, &admin, "POST", scrobblingMemberPath+"/lastfm/complete", map[string]string{"token": callback.Get("token"), "state": callback.Get("state")})
	requireScrobblingConnected(t, scrobblingDecode[scrobbling.Status](t, last)[scrobbling.LastFM], "mock-lastfm")
	connectScrobblingListenBrainz(t, f)

	want := func(i, score int) []scrobblingLoveCall {
		method := "track.love"
		if score == 0 {
			method = "track.unlove"
		}
		return []scrobblingLoveCall{
			{service: scrobbling.ListenBrainz, recording: mbids[i], score: score},
			{service: scrobbling.LastFM, method: method, artist: "Fixture performing artist", title: fmt.Sprintf("合成曲目 %d", i+1)},
		}
	}
	check := func(phase string, expected ...scrobblingLoveCall) {
		t.Helper()
		remaining := make(map[scrobblingLoveCall]bool, len(expected))
		for _, call := range expected {
			remaining[call] = true
		}
		deadline := time.NewTimer(25 * time.Second)
		defer deadline.Stop()
		for len(remaining) > 0 {
			select {
			case got := <-requests:
				if !remaining[got] {
					t.Fatalf("%s：收到额外的上游请求 %+v，尚待 %v", phase, got, remaining)
				}
				delete(remaining, got)
			case <-deadline.C:
				t.Fatalf("%s：未收到上游请求 %v", phase, remaining)
			}
		}
	}
	web := func(method string, i int) {
		t.Helper()
		personalOK(t, f.call(method, favoritesURL+"/tracks/"+f.tracks[i], nil), http.StatusOK)
	}
	web(http.MethodPut, 0)
	check("网页喜欢", want(0, 1)...)
	web(http.MethodDelete, 0)
	check("网页取消", want(0, 0)...)
	params := url.Values{"id": {f.tracks[1]}}
	requireSubsonicOK(t, subsonicPersonalRequest(app, subsonicAdmin, "POST", "star", params))
	check("Subsonic star", want(1, 1)...)
	requireSubsonicOK(t, subsonicPersonalRequest(app, subsonicAdmin, "POST", "unstar", params))
	check("Subsonic unstar", want(1, 0)...)

	batch := personal.NewService(app.database)
	for _, score := range []int{1, 0} {
		if err := batch.SetFavorites(t.Context(), admin.id, f.tracks[:2], nil, nil, score == 1); err != nil {
			t.Fatal(err)
		}
		check("批量切换", append(want(0, score), want(1, score)...)...)
	}

	web(http.MethodPut, 2)
	check("迁移前喜欢", want(2, 1)...)
	// 曲目整理迁移按同一事务内删除旧收藏、插入新收藏的形态验证。
	mustExec(t, app, `WITH moved AS (DELETE FROM favorite_tracks WHERE user_id=$1 AND track_id=$2 RETURNING user_id,created_at)
		INSERT INTO favorite_tracks(user_id,track_id,created_at) SELECT user_id,$3,created_at FROM moved`, admin.id, f.tracks[2], f.tracks[3])
	check("整理迁移", append(want(2, 0), want(3, 1)...)...)
	web(http.MethodDelete, 3)
	check("取消迁移后的喜欢", want(3, 0)...)
	waitScrobblingPersonal(t, func(ctx context.Context) bool {
		var done bool
		err := app.database.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT FROM scrobble_love_queue)
			AND NOT EXISTS (SELECT FROM scrobble_remote_loves)
			AND NOT EXISTS (SELECT FROM scrobble_accounts WHERE last_error IS NOT NULL)`).Scan(&done)
		if err != nil {
			t.Fatal(err)
		}
		return done
	}, "所有收藏变更完成")
}

func addScrobblingRecording(t *testing.T, f *personalFixture, index int) string {
	t.Helper()
	mbid := uuid.New()
	mustExec(t, f.app, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
		VALUES(gen_random_uuid(),'musicbrainz','track',$1,$2,'exact','high')`, f.tracks[index], mbid)
	return mbid
}

func connectScrobblingListenBrainz(t *testing.T, f *personalFixture) {
	t.Helper()
	response := scrobblingCall(t, f.app, &f.user, "PUT", scrobblingMemberPath+"/listenbrainz", map[string]string{"token": "fixture-listener"})
	requireScrobblingConnected(t, scrobblingDecode[scrobbling.Status](t, response)[scrobbling.ListenBrainz], "mock-listener")
}

func newScrobblingPlaylistFixture(t *testing.T, n int) (*personalFixture, *httptest.Server) {
	t.Helper()
	server := newScrobblingMock(t, nil)
	app := newConfiguredIntegrationTestApplication(t, nil, config.Server{UpstreamMockURL: server.URL})
	f := newPersonalFixtureForUser(t, app, app.createUser(t, "admin"), n)
	connectScrobblingListenBrainz(t, f)
	return f, server
}

func TestPostgreSQLScrobblingPlaylistLifecycle(t *testing.T) {
	f, server := newScrobblingPlaylistFixture(t, 3)
	a := addScrobblingRecording(t, f, 0)
	c := addScrobblingRecording(t, f, 2)
	playlist := f.create("Fixture original", []string{f.tracks[1], f.tracks[0]})
	base := playlistsURL + "/" + playlist.ID
	remote := waitScrobblingPlaylist(t, f, playlist.ID, playlist.Revision, 1)
	assertScrobblingRemotePlaylist(t, server, remote, "Fixture original", false, a)

	b := addScrobblingRecording(t, f, 1)
	if got := waitScrobblingPlaylist(t, f, playlist.ID, playlist.Revision, 0); got != remote {
		t.Fatalf("补齐后歌单 ID %s，期望 %s", got, remote)
	}
	assertScrobblingRemotePlaylist(t, server, remote, "Fixture original", false, b, a)

	const ext = "https://musicbrainz.org/doc/jspf#playlist"
	callScrobblingUpstream(t, server, "POST", "/listenbrainz/1/playlist/edit/"+remote,
		map[string]any{"playlist": map[string]any{"title": "Remote edit", "extension": map[string]any{ext: map[string]bool{"public": true}}}}, 200, nil)
	callScrobblingUpstream(t, server, "POST", "/listenbrainz/1/playlist/"+remote+"/item/add",
		map[string]any{"playlist": map[string]any{"track": []any{map[string]any{"identifier": []string{"https://musicbrainz.org/recording/" + c}}}}}, 200, nil)
	change := func(method, path string, body map[string]any) {
		t.Helper()
		body["expected_revision"] = playlist.Revision
		playlist = personalState(t, personalOK(t, f.call(method, base+path, body), 200))
		if got := waitScrobblingPlaylist(t, f, playlist.ID, playlist.Revision, 0); got != remote {
			t.Fatalf("更新后歌单 ID %s，期望 %s", got, remote)
		}
	}
	change("PATCH", "", map[string]any{"name": "Fixture renamed"})
	assertScrobblingRemotePlaylist(t, server, remote, "Fixture renamed", false, b, a)
	change("POST", "/items", map[string]any{"track_ids": f.tracks[2:]})
	assertScrobblingRemotePlaylist(t, server, remote, "Fixture renamed", false, b, a, c)
	items := f.items(playlist.ID)
	change("POST", "/items/"+items[2]["id"].(string)+"/move", map[string]any{"action": "first"})
	assertScrobblingRemotePlaylist(t, server, remote, "Fixture renamed", false, c, b, a)
	change("DELETE", "/items/"+items[1]["id"].(string), map[string]any{})
	assertScrobblingRemotePlaylist(t, server, remote, "Fixture renamed", false, c, b)
	for _, public := range []bool{true, false} {
		response := scrobblingCall(t, f.app, &f.user, "PUT", scrobblingMemberPath+"/listenbrainz/settings", map[string]bool{"playlists_public": public})
		if got := scrobblingDecode[scrobbling.Status](t, response)[scrobbling.ListenBrainz].PlaylistsPublic; got == nil || *got != public {
			t.Fatalf("公开设置响应 %+v，期望 %t", got, public)
		}
		if got := waitScrobblingPlaylist(t, f, playlist.ID, playlist.Revision, 0); got != remote {
			t.Fatalf("切换公开状态后歌单 ID %s，期望 %s", got, remote)
		}
		assertScrobblingRemotePlaylist(t, server, remote, "Fixture renamed", public, c, b)
	}

	callScrobblingUpstream(t, server, "POST", "/listenbrainz/1/playlist/"+remote+"/delete", nil, 200, nil)
	playlist = personalState(t, personalOK(t, f.call("PATCH", base, map[string]any{
		"expected_revision": playlist.Revision, "name": "Fixture recreated",
	}), 200))
	recreated := waitScrobblingPlaylist(t, f, playlist.ID, playlist.Revision, 0)
	if recreated == remote {
		t.Fatalf("远端删除后没有重建歌单 %s", remote)
	}
	assertScrobblingRemotePlaylist(t, server, recreated, "Fixture recreated", false, c, b)
	personalOK(t, f.call("DELETE", base, map[string]any{"expected_revision": playlist.Revision}), 200)
	waitScrobblingPlaylist(t, f, playlist.ID, 0, 0)
	callScrobblingUpstream(t, server, "GET", "/listenbrainz/1/playlist/"+recreated, nil, 404, nil)
}

func TestPostgreSQLScrobblingPlaylistReconnect(t *testing.T) {
	f, server := newScrobblingPlaylistFixture(t, 1)
	mbid := addScrobblingRecording(t, f, 0)
	playlist := f.create("Fixture connected", f.tracks)
	remote := waitScrobblingPlaylist(t, f, playlist.ID, playlist.Revision, 0)
	response := scrobblingCall(t, f.app, &f.user, "DELETE", scrobblingMemberPath+"/listenbrainz", nil)
	if status := scrobblingDecode[scrobbling.Status](t, response)[scrobbling.ListenBrainz]; status.State != "disconnected" {
		t.Fatalf("断开后状态 %+v", status)
	}
	playlist = personalState(t, personalOK(t, f.call("PATCH", playlistsURL+"/"+playlist.ID, map[string]any{
		"expected_revision": playlist.Revision, "name": "Fixture offline edit",
	}), 200))
	assertScrobblingRemotePlaylist(t, server, remote, "Fixture connected", false, mbid)

	connectScrobblingListenBrainz(t, f)
	if got := waitScrobblingPlaylist(t, f, playlist.ID, playlist.Revision, 0); got != remote {
		t.Fatalf("同账号重连使用歌单 %s，期望复用 %s", got, remote)
	}
	assertScrobblingRemotePlaylist(t, server, remote, "Fixture offline edit", false, mbid)
	var upstream []struct{ Path string }
	callScrobblingUpstream(t, server, "GET", "/_mock/requests?service=listenbrainz", nil, 200, &upstream)
	creates := 0
	for _, req := range upstream {
		if req.Path == "/listenbrainz/1/playlist/create" {
			creates++
		}
	}
	if creates != 1 {
		t.Fatalf("歌单创建请求 %d 次，期望一次", creates)
	}
}

func waitScrobblingPersonal(t *testing.T, ready func(context.Context) bool, description string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for !ready(ctx) {
		select {
		case <-ctx.Done():
			t.Fatalf("等待%s超时", description)
		case <-tick.C:
		}
	}
}

func waitScrobblingPlaylist(t *testing.T, f *personalFixture, id string, revision int64, missing int) string {
	t.Helper()
	var remote string
	waitScrobblingPersonal(t, func(ctx context.Context) bool {
		var rev int64
		var count int
		var pending bool
		err := f.app.database.QueryRowContext(ctx, `SELECT coalesce(r.remote_id::text,''),coalesce(r.synced_revision,0),coalesce(r.missing_count,0),
			EXISTS(SELECT FROM scrobble_playlist_queue q JOIN scrobble_accounts a ON a.id=q.account_id WHERE a.user_id=$1 AND q.playlist_id=$2)
			FROM (SELECT 1) seed LEFT JOIN scrobble_remote_playlists r ON r.user_id=$1 AND r.playlist_id=$2`, f.user.id, id).Scan(&remote, &rev, &count, &pending)
		if err != nil {
			t.Fatal(err)
		}
		return rev == revision && count == missing && pending == (missing > 0)
	}, fmt.Sprintf("歌单 %s 版本 %d 同步，缺失 %d 首", id, revision, missing))
	return remote
}

func callScrobblingUpstream(t *testing.T, server *httptest.Server, method, path string, body any, status int, out any) {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Token fixture-listener")
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != status {
		t.Fatalf("模拟上游 %s %s：HTTP %d，期望 %d", method, path, resp.StatusCode, status)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
}

func assertScrobblingRemotePlaylist(t *testing.T, server *httptest.Server, id, name string, public bool, mbids ...string) {
	t.Helper()
	const ext = "https://musicbrainz.org/doc/jspf#playlist"
	var out struct {
		Playlist struct {
			Title     string `json:"title"`
			Extension map[string]struct {
				Public *bool `json:"public"`
			} `json:"extension"`
			Tracks []struct {
				Identifier []string `json:"identifier"`
			} `json:"track"`
		} `json:"playlist"`
	}
	callScrobblingUpstream(t, server, "GET", "/listenbrainz/1/playlist/"+id, nil, 200, &out)
	got := out.Playlist
	if visibility := got.Extension[ext].Public; got.Title != name || visibility == nil || *visibility != public || len(got.Tracks) != len(mbids) {
		t.Fatalf("远端歌单 %+v，期望名称 %q、公开 %t、%d 首曲目", got, name, public, len(mbids))
	}
	for i, mbid := range mbids {
		if want := []string{"https://musicbrainz.org/recording/" + mbid}; !slices.Equal(got.Tracks[i].Identifier, want) {
			t.Fatalf("歌单第 %d 首 identifier %v，期望 %v", i+1, got.Tracks[i].Identifier, want)
		}
	}
}
