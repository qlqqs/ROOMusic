package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

// 本文件核对封面、歌词、专辑介绍、艺人资料和已匹配专辑的补写：
// 单项出错只让那一项等待，部分来源断开时其余来源照常补资料，恢复后再补齐。

func queueOrder(t *testing.T, app *integrationTestApplication, releases ...string) {
	t.Helper()
	for i, id := range releases {
		mustExec(t, app, `UPDATE releases SET created_at='2026-01-01'::timestamptz-$2*interval '1 minute' WHERE id=$1`, id, i)
	}
}

func TestPostgreSQLQueueMediaItemFaults(t *testing.T) {
	logger, logs := jsonLogger()
	var broken atomic.Bool
	broken.Store(true)
	f := newLoggedMediaFixture(t, logger, func(w http.ResponseWriter, r *http.Request) bool {
		title := r.URL.Query().Get("title")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case mediaLyricsLookup:
			text := "合成歌词"
			switch {
			case !broken.Load():
			case title == "空歌词":
				text = ""
			case title == "超时":
				<-r.Context().Done()
				return true
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"kind": "plain", "text": text, "source_url": "https://lyrics.example.org/api/song",
				"external_id": title, "title": title, "artist": "合成艺人", "duration_seconds": 180})
		case mediaCoverLookup:
			file := "cover.png"
			if title == "网页封面" && broken.Load() {
				file = "page.png"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"url": "https://images.example.org/" + file, "title": title, "artist": "合成艺人"})
		case strings.Replace(mediaCoverFile, "cover.png", "page.png", 1):
			if !broken.Load() {
				r.URL.Path = mediaCoverFile
				return false
			}
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html>暂时不可用</html>")
		default:
			return false
		}
		return true
	})
	f.lyricsPlugin(t, true)
	f.coverPlugin(t)
	var releases, tracks []string
	for _, names := range [][2]string{{"正常甲", "正常甲"}, {"网页封面", "空歌词"}, {"写入冲突", "超时"}, {"正常乙", "正常乙"}} {
		id, track := f.oneTrack(t, names[0], names[1], "合成艺人")
		f.link(t, identFirst, "release", id, "no-jacket-"+names[0])
		releases, tracks = append(releases, id), append(tracks, track)
	}
	app := f.integrationTestApplication
	queueOrder(t, app, releases...)
	mustExec(t, app, `CREATE FUNCTION reject_cover() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		IF NEW.release_id=TG_ARGV[0]::uuid THEN RAISE unique_violation USING MESSAGE='合成写入冲突'; END IF; RETURN NEW; END $$`)
	mustExec(t, app, fmt.Sprintf(`CREATE TRIGGER reject_cover BEFORE INSERT ON release_external_artworks FOR EACH ROW EXECUTE FUNCTION reject_cover('%s')`, releases[2]))
	f.clock.advance(t, time.Minute)
	now := time.Unix(0, f.clock.now.Load())

	const artworks = `SELECT count(*) FROM release_external_artworks WHERE release_id=$1 AND source=$2`
	const lyrics = `SELECT count(*) FROM track_external_lyrics WHERE track_id=$1 AND source=$2`
	for _, i := range []int{0, 3} {
		f.count(t, 1, artworks, releases[i], mediaCover)
		f.count(t, 1, lyrics, tracks[i], demoPluginSource)
	}
	events := logEvents(t, logs, "curation.program.item_failed")
	if len(events) != 4 {
		t.Errorf("应各记一条失败，实际 %v", events)
	}
	for _, want := range []struct{ subject, target, release, source, reason string }{
		{"artwork", releases[1], releases[1], mediaCover, "invalid_response"},
		{"artwork", releases[2], releases[2], mediaCover, "internal_error"},
		{"lyrics", tracks[1], releases[1], demoPluginSource, "invalid_response"},
		{"lyrics", tracks[2], releases[2], demoPluginSource, "request_failed"},
	} {
		var status, kind, reason string
		var failures int
		var next time.Time
		requireCurationOK(t, app.database.QueryRow(`SELECT status,result->'retry'->>'kind',result->'retry'->>'reason',retry_count,next_attempt_at
			FROM curation_work_states WHERE subject=$1 AND target_id=$2`, want.subject, want.target).Scan(&status, &kind, &reason, &failures, &next))
		if status != "try_later" || kind != "album" || reason != want.reason || failures != 1 || !next.Equal(now.Add(10*time.Minute)) {
			t.Errorf("%s 应按本项等待十分钟：%s/%s/%s，%d 次，%s", want.subject, status, kind, reason, failures, next)
		}
		if !slices.ContainsFunc(events, func(e map[string]any) bool {
			return e["module"] != nil && e["subject"] == want.subject && e["target_id"] == want.target && e["release_id"] == want.release &&
				e["source"] == want.source && e["reason"] == want.reason
		}) {
			t.Errorf("日志没有写明 %+v：%v", want, events)
		}
	}
	// 只剩自己在等待的项时不写来源连不上。
	var progress curation.Progress
	getJSON(t, app, &f.admin, curationBase+"/progress", &progress)
	for _, q := range progress.Queues {
		if q.ID != "artwork" && q.ID != "lyrics" {
			continue
		}
		if q.PauseReason == nil || !slices.Contains([]string{"invalid_response", "internal_error", "request_failed"}, *q.PauseReason) || q.RetryAt == nil {
			t.Errorf("%s 应写明本项的失败原因：%+v", q.ID, q)
		}
	}

	broken.Store(false)
	mustExec(t, app, `DROP TRIGGER reject_cover ON release_external_artworks`)
	f.clock.advance(t, 10*time.Minute)
	for i := range releases {
		f.count(t, 1, artworks, releases[i], mediaCover)
		f.count(t, 1, lyrics, tracks[i], demoPluginSource)
	}
	f.count(t, 0, `SELECT count(*) FROM curation_work_states WHERE subject IN ('artwork','lyrics') AND (status='try_later' OR retry_count<>0 OR result ? 'retry')`)
}

