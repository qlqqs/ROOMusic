package app

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"github.com/qlqq/roomusic/backend/internal/plugins"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

const (
	fileIDSource          = "plugin:itunes-demo"
	fileIDPluginSamples   = "plugins/file-id"
	fileIDCurationSamples = "curation/plugin-file-id"
	fileIDStoreAlbum      = "云尺手记"
	fileIDStoreArtist     = "雾线邮差"
	fileIDMBAlbum         = "潮线以北"
	fileIDMBArtist        = "纸屿"
)

type fileIDTrack struct {
	title   string
	seconds uint32
}

var (
	fileIDStoreTracks = []fileIDTrack{{"折叠雨声", 183}, {"云尺以南", 214}}
	fileIDMBTracks    = []fileIDTrack{{"潮汐信箱", 180}, {"细雨码头", 192}}
)

func TestPostgreSQLPluginFileIDScanAndRescan(t *testing.T) {
	f, mock := newFileIDFixture(t)
	app := f.integrationTestApplication
	createLibraryDirectory(t, app, fileIDStoreAlbum)
	createLibraryDirectory(t, app, "对照专辑")
	mtime := time.Now().Add(-2 * time.Minute)
	writeAlbum := func(albumID uint64) {
		t.Helper()
		for i, song := range fileIDStoreTracks {
			path := filepath.Join(app.allowedRoot, fileIDStoreAlbum, fmt.Sprintf("%02d.m4a", i+1))
			writeExternalFixture(t, path, fileIDM4A(song, i+1, albumID))
			requireCurationOK(t, os.Chtimes(path, mtime, mtime))
		}
		mtime = mtime.Add(time.Minute)
	}
	cacheRow := func(path string) string {
		t.Helper()
		return programString(t, app, `SELECT parser_version||':'||updated_at::text FROM library_parse_cache
WHERE root_id=$1 AND relative_path=$2`, f.root, path)
	}
	writeAlbum(910001)
	const flac = "对照专辑/01.flac"
	writeExternalFixture(t, filepath.Join(app.allowedRoot, flac), parsertest.FLACWithComments(t, []string{
		"TITLE=合成对照曲目", "ALBUM=合成对照专辑", "ARTIST=合成艺人", "TRACKNUMBER=1", "plID=910001",
	}))
	runScan(t, app, &f.admin)
	f.count(t, 0, "SELECT count(*) FROM track_file_ids")
	m4aPath := fileIDStoreAlbum + "/01.m4a"
	m4aBefore, flacBefore := cacheRow(m4aPath), cacheRow(flac)
	before := countRows(t, app, "SELECT count(*) FROM scan_runs")

	manifest, wasm := fileIDProgramPluginFiles(t)
	installFileIDPlugin(t, f, manifest, wasm)
	f.count(t, before+1, "SELECT count(*) FROM scan_runs")
	waitFileIDScan(t, f, programString(t, app, "SELECT id::text FROM scan_runs ORDER BY started_at DESC LIMIT 1"))
	if got := cacheRow(m4aPath); got == m4aBefore || !strings.Contains(got, ".ids-") {
		t.Errorf("m4a 解析缓存未更新，之前 %q，之后 %q", m4aBefore, got)
	}
	if got := cacheRow(flac); got != flacBefore {
		t.Errorf("FLAC 被重读，之前 %q，之后 %q", flacBefore, got)
	}
	f.count(t, 2, "SELECT count(*) FROM track_file_ids WHERE key='plID' AND value='910001'")
	f.count(t, 2, "SELECT count(*) FROM track_file_ids")

	manifest.Version = "1.1.1"
	installFileIDPlugin(t, f, manifest, wasm)
	f.count(t, before+1, "SELECT count(*) FROM scan_runs")

	f.enable(t, fileIDSource, true)
	id := programString(t, app, "SELECT id::text FROM releases WHERE source_root_id=$1 AND relative_directory=$2", f.root, fileIDStoreAlbum)
	confirmScannedFileIDRelease(t, f, id)
	f.run(t)
	requireFileIDMatch(t, f, id, "tw:910001")
	workDigest := programString(t, app, "SELECT input_digest FROM curation_work_states WHERE target_id=$1 AND subject='plugin_release'", id)
	requestCount := len(mock.calls())
	writeAlbum(910002)
	runScan(t, app, &f.admin)
	f.count(t, 0, "SELECT count(*) FROM track_file_ids WHERE value='910001'")
	f.count(t, 2, "SELECT count(*) FROM track_file_ids WHERE key='plID' AND value='910002'")
	confirmScannedFileIDRelease(t, f, id)
	f.run(t)
	if got := programString(t, app, "SELECT input_digest FROM curation_work_states WHERE target_id=$1 AND subject='plugin_release'", id); got == workDigest {
		t.Error("编号变化后识别输入摘要未更新")
	}
	requireFileIDMatch(t, f, id, "tw:910001")
	if requests := mock.calls(); len(requests) != requestCount {
		t.Errorf("已匹配的发行重扫后又发起识别请求：%v", requests)
	}
}

