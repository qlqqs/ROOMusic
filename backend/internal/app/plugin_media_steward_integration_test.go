package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/token"
)

func mediaCandidatePath(id string) string {
	return curationBase + "/releases/" + id + "/plugin-candidates?source=" + url.QueryEscape(identFirst)
}

func TestPostgreSQLPluginMediaCandidateSamples(t *testing.T) {
	f := newMediaFixture(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Query().Get("name") != "不可用的查询" {
			return false
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	})
	f.addPlugin(t, identFirst, "1.0.0")
	id, _ := f.oneTrack(t, "潮线以北", "潮汐信箱", "纸屿")
	samples := newAPISampleRecorder(t, f.integrationTestApplication)
	samples.scope = pluginMediaCandidates
	samples.forbid(f.admin.token)
	path := mediaCandidatePath(id)
	for _, tc := range []struct {
		name, query string
		status      int
	}{
		{"found", "", 200}, {"empty", "未收录的查询", 200}, {"unavailable", "不可用的查询", 503},
	} {
		query := path
		if tc.query != "" {
			query += "&title=" + url.QueryEscape(tc.query)
		}
		r := f.request(t, "GET", query, nil, &f.admin, map[string]string{"X-Request-ID": sampleRequestID})
		samples.record(pluginMediaCandidates+"/"+tc.name, r, tc.status)
		if tc.status == 503 {
			var failure struct{ Error struct{ Code string } }
			requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &failure))
			if failure.Error.Code != "source_unavailable" {
				t.Fatalf("错误信封 %s", r.Body)
			}
			continue
		}
		var out curation.PluginCandidates
		requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &out))
		if out.ReleaseID != id || out.Source != identFirst || out.LocalTrackCount != 1 || out.LocalDiscCount != 1 || out.Artist != "纸屿" {
			t.Fatalf("本地候选对照 %+v", out)
		}
		if tc.name == "empty" {
			if out.Items == nil || len(out.Items) != 0 || out.Title != tc.query {
				t.Fatalf("空候选 %+v", out)
			}
		} else if len(out.Items) != 1 || out.Items[0].ExternalID != "album-12" || out.Items[0].DiscCount == nil || *out.Items[0].DiscCount != 2 || out.Items[0].TrackCount == nil || *out.Items[0].TrackCount != 12 || out.Title != "潮线以北" {
			t.Fatalf("插件候选碟曲数 %+v", out)
		}
	}
	samples.finish()
}

func (f *mediaFixture) selectAlbum(t *testing.T, input map[string]string) program.ExternalMatchResult {
	t.Helper()
	server := httptest.NewServer(f.handler)
	t.Cleanup(server.Close)
	store := token.NewStore(f.database, identity.NewGuardWithSameHost(f.database))
	client := stewardMCPSession(t, server, store, f.admin.id, token.ScopeReadWrite)
	raw := c9MCPCall(t, client, stewardMatchTool, input, "")
	var out program.ExternalMatchResult
	requireCurationOK(t, json.Unmarshal([]byte(raw), &out))
	if !uuid.Valid(out.OperationID) || out.Level != "release" {
		t.Fatalf("管家选定收据 %s", raw)
	}
	return out
}

