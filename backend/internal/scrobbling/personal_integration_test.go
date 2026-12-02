package scrobbling

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const (
	mockFeedbackPath = "/listenbrainz/1/feedback/recording-feedback"
	mockLookupPath   = "/listenbrainz/1/metadata/lookup/"
	fixtureMBID      = "10000000-0000-4000-8000-000000000001"
)

type wireFeedback struct {
	MBID  string `json:"recording_mbid,omitempty"`
	MSID  string `json:"recording_msid,omitempty"`
	Score *int   `json:"score"`
}

type personalRequest struct {
	path, method, artist, title string
	query                       url.Values
	body                        []byte
}

type personalSenderFixture struct {
	*senderFixture
	personal chan personalRequest
}

func newPersonalSenderFixture(t *testing.T) *personalSenderFixture {
	t.Helper()
	f := &personalSenderFixture{personal: make(chan personalRequest, 32)}
	f.senderFixture = newSenderFixtureWithUpstream(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			item := personalRequest{path: r.URL.Path}
			switch {
			case item.path == "/lastfm/2.0/":
				item.method = r.PostForm.Get("method")
				if item.method == "track.love" || item.method == "track.unlove" {
					item.artist, item.title = r.PostForm.Get("artist"), r.PostForm.Get("track")
					f.personal <- item
				}
			case item.path == mockLookupPath:
				item.query = r.URL.Query()
				f.personal <- item
			case item.path == mockFeedbackPath || strings.HasSuffix(item.path, "/item/add"):
				var err error
				item.body, err = io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					http.Error(w, "read request", http.StatusBadRequest)
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(item.body))
				f.personal <- item
			}
			next.ServeHTTP(w, r)
		})
	})
	return f
}

func (f *personalSenderFixture) take(t *testing.T, path string) personalRequest {
	t.Helper()
	select {
	case req := <-f.personal:
		if req.path != path {
			t.Fatalf("上游请求 %s，期望 %s", req.path, path)
		}
		return req
	default:
		t.Fatalf("没有发出上游请求 %s", path)
		return personalRequest{}
	}
}

func (f *personalSenderFixture) noPersonalRequests(t *testing.T) {
	t.Helper()
	select {
	case req := <-f.personal:
		t.Fatalf("额外的个人同步请求 %s %s", req.path, req.method)
	default:
	}
}

func (f *personalSenderFixture) assertFeedback(t *testing.T, mbid, msid string, score int) {
	t.Helper()
	var got wireFeedback
	if err := json.Unmarshal(f.take(t, mockFeedbackPath).body, &got); err != nil {
		t.Fatal(err)
	}
	if got.MBID != mbid || got.MSID != msid || got.Score == nil || *got.Score != score {
		t.Fatalf("红心请求 %+v，期望记录 MBID %q、MSID %q、分数 %d", got, mbid, msid, score)
	}
}

