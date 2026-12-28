package app

import (
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// isolationUpstream 在会跳转旧编号的假 MusicBrainz 上，让查询其中一张专辑的请求一直返回 500。
type isolationUpstream struct {
	*mergedUpstream
	failing  string
	failMu   sync.Mutex
	failures int
}

func (u *isolationUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if u.failing != "" && strings.Contains(r.URL.Query().Get("query"), u.failing) {
		u.failMu.Lock()
		u.failures++
		u.failMu.Unlock()
		http.Error(w, "合成故障", http.StatusInternalServerError)
		return
	}
	u.mergedUpstream.ServeHTTP(w, r)
}

func (u *isolationUpstream) failureCount() int {
	u.failMu.Lock()
	defer u.failMu.Unlock()
	return u.failures
}

type isolationSong struct {
	title   string
	seconds int
}

// songList 给出一组歌，时长从 first 秒起每首多 15 秒。时长都一样的话，换掉的歌也会被当成吻合。
func songList(prefix string, count, first int) []isolationSong {
	songs := make([]isolationSong, count)
	for i := range songs {
		songs[i] = isolationSong{fmt.Sprintf("%s第%d段", prefix, i+1), first + 15*i}
	}
	return songs
}

// editions 登记同一个发行组的几个版本，同名的曲目是同一个录音。返回各版本的编号。
func (u *isolationUpstream) editions(title string, versions ...[]isolationSong) []string {
	artist := map[string]any{"id": uuid.New(), "name": title + "艺人", "sort-name": title + "艺人"}
	credit := []any{map[string]any{"name": title + "艺人", "artist": artist}}
	group := map[string]any{"id": uuid.New(), "title": title, "primary-type": "Album", "first-release-date": "2020-01-01", "artist-credit": credit}
	recordings := map[string]string{}
	var ids []string
	var listed []any
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, songs := range versions {
		var tracks []any
		for i, song := range songs {
			if recordings[song.title] == "" {
				recordings[song.title] = uuid.New()
			}
			length := song.seconds * 1000
			tracks = append(tracks, map[string]any{"id": uuid.New(), "position": i + 1, "number": fmt.Sprint(i + 1), "title": song.title, "length": length,
				"recording": map[string]any{"id": recordings[song.title], "title": song.title, "length": length}})
		}
		id := uuid.New()
		u.entries["release/"+id] = map[string]any{"id": id, "title": title, "status": "Official", "date": "2020-01-01", "score": 100,
			"artist-credit": credit, "release-group": group,
			"media": []any{map[string]any{"position": 1, "format": "CD", "track-count": len(songs), "tracks": tracks}}}
		listed = append(listed, map[string]any{"id": id, "title": title, "media": []any{map[string]any{"position": 1, "track-count": len(songs)}}})
		ids = append(ids, id)
	}
	details := map[string]any{"releases": listed}
	for key, value := range group {
		details[key] = value
	}
	u.entries["release-group/"+group["id"].(string)] = details
	u.entries["artist/"+artist["id"].(string)] = artist
	return ids
}

// isolationFixture 走完整的一条链：真实文件、真实扫描与确认、后台整理程序、假 MusicBrainz。
type isolationFixture struct {
	*schedulerFixture
	upstream *isolationUpstream
	clock    *programClock
	written  int
	contents map[string]byte
}

func newIsolationFixture(t *testing.T) *isolationFixture {
	t.Helper()
	clock := newProgramClock()
	clock.now.Store(time.Now().Truncate(time.Microsecond).UnixNano())
	u := &isolationUpstream{mergedUpstream: newMergedUpstream(t)}
	f := &isolationFixture{upstream: u, clock: clock, contents: map[string]byte{}, schedulerFixture: newSchedulerFixtureWithSources(t, nil, u,
		withPausedScanTimers, redoTestBackup(t), WithCurationProgram(true, clock.options()))}
	clock.wait(t)
	for _, source := range []string{"coverartarchive", "lrclib"} {
		f.update(t, http.MethodPut, curationBase+"/sources/"+source, map[string]bool{"enabled": false})
	}
	// 识别在一次推进里可以经过好几个状态，只看推进之后的结果会漏掉中途的冲突。
	mustExec(t, f.application, `CREATE TABLE seen_conflicts(release_id uuid,origin text)`)
	mustExec(t, f.application, `CREATE FUNCTION record_conflict() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		INSERT INTO seen_conflicts VALUES(CASE TG_TABLE_NAME WHEN 'curation_work_states' THEN (to_jsonb(NEW)->>'target_id')::uuid
			ELSE (to_jsonb(NEW)->>'release_id')::uuid END,TG_TABLE_NAME); RETURN NULL; END $$`)
	for _, table := range []string{"curation_work_states", "curation_release_match_results"} {
		mustExec(t, f.application, `CREATE TRIGGER record_conflict AFTER INSERT OR UPDATE ON `+table+`
			FOR EACH ROW WHEN (NEW.status='conflict') EXECUTE FUNCTION record_conflict()`)
	}
	f.enable(t)
	return f
}

// place 写入一个文件。每次的修改时间都不同，扫描才会把大小相同的新文件当成换了内容。
func (f *isolationFixture) place(t *testing.T, album string, number int, write func(path string)) {
	t.Helper()
	path := filepath.Join(f.application.allowedRoot, album, fmt.Sprintf("%02d.flac", number))
	requireCurationOK(t, os.MkdirAll(filepath.Dir(path), 0o755))
	write(path)
	f.written++
	modified := time.Now().Add(-24*time.Hour + time.Duration(f.written)*time.Minute)
	requireCurationOK(t, os.Chtimes(path, modified, modified))
}

// song 写一首歌。同一张专辑里同名的歌音频内容相同，其余各不相同；extra 可以带自己的曲号。
func (f *isolationFixture) song(t *testing.T, album string, number int, song isolationSong, extra ...string) {
	t.Helper()
	key := album + "/" + song.title
	if f.contents[key] == 0 {
		f.contents[key] = byte(len(f.contents) + 1)
	}
	f.place(t, album, number, func(path string) {
		tags := []string{"ALBUM=" + album, "ARTIST=" + album + "艺人", "ALBUMARTIST=" + album + "艺人", "TITLE=" + song.title}
		if !slices.ContainsFunc(extra, func(tag string) bool { return strings.HasPrefix(tag, "TRACKNUMBER=") }) {
			tags = append(tags, fmt.Sprintf("TRACKNUMBER=%d", number))
		}
		writeFreshRedoTrack(t, path, f.contents[key], song.seconds, append(tags, extra...)...)
	})
}

// scan 扫描并确认，再让程序时钟追上数据库时间，整理一轮。
func (f *isolationFixture) scan(t *testing.T) {
	t.Helper()
	scanAndConfirmCuration(t, f.application, &f.admin)
	var now time.Time
	requireCurationOK(t, f.application.database.QueryRowContext(t.Context(), `SELECT clock_timestamp()`).Scan(&now))
	if now.UnixNano() > f.clock.now.Load() {
		f.clock.now.Store(now.Truncate(time.Microsecond).UnixNano())
	}
	f.clock.advance(t, time.Second)
}

// album 返回目录现在的专辑和专辑组。
func (f *isolationFixture) album(t *testing.T, directory string) (release, group string) {
	t.Helper()
	requireCurationOK(t, f.application.database.QueryRowContext(t.Context(), `SELECT DISTINCT r.id,r.group_id FROM releases r JOIN media m ON m.release_id=r.id
		JOIN tracks t ON t.medium_id=m.id WHERE t.source_status='present' AND starts_with(t.relative_path,$1||'/')`, directory).Scan(&release, &group))
	return release, group
}

func (f *isolationFixture) tracks(t *testing.T, directory string) []string {
	t.Helper()
	return programStrings(t, f.application, `SELECT id FROM tracks WHERE source_status='present' AND starts_with(relative_path,$1||'/') ORDER BY relative_path`, directory)
}

// inbox 返回待处理里的全部专辑及原因：外部来源的状态，或缺了几首歌。
func (f *isolationFixture) inbox(t *testing.T) map[string]string {
	t.Helper()
	page, _ := readInbox(t, f.application, &f.admin, "?page_size=100")
	states := map[string]string{}
	for _, item := range page.Items {
		id, ok := strings.CutPrefix(item.Key, "release:")
		if !ok {
			continue
		}
		switch {
		case item.Open == nil:
			states[id] = ""
		case item.Open.Source != nil:
			states[id] = item.Open.Source.State
		case item.Open.MissingTracks > 0:
			states[id] = fmt.Sprintf("缺 %d 首", item.Open.MissingTracks)
		default:
			states[id] = item.Kind
		}
	}
	return states
}

// requireMatched 要求专辑已确认、每首在场曲目都对到这个版本，来源对照与专辑页都显示它。
func (f *isolationFixture) requireMatched(t *testing.T, directory, external string) {
	t.Helper()
	release, _ := f.album(t, directory)
	state := b3WorkState(t, f.application, "release", release)
	link := programString(t, f.application, `SELECT coalesce(max(external_id),'') FROM external_links WHERE object_type='release' AND object_id=$1`, release)
	if state.Status != "matched" || link != external {
		t.Fatalf("%s 的状态为 %s、对应为 %q，期望对到 %s：%s", directory, state.Status, link, external, state.Result)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_work_states s JOIN curation_stable_releases r ON r.id=s.target_id
		WHERE s.subject='release' AND s.target_id=$1 AND NOT s.needs_work AND s.retry_count=0`, release)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM unnest($1::uuid[]) t(id)
		WHERE NOT EXISTS (SELECT FROM external_links l WHERE l.object_type='track' AND l.object_id=t.id AND l.source='musicbrainz')`, f.tracks(t, directory))
	var details curation.MatchDetails
	getJSON(t, f.application, &f.admin, curationBase+"/releases/"+release+"/match-results", &details)
	if got := conclusion(details, apicontract.MusicBrainz); got != "matched" {
		t.Errorf("%s 的来源对照显示 %q，期望已匹配", directory, got)
	}
	var shown struct{ Year *int }
	getJSON(t, f.application, &f.admin, "/api/v1/releases/"+release, &shown)
	if shown.Year == nil || *shown.Year != 2020 {
		t.Errorf("%s 没有显示外部版本的年份：%v", directory, shown.Year)
	}
}

// requireInbox 要求待处理里恰好是这些专辑和原因，以目录为键。
func (f *isolationFixture) requireInbox(t *testing.T, want map[string]string) {
	t.Helper()
	expected := map[string]string{}
	for directory, reason := range want {
		release, _ := f.album(t, directory)
		expected[release] = reason
	}
	if got := f.inbox(t); !maps.Equal(got, expected) {
		t.Errorf("待处理里有 %v，期望 %v（%v）", got, expected, want)
	}
}

// requireNoConflicts 要求到现在为止没有一张专辑记过冲突，冲突列表也是空的。
func (f *isolationFixture) requireNoConflicts(t *testing.T) {
	t.Helper()
	if seen := programString(t, f.application, `SELECT coalesce(string_agg(DISTINCT r.relative_directory||' '||c.origin,'，'),'') FROM seen_conflicts c LEFT JOIN releases r ON r.id=c.release_id`); seen != "" {
		t.Errorf("途中记过冲突：%s", seen)
	}
	var list struct{ Pagination struct{ Total int } }
	getJSON(t, f.application, &f.admin, curationBase+"/conflicts?state=open", &list)
	if list.Pagination.Total != 0 {
		t.Errorf("冲突列表有 %d 张", list.Pagination.Total)
	}
}

// 11 首能读、1 首读不了：先按 11 首认到少一首的版本，修好文件后自动换到 12 首的版本，标识和收藏不变。
func TestPostgreSQLUnreadableTrackThenRepaired(t *testing.T) {
	t.Parallel()
	f := newIsolationFixture(t)
	const album = "缺一首的专辑"
	songs := songList("组曲", 12, 180)
	editions := f.upstream.editions(album, songs[:11], songs)
	for i, song := range songs[:11] {
		f.song(t, album, i+1, song)
	}
	f.place(t, album, 12, func(path string) { requireCurationOK(t, os.WriteFile(path, []byte("fLaC"), 0o644)) })
	f.scan(t)
	b3RequireCount(t, f.application, 1, `SELECT count(DISTINCT relative_path) FROM scan_diagnostics WHERE kind='parse_failure'`)
	f.requireMatched(t, album, editions[0])
	f.requireInbox(t, nil)
	release, group := f.album(t, album)
	tracks := f.tracks(t, album)
	if len(tracks) != 11 {
		t.Fatalf("读得了的曲目有 %d 首，期望 11 首", len(tracks))
	}
	favorites := []string{favoritesURL + "/albums/" + group, favoritesURL + "/tracks/" + tracks[4]}
	for _, path := range favorites {
		requireStewardAPIStatus(t, f.application.request(t, http.MethodPut, path, nil, &f.admin, nil), http.StatusOK)
	}
	rating := f.application.request(t, http.MethodPut, ratingsURL+"/albums/"+group, map[string]int{"rating": 4}, &f.admin, nil)
	requireStewardAPIStatus(t, rating, http.StatusOK)

	f.song(t, album, 12, songs[11])
	f.scan(t)
	f.requireMatched(t, album, editions[1])
	f.requireInbox(t, nil)
	f.requireNoConflicts(t)
	if gotRelease, gotGroup := f.album(t, album); gotRelease != release || gotGroup != group {
		t.Errorf("专辑标识从 %s、%s 变为 %s、%s", release, group, gotRelease, gotGroup)
	}
	if got := f.tracks(t, album); len(got) != 12 || !slices.Equal(got[:11], tracks) {
		t.Errorf("原有曲目的标识变了：%v，原来是 %v", got, tracks)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM favorite_albums WHERE user_id=$1 AND group_id=$2`, f.admin.id, group)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM favorite_tracks WHERE user_id=$1 AND track_id=$2`, f.admin.id, tracks[4])
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM rating_albums WHERE user_id=$1 AND group_id=$2 AND rating=4`, f.admin.id, group)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_suppressions`)
}