func TestPostgreSQLPluginFileIDMusicBrainzFirst(t *testing.T) {
	t.Run("编号命中", testPluginFileIDMusicBrainzMatch)
	t.Run("编号查空后按名字查询", func(t *testing.T) {
		f, mock := newFileIDFixture(t)
		installDefaultFileIDPlugin(t, f)
		f.enable(t, "musicbrainz", true)
		id := seedFileIDRelease(t, f, fileIDMBAlbum, fileIDMBArtist, "999999", fileIDMBTracks, true)
		f.run(t)
		f.result(t, id, "musicbrainz", "matched")
		f.enable(t, fileIDSource, true)
		f.run(t)
		f.result(t, id, fileIDSource, "unmatched")
		want := []string{"lookup:album:tw:999999", "lookup:album:jp:999999", "lookup:album:us:999999", "search:album:tw:"}
		if calls := mock.calls(); len(calls) < len(want) || !slices.Equal(calls[:len(want)], want) {
			t.Fatalf("编号查空后应按名字查询，调用为 %v，期望前缀 %v", calls, want)
		}
	})
}

func testPluginFileIDMusicBrainzMatch(t *testing.T) {
	t.Helper()
	f, mock := newFileIDFixture(t)
	installDefaultFileIDPlugin(t, f)
	f.enable(t, "musicbrainz", true)
	id := seedFileIDRelease(t, f, fileIDMBAlbum, fileIDMBArtist, "910003", fileIDMBTracks, true)
	f.run(t)
	f.result(t, id, "musicbrainz", "matched")
	app := f.integrationTestApplication
	display := func() string {
		t.Helper()
		return programString(t, app, `SELECT jsonb_build_array(title,album_artist,year,label,catalog_number,barcode)::text FROM release_effective WHERE id=$1`, id)
	}
	before := display()
	f.count(t, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND year=2021`, id)
	f.enable(t, fileIDSource, true)
	f.run(t)
	requireFileIDMatch(t, f, id, "us:910003")
	f.result(t, id, "musicbrainz", "matched")
	if after := display(); after != before {
		t.Errorf("编号识别改动已有展示字段，之前 %s，之后 %s", before, after)
	}
	f.count(t, 0, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND source=$2
AND field IN ('title','album_artist','label','catalog_number','barcode')`, id, fileIDSource)
	f.count(t, 1, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND source=$2
AND field='year' AND value='2024'`, id, fileIDSource)
	requireFileIDRequests(t, mock, "lookup:album:tw:910003", "lookup:album:jp:910003", "lookup:album:us:910003", "lookup:song:us:910003")
}

func TestPostgreSQLPluginFileIDRoutes(t *testing.T) {
	for _, tc := range []struct {
		name, value, artist, route string
		calls                      []string
	}{
		{"lookup", "910001", fileIDStoreArtist, "file_id", []string{"lookup:album:tw:910001", "lookup:song:tw:910001"}},
		{"different_artist_spelling", "910001", "Fogline Postman", "file_id", []string{"lookup:album:tw:910001", "lookup:song:tw:910001"}},
		{"fallback", "999999", fileIDStoreArtist, "album", []string{
			"lookup:album:tw:999999", "lookup:album:jp:999999", "lookup:album:us:999999",
			"search:album:tw:", "lookup:song:tw:910001",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, mock := newFileIDFixture(t)
			installDefaultFileIDPlugin(t, f)
			f.enable(t, fileIDSource, true)
			f.enable(t, "musicbrainz", true)
			id := seedFileIDRelease(t, f, fileIDStoreAlbum, tc.artist, tc.value, fileIDStoreTracks, false)
			f.run(t)
			f.result(t, id, "musicbrainz", "unmatched")
			if tc.route == "file_id" {
				requireFileIDMatch(t, f, id, "tw:910001")
			} else {
				f.result(t, id, fileIDSource, "matched")
				f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='plugin_release'
AND target_id=$1 AND result->'plugins'->$2->>'route'=$3`, id, fileIDSource, tc.route)
			}
			f.count(t, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title=$2 AND album_artist=$3 AND year=2022`, id, fileIDStoreAlbum, tc.artist)
			requireFileIDRequests(t, mock, tc.calls...)
		})
	}
}

func TestPostgreSQLPluginFileIDConflictWithMusicBrainzMatch(t *testing.T) {
	f, mock := newFileIDFixture(t)
	installDefaultFileIDPlugin(t, f)
	f.enable(t, "musicbrainz", true)
	id := seedFileIDRelease(t, f, fileIDMBAlbum, fileIDMBArtist, "910001", fileIDMBTracks, true)
	f.run(t)
	f.result(t, id, "musicbrainz", "matched")
	f.enable(t, fileIDSource, true)
	f.run(t)
	requireFileIDConflict(t, f, id)
	f.result(t, id, "musicbrainz", "matched")
	f.count(t, 0, "SELECT count(*) FROM external_links WHERE object_id=$1 AND source=$2", id, fileIDSource)
	for _, path := range []string{unmatchedPath, curationBase + "/conflicts"} {
		var page unmatchedTestPage
		getJSON(t, f.integrationTestApplication, &f.admin, path, &page)
		if page.Pagination.Total != 0 || len(page.Items) != 0 {
			t.Errorf("MB 已认出的发行出现在 %s：%+v", path, page)
		}
	}
	requireFileIDRequests(t, mock, "lookup:album:tw:910001", "lookup:song:tw:910001")

	samples := newAPISampleRecorder(t, f.integrationTestApplication)
	samples.scope = fileIDCurationSamples + "/conflict"
	samples.forbid(f.admin.token)
	samples.record(samples.scope, f.call(t, http.MethodGet, curationBase+"/releases/"+id+"/match-results", nil, http.StatusOK), http.StatusOK)
	samples.finish()
}

func TestPostgreSQLPluginFileIDKeepsExistingLink(t *testing.T) {
	f, mock := newFileIDFixture(t)
	app := f.integrationTestApplication
	installDefaultFileIDPlugin(t, f)
	f.enable(t, fileIDSource, true)
	const originalID, candidateID = "us:910001", "tw:910001"
	id := seedFileIDRelease(t, f, "Cloud Ruler Notes", "Fogline Postman", "", fileIDStoreTracks, false)
	other := seedFileIDRelease(t, f, fileIDStoreAlbum, fileIDStoreArtist, "910001", fileIDStoreTracks, false)
	f.run(t)
	original := f.result(t, id, fileIDSource, "matched")
	if original.ReleaseSummary == nil || original.ReleaseSummary.ExternalID == nil || *original.ReleaseSummary.ExternalID != originalID || original.SnapshotID == "" {
		t.Fatalf("名字路线应建立原发行对应，实际 %+v，摘要 %+v", original, original.ReleaseSummary)
	}
	requireFileIDMatch(t, f, other, candidateID)
	f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='plugin_release'
AND target_id=$1 AND result->'plugins'->$2->>'route'='album'`, id, fileIDSource)
	f.count(t, 2, `SELECT count(*) FROM external_links l JOIN tracks t ON t.id=l.object_id JOIN media m ON m.id=t.medium_id
WHERE m.release_id=$1 AND l.source=$2 AND l.object_type='track' AND l.external_id IN ('920009','920010')`, id, fileIDSource)
	f.count(t, 1, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND source=$2 AND field='year' AND value='2023'`, id, fileIDSource)
	readTracksAndFields := func() string {
		t.Helper()
		return programString(t, app, `WITH members AS (SELECT t.id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1)
SELECT jsonb_build_object(
  'track_links',(SELECT jsonb_agg(to_jsonb(l) ORDER BY l.object_id) FROM external_links l
    JOIN members t ON t.id=l.object_id WHERE l.object_type='track' AND l.source=$2),
  'release_fields',(SELECT jsonb_agg(to_jsonb(v) ORDER BY v.field) FROM release_external_values v
    WHERE v.release_id=$1 AND v.source=$2),
  'track_fields',(SELECT jsonb_agg(to_jsonb(v) ORDER BY v.track_id,v.field) FROM track_external_values v
    JOIN members t ON t.id=v.track_id WHERE v.source=$2))::text`, id, fileIDSource)
	}
	before := readTracksAndFields()
	oldInput := programString(t, app, `SELECT input_digest FROM curation_work_states WHERE subject='plugin_release' AND target_id=$1`, id)

	// 暂时移出发行对应，让现有的曲目对应产生真实的 existing_link 冲突和编号快照。
	link := programString(t, app, `WITH removed AS (DELETE FROM external_links WHERE object_id=$1 AND source=$2
AND object_type='release' AND external_id=$3 RETURNING *) SELECT to_jsonb(removed)::text FROM removed`, id, fileIDSource, originalID)
	mustExec(t, app, "DELETE FROM curation_release_match_results WHERE release_id=$1 AND source=$2", id, fileIDSource)
	track, _ := externalTrack(t, app, id)
	mustExec(t, app, "INSERT INTO track_file_ids(track_id,key,value,ordinal) VALUES($1,'plID','910001',1)", track)
	f.run(t)
	conflict := f.result(t, id, fileIDSource, "conflict")
	if conflict.Route != "file_id" || !slices.Contains(conflict.Conflicts, "existing_link") {
		t.Fatalf("已有曲目对应应使编号路线判 existing_link，实际 %+v", conflict)
	}
	f.count(t, 1, `SELECT count(*) FROM external_snapshots WHERE source=$1 AND entity_type='release'
AND entity_id=$2 AND request='album_tracks' AND jsonb_array_length(body->'Media'->0->'Tracks')=2`, fileIDSource, candidateID)
	f.count(t, 1, `SELECT count(*) FROM external_snapshots WHERE source=$1 AND entity_type='identification' AND entity_id=$2
AND request='plugin_search' AND body->'album_ids'=jsonb_build_array($3::text) AND body->'conflicts' ? 'existing_link'`, fileIDSource, id, candidateID)

	// 恢复原对应并标记旧规则与失效的输入摘要，模拟规则 3 遗留的同源发行冲突。
	mustExec(t, app, "INSERT INTO external_links SELECT * FROM jsonb_populate_record(NULL::external_links,$1::jsonb)", link)
	mustExec(t, app, `UPDATE external_snapshots SET body=jsonb_set(body,'{rule_version}','3') WHERE source=$1
AND entity_type='identification' AND entity_id=$2 AND request='plugin_search'`, fileIDSource, id)
	mustExec(t, app, `UPDATE curation_work_states SET rule_version=3,input_digest=$2
WHERE target_id=$1 AND subject='plugin_release'`, id, oldInput)
	const conflictsPath = curationBase + "/conflicts"
	var page unmatchedTestPage
	getJSON(t, app, &f.admin, conflictsPath, &page)
	if len(page.Items) != 1 || page.Items[0].ReleaseID != id || page.Items[0].Source != fileIDSource {
		t.Fatalf("重判前冲突列表应包含该发行，实际 %+v", page)
	}
	// 清空隔离实例的 HTTP 缓存，确保未出站来自数据库快照回放。
	requireCurationOK(t, os.RemoveAll(filepath.Join(app.dataDirectory, "sources", "cache")))
	requests := mock.calls()

	f.run(t)
	retained := f.result(t, id, fileIDSource, "matched")
	if retained.Reason != "already_matched" || len(retained.Conflicts) != 0 || retained.SnapshotID != original.SnapshotID ||
		retained.ReleaseSummary == nil || retained.ReleaseSummary.ExternalID == nil || *retained.ReleaseSummary.ExternalID != originalID {
		t.Fatalf("重判应保留原对应和快照，实际 %+v，摘要 %+v", retained, retained.ReleaseSummary)
	}
	if got := programString(t, app, `SELECT to_jsonb(l)::text FROM external_links l WHERE object_id=$1 AND source=$2 AND object_type='release'`, id, fileIDSource); got != link {
		t.Errorf("重判改动了原发行对应，之前 %s，之后 %s", link, got)
	}
	f.count(t, 1, `SELECT count(*) FROM external_links WHERE object_type='release' AND source=$1 AND external_id=$2 AND object_id=$3`, fileIDSource, candidateID, other)
	f.count(t, 1, `SELECT count(*) FROM external_links WHERE object_type='release' AND source=$1 AND external_id=$2`, fileIDSource, candidateID)
	f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE target_id=$1 AND subject='plugin_release'
AND rule_version=4 AND status='matched' AND NOT needs_work`, id)
	if after := readTracksAndFields(); after != before {
		t.Errorf("重判改动了曲目对应或字段，之前 %s，之后 %s", before, after)
	}
	getJSON(t, app, &f.admin, conflictsPath, &page)
	if page.Pagination.Total != 0 || len(page.Items) != 0 {
		t.Errorf("重判后该发行仍在冲突列表：%+v", page)
	}
	requireFileIDRequests(t, mock, requests...)
}

