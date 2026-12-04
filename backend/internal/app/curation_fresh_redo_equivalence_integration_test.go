package app

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/coverartarchive"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

func writeFreshRedoTrack(t *testing.T, path string, fingerprint byte, seconds int, tags ...string) {
	t.Helper()
	data := parsertest.FLACWithAudio(t, [16]byte{fingerprint}, bytes.Repeat([]byte{fingerprint}, 64), tags...)
	// STREAMINFO 的低 36 位是总采样数，与合成外部目录的曲目时长一致。
	const sampleCountMask = (1 << 36) - 1
	packed := binary.BigEndian.Uint64(data[18:26])
	binary.BigEndian.PutUint64(data[18:26], packed&^sampleCountMask|uint64(seconds*parsertest.FLACSampleRate))
	requireCurationOK(t, os.MkdirAll(filepath.Dir(path), 0o755))
	requireCurationOK(t, os.WriteFile(path, data, 0o644))
}

func TestPostgreSQLFreshRedoPluginDoesNotWaitForMusicBrainz(t *testing.T) {
	builtin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/musicbrainz/") {
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
	})
	mock := &identificationUpstream{builtin: builtin, groups: []string{"group-a"}, pageSize: len(identSongs)}
	p := newPluginProgramFixture(t, mock, withPausedScanTimers, redoTestBackup(t),
		WithCurationSources(sources.Options{Limiter: sources.NewLimiter(0, nil, nil)}, coverartarchive.Options{}, sources.Options{}))
	p.mock = mock
	p.addPlugin(t, identFirst, "1.0.0")
	app := p.integrationTestApplication
	f := &curationFixture{operationsEnvironment: &operationsEnvironment{groupEnvironment: &groupEnvironment{
		application: app, admin: p.admin, rootID: p.root,
	}}, writer: curation.NewWriter(app.database, app.dataDirectory, nil)}
	dir := redoAlbumDirectory(0)
	for i, title := range identSongs {
		file := filepath.Join(app.allowedRoot, dir, fmt.Sprintf("%02d.flac", i+1))
		writeFreshRedoTrack(t, file, byte(101+i), 180+i, "ALBUM="+identTitle, "ARTIST="+identArtist, "ALBUMARTIST="+identArtist,
			"TITLE="+title, fmt.Sprintf("TRACKNUMBER=%d", i+1))
	}
	scanAndConfirmCuration(t, app, &p.admin)
	id := programString(t, app, `SELECT id FROM releases WHERE relative_directory=$1`, dir)
	advanceAfterScan := func() {
		t.Helper()
		var finished time.Time
		requireCurationOK(t, app.database.QueryRowContext(t.Context(), `SELECT max(finished_at) FROM scan_runs`).Scan(&finished))
		p.clock.now.Store(finished.UnixNano())
		p.clock.advance(t, time.Second)
	}
	advanceAfterScan()
	p.result(t, id, identFirst, "matched")
	p.enable(t, "musicbrainz", true)
	// 全新重做保留来源 HTTP 缓存，清除该插件的夹具缓存以观察重查请求。
	cacheDirs, err := filepath.Glob(filepath.Join(app.dataDirectory, "sources", "cache", identFirst+".*"))
	requireCurationOK(t, err)
	if len(cacheDirs) == 0 {
		t.Fatal("未生成插件 HTTP 缓存夹具")
	}
	for _, dir := range cacheDirs {
		requireCurationOK(t, os.RemoveAll(dir))
	}
	mock.mu.Lock()
	mock.calls = nil
	mock.mu.Unlock()

	run := startRedoRun(t, f, apicontract.RedoSettled, uuid.New())
	waitRedoProgress(t, f, run.ID, "running", "scan", func(*apicontract.RedoRun) bool {
		return countRows(t, app, `SELECT count(*) FROM curation_redo_runs WHERE id=$1 AND scan_id IS NOT NULL`, run.ID) == 1
	})
	if got := waitForScanToFinish(t, app, redoScanID(t, f, run)); got != "succeeded" {
		t.Fatalf("重扫状态 = %q，期望 succeeded", got)
	}
	advanceAfterScan()
	waitRedoProgress(t, f, run.ID, "running", "query", nil)
	p.clock.advance(t, time.Second)
	p.result(t, id, identFirst, "matched")
	p.wantCalls(t, identFirst+"/by-name", identFirst+"/tracks")
	mb := b3WorkState(t, app, "release", id)
	if mb.Status != "try_later" || mb.RedoRequestedAt == nil || mb.NextAttemptAt == nil || !mb.NextAttemptAt.After(p.clock.options().Now()) {
		t.Fatalf("插件重查完成时 MB 仍应等待重试，实际 %+v", mb)
	}
	p.count(t, 0, `SELECT count(*) FROM curation_work_states WHERE subject='plugin_release' AND target_id=$1 AND redo_requested_at IS NOT NULL`, id)
	cancelRedoRun(t, f, run.ID)
}

