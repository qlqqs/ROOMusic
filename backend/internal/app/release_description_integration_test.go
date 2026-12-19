package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
	"github.com/qlqq/roomusic/backend/internal/sources/theaudiodb"
	"github.com/qlqq/roomusic/backend/internal/sources/wikidata"
	"github.com/qlqq/roomusic/backend/internal/sources/wikipedia"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

const (
	descriptionMBID = "20000000-0000-4000-8000-000000000001"
	descriptionPage = "https://zh.wikipedia.org/wiki/Album_A"
)

func linkDescriptionGroup(t *testing.T, f *curationFixture, group string) {
	t.Helper()
	req := curationCLinkRequest(f.a, "", curationCLink("release_group_match", f.a, group))
	req.Method = "search"
	curationCApplyLinks(t, f, req)
}

func unlinkDescriptionGroup(t *testing.T, f *curationFixture) {
	t.Helper()
	tx, err := f.application.database.BeginTx(t.Context(), nil)
	requireCurationOK(t, err)
	defer tx.Rollback()
	_, err = curation.RemoveLink(t.Context(), tx, "musicbrainz", "release_group_match", f.a)
	requireCurationOK(t, err)
	requireCurationOK(t, tx.Commit())
}

func wikiDescriptionRequest(release string) curation.ReleaseDescriptionRequest {
	return curation.ReleaseDescriptionRequest{ReleaseID: release, ReleaseGroupMBID: descriptionMBID, Key: uuid.New(),
		Description: sources.ReleaseDescription{ID: descriptionPage, Lang: "zh", Text: "维基百科的专辑介绍。", Attribution: sources.Attribution{
			Source: "wikipedia", SourceURL: descriptionPage, License: "CC BY-SA 4.0", LicenseURL: "https://creativecommons.org/licenses/by-sa/4.0/"}}}
}

func applyWikiDescription(t *testing.T, f *curationFixture) string {
	t.Helper()
	r, err := f.writer.ApplyReleaseDescription(t.Context(), wikiDescriptionRequest(f.a))
	if err != nil || !uuid.Valid(r.OperationID) || r.Skipped != "" {
		t.Fatalf("写入介绍=%+v，错误 %v", r, err)
	}
	return r.OperationID
}

func requireDescriptionSkip(t *testing.T, f *curationFixture, want string) {
	t.Helper()
	r, err := f.writer.ApplyReleaseDescription(t.Context(), wikiDescriptionRequest(f.a))
	curationCRequireProblem(t, err, 409, "nothing_to_apply")
	if r.Skipped != want || r.OperationID != "" {
		t.Fatalf("写入介绍=%+v，期望跳过 %s", r, want)
	}
}

func readReleaseDescription(t *testing.T, f *curationFixture) catalog.ReleaseDetail {
	t.Helper()
	var detail catalog.ReleaseDetail
	getJSON(t, f.application, &f.admin, "/api/v1/releases/"+f.a, &detail)
	return detail
}

func putDescription(t *testing.T, app *integrationTestApplication, user *integrationTestUser, id, key string, revision int64, text string) *httptest.ResponseRecorder {
	t.Helper()
	return app.request(t, http.MethodPut, "/api/v1/releases/"+id+"/description", map[string]any{"expected_revision": revision, "text": text, "lang": "zh"}, user, idempotencyHeader(key))
}

func requireDescriptionEdit(t *testing.T, r *httptest.ResponseRecorder, id, layer string, revision int64) string {
	t.Helper()
	requireStewardAPIStatus(t, r, http.StatusOK)
	result := decodeJSONMap(t, r)
	op, _ := result["operation_id"].(string)
	if !uuid.Valid(op) || result["release_id"] != id || result["layer"] != layer || result["revision"] != float64(revision) {
		t.Fatalf("介绍修改结果=%+v，期望 %s 层版本 %d", result, layer, revision)
	}
	return op
}

