package app

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

// mergedUpstream 按 MusicBrainz 的真实做法处理合并：旧编号回 301，正文是现用条目。没有登记的请求都按查不到回答。
type mergedUpstream struct {
	mu      sync.Mutex
	entries map[string]map[string]any
	moved   map[string]string
	reads   map[string]int
	missing http.Handler
}

func newMergedUpstream(t *testing.T) *mergedUpstream {
	t.Helper()
	mock, err := upstreammock.New(upstreammock.Options{Scenarios: map[string]string{"musicbrainz": "not_found"}})
	requireCurationOK(t, err)
	return &mergedUpstream{entries: map[string]map[string]any{}, moved: map[string]string{}, reads: map[string]int{}, missing: mock}
}

func (u *mergedUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/mb/")
	u.mu.Lock()
	target, moved := u.moved[path]
	u.reads[path]++
	entry := u.entries[path]
	var found []any
	if path == "release" {
		for _, key := range slices.Sorted(maps.Keys(u.entries)) {
			title, _ := u.entries[key]["title"].(string)
			if strings.HasPrefix(key, "release/") && strings.Contains(r.URL.Query().Get("query"), title) {
				found = append(found, u.entries[key])
			}
		}
	}
	u.mu.Unlock()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	switch {
	case moved:
		kind, _, _ := strings.Cut(path, "/")
		w.Header().Set("Location", "/mb/"+kind+"/"+target+"?"+r.URL.RawQuery)
		w.WriteHeader(http.StatusMovedPermanently)
	case entry != nil:
		_ = json.NewEncoder(w).Encode(entry)
	case len(found) > 0:
		_ = json.NewEncoder(w).Encode(map[string]any{"count": len(found), "offset": 0, "releases": found})
	default:
		r.URL.Path = "/musicbrainz/ws/2/" + path
		u.missing.ServeHTTP(w, r)
	}
}

// merge 把一个实体并入新编号，旧编号从此只会跳转。
func (u *mergedUpstream) merge(kind, old string) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	current := uuid.New()
	if entry := u.entries[kind+"/"+old]; entry != nil {
		entry = maps.Clone(entry)
		entry["id"] = current
		u.entries[kind+"/"+current] = entry
		delete(u.entries, kind+"/"+old)
	}
	u.moved[kind+"/"+old] = current
	return current
}

func (u *mergedUpstream) readCount(path string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.reads[path]
}

type mergedAlbum struct{ release, group, artist, title string }

func (a mergedAlbum) recording(n int) string { return fmt.Sprintf("%s%02d", a.release[:34], n) }

// add 登记一张两首歌的发行及其发行组、艺人。艺人有一个别名。
func (u *mergedUpstream) add(title string, extra ...any) mergedAlbum {
	a := mergedAlbum{uuid.New(), uuid.New(), uuid.New(), title}
	name := title + "艺人"
	artist := map[string]any{"id": a.artist, "name": name, "sort-name": name, "aliases": []any{map[string]any{"name": title + "别名"}}}
	credit := []any{map[string]any{"name": name, "artist": artist}}
	var tracks []any
	for i := 1; i <= 2; i++ {
		song := fmt.Sprintf("合成曲%d", i)
		tracks = append(tracks, map[string]any{"id": uuid.New(), "position": i, "number": fmt.Sprint(i), "title": song, "length": 240000,
			"recording": map[string]any{"id": a.recording(i), "title": song, "length": 240000}})
	}
	group := map[string]any{"id": a.group, "title": title, "primary-type": "Album", "first-release-date": "2020-01-01", "artist-credit": credit}
	media := append([]any{map[string]any{"position": 1, "format": "CD", "track-count": 2, "tracks": tracks}}, extra...)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.entries["release/"+a.release] = map[string]any{"id": a.release, "title": title, "status": "Official", "date": "2020-01-01", "score": 100,
		"artist-credit": credit, "release-group": group, "media": media}
	details := maps.Clone(group)
	details["releases"] = []any{map[string]any{"id": a.release, "title": title, "media": []any{map[string]any{"position": 1, "track-count": 2}}}}
	u.entries["release-group/"+a.group] = details
	u.entries["artist/"+a.artist] = artist
	return a
}

