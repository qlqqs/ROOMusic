package app

import (
	"encoding/json"
	"encoding/xml"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
	"github.com/qlqq/roomusic/backend/internal/recommend"
	"github.com/qlqq/roomusic/backend/internal/steward/token"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

const dailyURL = "/api/v1/me/daily-mix"
const recommendationSettingsURL = "/api/v1/admin/recommendations/settings"

type recommendationTestClock struct{ scheduledScanTestClock }

func (c *recommendationTestClock) NewTimer(d time.Duration) recommend.Timer {
	timer := &scheduledScanTestTimer{ticks: make(chan time.Time, 1), delay: d}
	c.timers <- timer
	return timer
}

func recommendationLibrary(t *testing.T, app *integrationTestApplication) {
	t.Helper()
	root := createPlaybackLibrary(t, app)
	// 全部身份可重现，使按账号、日期及曲目标识抽样的真实响应可直接重录。
	const series = " FROM generate_series(1,66) n"
	mustExec(t, app, `INSERT INTO release_groups(id) SELECT md5('g'||n)::uuid`+series)
	mustExec(t, app, `INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind)
 SELECT md5('r'||n)::uuid,md5('g'||n)::uuid,'发行 '||n,'艺人 '||n,$1,'album-'||n,'anchor-'||n,'ordinary_directory'`+series, root.rootID)
	mustExec(t, app, `INSERT INTO media(id,release_id,position) SELECT md5('m'||n)::uuid,md5('r'||n)::uuid,1`+series)
	mustExec(t, app, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at,duration_seconds,
 source_kind,codec,content_fingerprint,source_size,source_modified_at)
 SELECT md5('t'||n)::uuid,md5('m'||n)::uuid,1,'曲目 '||n,'艺人 '||n,$1,'album-'||n||'/song.flac',now(),CASE WHEN n%2=0 THEN 120 END,
 'flac_vorbis_comment','flac','snapshot-'||n,4096,now()`+series, root.rootID)
	mustExec(t, app, `INSERT INTO release_artworks(release_id,content_hash,mime_type,width,height,storage_key,source_type)
 SELECT id,repeat('c',64),'image/webp',320,240,'curation-cover.webp','embedded' FROM releases`)
	testsupport.RefreshFieldLayers(t, app.database)
	var v sonic.Embedding
	v[0] = 1
	vector, err := sonic.EncodeEmbedding(v)
	if err != nil {
		t.Fatal(err)
	}
	var tags sonic.Tags
	tags[2] = 1
	tagBytes, err := sonic.EncodeTags(tags)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, app, `INSERT INTO track_embeddings(track_id,model,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,status,embedding,tags_version,tags)
 SELECT id,$1,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,'done',$2,$3,$4 FROM tracks`, sonic.Model, vector, sonic.TagsVersion, tagBytes)
}

func readDailyResponse(t *testing.T, r *httptest.ResponseRecorder) *recommend.Mix {
	t.Helper()
	var out struct {
		Daily *recommend.Mix `json:"daily_mix"`
	}
	if r.Code != 200 {
		t.Fatalf("推荐响应 %d %s", r.Code, r.Body)
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Daily
}

func checkMixAndPlaylist(t *testing.T, f *personalFixture, m *recommend.Mix, wantGeneration int) []string {
	t.Helper()
	if m == nil || m.Generation != wantGeneration || len(m.Preview) != 10 {
		t.Fatalf("预览或代数不符：%+v", m)
	}
	var raw []byte
	var synced bool
	err := f.app.database.QueryRow(`SELECT array_to_json(m.track_ids),m.generation=$3 AND p.revision=$3 AND p.track_count=cardinality(m.track_ids)
 AND m.track_ids=ARRAY(SELECT track_id FROM personal_playlist_items WHERE playlist_id=p.id ORDER BY order_key)
 AND m.fresh_track_ids=$4::text[]::uuid[] FROM daily_mixes m JOIN personal_playlists p ON p.id=$1 AND p.user_id=m.user_id
 WHERE m.user_id=$2 AND m.mix_date=$5::date`, m.PlaylistID, f.user.id, wantGeneration, m.FreshTrackIDs, m.Date).Scan(&raw, &synced)
	if err != nil || !synced {
		t.Fatalf("每日行与歌单不同步：%v %v", synced, err)
	}
	var ids []string
	if err = json.Unmarshal(raw, &ids); err != nil {
		t.Fatal(err)
	}
	if len(ids) != m.TrackCount {
		t.Fatal("总数不符")
	}
	for i, p := range m.Preview {
		if p.TrackID != ids[i] {
			t.Fatalf("预览第 %d 首与播放顺序不同", i+1)
		}
	}
	return ids
}

func TestPostgreSQLDailyMixAPISamples(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	clock := &recommendationTestClock{scheduledScanTestClock{now: time.Date(2026, 3, 8, 4, 55, 0, 0, time.UTC), timers: make(chan *scheduledScanTestTimer, 8)}}
	app := newConfiguredIntegrationTestApplication(t, slog.New(slog.NewTextHandler(io.Discard, nil)), config.Server{Backup: config.Backup{Location: loc}}, withSampleSimilarity, WithRecommendationClock(clock))
	admin := setupSubsonicAdmin(t, app)
	setSubsonicEnabled(t, app, &admin, true)
	const username = "daily-listener"
	hash, err := identity.HashPassword(subsonicPassword)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, app, `INSERT INTO users(id,username,password_hash,role) VALUES('a1750000-0000-4000-8000-000000000001',$1,$2,'user')`, username, hash)
	user := loginPasswordUser(t, app, username, subsonicPassword, "user")
	f := &personalFixture{t: t, app: app, user: user}
	recommendationLibrary(t, app)
	clock.waitTimer(t)
	samples := newAPISampleRecorder(t, app)
	samples.scope = "recommendations"
	samples.forbid(admin.token)
	samples.forbid(user.token)
	record := func(name, method, path string, body any, u *integrationTestUser, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := app.request(t, method, path, body, u, map[string]string{"X-Request-ID": sampleRequestID})
		samples.record("recommendations/"+name, r, status)
		return r
	}
	set := func(enabled bool) map[string]bool { return map[string]bool{"daily_mix_enabled": enabled} }
	record("settings-disabled", "GET", recommendationSettingsURL, nil, &admin, 200)
	record("settings-forbidden", "PUT", recommendationSettingsURL, set(true), &user, 403)
	record("unauthorized", "GET", dailyURL, nil, nil, 401)
	if readDailyResponse(t, record("daily-mix-null", "GET", dailyURL, nil, &user, 200)) != nil {
		t.Fatal("默认关闭时返回了推荐")
	}
	record("refresh-disabled", "POST", dailyURL+"/refresh", nil, &user, 409)
	// 专辑收藏使管理员活跃，成员留作首次读取按需生成的对照。
	mustExec(t, app, `INSERT INTO favorite_albums(user_id,group_id) SELECT $1,id FROM release_groups LIMIT 1`, admin.id)
	record("settings-enabled", "PUT", recommendationSettingsURL, set(true), &admin, 200)
	timer := clock.waitTimer(t)
	if timer.delay != 5*time.Minute || countRows(t, app, "SELECT count(*) FROM daily_mixes WHERE user_id=$1", admin.id) != 1 || countRows(t, app, "SELECT count(*) FROM daily_mixes WHERE user_id=$1", user.id) != 0 {
		t.Fatal("开启后活跃成员与按需生成的边界错误")
	}
	mix := readDailyResponse(t, record("daily-mix", "GET", dailyURL, nil, &user, 200))
	ids := checkMixAndPlaylist(t, f, mix, 1)
	if mix.Date != "2026-03-07" || len(ids) != 50 || len(mix.FreshTrackIDs) <= 10 {
		t.Fatalf("本地日期或新歌数量有误：%+v", mix)
	}
	covered, unknown := false, false
	for _, p := range mix.Preview {
		covered = covered || p.Release.Artwork != nil
		unknown = unknown || p.DurationSeconds == nil
	}
	if !covered || !unknown || !slices.ContainsFunc(mix.FreshTrackIDs, func(id string) bool { return !slices.Contains(ids[:10], id) }) {
		t.Fatal("预览缺少封面、未知时长或预览外的新歌")
	}
	second := readDailyResponse(t, record("daily-mix-refresh", "POST", dailyURL+"/refresh", nil, &user, 200))
	next := checkMixAndPlaylist(t, f, second, 2)
	if len(next) != 16 || second.PlaylistID != mix.PlaylistID || f.state(mix.PlaylistID).Revision != 2 || slices.ContainsFunc(next, func(id string) bool { return slices.Contains(ids, id) }) {
		t.Fatal("同日换批内容或版本不符")
	}
	generated := record("settings-generated", "GET", recommendationSettingsURL, nil, &admin, 200)
	var settings recommend.Settings
	if err := json.Unmarshal(generated.Body.Bytes(), &settings); err != nil || settings != (recommend.Settings{Enabled: true, Available: true, GeneratedToday: 2, Timezone: loc.String()}) {
		t.Fatalf("生成设置：%+v %v", settings, err)
	}
	ordinary := f.create("普通歌单", []string{})
	record("system-playlists", "GET", playlistsURL, nil, &user, 200)
	record("system-detail-zh", "GET", playlistsURL+"/"+mix.PlaylistID, nil, &user, 200)
	english := app.request(t, "GET", playlistsURL+"/"+mix.PlaylistID, nil, &user, map[string]string{"X-ROOMusic-Locale": "en"})
	if state := personalState(t, english); state.Name != "Daily Mix" {
		t.Fatal(state)
	}
	samples.record("recommendations/system-detail-en", english, 200)
	fail := f.call("PATCH", playlistsURL+"/"+mix.PlaylistID, map[string]any{"name": "改名", "expected_revision": 2})
	requireAPIError(t, fail, 409, "playlist_read_only")
	samples.record("recommendations/playlist-read-only", fail, 409)
	recordRecommendationClients(t, samples, f, username, mix.PlaylistID, ordinary.ID, next)
	// 春季切换那天只有 23 小时；推进到本地午夜，调度器只给活跃账号生成。
	mustExec(t, app, `INSERT INTO daily_mixes(user_id,mix_date,generation,track_ids,fresh_track_ids)
 SELECT $1,d::date,1,'{}','{}' FROM unnest(ARRAY['2026-02-28','2026-03-01']) d`, admin.id)
	clock.fire(timer, clock.Now().Add(5*time.Minute))
	timer = clock.waitTimer(t)
	if timer.delay != 23*time.Hour || countRows(t, app, "SELECT count(*) FROM daily_mixes WHERE mix_date='2026-02-28'") != 0 || countRows(t, app, "SELECT count(*) FROM daily_mixes WHERE mix_date='2026-03-01'") != 1 {
		t.Fatal("夏令时或 8 日保留边界不符")
	}
	if countRows(t, app, "SELECT count(*) FROM daily_mixes WHERE mix_date='2026-03-08' AND user_id=$1", admin.id) != 1 {
		t.Fatal("午夜未自动补齐活跃账号")
	}
	checkConcurrentMix(t, app, f)
	// 让午夜调度持有设置共享锁、等待账号锁，关闭请求必须等生成事务提交再清理。
	tx, err := app.database.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`SELECT pg_advisory_xact_lock(hashtextextended('daily_mix:'||$1::text,0))`, admin.id); err != nil {
		t.Fatal(err)
	}
	clock.fire(timer, clock.Now().Add(23*time.Hour))
	waitForMixLock(t, app, "advisory")
	disabled := make(chan *httptest.ResponseRecorder, 1)
	go func() { disabled <- app.request(t, "PUT", recommendationSettingsURL, set(false), &admin, nil) }()
	waitForMixLock(t, app, "transactionid")
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	response := <-disabled
	if response.Code != 200 {
		t.Fatalf("并发关闭：%s", response.Body)
	}
	clock.waitTimer(t)
	if countRows(t, app, "SELECT count(*) FROM daily_mixes") != 0 || countRows(t, app, "SELECT count(*) FROM personal_playlists WHERE system_kind IS NOT NULL") != 0 || countRows(t, app, "SELECT count(*) FROM personal_playlists WHERE system_kind IS NULL") != 1 {
		t.Fatal("关闭后结果或歌单数错误")
	}
	// 声音分析关闭的独立实例。
	off := newIntegrationTestApplication(t)
	offAdmin := off.createUser(t, "admin")
	for _, tc := range []struct {
		name, method string
		body         any
		status       int
	}{{"settings-unavailable", "GET", nil, 200}, {"enable-unavailable", "PUT", set(true), 409}} {
		samples.record("recommendations/"+tc.name, off.request(t, tc.method, recommendationSettingsURL, tc.body, &offAdmin, map[string]string{"X-Request-ID": sampleRequestID}), tc.status)
	}
	samples.finish()
}

func recordRecommendationClients(t *testing.T, samples *apiSampleRecorder, f *personalFixture, username, system, ordinary string, tracks []string) {
	t.Helper()
	server := httptest.NewServer(f.app.handler)
	t.Cleanup(server.Close)
	store := token.NewStore(f.app.database, identity.NewGuardWithSameHost(f.app.database))
	session := stewardMCPSession(t, server, store, f.user.id, token.ScopeReadWrite)
	raw := c9MCPCall(t, session, "rename_playlist", map[string]any{"playlist_id": system, "expected_revision": 2, "name": "改名"}, "playlist_read_only")
	samples.recordPayload("recommendations/steward-read-only", json.RawMessage(raw))
	// 固定时间戳用于逐字核对 JSON 和 XML，保留 validUntil 的实际偏移量。
	mustExec(t, f.app, `UPDATE personal_playlists SET created_at='2026-03-07 12:00Z',updated_at='2026-03-07 12:01Z' WHERE user_id=$1`, f.user.id)
	call := func(method, endpoint string, params url.Values) *httptest.ResponseRecorder {
		return subsonicPersonalRequest(f.app, username, method, endpoint, params)
	}
	for _, locale := range []string{"zh-CN", "en"} {
		mustExec(t, f.app, `UPDATE users SET locale=$2 WHERE id=$1`, f.user.id, locale)
		resp := call("GET", "getPlaylists", nil)
		playlists := subsonicBrowseJSON[protocol.Playlists](t, resp, "playlists").Items
		want := "每日推荐"
		if locale == "en" {
			want = "Daily Mix"
		}
		if len(playlists) != 2 || playlists[0].ID != system || playlists[0].Name != want || !playlists[0].Readonly || playlists[0].ValidUntil != "2026-03-08T00:00:00-05:00" || playlists[1].ID != ordinary {
			t.Fatalf("Subsonic 歌单属性错误：%+v", playlists)
		}
		object := requireSubsonicOK(t, resp)["playlists"].(map[string]any)["playlist"].([]any)[1].(map[string]any)
		for _, field := range []string{"readonly", "validUntil"} {
			if _, ok := object[field]; ok {
				t.Fatalf("普通歌单携带 %s", field)
			}
		}
		// 固定的时间戳已经是夹具数据，只规范化每次生成的歌单 UUID。
		var payload any
		normalized := strings.NewReplacer(system, "00000000-0000-4000-8000-000000000001", ordinary, "00000000-0000-4000-8000-000000000002").Replace(resp.Body.String())
		if err := json.Unmarshal([]byte(normalized), &payload); err != nil {
			t.Fatal(err)
		}
		wire, err := json.MarshalIndent(map[string]any{"body": payload, "status": resp.Code}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		samples.samples["recommendations/subsonic-playlists-"+locale] = append(wire, '\n')
	}
	detail := subsonicBrowseJSON[protocol.Playlist](t, call("GET", "getPlaylist", url.Values{"id": {system}}), "playlist")
	requireSubsonicPlaylist(t, detail, system, "Daily Mix", username, tracks)
	if !detail.Readonly || detail.ValidUntil != "2026-03-08T00:00:00-05:00" {
		t.Fatal("Subsonic 歌单详情缺少只读状态或有效期")
	}
	deleteResponse := call("POST", "deletePlaylist", url.Values{"id": {system}})
	requireSubsonicFailure(t, deleteResponse, 200, protocol.Forbidden)
	samples.record("recommendations/subsonic-read-only", deleteResponse, 200)
	for _, op := range []string{"updatePlaylist", "createPlaylist"} {
		fields := url.Values{"playlistId": {system}}
		if op == "updatePlaylist" {
			fields.Set("name", "改名")
		}
		r := call("POST", op, fields)
		requireSubsonicFailure(t, r, 200, protocol.Forbidden)
	}
	for _, op := range []string{"getPlaylists", "deletePlaylist"} {
		method := "GET"
		params := url.Values{"f": {"xml"}}
		if op == "deletePlaylist" {
			method = "POST"
			params.Set("id", system)
		}
		r := call(method, op, params)
		if r.Code != 200 {
			t.Fatal(r.Code, r.Body)
		}
		var envelope protocol.Response
		if err := xml.Unmarshal(r.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		if op == "deletePlaylist" {
			if envelope.Error == nil || envelope.Error.Code != protocol.Forbidden {
				t.Fatal("XML 删除错误码有误", r.Body)
			}
		} else if p := envelope.Playlists; p == nil || len(p.Items) != 2 || !p.Items[0].Readonly || p.Items[0].ValidUntil != "2026-03-08T00:00:00-05:00" {
			t.Fatal("XML 歌单有效期有误", r.Body)
		}
		samples.recordPayload("recommendations/subsonic-"+op+"-xml", map[string]any{"status": r.Code, "body": r.Body.String()})
	}
}

func checkConcurrentMix(t *testing.T, app *integrationTestApplication, f *personalFixture) {
	t.Helper()
	parallel := func(methods []string) []*recommend.Mix {
		t.Helper()
		responses := make(chan *httptest.ResponseRecorder, len(methods))
		start := make(chan struct{})
		for _, method := range methods {
			go func() {
				<-start
				path := dailyURL
				if method == "POST" {
					path += "/refresh"
				}
				responses <- app.request(t, method, path, nil, &f.user, nil)
			}()
		}
		close(start)
		out := make([]*recommend.Mix, 0, len(methods))
		for range methods {
			mix := readDailyResponse(t, <-responses)
			if mix == nil {
				t.Fatal("并发推荐响应为空")
			}
			out = append(out, mix)
		}
		return out
	}
	first := parallel([]string{"GET", "GET", "GET", "GET"})
	for _, m := range first {
		if m.Generation != 1 || m.PlaylistID != first[0].PlaylistID {
			t.Fatalf("并发首次读取重复创建：%+v", m)
		}
	}
	before := f.state(first[0].PlaylistID).Revision
	parallel([]string{"GET", "POST", "POST", "GET"})
	latest := readDailyResponse(t, f.call("GET", dailyURL, nil))
	checkMixAndPlaylist(t, f, latest, 3)
	if f.state(latest.PlaylistID).Revision != before+2 {
		t.Fatal("并发换批未同步递增歌单版本")
	}
}

func waitForMixLock(t *testing.T, app *integrationTestApplication, kind string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if countRows(t, app, `SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a USING(pid) WHERE NOT granted AND locktype=$1 AND a.datname=current_database()`, kind) > 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("未观察到调度交错所需的 %s 锁等待", kind)
}