// 一首歌的歌词坏了，同一轮里专辑合并、无效艺人待办和名字巡检照常走到。
func TestPostgreSQLQueueItemFaultKeepsClosingSteps(t *testing.T) {
	f := newProgramFixture(t)
	f.enable(t)
	f.sourceEnabled(t, "coverartarchive", false)
	app := f.application
	mustExec(t, app, `UPDATE curation_settings SET model='synthetic' WHERE id=1`)
	mustExec(t, app, `UPDATE tracks SET source_status='present'`)
	third, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: "第三碟", artist: "Artist A", tracks: []string{"present"}})
	external := uuid.New()
	for i, release := range []string{f.a, f.b, third} {
		mustExec(t, app, `UPDATE tracks SET disc_number=$2 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, release, i+1)
		seedReleaseMergeLink(t, f.curationFixture, release, external, uuid.New(), 3, 3)
		discoverReleaseMerge(t, f.curationFixture, external)
	}
	first := requireReleaseMergeItem(t, f.curationFixture, f.a, f.b, external, true)
	mustExec(t, app, `UPDATE curation_pending_items SET status='resolved',resolution='kept',resolved_at=now(),updated_at=now() WHERE id=$1`, first.ID)
	mustExec(t, app, `UPDATE tracks SET duration_seconds=180`)
	refreshFixtureLayers(t, app, f.a, f.b, third)
	artist := uuid.New()
	mustExec(t, app, `INSERT INTO artists(id,initial_name) VALUES($1,'没有歌曲的艺人')`, artist)
	requireCurationOK(t, curation.UpsertPendingItem(t.Context(), app.database, curation.PendingItem{ArtistID: artist, TargetType: "artist",
		Kind: "artist_identity", RuleVersion: program.StoredRuleVersion, InputDigest: "合成艺人证据", Evidence: []byte(`{"names":["没有歌曲的艺人"],"albums":[],"tracks":[]}`)}))
	f.source.hook = func(method string) error {
		if method == "LyricsFor" {
			return sources.ErrInvalidResponse
		}
		return nil
	}
	var patrolled atomic.Int32
	opts := f.clock.options()
	opts.RefreshMatchNames = func(ctx context.Context, id string) error { patrolled.Add(1); return nil }
	mustExec(t, app, `UPDATE release_field_decisions SET reason='tied_candidates' WHERE release_id=$1`, f.a)
	f.startWithOptions(t, opts)
	f.clock.wait(t)
	if f.source.callCount("LyricsFor") == 0 {
		t.Fatal("没有查歌词")
	}
	f.assertCount(t, 0, `SELECT count(*) FROM curation_work_states WHERE subject='lyrics' AND status<>'try_later'`)
	f.assertCount(t, 1, `SELECT count(*) FROM curation_pending_items WHERE kind='release_merge' AND status<>'resolved'`)
	f.assertCount(t, 0, `SELECT count(*) FROM curation_pending_items WHERE kind='artist_identity' AND status<>'resolved'`)
	if patrolled.Load() == 0 {
		t.Error("名字巡检没有执行")
	}
	if f.worker.LastPassFinishedAt() == nil {
		t.Error("这一轮没有走完")
	}
}

// 三张专辑里一张的封面不是图片、另一张一直查询失败，全库重做照样从扫描走到结束。
func TestPostgreSQLRedoFinishesWithFaultyAlbums(t *testing.T) {
	mbid := uuid.New()
	f := newRedoStageFixtureWithSource(t, 3, func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case strings.HasPrefix(r.URL.Path, "/mb/") && strings.Contains(r.URL.Query().Get("query"), "123456789012"):
			w.WriteHeader(http.StatusInternalServerError)
		case strings.HasSuffix(r.URL.Path, mbid+"/"):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"release":"https://musicbrainz.org/release/%[1]s","images":[{"id":"12345","front":true,"approved":true,"types":["Front"],"image":"https://coverartarchive.org/release/%[1]s/12345.jpg","thumbnails":{}}]}`, mbid)
		case strings.Contains(r.URL.Path, "/12345"):
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html>暂时不可用</html>")
		default:
			return false
		}
		return true
	}, nil)
	app := f.application
	queueOrder(t, app, f.releases[0], f.releases[2], f.releases[1])
	mustExec(t, app, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
		VALUES(gen_random_uuid(),'musicbrainz','release',$1,$2,'search','strong')`, f.releases[0], mbid)
	f.update(t, http.MethodPut, curationBase+"/sources/coverartarchive", map[string]bool{"enabled": true})
	f.musicBrainz(t, true)
	run := f.startAndWaitForScan(t, apicontract.RedoKeepSettled)
	f.finishProgramPass(t, run)
	waitRedoProgress(t, f.curationFixture, run.ID, "running", "query", nil)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_work_states WHERE subject='artwork' AND target_id=$1 AND status='try_later'
		AND result->'retry'->>'reason'='invalid_response'`, f.releases[0])
	for _, wait := range []time.Duration{time.Second, 10 * time.Minute, 20 * time.Minute} {
		f.programClock.advance(t, wait)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND status='query_error'`, f.releases[1])
	requireRedoDone(t, f.curationFixture, run.ID, "corrections", "judgement")
}

// 维基百科一直连不上时，每位艺人都能拿到 Fanart.tv 的图片；恢复后补上简介，图片不重写。
func TestPostgreSQLQueueArtistsPartialOutage(t *testing.T) {
	const artists = 101
	f := &artistMediaProgram{programFixture: newArtistProgram(t)}
	mbid := func(i int) string { return fmt.Sprintf("20000000-0000-4000-8000-%012d", i) }
	for i := range artists {
		insertGroupedRelease(t, f.application, f.rootID, groupedRelease{title: fmt.Sprintf("合成专辑%03d", i), artist: fmt.Sprintf("合成歌手%03d", i), tracks: []string{"present"}})
	}
	publishSearch(t, f.application)
	for i := range artists {
		linkArtistMedia(t, f.application, artistIDByName(t, f.programFixture, fmt.Sprintf("合成歌手%03d", i)), mbid(i))
	}
	var down atomic.Bool
	down.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		switch {
		case strings.HasPrefix(r.URL.Path, "/ws/2/artist/"):
			fmt.Fprintf(w, `{"id":%q,"name":"合成歌手","relations":[{"type":"wikipedia","url":{"resource":"https://zh.wikipedia.org/wiki/%s"}}]}`, id, id)
		case strings.HasPrefix(r.URL.Path, "/wikidata/"):
			fmt.Fprint(w, `{"query":{"search":[]}}`)
		case strings.HasPrefix(r.URL.Path, "/fanarttv/"):
			fmt.Fprintf(w, `{"artistthumb":[{"id":"fanart-%s","url":"http://%s/image/fanart","likes":"3"}]}`, id, r.Host)
		case strings.HasPrefix(r.URL.Path, "/image/"):
			w.Header().Set("Content-Type", "image/gif")
			w.Write(externalArtworkRequest("").Data)
		case strings.HasPrefix(r.URL.Path, "/wikipedia/"):
			f.wikiZH.Add(1)
			if down.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			fmt.Fprintf(w, `{"title":%q,"lang":"zh","extract":"合成简介"}`, id)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	f.gate = artistMediaSourceGate(f, server, "/ws/2")
	f.key(t, "fanarttv", "project", "synthetic-project")
	f.run(t)
	const images = `SELECT count(*) FROM artist_external_artworks`
	const imageWrites = `SELECT count(*) FROM operations WHERE operation_type LIKE '%artist%' AND target_type='artist'`
	f.assertCount(t, artists, images)
	f.assertCount(t, 0, `SELECT count(*) FROM artist_external_bios`)
	writes := countRows(t, f.application, imageWrites)
	generations := func() string {
		return programString(t, f.application, `SELECT string_agg(generation::text||'/'||attempts||'/'||retry_count,',' ORDER BY target_id) FROM curation_work_states
			WHERE subject='artist_media' AND status='try_later'`)
	}
	before := generations()
	for _, wait := range []time.Duration{5, 10, 20, 40} {
		probes := f.wikiZH.Load()
		f.clock.advance(t, wait*time.Second)
		if n := f.wikiZH.Load() - probes; n != 1 {
			t.Errorf("维基百科断开期间一个窗口请求了 %d 次", n)
		}
	}
	if after := generations(); after != before {
		t.Errorf("等待期间代次、尝试或失败次数变了：\n%s\n%s", before, after)
	}
	f.assertCount(t, int(writes), imageWrites)

	down.Store(false)
	f.clock.advance(t, 80*time.Second)
	f.assertCount(t, artists, `SELECT count(*) FROM artist_external_bios WHERE text='合成简介' AND source='wikipedia'`)
	f.assertCount(t, artists, images)
	f.assertCount(t, int(writes)+artists, imageWrites)
	f.assertCount(t, 0, `SELECT count(*) FROM curation_work_states WHERE subject='artist_media' AND status='try_later'`)
}

// 封面来源对一张专辑的清单、另一张的图片一直返回 500：只有它们按自己的次数退避，其余专辑照常拿到封面。
func TestPostgreSQLQueueFaultyCovers(t *testing.T) {
	png, err := os.ReadFile("../upstreammock/testdata/cover.png")
	requireCurationOK(t, err)
	line := &faultTimeline{subject: "artwork", ids: map[string]string{}}
	var mu sync.Mutex
	names := map[string]string{}
	f := newPluginProgramFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, ok := strings.CutPrefix(r.URL.Path, "/coverartarchive/release/")
		if !ok {
			http.NotFound(w, r)
			return
		}
		id, image, _ := strings.Cut(path, "/")
		mu.Lock()
		album := names[id]
		mu.Unlock()
		if album == "A" && image == "" || album == "B" && image != "" {
			line.record(album, true)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if image != "" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png)
			return
		}
		base := "http://" + r.Host + "/coverartarchive/release/" + id
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"release":%q,"images":[{"id":1,"front":true,"back":false,"types":["Front"],"image":%q,"thumbnails":{"1200":%q,"500":%q,"250":%q}}]}`,
			base, base+"/1", base+"/1-1200", base+"/1-500", base+"/1-250")
	}))
	line.clock, line.app, line.start = f.clock, f.integrationTestApplication, f.clock.now.Load()
	var order []string
	for _, album := range "CABD" {
		id, _ := f.release(t, "TITLE"+string(album), false)
		external := uuid.New()
		mu.Lock()
		names[external] = string(album)
		mu.Unlock()
		mustExec(t, line.app, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
			VALUES(gen_random_uuid(),'musicbrainz','release',$1,$2,'search','strong')`, id, external)
		line.ids[string(album)], order = id, append(order, id)
	}
	queueOrder(t, line.app, order...)
	f.enable(t, "coverartarchive", true)
	line.until(t, minutes)
	const stored = `SELECT count(*) FROM release_external_artworks WHERE release_id IN ($1,$2)`
	f.count(t, 2, stored, line.ids["C"], line.ids["D"])
	start := line.attempts("A")[0]
	line.until(t, start+70*minutes)
	for _, album := range []string{"A", "B"} {
		line.wantAttempts(t, album, start, start+10*minutes, start+30*minutes, start+70*minutes)
		line.want(t, album, faultState{"try_later", "album", "request_failed", 4, start, start + 150*minutes})
	}
	f.count(t, 0, stored, line.ids["A"], line.ids["B"])
}

// LRCLIB 断开时歌词插件照常补歌词；插件没有的那首等 LRCLIB 恢复后补上。
func TestPostgreSQLQueueLyricsPartialOutage(t *testing.T) {
	var down atomic.Bool
	down.Store(true)
	f := newMediaFixture(t, func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/lrclib/api/get", "/lrclib/api/search":
			if down.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				return true
			}
			q := r.URL.Query()
			fmt.Fprintf(w, `{"id":7,"trackName":%q,"artistName":%q,"albumName":%q,"duration":180,"instrumental":false,"plainLyrics":"LRCLIB 歌词","syncedLyrics":""}`,
				q.Get("track_name"), q.Get("artist_name"), q.Get("album_name"))
		case mediaLyricsLookup:
			title := r.URL.Query().Get("title")
			if title != "插件有的歌" {
				http.NotFound(w, r)
				return true
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"kind": "plain", "text": "插件歌词", "source_url": "https://lyrics.example.org/api/song",
				"external_id": "1", "title": title, "artist": "合成艺人", "duration_seconds": 180})
		default:
			return false
		}
		return true
	})
	f.lyricsPlugin(t, true)
	first, missing := f.oneTrack(t, "合成专辑甲", "插件没有的歌", "合成艺人")
	second, found := f.oneTrack(t, "合成专辑乙", "插件有的歌", "合成艺人")
	queueOrder(t, f.integrationTestApplication, first, second)
	f.enable(t, "lrclib", true)
	f.clock.advance(t, time.Minute)
	const stored = `SELECT count(*) FROM track_external_lyrics WHERE track_id=$1 AND lyrics=$2`
	f.count(t, 1, stored, found, "插件歌词")
	f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='lyrics' AND target_id=$1 AND status='try_later'
		AND retry_count=0 AND result->'retry'->>'source'='lrclib' AND result->'retry'->>'kind'='source'`, missing)
	down.Store(false)
	f.clock.advance(t, 5*time.Second)
	f.count(t, 1, stored, missing, "LRCLIB 歌词")
	f.count(t, 0, `SELECT count(*) FROM curation_work_states WHERE subject='lyrics' AND status='try_later'`)
}