type mergedFixture struct {
	*schedulerFixture
	upstream *mergedUpstream
	clock    *programClock
}

func newMergedFixture(t *testing.T) *mergedFixture {
	t.Helper()
	clock := newProgramClock()
	// 程序时钟贴近数据库时间，否则按数据库时间登记的待处理项一直不到期。
	clock.now.Store(time.Now().Add(-time.Minute).UnixNano())
	u := newMergedUpstream(t)
	f := newSchedulerFixtureWithSources(t, nil, u, withPausedScanTimers, WithCurationProgram(true, clock.options()))
	clock.wait(t)
	return &mergedFixture{f, u, clock}
}

func (f *mergedFixture) write(t *testing.T, a mergedAlbum, artist string, seed int, perTrack func(int) []string) {
	t.Helper()
	for track := 1; track <= 2; track++ {
		tags := []string{"ALBUM=" + a.title, "ARTIST=" + artist, "ALBUMARTIST=" + artist, fmt.Sprintf("TRACKNUMBER=%d", track), fmt.Sprintf("TITLE=合成曲%d", track)}
		writeSyntheticTrack(t, filepath.Join(f.application.allowedRoot, a.title, fmt.Sprintf("%02d.flac", track)), byte(10*seed+track), append(tags, perTrack(track)...)...)
	}
}

func (f *mergedFixture) releaseID(t *testing.T, a mergedAlbum) string {
	t.Helper()
	return programString(t, f.application, `SELECT id FROM releases WHERE relative_directory=$1`, a.title)
}

// requireSettled 要求每张专辑都已匹配到期望编号、没有失败记录，MusicBrainz 也没有被当成故障暂停。
func (f *mergedFixture) requireSettled(t *testing.T, want map[string]mergedAlbum) {
	t.Helper()
	defer func() {
		if t.Failed() {
			t.Logf("各专辑状态：%s", programString(t, f.application, `SELECT coalesce(jsonb_agg(jsonb_build_object('dir',r.relative_directory,'status',s.status,'needs',s.needs_work,'result',s.result))::text,'') FROM curation_work_states s JOIN releases r ON r.id=s.target_id WHERE s.subject='release'`))
		}
	}()
	for external, a := range want {
		id := f.releaseID(t, a)
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_work_states s JOIN external_links l ON l.object_type='release' AND l.object_id=s.target_id
 JOIN curation_release_match_results m ON m.release_id=s.target_id AND m.source='musicbrainz'
 WHERE s.subject='release' AND s.target_id=$1 AND s.status='matched' AND NOT s.needs_work AND s.retry_count=0 AND l.external_id=$2 AND m.status='matched'`, id, external)
	}
	f.requireNotPaused(t)
}

func (f *mergedFixture) requireNotPaused(t *testing.T) {
	t.Helper()
	// 假来源不提供封面和歌词，那两项会一直等来源恢复，与合并无关。
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_work_states WHERE status IN ('try_later','query_error')
 AND (subject='release' OR result->'retry'->>'source'='musicbrainz')`)
	var progress struct {
		Queues []struct {
			ID, State string
			Source    *string
		}
	}
	getJSON(t, f.application, &f.admin, curationBase+"/progress", &progress)
	if len(progress.Queues) == 0 {
		t.Fatal("进度应列出各条队列")
	}
	for _, q := range progress.Queues {
		if q.State == "paused" && q.Source != nil && *q.Source == "musicbrainz" {
			t.Fatalf("合并编号不应暂停来源：%+v", progress.Queues)
		}
	}
}

// matcher 按生产的组装方式另建一份核对入口，名称巡检与后台工作者互不等待。
func (f *mergedFixture) matcher(t *testing.T) *program.ModelMatcher {
	t.Helper()
	server := httptest.NewServer(f.upstream)
	t.Cleanup(server.Close)
	client := curationMusicBrainz{musicbrainz.New(sources.Options{BaseURL: server.URL + "/mb", NewClient: b3HTTPClient(server), Limiter: sources.NewLimiter(0, nil, nil)})}
	return program.NewModelMatcher(f.application.database, f.writer, curation.NewSources(f.application.database,
		curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Releases: client, Recordings: client, Artists: client}))
}