func newFreshRedoLibrary(t *testing.T, logs *c9Buffer) *redoStageFixture {
	t.Helper()
	mock, err := upstreammock.New(upstreammock.Options{})
	requireCurationOK(t, err)
	server := httptest.NewServer(mock)
	t.Cleanup(server.Close)
	app := newConfiguredIntegrationTestApplication(t, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelError})),
		config.Server{UpstreamMockURL: server.URL}, withPausedScanTimers, redoTestBackup(t),
		WithCurationSources(sources.Options{Limiter: sources.NewLimiter(0, nil, nil)},
			coverartarchive.Options{}, sources.Options{}),
		WithCurationProgram(true, program.Options{PollInterval: 100 * time.Millisecond, ScanInterval: 100 * time.Millisecond, FullPassInterval: 2 * time.Second}))
	admin := app.createUser(t, "admin")
	root := b3Root(t, app)
	f := &curationFixture{operationsEnvironment: &operationsEnvironment{groupEnvironment: &groupEnvironment{
		application: app, admin: admin, rootID: root,
	}}, writer: curation.NewWriter(app.database, app.dataDirectory, nil)}
	for _, source := range []string{"coverartarchive", "lrclib"} {
		requireStewardAPIStatus(t, app.request(t, http.MethodPut, curationBase+"/sources/"+source, map[string]bool{"enabled": false}, &admin, nil), 200)
	}
	// 第一张命中已有 MusicBrainz 合成目录，另外两张提供结构和未匹配场景。
	for i, album := range []struct {
		title, artist string
		songs         []string
	}{
		{"潮线以北", "纸屿", []string{"潮汐信箱", "细雨码头"}},
		{"合成云层", "北岸组合", []string{"第一片云", "第二片云"}},
		{"合成海岸", "堤边组合", []string{"第一段浪", "第二段浪"}},
	} {
		for j, song := range album.songs {
			tags := []string{"ALBUM=" + album.title, "ARTIST=" + album.artist, "ALBUMARTIST=" + album.artist,
				"TITLE=" + song, fmt.Sprintf("TRACKNUMBER=%d", j+1)}
			if i == 0 {
				tags = append(tags, "MUSICBRAINZ_ALBUMID=30000000-0000-4000-8000-000000000001")
			}
			writeFreshRedoTrack(t, filepath.Join(app.allowedRoot, redoAlbumDirectory(i), fmt.Sprintf("%02d.flac", j+1)),
				byte(51+i*2+j), []int{180, 192}[j], tags...)
		}
	}
	scanAndConfirmCuration(t, app, &admin)
	f.enable(t)
	stage := &redoStageFixture{schedulerFixture: &schedulerFixture{curationFixture: f}}
	for i := range 3 {
		stage.releases = append(stage.releases, programString(t, app, `SELECT id FROM releases WHERE relative_directory=$1`, redoAlbumDirectory(i)))
	}
	for deadline := time.Now().Add(20 * time.Second); ; {
		if countRows(t, app, `SELECT count(*) FROM curation_release_match_results WHERE source='musicbrainz'
			AND status=CASE WHEN release_id=$1 THEN 'matched' ELSE 'unmatched' END`, stage.releases[0]) == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("首次添加未完成一张匹配与两张未匹配的整理")
		}
		time.Sleep(50 * time.Millisecond)
	}
	publishSearch(t, app)
	for deadline := time.Now().Add(20 * time.Second); ; {
		var progress curation.Progress
		getJSON(t, app, &admin, curationBase+"/progress", &progress)
		if progress.LastPassFinishedAt != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Logf("首次添加的后端错误日志：%s", logs.text())
			logFreshRedoQueue(t, f, progress)
			t.Fatal("首次添加尚未完成程序整理的一轮")
		}
		time.Sleep(100 * time.Millisecond)
	}
	return stage
}