func (f *personalSenderFixture) assertLookup(t *testing.T, artist, title string) {
	t.Helper()
	got := f.take(t, mockLookupPath).query
	want := url.Values{"artist_name": {artist}, "recording_name": {title}, "release_name": {"Source album"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("名称查找参数 %v，期望 %v", got, want)
	}
}

func (f *senderFixture) favorite(t *testing.T, id string, want bool) {
	t.Helper()
	if want {
		f.exec(t, `INSERT INTO favorite_tracks(user_id,track_id) VALUES($1,$2)`, f.user, id)
	} else {
		f.exec(t, `DELETE FROM favorite_tracks WHERE user_id=$1 AND track_id=$2`, f.user, id)
	}
}

func (f *senderFixture) linkRecording(t *testing.T, track, mbid string) {
	t.Helper()
	f.exec(t, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
		VALUES(gen_random_uuid(),'musicbrainz','track',$1,$2,'exact','high')`, track, mbid)
}

func (f *senderFixture) seedArtistTrack(t *testing.T, title, artist string) string {
	t.Helper()
	id := uuid.New()
	f.seedTrack(t, id, title)
	f.exec(t, `UPDATE tracks SET artist=$2 WHERE id=$1`, id, artist)
	var release string
	if err := f.db.QueryRowContext(t.Context(), `SELECT m.release_id FROM media m JOIN tracks t ON t.medium_id=m.id WHERE t.id=$1`, id).Scan(&release); err != nil {
		t.Fatal(err)
	}
	testsupport.RefreshFieldLayers(t, f.db, release)
	return id
}

func mockScrobblingCall(t *testing.T, f *senderFixture, method, path, token, body string, status int) []byte {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Token "+token)
	}
	if path == "/lastfm/2.0/" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	w := httptest.NewRecorder()
	f.mock.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("模拟上游 %s %s：HTTP %d，期望 %d：%s", method, path, w.Code, status, w.Body)
	}
	return w.Body.Bytes()
}

func mockListenPage(t *testing.T, f *senderFixture, user, token string) []struct {
	At   int64  `json:"listened_at"`
	MSID string `json:"recording_msid"`
} {
	t.Helper()
	var out struct {
		Payload struct {
			Listens []struct {
				At   int64  `json:"listened_at"`
				MSID string `json:"recording_msid"`
			} `json:"listens"`
		} `json:"payload"`
	}
	body := mockScrobblingCall(t, f, "GET", "/listenbrainz/1/user/"+user+"/listens", token, "", 200)
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out.Payload.Listens
}

func TestPostgreSQLScrobblingFavoriteRecordingResolution(t *testing.T) {
	f := newPersonalSenderFixture(t)
	const artist, title = "纸屿", "潮汐信箱"
	const lookupMBID = "40000000-0000-4000-8000-000000000001"
	local := f.seedArtistTrack(t, title, artist)
	lookup := f.seedArtistTrack(t, title, artist)
	localMBID := uuid.New()
	f.linkRecording(t, local, localMBID)
	f.connect(t, ListenBrainz)
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	f.seedPlays(t, local, start, 1)
	f.seedPlays(t, lookup, start.Add(time.Second), 1)
	f.batch(t, true)
	assertBrainzTimes(t, f.request(t).body, "import", start, start.Add(time.Second))
	// 提前到期的只有异步回查；两首曲目的 msid 都由实际发送后回填。
	f.exec(t, `UPDATE scrobble_msid_queue SET next_attempt_at=now()`)
	f.batch(t, true)
	var cached int
	if err := f.db.QueryRowContext(t.Context(), `SELECT count(*) FROM listenbrainz_msids WHERE track_id IN ($1,$2)`, local, lookup).Scan(&cached); err != nil || cached != 2 {
		t.Fatalf("用于验证优先级的 msid 有 %d 条，期望 2 条，查询错误 %v", cached, err)
	}
	f.favorite(t, local, true)
	f.batch(t, true)
	f.assertFeedback(t, localMBID, "", 1)
	f.favorite(t, lookup, true)
	f.batch(t, true)
	f.assertLookup(t, artist, title)
	f.assertFeedback(t, lookupMBID, "", 1)
	f.batch(t, false)
	f.noPersonalRequests(t)
}

func TestPostgreSQLScrobblingFavoriteDeferredRecording(t *testing.T) {
	for _, resolveBy := range []string{"listen", "local_link"} {
		t.Run(resolveBy, func(t *testing.T) {
			f := newPersonalSenderFixture(t)
			const title = "Fixture unmapped song"
			id := uuid.New()
			f.seedTrack(t, id, title)
			f.connect(t, ListenBrainz)
			f.favorite(t, id, true)
			f.batch(t, true)
			f.assertLookup(t, "Track artist", title)
			if s := f.status(t, ListenBrainz); s.PendingLoves != 1 || s.LastError == nil || *s.LastError != "recording_unmapped" {
				t.Fatalf("缺少录音编号时的状态 %+v", s)
			}
			f.batch(t, false)
			f.noPersonalRequests(t)
			if resolveBy == "local_link" {
				mbid := uuid.New()
				f.linkRecording(t, id, mbid)
				f.batch(t, true)
				f.assertFeedback(t, mbid, "", 1)
			} else {
				start := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
				f.seedPlays(t, id, start, 1)
				f.batch(t, true)
				assertBrainzTimes(t, f.request(t).body, "single", start)
				page := mockListenPage(t, f.senderFixture, "mock-listener", "synthetic-listener")
				if len(page) != 1 || !uuid.Valid(page[0].MSID) || page[0].At != start.Unix() {
					t.Fatalf("模拟听歌记录没有返回对应的 msid：%+v", page)
				}
				f.exec(t, `UPDATE scrobble_msid_queue SET next_attempt_at=now()`)
				f.batch(t, true)
				f.batch(t, true)
				f.assertLookup(t, "Track artist", title)
				f.assertFeedback(t, "", page[0].MSID, 1)
			}
			if s := f.status(t, ListenBrainz); s.PendingLoves != 0 || s.LastError != nil {
				t.Fatalf("补齐录音编号后的状态 %+v", s)
			}
			f.batch(t, false)
			f.noPersonalRequests(t)
		})
	}
}

func assertBrainzTimes(t *testing.T, got submission, kind string, times ...time.Time) {
	t.Helper()
	if got.Type != kind || len(got.Payload) != len(times) {
		t.Fatalf("ListenBrainz 提交 %s/%d，期望 %s/%d", got.Type, len(got.Payload), kind, len(times))
	}
	for i, raw := range got.Payload {
		var item listen
		if err := json.Unmarshal(raw, &item); err != nil {
			t.Fatal(err)
		}
		if item.At == nil || *item.At != times[i].Unix() {
			t.Fatalf("ListenBrainz 第 %d 条记录 %s，期望时间戳 %d", i+1, raw, times[i].Unix())
		}
	}
}

func TestPostgreSQLScrobblingHistoryAndLoveReconnect(t *testing.T) {
	for _, service := range []string{ListenBrainz, LastFM} {
		t.Run(service, func(t *testing.T) {
			f := newPersonalSenderFixture(t)
			const oldTitle, newTitle = "Fixture other love", "Fixture offline love"
			oldLove, newLove := uuid.New(), uuid.New()
			f.seedTrack(t, oldLove, oldTitle)
			f.seedTrack(t, newLove, newTitle)
			oldMBID, newMBID := uuid.New(), uuid.New()
			f.linkRecording(t, oldLove, oldMBID)
			f.linkRecording(t, newLove, newMBID)
			recent := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
			old := recent.Add(-15 * 24 * time.Hour)
			f.seedPlays(t, f.track, old, 1)
			f.seedPlays(t, f.track, recent, 1)
			f.favorite(t, f.track, true)
			f.favorite(t, oldLove, true)
			seedRemoteLove(t, f.senderFixture, service)

			f.connect(t, service)
			assertLoveAlignment(t, f, service, 1, map[string]string{fixtureMBID: "Display track", oldMBID: oldTitle})
			assertHistoricalSubmission(t, f.senderFixture, service, old, recent)
			// 这里关注历史是否重发，异步回查的排期由录音识别用例覆盖。
			f.exec(t, `UPDATE scrobble_msid_queue SET next_attempt_at=now()+interval '1 day'`)
			f.batch(t, false)

			f.change(t, Change{Action: "disconnect." + service})
			f.favorite(t, oldLove, false)
			f.favorite(t, newLove, true)
			f.batch(t, false)
			f.noRequests(t)
			f.noPersonalRequests(t)
			if service == ListenBrainz {
				assertRemoteListens(t, f.senderFixture, "mock-listener", "synthetic-listener", recent, old)
			}

			f.connect(t, service)
			for range 3 {
				f.batch(t, true)
			}
			assertReconnectedLoveChanges(t, f, service, oldMBID, oldTitle, newMBID, newTitle)
			f.batch(t, false)
			f.noRequests(t)
			f.noPersonalRequests(t)

			remote := "mock-alternate"
			if service == ListenBrainz {
				f.change(t, Change{Action: "connect", Token: "synthetic-alternate"})
			} else {
				remote = "mock-lastfm-alternate"
				f.connectLastFM(t, "synthetic-alternate")
			}
			if s := f.status(t, service); s.RemoteUsername == nil || *s.RemoteUsername != remote {
				t.Fatalf("切换远端账号后的状态 %+v，期望 %s", s, remote)
			}
			assertLoveAlignment(t, f, service, 1, map[string]string{fixtureMBID: "Display track", newMBID: newTitle})
			assertHistoricalSubmission(t, f.senderFixture, service, old, recent)
			f.noRequests(t)
			f.noPersonalRequests(t)
			if service == ListenBrainz {
				assertRemoteListens(t, f.senderFixture, remote, "synthetic-alternate", recent, old)
			}
		})
	}
}

func seedRemoteLove(t *testing.T, f *senderFixture, service string) {
	t.Helper()
	if service == ListenBrainz {
		const unrelated = "40000000-0000-4000-8000-000000000099"
		mockScrobblingCall(t, f, "POST", mockFeedbackPath, "synthetic-listener", `{"recording_mbid":"`+unrelated+`","score":1}`, 200)
		return
	}
	values := url.Values{"method": {"track.love"}, "artist": {"Outside artist"}, "track": {"Outside love"}, "sk": {"mock-session-key"}, "api_sig": {"fixture"}}
	mockScrobblingCall(t, f, "POST", "/lastfm/2.0/", "", values.Encode(), 200)
}

func assertLoveAlignment(t *testing.T, f *personalSenderFixture, service string, score int, expected map[string]string) {
	t.Helper()
	remaining := make(map[string]int, len(expected))
	for mbid, name := range expected {
		key := mbid
		if service == LastFM {
			key = name
		}
		remaining[key] = score
	}
	for range expected {
		f.batch(t, true)
		assertOneLoveChange(t, f, service, remaining)
	}
	f.noPersonalRequests(t)
}

func assertReconnectedLoveChanges(t *testing.T, f *personalSenderFixture, service, oldMBID, oldTitle, newMBID, newTitle string) {
	t.Helper()
	remaining := map[string]int{oldMBID: 0, newMBID: 1}
	if service == LastFM {
		remaining = map[string]int{oldTitle: 0, newTitle: 1}
	}
	for range 2 {
		assertOneLoveChange(t, f, service, remaining)
	}
	// 同账号重连只处理离线改动，远端自己设的红心没有收到变更请求。
	f.noPersonalRequests(t)
}

func assertOneLoveChange(t *testing.T, f *personalSenderFixture, service string, remaining map[string]int) {
	t.Helper()
	var key string
	var score int
	if service == ListenBrainz {
		var body wireFeedback
		if err := json.Unmarshal(f.take(t, mockFeedbackPath).body, &body); err != nil || body.Score == nil || body.MSID != "" {
			t.Fatalf("ListenBrainz 红心请求 %+v：%v", body, err)
		}
		key, score = body.MBID, *body.Score
	} else {
		req := f.take(t, "/lastfm/2.0/")
		if req.artist != "Track artist" || req.method != "track.love" && req.method != "track.unlove" {
			t.Fatalf("Last.fm 红心请求 %+v", req)
		}
		key = req.title
		if req.method == "track.love" {
			score = 1
		}
	}
	if want, ok := remaining[key]; !ok || score != want {
		t.Fatalf("%s 红心变更 %q=%d，尚待 %v", service, key, score, remaining)
	}
	delete(remaining, key)
}

func assertHistoricalSubmission(t *testing.T, f *senderFixture, service string, old, recent time.Time) {
	t.Helper()
	f.batch(t, true)
	req := f.request(t)
	if service == ListenBrainz {
		assertBrainzTimes(t, req.body, "import", old, recent)
	} else {
		assertLastFMForm(t, req.form, recent, 1)
	}
	if s := f.status(t, service); s.PendingHistory != 0 || s.Pending != 0 || s.PendingLoves != 0 {
		t.Fatalf("补发完成后的状态 %+v", s)
	}
}

func assertRemoteListens(t *testing.T, f *senderFixture, user, token string, times ...time.Time) {
	t.Helper()
	page := mockListenPage(t, f, user, token)
	var got, want []int64
	for _, item := range page {
		got = append(got, item.At)
	}
	for _, stamp := range times {
		want = append(want, stamp.Unix())
	}
	if !slices.Equal(got, want) {
		t.Fatalf("远端账号 %s 的听歌记录 %v，期望 %v", user, got, want)
	}
}

func TestPostgreSQLScrobblingPlaylistAppendBatches(t *testing.T) {
	f := newPersonalSenderFixture(t)
	f.connect(t, ListenBrainz)
	id := uuid.New()
	f.exec(t, `INSERT INTO personal_playlists(id,user_id,name) VALUES($1,$2,'Fixture large playlist')`, id, f.user)
	f.batch(t, true)
	var remote, release string
	if err := f.db.QueryRowContext(t.Context(), `SELECT remote_id FROM scrobble_remote_playlists WHERE playlist_id=$1`, id).Scan(&remote); err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRowContext(t.Context(), `SELECT m.release_id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=$1`, f.track).Scan(&release); err != nil {
		t.Fatal(err)
	}
	const count = 101
	tracks, mbids := make([]string, count), make([]string, count)
	for i := range tracks {
		tracks[i], mbids[i] = uuid.New(), uuid.New()
	}
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at,duration_seconds)
		SELECT x.id,t.medium_id,x.n+10,'Fixture playlist track '||x.n,t.artist,t.source_root_id,'large-'||x.n||'.flac',now(),123
		FROM tracks t CROSS JOIN unnest($2::uuid[]) WITH ORDINALITY AS x(id,n) WHERE t.id=$1`, f.track, tracks)
	f.exec(t, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
		SELECT gen_random_uuid(),'musicbrainz','track',track,mbid,'exact','high' FROM unnest($1::uuid[],$2::text[]) AS x(track,mbid)`, tracks, mbids)
	testsupport.RefreshFieldLayers(t, f.db, release)
	f.exec(t, `INSERT INTO personal_playlist_items(id,user_id,playlist_id,track_id,order_key)
		SELECT gen_random_uuid(),$1,$2,x.id,x.n FROM unnest($3::uuid[]) WITH ORDINALITY AS x(id,n)`, f.user, id, tracks)
	f.exec(t, `UPDATE personal_playlists SET revision=revision+1,track_count=$2 WHERE id=$1`, id, count)

	path := "/listenbrainz/1/playlist/" + remote
	// 解析第一页后，下一批会完成解析并追加前 100 首。
	f.batch(t, true)
	f.batch(t, true)
	assertPlaylistRecordingOrder(t, f.take(t, path+"/item/add").body, mbids[:100])
	assertPlaylistRecordingOrder(t, mockScrobblingCall(t, f.senderFixture, "GET", path, "synthetic-listener", "", 200), mbids[:100])

	f.scenario(t, ListenBrainz, `{"scenario":"unavailable","retry_after":1}`)
	f.batch(t, true)
	if s := f.status(t, ListenBrainz); s.PendingPlaylists != 1 || s.LastError == nil || *s.LastError != "upstream_unavailable" {
		t.Fatalf("后续批次暂时失败后状态 %+v", s)
	}
	f.noPersonalRequests(t)
	f.scenario(t, ListenBrainz, `{"scenario":"ok"}`)
	var due time.Time
	if err := f.db.QueryRowContext(t.Context(), `SELECT next_attempt_at FROM scrobble_playlist_queue WHERE playlist_id=$1`, id).Scan(&due); err != nil {
		t.Fatal(err)
	}
	waitScrobbleRetry(t, due)
	f.batch(t, true)
	assertPlaylistRecordingOrder(t, f.take(t, path+"/item/add").body, mbids[100:])
	f.batch(t, false)
	f.noPersonalRequests(t)
	assertPlaylistRecordingOrder(t, mockScrobblingCall(t, f.senderFixture, "GET", path, "synthetic-listener", "", 200), mbids)
}

func assertPlaylistRecordingOrder(t *testing.T, body []byte, mbids []string) {
	t.Helper()
	var doc struct {
		Playlist struct {
			Tracks []struct {
				Identifier []string `json:"identifier"`
			} `json:"track"`
		} `json:"playlist"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	if got := len(doc.Playlist.Tracks); got != len(mbids) {
		t.Fatalf("歌单曲目数 %d，期望 %d", got, len(mbids))
	}
	for pos, mbid := range mbids {
		if got, want := doc.Playlist.Tracks[pos].Identifier, []string{"https://musicbrainz.org/recording/" + mbid}; !slices.Equal(got, want) {
			t.Fatalf("歌单第 %d 首曲目标识 %v，期望 %v", pos+1, got, want)
		}
	}
}

func TestPostgreSQLScrobblingPersonalRetry(t *testing.T) {
	var status, requests atomic.Int32
	status.Store(http.StatusTooManyRequests)
	f := newSenderFixtureWithUpstream(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != mockFeedbackPath {
				next.ServeHTTP(w, r)
				return
			}
			requests.Add(1)
			code := int(status.Load())
			if code == http.StatusOK {
				next.ServeHTTP(w, r)
				return
			}
			if code == http.StatusTooManyRequests {
				w.Header().Set("X-RateLimit-Reset-In", "3")
				w.Header().Set("Retry-After", "90")
			}
			w.WriteHeader(code)
		})
	})
	f.connect(t, ListenBrainz)
	f.favorite(t, f.track, true)
	checkBackoff := func(attempts int, delay time.Duration, after time.Time) time.Time {
		t.Helper()
		var got int
		var due time.Time
		if err := f.db.QueryRowContext(t.Context(), `SELECT attempts,next_attempt_at FROM scrobble_love_queue`).Scan(&got, &due); err != nil {
			t.Fatal(err)
		}
		if got != attempts || due.Before(after.Add(delay)) || due.After(time.Now().Add(delay)) {
			t.Fatalf("红心排程 attempts=%d、next_attempt_at=%s，期望 %d 次后退避 %s", got, due, attempts, delay)
		}
		if s := f.status(t, ListenBrainz); s.State != "active" || s.PendingLoves != 1 || s.LastError == nil || *s.LastError != "upstream_unavailable" {
			t.Fatalf("暂时失败后状态 %+v", s)
		}
		f.batch(t, false)
		if n := requests.Load(); n != int32(attempts) {
			t.Fatalf("退避期间收到 %d 次请求，期望 %d 次", n, attempts)
		}
		return due
	}
	before := time.Now()
	f.batch(t, true)
	due := checkBackoff(1, 3*time.Second, before)
	var accountDue time.Time
	if err := f.db.QueryRowContext(t.Context(), `SELECT next_attempt_at FROM scrobble_accounts`).Scan(&accountDue); err != nil || accountDue.Before(before.Add(3*time.Second)) || accountDue.After(due) {
		t.Fatalf("429 的连接冷却时间 %s，队列到期 %s，查询错误 %v", accountDue, due, err)
	}
	status.Store(http.StatusServiceUnavailable)
	// 429 按真实时间等待，分钟级 503 退避只推进待发时间，保留累计尝试次数。
	waitScrobbleRetry(t, due)
	before = time.Now()
	f.batch(t, true)
	checkBackoff(2, 60*time.Second, before)
	f.exec(t, `UPDATE scrobble_love_queue SET next_attempt_at=now()`)
	before = time.Now()
	f.batch(t, true)
	checkBackoff(3, 120*time.Second, before)

	f.exec(t, `UPDATE scrobble_love_queue SET next_attempt_at=now()`)
	status.Store(http.StatusUnauthorized)
	f.batch(t, true)
	if s := f.status(t, ListenBrainz); s.State != "reauth_required" || s.PendingLoves != 1 || s.LastError == nil || *s.LastError != "invalid_credential" {
		t.Fatalf("401 后应暂停并保留红心，实际状态 %+v", s)
	}
	f.batch(t, false)
	if n := requests.Load(); n != 4 {
		t.Fatalf("暂停时红心累计请求 %d 次，期望 4 次", n)
	}
	status.Store(http.StatusOK)
	f.connect(t, ListenBrainz)
	f.batch(t, true)
	if s := f.status(t, ListenBrainz); s.State != "active" || s.PendingLoves != 0 || s.LastError != nil || requests.Load() != 5 {
		t.Fatalf("重连恢复后状态 %+v，累计请求 %d 次", s, requests.Load())
	}
	f.batch(t, false)
}