func (f *mergedFixture) owner(t *testing.T, id string) string {
	t.Helper()
	return programString(t, f.application, `SELECT operation_id FROM external_links WHERE object_type='release' AND object_id=$1`, id)
}

func (f *mergedFixture) clearCache(t *testing.T) {
	t.Helper()
	requireCurationOK(t, os.RemoveAll(filepath.Join(f.application.dataDirectory, "sources", "cache")))
}

// 四张专辑里有三张用到已合并的编号，一轮就全部认完，与它们排在前面还是后面无关。
func TestPostgreSQLMergedIdentifiersFinishInOneRound(t *testing.T) {
	for _, newest := range []bool{true, false} {
		t.Run(map[bool]string{true: "旧编号最新加入", false: "旧编号最早加入"}[newest], func(t *testing.T) {
			f := newMergedFixture(t)
			release, group, artist, plain := f.upstream.add("旧发行编号"), f.upstream.add("旧组和录音编号"), f.upstream.add("旧艺人编号"), f.upstream.add("普通专辑")
			oldRelease, oldGroup, oldRecording := uuid.New(), uuid.New(), uuid.New()
			f.upstream.moved["release/"+oldRelease] = release.release
			f.upstream.moved["release-group/"+oldGroup] = group.group
			f.upstream.moved["recording/"+oldRecording] = group.recording(1)
			f.upstream.merge("artist", artist.artist)
			album := func(id string) func(int) []string {
				return func(int) []string { return []string{"MUSICBRAINZ_ALBUMID=" + id} }
			}
			f.write(t, release, release.title+"艺人", 1, album(oldRelease))
			f.write(t, group, group.title+"艺人", 2, func(track int) []string {
				tags := []string{"MUSICBRAINZ_ALBUMID=" + group.release, "MUSICBRAINZ_RELEASEGROUPID=" + oldGroup}
				if track == 1 {
					tags = append(tags, "MUSICBRAINZ_TRACKID="+oldRecording)
				}
				return tags
			})
			// 本地写的是别名，要按艺人编号读详情才能确认是同一人。
			f.write(t, artist, artist.title+"别名", 3, album(artist.release))
			f.write(t, plain, plain.title+"艺人", 4, album(plain.release))
			scanAndConfirmCuration(t, f.application, &f.admin)
			mustExec(t, f.application, `UPDATE releases SET created_at=created_at+$1::interval WHERE relative_directory=$2`,
				map[bool]string{true: "1 hour", false: "-1 hour"}[newest], release.title)
			f.enable(t)
			f.clock.advance(t, time.Second)
			f.requireSettled(t, map[string]mergedAlbum{oldRelease: release, group.release: group, artist.release: artist, plain.release: plain})
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1
 AND accepted_differences @> ARRAY['group_tag_mismatch','recording_tag_mismatch']`, f.releaseID(t, group))
			if f.upstream.readCount("artist/"+artist.artist) == 0 {
				t.Fatal("应按旧艺人编号读过详情，用例才有意义")
			}
		})
	}
}

// 先正常对应、后来编号被合并：之后每一条会重新读取它的路线都要走完，对应保持不变，其他专辑照常。
func TestPostgreSQLLinkedReleaseMergedLater(t *testing.T) {
	f := newMergedFixture(t)
	app := f.application
	linked, plain := f.upstream.add("先对应后合并"), f.upstream.add("普通专辑")
	for i, a := range []mergedAlbum{linked, plain} {
		f.write(t, a, a.title+"艺人", i+1, func(int) []string { return []string{"MUSICBRAINZ_ALBUMID=" + a.release} })
	}
	scanAndConfirmCuration(t, app, &f.admin)
	f.enable(t)
	f.clock.advance(t, time.Second)
	want := map[string]mergedAlbum{linked.release: linked, plain.release: plain}
	f.requireSettled(t, want)
	id := f.releaseID(t, linked)
	owner := f.owner(t, id)
	current := f.upstream.merge("release", linked.release)
	f.upstream.merge("release-group", linked.group)

	matcher := f.matcher(t)
	for _, step := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"文件变化后核对已有对应", func(t *testing.T) {
			mustExec(t, app, `UPDATE tracks SET source_modified_at=now() WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, id)
			f.clock.advance(t, 6*time.Hour)
		}},
		{"版次存疑的专辑随规则升级复核", func(t *testing.T) {
			mustExec(t, app, `UPDATE curation_release_match_results SET multiple_editions=true WHERE release_id=$1`, id)
			mustExec(t, app, `UPDATE curation_work_states SET match_rule_version=match_rule_version-1,rule_version=rule_version-1 WHERE subject='release' AND target_id=$1`, id)
			f.clock.advance(t, 6*time.Hour)
		}},
		{"补全 MusicBrainz 字段", func(t *testing.T) {
			mustExec(t, app, `UPDATE curation_work_states SET result=result-'snapshot_fields_version' WHERE subject='release'`)
			n, err := f.writer.RetryCuration(t.Context(), f.admin.id, uuid.New(), "musicbrainz_fields")
			requireCurationOK(t, err)
			if n != 2 {
				t.Fatalf("应登记两张专辑，实际 %d", n)
			}
			f.clock.advance(t, time.Minute)
			b3RequireCount(t, app, 2, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND result->>'snapshot_fields_status'='done'
 AND (result->>'snapshot_fields_version')::integer=$1`, curation.SnapshotFieldsVersion)
		}},
		{"全部重新查询", func(t *testing.T) {
			requireStewardAPIStatus(t, app.request(t, http.MethodPost, curationBase+"/requery", map[string]string{"scope": apicontract.RequeryAll},
				&f.admin, idempotencyHeader(uuid.New())), http.StatusOK)
			f.clock.advance(t, time.Minute)
			b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_work_states WHERE redo_requested_at IS NOT NULL`)
		}},
		{"名称巡检", func(t *testing.T) {
			mustExec(t, app, `DELETE FROM curation_match_names WHERE release_id=$1`, id)
			requireCurationOK(t, matcher.RefreshMatchNames(t.Context(), id))
			b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_match_names WHERE release_id=$1 AND target_type='release' AND field='title' AND external_id=$2`, id, linked.release)
		}},
	} {
		t.Run(step.name, func(t *testing.T) {
			f.clearCache(t)
			before := f.upstream.readCount("release/" + linked.release)
			step.run(t)
			if f.upstream.readCount("release/"+linked.release) == before || f.upstream.readCount("release/"+current) == 0 {
				t.Fatal("这一步没有重新读取被合并的发行，用例没有测到")
			}
			f.requireSettled(t, want)
			if got := f.owner(t, id); got != owner {
				t.Fatalf("对应被撤回重写：原操作 %s，现在 %s", owner, got)
			}
		})
	}
}

// 只对应到发行组的专辑，组被合并后，补专辑类型照常完成，也不挡住别的专辑。
func TestPostgreSQLLinkedGroupMergedLater(t *testing.T) {
	f := newMergedFixture(t)
	app := f.application
	group, plain := f.upstream.add("组级专辑"), f.upstream.add("普通专辑")
	for i, a := range []mergedAlbum{group, plain} {
		f.write(t, a, a.title+"艺人", i+1, func(int) []string { return nil })
	}
	scanAndConfirmCuration(t, app, &f.admin)
	f.enable(t)
	id := f.releaseID(t, group)
	applied := curationCApplyLinks(t, f.curationFixture, curationCLinkRequest(id, "", curationCLink("release_group_match", id, group.group)))
	mustExec(t, app, `INSERT INTO curation_release_match_results(release_id,source,status,checked_at,multiple_editions,match_operation_id) VALUES($1,'musicbrainz','matched',now(),true,$2)`, id, applied.OperationID)
	entries, err := f.writer.LoadCurationEvidence(t.Context(), []string{id})
	requireCurationOK(t, err)
	e := entries[id]
	next := time.Now().Add(80 * 24 * time.Hour)
	requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, curation.WorkState{
		Subject: "release", TargetID: id, Status: "matched", RuleVersion: program.MatchRuleVersion, MatchRuleVersion: program.MatchRuleVersion, LocalRuleVersion: program.LocalRuleVersion,
		InputDigest: program.ReleaseDigest(e), IdentityDigest: program.IdentityDigest(e), GapDigest: program.GapDigest(e), FileDigest: e.FileDigest, Generation: 1, NextAttemptAt: &next,
		Result: json.RawMessage(fmt.Sprintf(`{"mode":"album","method":"search","level":"release_group","rule":"unique_group","external_group_id":%q,"conflicts":[],"artist_links":"done"}`, group.group)),
	}))
	current := f.upstream.merge("release-group", group.group)
	f.clock.advance(t, time.Second)
	if f.upstream.readCount("release-group/"+current) == 0 {
		t.Fatal("应跟着跳转读到现用的发行组")
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND status='matched' AND album_type_version=$2`, id, program.AlbumTypeRuleVersion)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM external_links WHERE object_type='release_group_match' AND object_id=$1 AND external_id=$2`, id, group.group)
	f.requireSettled(t, map[string]mergedAlbum{plain.release: plain})
	requireCurationOK(t, f.matcher(t).RefreshMatchNames(t.Context(), id))
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_match_names WHERE release_id=$1 AND mb_value=$2 AND external_id=$3`, id, group.title, group.group)
}