func logFreshRedoQueue(t *testing.T, f *curationFixture, progress curation.Progress) {
	t.Helper()
	t.Logf("程序状态=%s，最后完成整理=%v，队列=%+v", progress.State, progress.LastPassFinishedAt, progress.Queues)
	t.Logf("仍有工作的状态行：%s", programString(t, f.application, `SELECT coalesce(jsonb_agg(jsonb_build_object(
		'subject',s.subject,'target',s.target_id,'directory',r.relative_directory,'status',s.status,'needs_work',s.needs_work,
		'generation',s.generation,'attempts',s.attempts,'next_attempt_at',s.next_attempt_at,
		'redo_requested_at',s.redo_requested_at,'result',s.result) ORDER BY s.subject,s.target_id),'[]')::text
		FROM curation_work_states s LEFT JOIN releases r ON r.id=s.queue_release_id
		WHERE s.needs_work OR s.redo_requested_at IS NOT NULL OR s.status='try_later'`))
}

func logFreshRedoMatchReceipts(t *testing.T, f *curationFixture, releases []string) {
	t.Helper()
	for _, id := range releases {
		key := curation.DerivedKey(id, fmt.Sprintf("roomusic/curation/release/%d/1/links", program.MatchRuleVersion))
		t.Logf("首代匹配写入凭据（发行 %s）：%s", id, programString(t, f.application, `SELECT coalesce(jsonb_agg(jsonb_build_object(
			'operation',o.id,'key',o.idempotency_key,'response',o.response,
			'reverted_by',(SELECT id FROM operations WHERE reverts_operation_id=o.id),
			'current_links',(SELECT count(*) FROM external_links l WHERE l.operation_id=o.id)))::text,'[]')
			FROM operations o WHERE o.actor_id=$1 AND o.idempotency_key=$2`, f.admin.id, key))
	}
}

func freshRedoSnapshot(t *testing.T, app *integrationTestApplication) string {
	t.Helper()
	return programString(t, app, `WITH visible AS (
		SELECT r.id,r.relative_directory dir,r.group_id,e.title,e.album_artist,e.year,e.label
		FROM releases r JOIN release_effective e ON e.id=r.id WHERE EXISTS (
			SELECT FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=r.id AND t.source_status='present')
	), tracks AS (
		SELECT v.dir,t.position,t.relative_path,t.title,t.artist,t.id,v.id release_id
		FROM visible v JOIN media m ON m.release_id=v.id JOIN track_effective t ON t.medium_id=m.id
		WHERE t.source_status='present'
	)
	SELECT jsonb_build_object(
		'releases',(SELECT jsonb_agg(jsonb_build_array(v.dir,v.title,v.album_artist,v.year,v.label,
		 (SELECT array_agg(member.dir ORDER BY member.dir) FROM visible member WHERE member.group_id=v.group_id),
		 (SELECT d.dir FROM release_groups g JOIN visible d ON d.id=g.default_release_id WHERE g.id=v.group_id)) ORDER BY v.dir) FROM visible v),
		'tracks',(SELECT jsonb_agg(jsonb_build_array(relative_path,position,title,artist) ORDER BY relative_path) FROM tracks),
		'artist_credits',(SELECT jsonb_agg(jsonb_build_array(v.dir,t.relative_path,c.role,c.position,n.spelling,p.effective_display_name)
		 ORDER BY v.dir,t.relative_path,c.role,c.position,n.spelling,p.effective_display_name)
		 FROM visible v JOIN artist_effective_credits c ON c.release_id=v.id JOIN artist_names n ON n.id=c.name_id
		 JOIN artist_profiles p ON p.artist_id=c.artist_id LEFT JOIN tracks t ON t.id=c.track_id),
		'links',(SELECT jsonb_agg(jsonb_build_array(l.object_type,l.source,l.external_id,v.dir,t.relative_path,p.effective_display_name)
		 ORDER BY l.object_type,l.source,l.external_id,v.dir,t.relative_path,p.effective_display_name)
		 FROM external_links l LEFT JOIN visible v ON l.object_type='release' AND v.id=l.object_id
		 LEFT JOIN tracks t ON l.object_type='track' AND t.id=l.object_id
		 LEFT JOIN artist_profiles p ON l.object_type='artist' AND p.artist_id=l.object_id),
		'results',(SELECT jsonb_agg(jsonb_build_array(v.dir,m.source,m.status,m.reason) ORDER BY v.dir,m.source)
		 FROM curation_release_match_results m JOIN visible v ON v.id=m.release_id),
		'pending',(SELECT jsonb_agg(jsonb_build_array(v.dir,p.kind,p.status,p.resolution) ORDER BY v.dir,p.kind,p.status,p.resolution)
		 FROM curation_pending_items p LEFT JOIN visible v ON v.id=p.target_id),
		'suppressions',(SELECT count(*) FROM curation_suppressions)
	)::text`)
}