// 维基百科断开时先用 TheAudioDB 的中文介绍，恢复后补上缺的英文，已有的中文不重写。
func TestPostgreSQLQueueDescriptionPartialOutage(t *testing.T) {
	u := &descriptionUpstream{zh: "维基中文。", en: "Wiki", audioZH: "中文资料。"}
	u.offline.Store(true)
	f := newDescriptionProgram(t, u)
	_, album := f.tagged(t)
	album.Group.ID = descriptionMBID
	f.source.releases[album.ID] = album
	f.run(t)
	requireMediaText(t, readReleaseDescriptionInLanguage(t, f.curationFixture, "zh-CN").Description, "zh", "theaudiodb", "中文资料。")
	waiting := f.stateFor(t, "album_description", f.a)
	if waiting.Status != "try_later" || waiting.RetryCount != 0 || waiting.NextAttemptAt == nil {
		t.Fatalf("维基百科断开期间应等它恢复：%+v", waiting)
	}
	// 库里的时间只到微秒，多推进一毫秒才过得了内存里的窗口。
	f.clock.advance(t, waiting.NextAttemptAt.Sub(time.Unix(0, f.clock.now.Load()))+time.Millisecond)
	if again := f.stateFor(t, "album_description", f.a); again.Status != "try_later" || u.zhHits.Load()+u.enHits.Load() != 2 || again.Generation != waiting.Generation || again.Attempts != waiting.Attempts {
		t.Errorf("重试时推进了代次：%+v → %+v", waiting, again)
	}
	const writes = `SELECT count(*) FROM release_external_descriptions WHERE release_id=$1`
	f.assertCount(t, 1, writes, f.a)
	u.offline.Store(false)
	next := f.stateFor(t, "album_description", f.a).NextAttemptAt
	f.clock.advance(t, next.Sub(time.Unix(0, f.clock.now.Load()))+time.Millisecond)
	requireMediaText(t, readReleaseDescriptionInLanguage(t, f.curationFixture, "zh-CN").Description, "zh", "theaudiodb", "中文资料。")
	requireMediaText(t, readReleaseDescriptionInLanguage(t, f.curationFixture, "en").Description, "en", "wikipedia", "Wiki")
	if state := f.stateFor(t, "album_description", f.a); state.Status != "done" {
		t.Errorf("介绍补齐后应完成：%+v", state)
	}
}