func TestPostgreSQLPluginMediaStewardSelection(t *testing.T) {
	f := newMediaFixture(t, nil)
	f.addPlugin(t, identFirst, "1.0.0")
	f.enable(t, "musicbrainz", true)
	id, _ := insertGroupedRelease(t, f.integrationTestApplication, f.root, groupedRelease{title: "未收录手记", artist: "纸屿", tracks: []string{"present", "present"}})
	mustExec(t, f.integrationTestApplication, `UPDATE tracks SET position=CASE position WHEN 1 THEN 3 ELSE 7 END,title='Track 01',duration_seconds=180
 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, id)
	refreshFixtureLayers(t, f.integrationTestApplication, id)
	f.run(t)
	f.result(t, id, "musicbrainz", "unmatched")
	f.result(t, id, identFirst, "unmatched")
	listed := func() bool {
		var page unmatchedTestPage
		getJSON(t, f.integrationTestApplication, &f.admin, unmatchedPath, &page)
		for _, row := range page.Items {
			if row.ReleaseID == id {
				return true
			}
		}
		return false
	}
	if !listed() {
		t.Fatal("所有来源都未认出的发行应列在未匹配列表")
	}
	var candidates curation.PluginCandidates
	getJSON(t, f.integrationTestApplication, &f.admin, mediaCandidatePath(id)+"&title="+url.QueryEscape("潮线以北"), &candidates)
	if len(candidates.Items) != 1 || candidates.LocalTrackCount != 2 || candidates.Items[0].TrackCount == nil || *candidates.Items[0].TrackCount != 12 {
		t.Fatalf("管家候选 %+v", candidates)
	}
	f.lyricsPlugin(t, true)
	f.coverPlugin(t)
	out := f.selectAlbum(t, map[string]string{"source": candidates.Source, "release_id": id, "entity": "release", "external_id": candidates.Items[0].ExternalID})
	f.count(t, 1, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1 AND source=$2 AND external_id='album-12' AND operation_id=$3`, id, identFirst, out.OperationID)
	f.count(t, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND year=2024 AND barcode='0012345678905'`, id)
	f.count(t, 1, `SELECT count(*) FROM external_links l JOIN tracks t ON t.id=l.object_id JOIN media m ON m.id=t.medium_id
 WHERE m.release_id=$1 AND l.source=$2 AND l.object_type='track' AND l.external_id='42' AND t.position=3`, id, identFirst)
	f.count(t, 0, `SELECT count(*) FROM external_links l JOIN tracks t ON t.id=l.object_id JOIN media m ON m.id=t.medium_id
 WHERE m.release_id=$1 AND l.source=$2 AND t.position=7`, id, identFirst)
	f.count(t, 1, `SELECT count(*) FROM track_external_values v JOIN tracks t ON t.id=v.track_id JOIN media m ON m.id=t.medium_id
 WHERE m.release_id=$1 AND t.position=3 AND v.field='title' AND v.value=to_jsonb('潮汐信箱'::text)`, id)
	f.count(t, 0, `SELECT count(*) FROM track_external_values v JOIN tracks t ON t.id=v.track_id JOIN media m ON m.id=t.medium_id
 WHERE m.release_id=$1 AND t.position=7`, id)
	if listed() {
		t.Error("选定后发行仍在未匹配列表")
	}
	f.run(t)
	if len(f.queries(mediaNestedFile)) == 0 {
		t.Error("未请求识别快照中的封面")
	}
	if q := f.queries(mediaCoverLookup); len(q) != 0 {
		t.Errorf("快照已有封面仍查询了封面插件：%v", q)
	}
	f.count(t, 1, `SELECT count(*) FROM release_external_artworks WHERE release_id=$1 AND source=$2 AND unverified_plugin_version IS NULL`, id, identFirst)
	f.count(t, 1, `SELECT count(*) FROM track_external_lyrics l JOIN tracks t ON l.track_id=t.id JOIN media m ON m.id=t.medium_id
 WHERE m.release_id=$1 AND t.position=3 AND l.source=$2 AND l.external_id='demo-tide'`, id, demoPluginSource)
}

func TestPostgreSQLPluginMediaStewardDefaultMusicBrainz(t *testing.T) {
	f := newMediaFixture(t, nil)
	f.enable(t, "musicbrainz", true)
	id, _ := insertGroupedRelease(t, f.integrationTestApplication, f.root, groupedRelease{title: "未收录双曲", artist: "纸屿", tracks: []string{"present", "present"}})
	const mbid = "30000000-0000-4000-8000-000000000001"
	out := f.selectAlbum(t, map[string]string{"release_id": id, "entity": "release", "mbid": mbid})
	if out.MatchedMBID != mbid {
		t.Errorf("缺省来源收据 %+v", out)
	}
	f.count(t, 1, `SELECT count(*) FROM external_links WHERE object_id=$1 AND source='musicbrainz' AND external_id=$2`, id, mbid)
}