func TestPostgreSQLFreshRedoMatchesInitialImport(t *testing.T) {
	logs := &c9Buffer{}
	initial := newFreshRedoLibrary(t, &c9Buffer{})
	dirty := newFreshRedoLibrary(t, logs)
	f, app := dirty.curationFixture, dirty.application
	a, b, c := dirty.releases[0], dirty.releases[1], dirty.releases[2]
	requireStewardAPIStatus(t, freshReleaseEdit(t, f, b, "人工专辑标题"), 200)
	track, _ := externalTrack(t, app, b)
	var revision int
	requireCurationOK(t, app.database.QueryRowContext(t.Context(), `SELECT edit_revision FROM tracks WHERE id=$1`, track).Scan(&revision))
	requireStewardAPIStatus(t, app.request(t, http.MethodPatch, trackCorrectionPath(track),
		correctionBody(revision, map[string]any{"title": setChange("人工曲目标题")}), &f.admin, idempotencyHeader(uuid.New())), 200)

	// 旧发行只有缺失曲目与人工值，认领后再将它的新发行并入另一张。
	old, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: "认领前的旧发行", artist: "堤边组合", tracks: []string{"present"}})
	requireStewardAPIStatus(t, freshReleaseEdit(t, f, old, "认领带来的人工值"), 200)
	mustExec(t, app, `UPDATE tracks SET source_status='missing' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, old)
	var claim map[string]any
	getJSON(t, app, &f.admin, claimPreviewPath(c, old), &claim)
	requireStewardAPIStatus(t, redoPost(t, f, claimPath(c), uuid.New(), claimBody(int64(claim["revision"].(float64)),
		int64(claim["source_revision"].(float64)), old, claim["token"].(string))), 200)

	artists := &artistSamples{t: t, app: app, admin: f.admin}
	artist := func(name string) string {
		t.Helper()
		return programString(t, app, `SELECT artist_id FROM artist_profiles WHERE effective_display_name=$1`, name)
	}
	lead, source := artist("北岸组合"), artist("堤边组合")
	path := "/api/v1/artists/" + lead
	item := seedVerificationCandidate(t, app, a, "verify_artist_merge", "shelved", "", curation.VerificationCandidate{
		ReleaseID: a, ArtistA: lead, ArtistB: source, Before: "北岸组合", After: "堤边组合",
	}, time.Now())
	requireStewardAPIStatus(t, postVerificationDecision(t, f, item, uuid.New(), "different", "人工否定合成艺人对"), 200)
	aliasCommand(artists, http.MethodPost, path+"/merge", map[string]any{
		"expected_revision": artists.revision(lead), "source_artist_id": source, "source_expected_revision": artists.revision(source),
	}, uuid.New())
	split := map[string]any{"mode": "aliases", "name_key_ids": []string{artists.key(source)}}
	split["basis"] = aliasCommand(artists, http.MethodPost, path+"/split-preview", split, uuid.New())["basis"]
	split["expected_revision"] = artists.revision(lead)
	split["target"] = map[string]string{"kind": "new", "display_name": "人工拆出的艺人"}
	aliasCommand(artists, http.MethodPost, path+"/split", split, uuid.New())
	aliasCommand(artists, http.MethodPost, path+"/aliases", map[string]any{"expected_revision": artists.revision(lead), "name": "人工艺人别名"}, uuid.New())
	aliasCommand(artists, http.MethodPatch, path+"/name", map[string]any{"expected_revision": artists.revision(lead), "mode": "set", "name": "人工艺人名"}, uuid.New())

	digest := programString(t, app, `SELECT curation_release_file_digest($1)`, b)
	requireStewardAPIStatus(t, redoPost(t, f, curationBase+"/releases/"+b+"/match-dismissal", uuid.New(), map[string]string{
		"source": "musicbrainz", "file_digest": digest, "reason": "人工忽略未匹配的合成发行",
	}), 200)
	auto := f.apply(t, c, "synthetic", "", map[string]any{"year": 2040})
	f.undo(t, auto)
	if countRows(t, app, `SELECT count(*) FROM curation_suppressions`) == 0 {
		t.Fatal("应在重做前通过普通撤销写入抑制")
	}
	personal := seedFreshPersonal(t, f, b, c, track)

	mergePath := "/api/v1/releases/" + b + "/merge"
	var merge map[string]any
	getJSON(t, app, &f.admin, mergePath+"-preview?source="+c, &merge)
	requireStewardAPIStatus(t, redoPost(t, f, mergePath, uuid.New(), map[string]any{"source_release_id": c, "token": merge["token"]}), 200)
	if got := freshRedoSnapshot(t, app); got == freshRedoSnapshot(t, initial.application) {
		t.Fatal("人工操作没有改变待比较的整理结果")
	}
	run := startRedoRun(t, f, apicontract.RedoSettled, uuid.New())
	waitRedoProgress(t, f, run.ID, "running", "scan", nil)
	personal()
	defer func() {
		if t.Failed() {
			t.Logf("全新重做的后端错误日志：%s", logs.text())
			var progress curation.Progress
			getJSON(t, app, &f.admin, curationBase+"/progress", &progress)
			logFreshRedoQueue(t, f, progress)
			logFreshRedoMatchReceipts(t, f, dirty.releases)
			t.Logf("扫描=%s",
				programString(t, app, `SELECT coalesce((SELECT row_to_json(s)::text FROM scan_runs s WHERE s.id=r.scan_id),'未启动') FROM curation_redo_runs r WHERE r.id=$1`, run.ID))
		}
	}()
	done := requireRedoDone(t, f, run.ID, "corrections", "judgement")
	requireFreshSplitFailures(t, done, 1)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_release_match_results m
		JOIN operations o ON o.id=m.match_operation_id JOIN curation_redo_runs r ON r.id=$1
		WHERE m.release_id=$2 AND m.source='musicbrainz' AND m.status='matched'
		AND o.created_at>(r.reset->>'swept_through')::timestamptz`, run.ID, a)
	publishSearch(t, app)
	if got, want := freshRedoSnapshot(t, app), freshRedoSnapshot(t, initial.application); got != want {
		t.Errorf("全新重做后整理结果 = %s\n首次添加整理结果 = %s", got, want)
	}
	personal()
}