func requireDescriptionMarker(t *testing.T, f *curationFixture, undo string) {
	t.Helper()
	curationCRequireMarker(t, f, "release", f.a, "album_description", "wikipedia\x00"+descriptionPage, undo, map[string]any{"source": "wikipedia", "external_id": descriptionPage})
	requireDescriptionSkip(t, f, "suppressed")
	if got := readReleaseDescription(t, f).Description; got != nil {
		t.Fatalf("撤销后介绍被写回：%+v", got)
	}
}

func TestPostgreSQLReleaseDescriptionManual(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	revision := readReleaseDescription(t, f).Revision
	key := uuid.New()
	put := func(key, text string) *httptest.ResponseRecorder {
		return putDescription(t, app, &f.admin, f.a, key, revision, text)
	}
	requireAPIError(t, putDescription(t, app, &f.ordinary, f.a, key, revision, "普通成员"), 403, "forbidden")
	first := put(key, "原介绍")
	requireDescriptionEdit(t, first, f.a, "manual", revision+1)
	replay := put(key, "原介绍")
	requireStewardAPIStatus(t, replay, 200)
	if !reflect.DeepEqual(decodeJSONMap(t, first), decodeJSONMap(t, replay)) {
		t.Fatalf("同键重放改变结果：%s / %s", first.Body, replay.Body)
	}
	requireAPIError(t, put(key, "不同内容"), 409, "idempotency_conflict")
	requireAPIError(t, put(uuid.New(), "旧版本"), 409, "revision_conflict")
	b3RequireCount(t, app, 1, "SELECT count(*) FROM operations WHERE operation_type='release_manual_description'")
	edited := putDescription(t, app, &f.admin, f.a, uuid.New(), revision+1, "新介绍")
	op := requireDescriptionEdit(t, edited, f.a, "manual", revision+2)
	f.undo(t, op)
	got := readReleaseDescription(t, f)
	if got.Revision != revision+3 || got.Description == nil || got.Description.Source != "manual" || got.Description.Text != "原介绍" || got.Description.Lang != "zh" {
		t.Fatalf("撤销后版本=%d，介绍=%+v", got.Revision, got.Description)
	}
}

func TestPostgreSQLReleaseDescriptionReject(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	linkDescriptionGroup(t, f, descriptionMBID)
	external := applyWikiDescription(t, f)
	revision := readReleaseDescription(t, f).Revision
	r := putDescription(t, f.application, &f.admin, f.a, uuid.New(), revision, "人工覆盖")
	requireDescriptionEdit(t, r, f.a, "manual", revision+1)
	if got := readReleaseDescription(t, f).Description; got == nil || got.Text != "人工覆盖" || catalog.MediaRank(got.Source) != 4 {
		t.Fatalf("人工层=%+v", got)
	}
	requireDescriptionSkip(t, f, "occupied")
	reject := func(rev int64, layer string) string {
		t.Helper()
		r := f.application.request(t, http.MethodPost, "/api/v1/releases/"+f.a+"/description/reject", map[string]any{"expected_revision": rev}, &f.admin, idempotencyHeader(uuid.New()))
		return requireDescriptionEdit(t, r, f.a, layer, rev+1)
	}
	reject(revision+1, "manual")
	if got := readReleaseDescription(t, f).Description; got == nil || got.Source != "wikipedia" || got.Text != "维基百科的专辑介绍。" {
		t.Fatalf("标错后外部层=%+v", got)
	}
	b3RequireCount(t, f.application, 0, "SELECT count(*) FROM curation_suppressions WHERE subject='album_description'")
	undo := reject(revision+2, "auto")
	b3RequireCount(t, f.application, 1, "SELECT count(*) FROM operations WHERE id=$1 AND reverts_operation_id=$2", undo, external)
	requireDescriptionMarker(t, f, undo)
}