func waitScrobbleRetry(t *testing.T, due time.Time) {
	t.Helper()
	if remaining := time.Until(due); remaining > 5*time.Second {
		t.Fatalf("该情景应在几秒内重试，排程还有 %s", remaining)
	}
	wait := time.NewTimer(time.Until(due) + 25*time.Millisecond)
	defer wait.Stop()
	select {
	case <-wait.C:
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
}

func TestPostgreSQLScrobblingRealtimeBeforeHistory(t *testing.T) {
	const submit = "/listenbrainz/1/submit-listens"
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var first atomic.Bool
	f := newSenderFixtureWithUpstream(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == submit && first.CompareAndSwap(false, true) {
				close(entered)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	})
	t.Cleanup(unblock)
	start := time.Now().UTC().Truncate(time.Second).Add(-30 * 24 * time.Hour)
	f.seedPlays(t, f.track, start, 1001)
	f.connect(t, ListenBrainz)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	defer unblock()
	type result struct {
		more bool
		err  error
	}
	finished := make(chan result, 1)
	go func() {
		more, err := f.sendBatch(ctx)
		finished <- result{more, err}
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatalf("历史首批没有到达上游：%v", ctx.Err())
	}
	realtime := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	if _, err := f.db.ExecContext(ctx, `INSERT INTO play_history(user_id,track_id,idempotency_key,played_seconds,played_at,started_at)
		VALUES($1,$2,gen_random_uuid(),60,now(),$3)`, f.user, f.track, realtime); err != nil {
		t.Fatalf("补发请求尚未返回时写入实时播放：%v", err)
	}
	unblock()
	select {
	case got := <-finished:
		if got.err != nil || !got.more {
			t.Fatalf("历史首批结果 %+v", got)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	times := make([]time.Time, 1000)
	for i := range times {
		times[i] = start.Add(time.Duration(i) * time.Second)
	}
	assertBrainzTimes(t, f.request(t).body, "import", times...)
	if s := f.status(t, ListenBrainz); s.PendingHistory != 1 || s.Pending != 1 {
		t.Fatalf("首批后应各留一条历史和实时播放，实际状态 %+v", s)
	}
	f.batch(t, true)
	assertBrainzTimes(t, f.request(t).body, "single", realtime)
	if s := f.status(t, ListenBrainz); s.PendingHistory != 1 || s.Pending != 0 {
		t.Fatalf("实时播放发出后应仍有一条历史，实际状态 %+v", s)
	}
	f.exec(t, `UPDATE scrobble_msid_queue SET next_attempt_at=now()+interval '1 day'`)
	f.batch(t, true)
	assertBrainzTimes(t, f.request(t).body, "import", start.Add(1000*time.Second))
}