func seedFreshPersonal(t *testing.T, f *curationFixture, a, b, track string) func() {
	t.Helper()
	app := f.application
	group := func(id string) string {
		t.Helper()
		return programString(t, app, `SELECT group_id FROM releases WHERE id=$1`, id)
	}
	groups := []string{group(a), group(b)}
	for i, id := range groups {
		requireStewardAPIStatus(t, app.request(t, http.MethodPut, favoritesURL+"/albums/"+id, nil, &f.admin, nil), 200)
		requireStewardAPIStatus(t, app.request(t, http.MethodPut, ratingsURL+"/albums/"+id, map[string]int{"rating": 3 + i}, &f.admin, nil), 200)
	}
	requireStewardAPIStatus(t, app.request(t, http.MethodPut, favoritesURL+"/tracks/"+track, nil, &f.admin, nil), 200)
	requireStewardAPIStatus(t, app.request(t, http.MethodPut, ratingsURL+"/tracks/"+track, map[string]int{"rating": 5}, &f.admin, nil), 200)
	(&personalFixture{t: t, app: app, user: f.admin}).create("全新重做保留的合成歌单", []string{track})
	mustExec(t, app, `INSERT INTO play_history(user_id,track_id,idempotency_key,played_seconds,played_at,started_at)
		VALUES($1,$2,gen_random_uuid(),120,now(),now()-interval '120 seconds')`, f.admin.id, track)
	return func() {
		t.Helper()
		for table, n := range map[string]int{"favorite_albums": 2, "rating_albums": 2, "favorite_tracks": 1,
			"rating_tracks": 1, "personal_playlists": 1, "personal_playlist_items": 1, "play_history": 1} {
			b3RequireCount(t, app, n, `SELECT count(*) FROM `+table)
		}
		for i, id := range []string{group(a), group(b)} {
			b3RequireCount(t, app, 1, `SELECT count(*) FROM favorite_albums WHERE group_id=$1 AND user_id=$2`, id, f.admin.id)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM rating_albums WHERE group_id=$1 AND user_id=$2 AND rating=$3`, id, f.admin.id, 3+i)
		}
	}
}