func TestPostgreSQLReleaseDescriptionLinkAndRevert(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	linkDescriptionGroup(t, f, descriptionMBID)
	applyWikiDescription(t, f)
	unlinkDescriptionGroup(t, f)
	linkDescriptionGroup(t, f, uuid.New())
	requireDescriptionSkip(t, f, "stale")
	b3RequireCount(t, f.application, 0, "SELECT count(*) FROM release_external_descriptions")
	b3RequireCount(t, f.application, 0, "SELECT count(*) FROM curation_suppressions WHERE subject='album_description'")
	unlinkDescriptionGroup(t, f)
	linkDescriptionGroup(t, f, descriptionMBID)
	op := applyWikiDescription(t, f)
	undo := f.undo(t, op)["operation_id"].(string)
	requireDescriptionMarker(t, f, undo)
	other := wikiDescriptionRequest(f.a)
	other.Description.ID += "_2"
	other.Description.SourceURL = other.Description.ID
	applied, err := f.writer.ApplyReleaseDescription(t.Context(), other)
	if err != nil || !uuid.Valid(applied.OperationID) {
		t.Fatalf("屏蔽误伤其他身份：%+v，错误 %v", applied, err)
	}
}

func TestPostgreSQLReleaseDescriptionDeleted(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	linkDescriptionGroup(t, f, descriptionMBID)
	external := applyWikiDescription(t, f)
	rev := readReleaseDescription(t, f).Revision
	manual := requireDescriptionEdit(t, putDescription(t, f.application, &f.admin, f.a, uuid.New(), rev, "人工介绍"), f.a, "manual", rev+1)
	mustExec(t, f.application, "DELETE FROM releases WHERE id=$1", f.a)
	for _, op := range []string{external, manual} {
		requireAPIError(t, f.revert(t, &f.admin, op, uuid.New()), 409, "revert_conflict")
	}
}

func TestPostgreSQLReleaseDescriptionMerge(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	linkDescriptionGroup(t, f, descriptionMBID)
	external := applyWikiDescription(t, f)
	rev := readReleaseDescription(t, f).Revision
	manual := requireDescriptionEdit(t, putDescription(t, f.application, &f.admin, f.a, uuid.New(), rev, "人工介绍"), f.a, "manual", rev+1)
	path := "/api/v1/releases/" + f.b
	var preview struct{ Token string }
	getJSON(t, f.application, &f.admin, path+"/merge-preview?source="+f.a, &preview)
	merged := f.application.request(t, http.MethodPost, path+"/merge", map[string]any{"source_release_id": f.a, "token": preview.Token}, &f.admin, idempotencyHeader(uuid.New()))
	requireStewardAPIStatus(t, merged, 200)
	requireAPIError(t, f.application.request(t, http.MethodGet, "/api/v1/releases/"+f.a, nil, &f.admin, nil), 404, "not_found")
	b3RequireCount(t, f.application, 2, "SELECT count(*) FROM ("+catalog.ReleaseDescriptionRowsSQL+") d WHERE release_id=$1 AND operation_id IN ($2,$3)", f.a, external, manual)
	var detail catalog.ReleaseDetail
	getJSON(t, f.application, &f.admin, path, &detail)
	if detail.Description != nil {
		t.Fatalf("介绍被转移到目标发行：%+v", detail.Description)
	}
}

func TestPostgreSQLReleaseDescriptionRedo(t *testing.T) {
	stages := newRedoStageFixture(t, 1, nil, nil)
	f := stages.curationFixture
	f.a = stages.releases[0]
	linkDescriptionGroup(t, f, descriptionMBID)
	applyWikiDescription(t, f)
	rev := readReleaseDescription(t, f).Revision
	requireDescriptionEdit(t, putDescription(t, f.application, &f.admin, f.a, uuid.New(), rev, "重做前"), f.a, "manual", rev+1)
	run := stages.startAndWaitForScan(t, apicontract.RedoSettled)
	stages.finishProgramPass(t, run)
	requireRedoDone(t, f, run.ID, "corrections", "query", "judgement")
	b3RequireCount(t, f.application, 0, "SELECT count(*) FROM ("+catalog.ReleaseDescriptionRowsSQL+") d")
	b3RequireCount(t, f.application, 0, "SELECT count(*) FROM operations WHERE operation_type IN ('release_manual_description','release_external_description')")
}