func TestPostgreSQLPluginFileIDSamples(t *testing.T) {
	f, _ := newFileIDFixture(t)
	manifest, wasm := examplePluginFiles(t, "itunes")
	invalid := manifest
	invalid.FileIDs = []plugins.FileID{{Key: "plID", Formats: []string{"m4a"}, Scope: "track"}}
	bad := previewPluginRequest(t, f.integrationTestApplication, f.admin, demoPluginArchive(t, invalid, wasm))
	requireAPIError(t, bad, http.StatusBadRequest, "invalid_manifest")
	preview := installFileIDPlugin(t, f, manifest, wasm)
	waitFileIDScan(t, f, programString(t, f.integrationTestApplication, "SELECT id::text FROM scan_runs ORDER BY started_at DESC LIMIT 1"))
	f.enable(t, fileIDSource, true)
	id := seedFileIDRelease(t, f, fileIDStoreAlbum, fileIDStoreArtist, "910001", fileIDStoreTracks, false)
	f.run(t)
	requireFileIDMatch(t, f, id, "tw:910001")
	app := f.integrationTestApplication
	samples := newAPISampleRecorder(t, app)
	samples.scope = fileIDPluginSamples
	samples.forbid(f.admin.token)
	samples.record(fileIDPluginSamples+"/preview", preview, http.StatusOK)
	samples.record(fileIDPluginSamples+"/list", f.call(t, http.MethodGet, pluginAPIBase, nil, http.StatusOK), http.StatusOK)
	samples.record(fileIDPluginSamples+"/invalid-manifest", bad, http.StatusBadRequest)
	samples.finish()

	match := newAPISampleRecorder(t, app)
	match.scope = fileIDCurationSamples + "/matched"
	match.forbid(f.admin.token)
	match.record(match.scope, f.call(t, http.MethodGet, curationBase+"/releases/"+id+"/match-results", nil, http.StatusOK), http.StatusOK)
	match.finish()
}