// 视频碟、下载卡没有曲表：详情里不带 tracks 键，专辑按音频碟照常认到。
func TestPostgreSQLReleaseWithTracklessMedium(t *testing.T) {
	f := newMergedFixture(t)
	video := f.upstream.add("附带空视频碟", map[string]any{"position": 2, "format": "DVD-Video", "track-count": 0})
	card := f.upstream.add("附带下载卡", map[string]any{"position": 2, "format": "Digital Media", "track-count": 0, "title": "Download Card"})
	broken := f.upstream.add("曲表缺失", map[string]any{"position": 2, "format": "CD", "track-count": 3})
	for i, a := range []mergedAlbum{video, card, broken} {
		f.write(t, a, a.title+"艺人", i+1, func(int) []string { return []string{"MUSICBRAINZ_ALBUMID=" + a.release} })
	}
	scanAndConfirmCuration(t, f.application, &f.admin)
	f.enable(t)
	f.clock.advance(t, time.Second)
	for _, a := range []mergedAlbum{video, card} {
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_work_states s JOIN external_links l ON l.object_type='release' AND l.object_id=s.target_id
 WHERE s.subject='release' AND s.target_id=$1 AND s.status='matched' AND l.external_id=$2`, f.releaseID(t, a), a.release)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND status='try_later'
 AND result->'retry'->>'reason'='invalid_response'`, f.releaseID(t, broken))
}