func TestPostgreSQLReleaseDescriptionSubsonic(t *testing.T) {
	f := newSubsonicBrowseFixture(t)
	f.publish(t)
	main, alt := f.albums[subsonicZebra], f.albums[subsonicAlt]
	for _, tc := range []struct{ release, text string }{{alt.release, "其他版本 & 附录"}, {main.release, "代表版本 <序言>"}} {
		var detail catalog.ReleaseDetail
		getJSON(t, f.app, &f.admin, "/api/v1/releases/"+tc.release, &detail)
		requireDescriptionEdit(t, putDescription(t, f.app, &f.admin, tc.release, uuid.New(), detail.Revision, tc.text), tc.release, "manual", detail.Revision+1)
		for _, endpoint := range []string{"getAlbumInfo", "getAlbumInfo2"} {
			for _, format := range []string{"xml", "json"} {
				got := subsonicBrowseResult[protocol.AlbumInfo](t, f, format, endpoint, "albumInfo", "id", main.group)
				if got.Notes != tc.text {
					t.Errorf("%s %s notes=%q，期望 %q", endpoint, format, got.Notes, tc.text)
				}
			}
		}
	}
}

func recordReleaseDescriptionOperations(t *testing.T, samples *apiSampleRecorder) {
	t.Helper()
	f := newCurationFixture(t)
	mustExec(t, f.application, "UPDATE users SET username='description-curator' WHERE id=$1", f.admin.id)
	f.enable(t)
	linkDescriptionGroup(t, f, descriptionMBID)
	external := applyWikiDescription(t, f)
	rev := readReleaseDescription(t, f).Revision
	manual := requireDescriptionEdit(t, putDescription(t, f.application, &f.admin, f.a, uuid.New(), rev, "管理员填写的专辑介绍。"), f.a, "manual", rev+1)
	record := func(name string) {
		t.Helper()
		r := f.application.request(t, http.MethodGet, "/api/v1/operations?release_id="+f.a, nil, &f.admin, map[string]string{"X-Request-ID": sampleRequestID})
		samples.record("operations/"+name, r, 200, external, manual)
	}
	record("release-description")
	f.undo(t, manual)
	f.undo(t, external)
	record("release-description-reverted")
}

type descriptionUpstream struct {
	zh, en, audio        string
	offline              bool
	hits, zhHits, enHits atomic.Int64
}