func TestPostgreSQLPluginFileIDNonNumeric(t *testing.T) {
	mock := newFileIDUpstream(t)
	server := httptest.NewServer(mock)
	t.Cleanup(server.Close)
	h := newPluginTestHost(t, server.URL)
	manifest, wasm := examplePluginFiles(t, "itunes")
	h.install(t, manifest, wasm, sources.CoverArt, sources.TrackSearch, sources.AlbumSearch, sources.AlbumTracks, sources.FileIDLookup)
	h.enable(t, fileIDSource, true)
	ctx := curation.WithManualSourceActor(t.Context(), h.admin.id)
	got, err := h.gate.LookupFileID(ctx, fileIDSource, sources.FileIDQuery{Key: "plID", Value: "not-a-number"})
	if err != nil || len(got.Items) != 0 || got.Total != 0 || got.Complete == nil || !*got.Complete || got.TotalKnown == nil || !*got.TotalKnown {
		t.Errorf("非数字编号应返回完整空结果，实际 %+v，错误 %v", got, err)
	}
	requireFileIDRequests(t, mock)
}

func newFileIDFixture(t *testing.T) (*identificationFixture, *fileIDUpstream) {
	t.Helper()
	mock := newFileIDUpstream(t)
	return newPluginProgramFixture(t, mock, withPausedScanTimers), mock
}