// 人工或管家填写旧编号：能核对、能写入，写下的是填写的编号。
func TestPostgreSQLSelectMergedIdentifier(t *testing.T) {
	album, loose := stewardMatchAlbum("合成合并专辑", 2), stewardMatchLoose()
	oldRelease, oldRecording := uuid.New(), uuid.New()
	moved := map[string]string{oldRelease: album.External.Releases[0].ID, oldRecording: loose.External.Releases[0].Tracks[0].ID}
	f := newStewardMatchFixture(t, []metricSample{album, loose}, func(mock http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for old, current := range moved {
				if strings.HasSuffix(r.URL.Path, "/"+old) {
					http.Redirect(w, r, strings.Replace(r.URL.RequestURI(), old, current, 1), http.StatusMovedPermanently)
					return
				}
			}
			mock.ServeHTTP(w, r)
		})
	})
	for _, tc := range []struct {
		entity, old, object string
		sample              metricSample
	}{
		{"release", oldRelease, "release", album},
		{"recording", oldRecording, "track", loose},
	} {
		t.Run(tc.entity, func(t *testing.T) {
			in := program.ExternalMatchInput{ReleaseID: stewardMatchScan(t, f.application, tc.sample).ids[0], Entity: tc.entity, MBID: tc.old}
			preview, err := f.matcher.PreviewExternal(t.Context(), in, f.admin.id)
			requireCurationOK(t, err)
			if preview.MatchedMBID != tc.old {
				t.Fatalf("预览应沿用填写的编号：%+v", preview)
			}
			out, err := f.selectExternal(t.Context(), in, uuid.New())
			requireCurationOK(t, err)
			if out.Level != tc.entity || out.MatchedMBID != tc.old {
				t.Fatalf("对应层级或编号错误：%+v", out)
			}
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM external_links WHERE source='musicbrainz' AND object_type=$1 AND external_id=$2 AND operation_id=$3`, tc.object, tc.old, out.OperationID)
		})
	}
}