// 有问题的专辑只影响自己：同一批的其他专辑照常匹配，“已定的也重来”照常走完，走完后可以手工修改。
func TestPostgreSQLMixedBatchIsolatesFailures(t *testing.T) {
	t.Parallel()
	f := newIsolationFixture(t)
	const failing, huge = "一直出错的专辑", "超大曲号的专辑"
	f.upstream.failing = failing
	want := map[string]string{} // 目录对应的外部编号
	add := func(title string, tagged bool, extra ...any) mergedAlbum {
		a := f.upstream.add(title, extra...)
		want[title] = a.release
		for track := 1; track <= 2; track++ {
			var tags []string
			if tagged {
				tags = append(tags, "MUSICBRAINZ_ALBUMID="+want[title])
			}
			if title == huge && track == 2 {
				tags = append(tags, "TRACKNUMBER=99999999999")
			}
			f.song(t, title, track, isolationSong{fmt.Sprintf("合成曲%d", track), 240}, tags...)
		}
		return a
	}
	const merged = "编号已合并的专辑"
	add(merged, true)
	f.upstream.merge("release", want[merged])
	add("附带空介质的专辑", true, map[string]any{"position": 2, "format": "DVD-Video", "track-count": 0})
	add(failing, false)
	delete(want, failing)
	add(huge, false)
	for i := range 4 {
		add(fmt.Sprintf("正常专辑%d", i+1), i%2 == 0)
	}
	f.scan(t)
	failed, _ := f.album(t, failing)
	requireBatch := func(t *testing.T) {
		t.Helper()
		for directory, external := range want {
			f.requireMatched(t, directory, external)
		}
		f.requireNoConflicts(t)
	}
	// settle 每次推进 10 分钟，直到一直出错的那张用完三次机会，返回这期间请求它的次数。
	settle := func(t *testing.T) int {
		t.Helper()
		before := f.upstream.failureCount()
		for range 12 {
			if countRows(t, f.application, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1
				AND status='query_error' AND NOT needs_work AND redo_requested_at IS NULL`, failed) == 1 {
				return f.upstream.failureCount() - before
			}
			f.clock.advance(t, 10*time.Minute)
		}
		t.Fatalf("一直出错的专辑没有停在查询出错：%+v", b3WorkState(t, f.application, "release", failed))
		return 0
	}
	requireListed := func(t *testing.T) time.Time {
		t.Helper()
		f.requireInbox(t, map[string]string{failing: "query_error"})
		state := b3WorkState(t, f.application, "release", failed)
		if state.NextAttemptAt == nil {
			t.Fatalf("查询出错缺少下次自动重试的时间：%+v", state)
		}
		return *state.NextAttemptAt
	}

	t.Run("一起入库", func(t *testing.T) {
		requireBatch(t) // 出错的那张还没用完三次机会，其他专辑已经认完
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM releases WHERE id=$1 AND curation_confirmed`, failed)
		settle(t)
		if n := f.upstream.failureCount(); n != 3 {
			t.Errorf("用完三次机会时请求了 %d 次", n)
		}
		retryAt := requireListed(t)
		now := f.clock.options().Now()
		if left := retryAt.Sub(now); left <= 23*time.Hour || left > 24*time.Hour {
			t.Errorf("应在 24 小时后自动重试，实际还差 %v", left)
		}
		f.clock.advance(t, retryAt.Sub(now)-time.Minute)
		if n := f.upstream.failureCount(); n != 3 {
			t.Errorf("没到时间就重试，累计请求 %d 次", n)
		}
		f.clock.advance(t, time.Minute)
		if n := f.upstream.failureCount(); n != 4 {
			t.Errorf("24 小时后应自动再试一次，累计请求 %d 次", n)
		}
		if next := requireListed(t); !next.Equal(retryAt.Add(24 * time.Hour)) {
			t.Errorf("再失败后下次重试在 %v，期望 %v", next, retryAt.Add(24*time.Hour))
		}
		requireBatch(t)
	})
	if t.Failed() {
		t.FailNow()
	}

	t.Run("已定的也重来", func(t *testing.T) {
		owners := map[string]string{}
		for directory := range want {
			release, _ := f.album(t, directory)
			owners[directory] = programString(t, f.application, `SELECT operation_id FROM external_links WHERE object_type='release' AND object_id=$1`, release)
		}
		run := startRedoRun(t, f.curationFixture, apicontract.RedoSettled, uuid.New())
		// 程序时钟已比数据库快一天多，扫描结束后不必再推进就算整理完一轮，直接到查询。
		waitRedoProgress(t, f.curationFixture, run.ID, "running", "query", nil)
		if n := settle(t); n != 3 {
			t.Errorf("重做期间请求了出错的专辑 %d 次，期望 3 次", n)
		}
		requireRedoDone(t, f.curationFixture, run.ID, "corrections", "judgement")
		requireBatch(t)
		requireListed(t)
		for directory, owner := range owners {
			release, _ := f.album(t, directory)
			b3RequireCount(t, f.application, 0, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1 AND operation_id=$2`, release, owner)
		}
		for _, directory := range []string{"正常专辑1", huge, failing} {
			release, _ := f.album(t, directory)
			requireStewardAPIStatus(t, freshReleaseEdit(t, f.curationFixture, release, directory+"（手工改名）"), http.StatusOK)
			var shown struct{ Title string }
			getJSON(t, f.application, &f.admin, "/api/v1/releases/"+release, &shown)
			if shown.Title != directory+"（手工改名）" {
				t.Errorf("手工改名后显示 %q", shown.Title)
			}
		}
	})
}

// 程序对应好的专辑整批换成曲目数不同的文件：撤回旧对应，换到合适的版本，不停在冲突。
func TestPostgreSQLReplacedFilesMoveToFittingEdition(t *testing.T) {
	t.Parallel()
	f := newIsolationFixture(t)
	const renewed, renumbered = "全部换新的专辑", "旧歌改号的专辑"
	old, fresh := songList("旧曲", 6, 180), songList("新曲", 4, 300)
	kept := append([]isolationSong{old[5]}, fresh[1:]...)
	editions := map[string][]string{renewed: f.upstream.editions(renewed, old, fresh), renumbered: f.upstream.editions(renumbered, old, kept)}
	for album := range editions {
		for i, song := range old {
			f.song(t, album, i+1, song)
		}
	}
	f.scan(t)
	owners, before := map[string]string{}, map[string][]string{}
	for album, ids := range editions {
		f.requireMatched(t, album, ids[0])
		release, _ := f.album(t, album)
		owners[album] = programString(t, f.application, `SELECT operation_id FROM external_links WHERE object_type='release' AND object_id=$1`, release)
		before[album] = f.tracks(t, album)
	}

	// 原来的末首改成第一首，占了它的文件名，扫描收尾时清掉原来的第一首。
	f.song(t, renumbered, 1, old[5])
	f.song(t, renewed, 1, fresh[0])
	for album := range editions {
		for number := 2; number <= 4; number++ {
			f.song(t, album, number, fresh[number-1])
		}
		for number := 5; number <= 6; number++ {
			requireCurationOK(t, os.Remove(filepath.Join(f.application.allowedRoot, album, fmt.Sprintf("%02d.flac", number))))
		}
	}
	f.scan(t)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM tracks WHERE id=$1`, before[renumbered][0])
	for album, ids := range editions {
		f.requireMatched(t, album, ids[1])
		if n := len(f.tracks(t, album)); n != 4 {
			t.Errorf("%s 换文件后有 %d 首在场曲目，期望 4 首", album, n)
		}
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, owners[album])
		b3RequireCount(t, f.application, 0, `SELECT count(*) FROM external_links WHERE operation_id=$1`, owners[album])
	}
	// 少掉的歌照常提示缺失，除此之外没有要处理的。改号的那张末首还在，第一首已清掉，只缺第五首。
	f.requireInbox(t, map[string]string{renewed: "缺 2 首", renumbered: "缺 1 首"})
	f.requireNoConflicts(t)
}