func newFileIDUpstream(t *testing.T) *fileIDUpstream {
	t.Helper()
	mock, err := upstreammock.New(upstreammock.Options{})
	requireCurationOK(t, err)
	return &fileIDUpstream{Handler: mock}
}

func fileIDProgramPluginFiles(t *testing.T) (plugins.Manifest, []byte) {
	t.Helper()
	manifest, wasm := examplePluginFiles(t, "itunes")
	// 识别夹具用独立的模拟服务，不等待生产商店的限速间隔。
	manifest.Upstreams[0].MinIntervalMS = 0
	return manifest, wasm
}

func installDefaultFileIDPlugin(t *testing.T, f *identificationFixture) {
	t.Helper()
	manifest, wasm := fileIDProgramPluginFiles(t)
	installFileIDPlugin(t, f, manifest, wasm)
	waitFileIDScan(t, f, programString(t, f.integrationTestApplication, "SELECT id::text FROM scan_runs ORDER BY started_at DESC LIMIT 1"))
}

func installFileIDPlugin(t *testing.T, f *identificationFixture, manifest plugins.Manifest, wasm []byte) *httptest.ResponseRecorder {
	t.Helper()
	r := f.install(t, manifest, wasm, sources.CoverArt, sources.TrackSearch, sources.AlbumSearch, sources.AlbumTracks, sources.FileIDLookup)
	var preview plugins.Preview
	requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &preview))
	var list struct{ Items []plugins.Item }
	getJSON(t, f.integrationTestApplication, &f.admin, pluginAPIBase, &list)
	if len(list.Items) != 1 || !sameFileIDDeclaration(preview.Manifest) || !sameFileIDDeclaration(list.Items[0].Manifest) {
		t.Fatalf("预检与列表应提供 plID 声明，预检 %+v，列表 %+v", preview.Manifest.FileIDs, list.Items)
	}
	return r
}