// 补全字段时来源断开：专辑仍是已匹配，库里不留等待，恢复后补上。
func TestPostgreSQLQueueBackfillWaitsForSource(t *testing.T) {
	f := newProgramFixture(t)
	f.enable(t)
	f.sourceEnabled(t, "lrclib", false)
	f.sourceEnabled(t, "coverartarchive", false)
	other, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{title: "另一张专辑", artist: "合成艺人", tracks: []string{"present"}})
	mustExec(t, f.application, `UPDATE releases SET curation_confirmed=true`)
	refreshFixtureLayers(t, f.application, other)
	for id, names := range map[string][2]string{f.a: {"Album A", "Artist A"}, other: {"另一张专辑", "合成艺人"}} {
		seedMatchedAlbum(t, f, id, names[0], names[1])
	}
	f.run(t)
	var down atomic.Bool
	down.Store(true)
	f.source.hook = func(method string) error {
		if method == "ReleaseByID" && down.Load() {
			return sources.ErrUnavailable
		}
		return nil
	}
	_, err := f.writer.RetryCuration(t.Context(), f.admin.id, uuid.New(), "musicbrainz_fields")
	requireCurationOK(t, err)
	const untouched = `SELECT count(*) FROM curation_work_states WHERE subject='release' AND status='matched' AND retry_count=0
		AND next_attempt_at IS NULL AND NOT result ? 'retry' AND result->>'snapshot_fields_status' IS DISTINCT FROM 'done'`
	delay := f.clock.advance(t, time.Minute)
	for range 3 {
		f.assertCount(t, 2, untouched)
		calls := f.source.callCount("ReleaseByID")
		delay = f.clock.advance(t, delay)
		if n := f.source.callCount("ReleaseByID") - calls; n != 1 {
			t.Errorf("断开期间一个窗口补写了 %d 张", n)
		}
	}
	down.Store(false)
	f.clock.advance(t, delay)
	f.assertCount(t, 2, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND status='matched' AND result->>'snapshot_fields_status'='done'`)
}

// seedMatchedAlbum 建好一张已经匹配、只缺补全字段的专辑。
func seedMatchedAlbum(t *testing.T, f *programFixture, release, title, artist string) {
	t.Helper()
	track, _ := externalTrack(t, f.application, release)
	remote := programAlbum(title, artist)
	f.source.releases[remote.ID] = remote
	song := remote.Media[0].Tracks[0]
	body, err := json.Marshal(musicbrainz.Entity{ID: remote.ID, Title: title, Media: []musicbrainz.Medium{{Position: 1,
		Tracks: []musicbrainz.Track{{ID: song.ID, Title: song.Title, Recording: &musicbrainz.Entity{ID: song.RecordingID}}}}}})
	requireCurationOK(t, err)
	mustExec(t, f.application, `INSERT INTO external_snapshots(source,entity_type,entity_id,request,body,fetched_at) VALUES('musicbrainz','release',$1,$2,$3,now())`,
		remote.ID, "/ws/2/release/"+remote.ID, body)
	curationCApplyLinks(t, f.curationFixture, curationCLinkRequest(release, "",
		curationCLink("release", release, remote.ID), curationCLink("track", track, song.RecordingID)))
	entries, err := f.writer.LoadCurationEvidence(t.Context(), []string{release})
	requireCurationOK(t, err)
	e := entries[release]
	requireCurationOK(t, curation.SaveWorkState(t.Context(), f.application.database, curation.WorkState{
		Subject: "release", TargetID: release, Status: "matched",
		RuleVersion: program.MatchRuleVersion, MatchRuleVersion: program.MatchRuleVersion, LocalRuleVersion: program.LocalRuleVersion,
		InputDigest: program.ReleaseDigest(e), IdentityDigest: program.IdentityDigest(e), GapDigest: program.GapDigest(e), FileDigest: e.FileDigest,
		Generation: 1, Attempts: 1,
		Result: json.RawMessage(`{"mode":"album","method":"barcode","conflicts":[],"track_fields":"done","artist_links":"done","release_merge":"done"}`),
	}))
}