func newDescriptionProgram(t *testing.T, u *descriptionUpstream) *programFixture {
	t.Helper()
	f := newArtistProgram(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		switch r.URL.Path {
		case "/ws/2/release-group/" + descriptionMBID:
			fmt.Fprintf(w, `{"id":%q,"title":"Album A","relations":[{"type":"wikidata","url":{"resource":"https://www.wikidata.org/wiki/Q123"}}]}`, descriptionMBID)
		case "/wikidata/w/api.php":
			fmt.Fprintf(w, `{"entities":{"Q123":{"id":"Q123","claims":{"P436":[{"rank":"normal","mainsnak":{"datavalue":{"value":%q}}}]},"sitelinks":{"zhwiki":{"title":"Album_A"},"enwiki":{"title":"Album_A"}}}}}`, descriptionMBID)
		case "/zh/api/rest_v1/page/summary/Album_A", "/en/api/rest_v1/page/summary/Album_A":
			lang := r.URL.Path[1:3]
			text := u.zh
			if lang == "en" {
				text = u.en
				u.enHits.Add(1)
			} else {
				u.zhHits.Add(1)
			}
			if u.offline {
				w.Header().Set("Retry-After", "17")
				w.WriteHeader(503)
				return
			}
			fmt.Fprintf(w, `{"lang":%q,"title":"Album A","wikibase_item":"Q123","extract":%q}`, lang, text)
		case "/api/v1/json/synthetic/album-mb.php":
			fmt.Fprintf(w, `{"album":[{"idAlbum":"42","strMusicBrainzID":%q,"strDescription":%q}]}`, descriptionMBID, u.audio)
		default:
			t.Errorf("意外请求 %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	opts := func(path string) sources.Options {
		return sources.Options{BaseURL: server.URL + path, MockHost: sources.NewMockHost(server.URL),
			NewClient: func(egress.Options) (*http.Client, error) { return server.Client(), nil }, Limiter: sources.NewLimiter(0, nil, nil),
			Keys: func(ctx context.Context) (map[string]string, error) { return f.gate.Keys(ctx, "theaudiodb") }}
	}
	f.gate = curation.NewSources(f.application.database,
		curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Releases: f.source, Recordings: f.source, ReleaseLinks: musicbrainz.New(opts("/ws/2"))},
		curation.SourceRegistration{Declaration: wikidata.Declaration(), ReleaseLinks: wikidata.New(opts("/wikidata"))},
		curation.SourceRegistration{Declaration: wikipedia.Declaration(), ReleaseDescriptions: wikipedia.New(opts(""))},
		curation.SourceRegistration{Declaration: theaudiodb.Declaration(), ReleaseDescriptions: theaudiodb.New(opts(""))},
	).WithScanCheck(f.scanCheck).WithKeyStore(newInstanceSecrets(f.application.dataDirectory))
	if u.audio != "" {
		_, err := f.gate.SetKey(t.Context(), "theaudiodb", "api_key", f.admin.id, "synthetic")
		requireCurationOK(t, err)
	}
	return f
}

func TestPostgreSQLReleaseDescriptionProgram(t *testing.T) {
	for _, tc := range []struct {
		name, zh, en, audio, source, lang, text, status string
		reorder, offline                                bool
	}{
		{"default", "中文导语[1]。", "English", "Audio", "wikipedia", "zh", "中文导语。", "done", false, false},
		{"fallback", "", "English", "", "wikipedia", "en", "English", "done", false, false},
		{"reordered", "中文导语。", "English", "Audio", "theaudiodb", "en", "Audio", "done", true, false},
		{"empty", "", "", "", "", "", "", "done", false, false},
		{"offline", "", "", "", "", "", "", "try_later", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &descriptionUpstream{zh: tc.zh, en: tc.en, audio: tc.audio, offline: tc.offline}
			f := newDescriptionProgram(t, u)
			_, album := f.tagged(t)
			album.Group.ID = descriptionMBID
			f.source.releases[album.ID] = album
			if tc.reorder {
				_, err := f.gate.SetOrder(t.Context(), "album_description", 0, []string{"theaudiodb", "wikipedia"})
				requireCurationOK(t, err)
			}
			f.run(t)
			f.assertRelease(t, f.a, "matched", "tag_id")
			state := f.stateFor(t, "album_description", f.a)
			if state.Status != tc.status || u.hits.Load() == 0 {
				t.Fatalf("介绍状态=%+v，请求=%d，期望 %s", state, u.hits.Load(), tc.status)
			}
			got := readReleaseDescription(t, f.curationFixture).Description
			if tc.text == "" {
				if got != nil || u.zhHits.Load() == 0 {
					t.Fatalf("期望尝试后未命中，得到 %+v，中文请求 %d", got, u.zhHits.Load())
				}
				return
			}
			if got == nil || got.Source != tc.source || got.Lang != tc.lang || got.Text != tc.text || catalog.MediaRank(got.Source) != 3 {
				t.Fatalf("介绍=%+v，期望 %s/%s/%s", got, tc.source, tc.lang, tc.text)
			}
			if tc.source == "wikipedia" {
				if got.License == nil || *got.License != "CC BY-SA 4.0" || got.SourceURL == nil || *got.SourceURL != "https://"+tc.lang+".wikipedia.org/wiki/Album_A" || u.zhHits.Load() == 0 || (tc.lang == "en") != (u.enHits.Load() > 0) {
					t.Fatalf("维基百科来源或语言回退不符：%+v，中文 %d，英文 %d", got, u.zhHits.Load(), u.enHits.Load())
				}
			} else if got.License != nil || u.zhHits.Load() != 0 {
				t.Fatalf("自定义顺序应先取 TheAudioDB：%+v", got)
			}
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_external_descriptions WHERE release_id=$1 AND basis_source='musicbrainz' AND basis_id=$2`, f.a, descriptionMBID)
			if tc.name == "default" {
				f.undo(t, f.linkOwner(t, f.a))
				b3RequireCount(t, f.application, 0, "SELECT count(*) FROM release_external_descriptions")
				b3RequireCount(t, f.application, 0, "SELECT count(*) FROM curation_suppressions WHERE subject='album_description'")
			}
		})
	}
}

func TestPostgreSQLReleaseDescriptionWaiting(t *testing.T) {
	u := &descriptionUpstream{zh: "等待识别后才写入。"}
	f := newDescriptionProgram(t, u)
	linkDescriptionGroup(t, f.curationFixture, descriptionMBID)
	_, album := f.tagged(t)
	album.Group.ID = descriptionMBID
	f.source.releases[album.ID] = album
	f.source.hook = func(method string) error {
		if method == "ReleaseByID" && f.source.callCount(method) == 1 {
			return sources.ErrTryLater
		}
		return nil
	}
	f.run(t)
	state := f.stateFor(t, "release", f.a)
	if state.Status != "try_later" || u.hits.Load() != 0 {
		t.Fatalf("识别应处于重试等待，状态=%+v，介绍出站 %d", state, u.hits.Load())
	}
	f.clock.advance(t, 5*time.Second)
	if got := readReleaseDescription(t, f.curationFixture).Description; got == nil || got.Text != u.zh {
		t.Fatalf("识别完成后介绍=%+v，识别状态=%+v", got, f.stateFor(t, "release", f.a))
	}
	owner := programString(t, f.application, "SELECT operation_id FROM release_external_descriptions WHERE release_id=$1", f.a)
	f.undo(t, owner)
	f.clock.advance(t, time.Minute)
	b3RequireCount(t, f.application, 0, "SELECT count(*) FROM release_external_descriptions")
	if state := f.stateFor(t, "album_description", f.a); state.Status != "done" || u.enHits.Load() == 0 {
		t.Fatalf("重新整理应跳过已屏蔽的中文条目并查询英文，状态=%+v，英文请求 %d", state, u.enHits.Load())
	}
}

func TestPostgreSQLReleaseDescriptionProjection(t *testing.T) {
	u := &descriptionUpstream{}
	f := newDescriptionProgram(t, u)
	linkDescriptionGroup(t, f.curationFixture, descriptionMBID)
	applyWikiDescription(t, f.curationFixture)
	// 模拟未经过链接变更钩子的旧数据，让投影自行发现失效依据。
	mustExec(t, f.application, "DELETE FROM external_links WHERE object_id=$1 AND object_type='release_group_match'", f.a)
	f.run(t)
	b3RequireCount(t, f.application, 0, "SELECT count(*) FROM release_external_descriptions")
	b3RequireCount(t, f.application, 0, "SELECT count(*) FROM curation_suppressions WHERE subject='album_description'")
	if u.hits.Load() != 0 {
		t.Fatalf("缺发行组仍然出站 %d 次", u.hits.Load())
	}
}