func sameFileIDDeclaration(m plugins.Manifest) bool {
	return len(m.FileIDs) == 1 && m.FileIDs[0].Key == "plID" && m.FileIDs[0].Scope == "album" && slices.Equal(m.FileIDs[0].Formats, []string{"m4a"})
}

func waitFileIDScan(t *testing.T, f *identificationFixture, id string) {
	t.Helper()
	if status := waitForScanToFinish(t, f.integrationTestApplication, id); status != "succeeded" {
		t.Fatalf("扫描 %s 结束时状态 %s", id, status)
	}
}

func confirmScannedFileIDRelease(t *testing.T, f *identificationFixture, id string) {
	t.Helper()
	app := f.integrationTestApplication
	// 推进成员静默窗口，后续仍由程序触发真实确认扫描。
	const due = "UPDATE releases SET curation_changed_at=now()-interval '60 seconds' WHERE id=$1"
	mustExec(t, app, due, id)
	f.run(t)
	requireCurationOK(t, app.app.WaitForScans(t.Context()))
	f.count(t, 1, "SELECT count(*) FROM curation_stable_releases WHERE id=$1", id)
}

func seedFileIDRelease(t *testing.T, f *identificationFixture, title, artist, value string, tracks []fileIDTrack, mbTag bool) string {
	t.Helper()
	app := f.integrationTestApplication
	id, _ := insertGroupedRelease(t, app, f.root, groupedRelease{title: title, artist: artist, tracks: slices.Repeat([]string{"present"}, len(tracks))})
	for i, song := range tracks {
		mustExec(t, app, `UPDATE tracks SET title=$3,duration_seconds=$4 WHERE medium_id IN
(SELECT id FROM media WHERE release_id=$1) AND position=$2`, id, i+1, song.title, song.seconds)
	}
	mustExec(t, app, "UPDATE releases SET album_artist=$2 WHERE id=$1", id, artist)
	track, _ := externalTrack(t, app, id)
	if value != "" {
		mustExec(t, app, "INSERT INTO track_file_ids(track_id,key,value,ordinal) VALUES($1,'plID',$2,1)", track, value)
	}
	if mbTag {
		programTag(t, app, track, "mb_release", "30000000-0000-4000-8000-000000000001")
	}
	cover, err := os.ReadFile("../upstreammock/testdata/cover.png")
	requireCurationOK(t, err)
	requireCurationOK(t, testsupport.BindArtwork(t.Context(), app.database, artwork.NewStore(app.dataDirectory), id, cover, "embedded"))
	refreshFixtureLayers(t, app, id)
	return id
}

func requireFileIDMatch(t *testing.T, f *identificationFixture, id, externalID string) {
	t.Helper()
	row := f.result(t, id, fileIDSource, "matched")
	summary := row.ReleaseSummary
	if row.Route != "file_id" || len(row.Conflicts) != 0 || summary == nil || summary.Method == nil || *summary.Method != "file_id" ||
		summary.ExternalID == nil || *summary.ExternalID != externalID {
		t.Fatalf("期望按编号匹配 %s，实际 %+v，摘要 %+v", externalID, row, summary)
	}
	f.count(t, 1, "SELECT count(*) FROM external_links WHERE object_id=$1 AND object_type='release' AND source=$2 AND external_id=$3", id, fileIDSource, externalID)
}

func requireFileIDConflict(t *testing.T, f *identificationFixture, id string) {
	t.Helper()
	row := f.result(t, id, fileIDSource, "conflict")
	if row.Route != "file_id" || len(row.Conflicts) == 0 {
		t.Fatalf("期望编号路线的结构冲突，实际 %+v", row)
	}
}

type fileIDUpstream struct {
	http.Handler
	mu       sync.Mutex
	requests []string
}

func (m *fileIDUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	endpoint := filepath.Base(r.URL.Path)
	if strings.HasPrefix(r.URL.Path, "/plugins/itunes-demo/main/") && query.Get("entity") != "" && (endpoint == "lookup" || endpoint == "search") {
		m.mu.Lock()
		m.requests = append(m.requests, strings.Join([]string{endpoint, query.Get("entity"), query.Get("country"), query.Get("id")}, ":"))
		m.mu.Unlock()
	}
	m.Handler.ServeHTTP(w, r)
}

func (m *fileIDUpstream) calls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.requests)
}

func requireFileIDRequests(t *testing.T, mock *fileIDUpstream, want ...string) {
	t.Helper()
	if got := mock.calls(); !slices.Equal(got, want) {
		t.Errorf("识别上游调用 %v，期望 %v", got, want)
	}
}

func fileIDM4A(song fileIDTrack, position int, id uint64) []byte {
	atom := func(kind string, payload ...[]byte) []byte {
		body := bytes.Join(payload, nil)
		header := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
		return append(append(header, kind...), body...)
	}
	item := func(kind string, code uint32, value []byte) []byte {
		return atom(kind, atom("data", binary.BigEndian.AppendUint32(nil, code), make([]byte, 4), value))
	}
	sample := make([]byte, 28)
	binary.BigEndian.PutUint16(sample[16:18], 2)
	binary.BigEndian.PutUint16(sample[18:20], 16)
	binary.BigEndian.PutUint32(sample[24:28], 44100<<16)
	stsd := atom("stsd", []byte{0, 0, 0, 0, 0, 0, 0, 1}, atom("mp4a", sample))
	clock := make([]byte, 20)
	binary.BigEndian.PutUint32(clock[12:16], 44100)
	binary.BigEndian.PutUint32(clock[16:20], 44100*song.seconds)
	ilst := atom("ilst",
		item("\xa9nam", 1, []byte(song.title)), item("\xa9ART", 1, []byte(fileIDStoreArtist)), item("\xa9alb", 1, []byte(fileIDStoreAlbum)),
		item("aART", 1, []byte(fileIDStoreArtist)), item("trkn", 0, []byte{0, 0, 0, byte(position), 0, 2, 0, 0}),
		item("plID", 21, binary.BigEndian.AppendUint64(nil, id)),
	)
	moov := atom("moov", atom("mvhd", clock), atom("trak", atom("mdia", atom("mdhd", clock), atom("minf", atom("stbl", stsd)))),
		atom("udta", atom("meta", make([]byte, 4), ilst)))
	return append(atom("ftyp", []byte("M4A \x00\x00\x00\x00")), moov...)
}
