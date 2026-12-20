package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/plugins"
	"github.com/qlqq/roomusic/backend/internal/plugins/runtime/runtimetest"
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
	return readReleaseDescriptionInLanguage(t, f, "zh-CN")
}

func readReleaseDescriptionInLanguage(t *testing.T, f *curationFixture, lang string) catalog.ReleaseDetail {
	t.Helper()
	r := f.application.request(t, http.MethodGet, "/api/v1/releases/"+f.a, nil, &f.admin, map[string]string{"X-ROOMusic-Locale": lang})
	requireStewardAPIStatus(t, r, http.StatusOK)
	var detail catalog.ReleaseDetail
	requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &detail))
	return detail
}

func putDescription(t *testing.T, app *integrationTestApplication, user *integrationTestUser, id, key string, revision int64, text string) *httptest.ResponseRecorder {
	t.Helper()
	return putDescriptionInLanguage(t, app, user, id, key, revision, text, "zh")
}

func putDescriptionInLanguage(t *testing.T, app *integrationTestApplication, user *integrationTestUser, id, key string, revision int64, text, lang string) *httptest.ResponseRecorder {
	t.Helper()
	return app.request(t, http.MethodPut, "/api/v1/releases/"+id+"/description", map[string]any{"expected_revision": revision, "text": text, "lang": lang}, user, idempotencyHeader(key))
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
	requireDescriptionEdit(t, putDescriptionInLanguage(t, app, &f.admin, f.a, uuid.New(), revision+2, "English introduction.", "en"), f.a, "manual", revision+3)
	f.undo(t, op)
	requireMediaText(t, readReleaseDescriptionInLanguage(t, f, "en").Description, "en", "manual", "English introduction.")
	got := readReleaseDescription(t, f)
	if got.Revision != revision+4 || got.Description == nil || got.Description.Source != "manual" || got.Description.Text != "原介绍" || got.Description.Lang != "zh" {
		t.Fatalf("撤销后版本=%d，介绍=%+v", got.Revision, got.Description)
	}
}

func TestPostgreSQLReleaseDescriptionReject(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	linkDescriptionGroup(t, f, descriptionMBID)
	external := applyWikiDescription(t, f)
	english := wikiDescriptionRequest(f.a)
	english.Description.Lang, english.Description.Text = "en", "English introduction."
	english.Description.ID = "https://en.wikipedia.org/wiki/Album_A"
	english.Description.SourceURL = english.Description.ID
	applied, err := f.writer.ApplyReleaseDescription(t.Context(), english)
	requireExternalApply(t, applied, err)
	revision := readReleaseDescription(t, f).Revision
	r := putDescription(t, f.application, &f.admin, f.a, uuid.New(), revision, "人工覆盖")
	requireDescriptionEdit(t, r, f.a, "manual", revision+1)
	if got := readReleaseDescription(t, f).Description; got == nil || got.Text != "人工覆盖" || catalog.MediaRank(got.Source) != 4 {
		t.Fatalf("人工层=%+v", got)
	}
	requireDescriptionSkip(t, f, "occupied")
	reject := func(rev int64, layer string) string {
		t.Helper()
		r := f.application.request(t, http.MethodPost, "/api/v1/releases/"+f.a+"/description/reject", map[string]any{"expected_revision": rev, "lang": "zh"}, &f.admin, idempotencyHeader(uuid.New()))
		return requireDescriptionEdit(t, r, f.a, layer, rev+1)
	}
	requireAPIError(t, f.application.request(t, http.MethodPost, "/api/v1/releases/"+f.a+"/description/reject", map[string]any{"expected_revision": revision + 1}, &f.admin, idempotencyHeader(uuid.New())), 400, "invalid_input")
	reject(revision+1, "manual")
	requireMediaText(t, readReleaseDescriptionInLanguage(t, f, "en").Description, "en", "wikipedia", english.Description.Text)
	if got := readReleaseDescription(t, f).Description; got == nil || got.Source != "wikipedia" || got.Text != "维基百科的专辑介绍。" {
		t.Fatalf("标错后外部层=%+v", got)
	}
	b3RequireCount(t, f.application, 0, "SELECT count(*) FROM curation_suppressions WHERE subject='album_description'")
	undo := reject(revision+2, "auto")
	b3RequireCount(t, f.application, 1, "SELECT count(*) FROM operations WHERE id=$1 AND reverts_operation_id=$2", undo, external)
	curationCRequireMarker(t, f, "release", f.a, "album_description", "wikipedia\x00"+descriptionPage, undo, map[string]any{"source": "wikipedia", "external_id": descriptionPage})
	requireDescriptionSkip(t, f, "suppressed")
	b3RequireCount(t, f.application, 0, "SELECT count(*) FROM release_external_descriptions WHERE release_id=$1 AND lang='zh'", f.a)
	requireMediaText(t, readReleaseDescription(t, f).Description, "en", "wikipedia", english.Description.Text)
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
	const english = "English notes on the alternate edition."
	var altDetail catalog.ReleaseDetail
	getJSON(t, f.app, &f.admin, "/api/v1/releases/"+alt.release, &altDetail)
	r := putDescriptionInLanguage(t, f.app, &f.admin, alt.release, uuid.New(), altDetail.Revision, english, "en")
	requireDescriptionEdit(t, r, alt.release, "manual", altDetail.Revision+1)

	artist, single := f.artists["Atlas Collective"], f.artists["Cedar Band"]
	const bioZH, bioEN = "中文艺人简介。", "English artist biography."
	for _, tc := range []struct{ id, lang, text string }{{artist, "zh", bioZH}, {artist, "en", bioEN}, {single, "en", bioEN}} {
		rev := readArtistMedia(t, f.app, &f.admin, tc.id).Revision
		r := artistMediaCommand(t, f.app, &f.admin, http.MethodPut, tc.id, "/bio", uuid.New(),
			map[string]any{"expected_revision": rev, "text": tc.text, "lang": tc.lang})
		requireArtistMediaEdit(t, r, tc.id, "", rev+1)
	}
	maple := f.albums[subsonicMaple]
	var mapleDetail catalog.ReleaseDetail
	getJSON(t, f.app, &f.admin, "/api/v1/releases/"+maple.release, &mapleDetail)
	r = putDescription(t, f.app, &f.admin, maple.release, uuid.New(), mapleDetail.Revision, "仅中文的介绍。")
	requireDescriptionEdit(t, r, maple.release, "manual", mapleDetail.Revision+1)

	for _, tc := range []struct {
		locale     any
		notes, bio string
	}{{nil, "代表版本 <序言>", bioZH}, {"en", english, bioEN}} {
		mustExec(t, f.app, "UPDATE users SET locale=$2 WHERE id=$1", f.admin.id, tc.locale)
		for _, format := range []string{"json", "xml"} {
			got := subsonicBrowseResult[protocol.AlbumInfo](t, f, format, "getAlbumInfo2", "albumInfo", "id", main.group)
			if got.Notes != tc.notes {
				t.Errorf("语言 %v、格式 %s 的专辑介绍=%q，期望 %q", tc.locale, format, got.Notes, tc.notes)
			}
			got = subsonicBrowseResult[protocol.AlbumInfo](t, f, format, "getAlbumInfo2", "albumInfo", "id", maple.group)
			if got.Notes != "仅中文的介绍。" {
				t.Errorf("语言 %v、格式 %s 的单语专辑介绍=%q", tc.locale, format, got.Notes)
			}
			person := subsonicBrowseResult[protocol.ArtistInfo](t, f, format, "getArtistInfo2", "artistInfo2", "id", artist)
			if person.Biography != tc.bio {
				t.Errorf("语言 %v、格式 %s 的艺人简介=%q，期望 %q", tc.locale, format, person.Biography, tc.bio)
			}
			person = subsonicBrowseResult[protocol.ArtistInfo](t, f, format, "getArtistInfo2", "artistInfo2", "id", single)
			if person.Biography != bioEN {
				t.Errorf("语言 %v、格式 %s 的单语艺人简介=%q", tc.locale, format, person.Biography)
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
	zh, en, audioZH, audio          string
	offline                         atomic.Bool
	hits, zhHits, enHits, audioHits atomic.Int64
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
			if u.offline.Load() {
				w.Header().Set("Retry-After", "17")
				w.WriteHeader(503)
				return
			}
			fmt.Fprintf(w, `{"lang":%q,"title":"Album A","wikibase_item":"Q123","extract":%q}`, lang, text)
		case "/api/v1/json/synthetic/album-mb.php":
			u.audioHits.Add(1)
			fmt.Fprintf(w, `{"album":[{"idAlbum":"42","strMusicBrainzID":%q,"strDescriptionCN":%q,"strDescription":%q}]}`, descriptionMBID, u.audioZH, u.audio)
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
	if u.audio != "" || u.audioZH != "" {
		_, err := f.gate.SetKey(t.Context(), "theaudiodb", "api_key", f.admin.id, "synthetic")
		requireCurationOK(t, err)
	}
	return f
}

func requireMediaText(t *testing.T, got *catalog.ArtistBio, lang, source, text string) {
	t.Helper()
	if got == nil || got.Lang != lang || got.Source != source || got.Text != text {
		t.Fatalf("介绍=%+v，期望 %s/%s/%s", got, lang, source, text)
	}
}

func TestPostgreSQLReleaseDescriptionProgram(t *testing.T) {
	for _, tc := range []struct {
		name, wikiZH, wikiEN, status         string
		reorder, offline, manual             bool
		wantZH, wantEN                       [3]string
		wikiZHCalls, wikiENCalls, audioCalls int64
		rows                                 int
	}{
		{"default", "中文导语[1]。", "English", "done", false, false, false,
			[3]string{"zh", "wikipedia", "中文导语。"}, [3]string{"en", "wikipedia", "English"}, 1, 1, 0, 2},
		{"fallback", "", "English", "done", false, false, false,
			[3]string{"en", "wikipedia", "English"}, [3]string{"en", "wikipedia", "English"}, 1, 1, 0, 1},
		{"reordered", "中文导语。", "English", "done", true, false, false,
			[3]string{"zh", "theaudiodb", "中文资料。"}, [3]string{"en", "theaudiodb", "Audio"}, 0, 0, 2, 2},
		{"empty", "", "", "done", false, false, false, [3]string{}, [3]string{}, 1, 1, 0, 0},
		{"offline", "", "", "try_later", false, true, false, [3]string{}, [3]string{}, 1, 0, 0, 0},
		{"manual_chinese", "中文导语。", "English", "done", false, false, true,
			[3]string{"zh", "manual", "手动中文。"}, [3]string{"en", "wikipedia", "English"}, 0, 1, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &descriptionUpstream{zh: tc.wikiZH, en: tc.wikiEN}
			if tc.name == "default" || tc.reorder {
				u.audioZH, u.audio = "中文资料。", "Audio"
			}
			u.offline.Store(tc.offline)
			f := newDescriptionProgram(t, u)
			_, album := f.tagged(t)
			album.Group.ID = descriptionMBID
			f.source.releases[album.ID] = album
			if tc.reorder {
				_, err := f.gate.SetOrder(t.Context(), "album_description", 0, []string{"theaudiodb", "wikipedia"})
				requireCurationOK(t, err)
			}
			if tc.manual {
				rev := readReleaseDescription(t, f.curationFixture).Revision
				r := putDescription(t, f.application, &f.admin, f.a, uuid.New(), rev, tc.wantZH[2])
				requireDescriptionEdit(t, r, f.a, "manual", rev+1)
			}
			f.run(t)
			f.assertRelease(t, f.a, "matched", "tag_id")
			state := f.stateFor(t, "album_description", f.a)
			if state.Status != tc.status {
				t.Fatalf("介绍状态=%+v，期望 %s", state, tc.status)
			}
			if zh, en, audio := u.zhHits.Load(), u.enHits.Load(), u.audioHits.Load(); zh != tc.wikiZHCalls || en != tc.wikiENCalls || audio != tc.audioCalls {
				t.Fatalf("维基中文、英文及 TheAudioDB 请求数=%d/%d/%d，期望 %d/%d/%d", zh, en, audio, tc.wikiZHCalls, tc.wikiENCalls, tc.audioCalls)
			}
			for lang, want := range map[string][3]string{"zh-CN": tc.wantZH, "en": tc.wantEN} {
				got := readReleaseDescriptionInLanguage(t, f.curationFixture, lang).Description
				if want[0] == "" {
					if got != nil {
						t.Fatalf("期望没有介绍，得到 %+v", got)
					}
					continue
				}
				requireMediaText(t, got, want[0], want[1], want[2])
				if got.Source == "wikipedia" && (got.License == nil || *got.License != "CC BY-SA 4.0" ||
					got.SourceURL == nil || *got.SourceURL != "https://"+got.Lang+".wikipedia.org/wiki/Album_A") {
					t.Fatalf("维基百科许可或出处不符：%+v", got)
				}
				if got.Source == "theaudiodb" && got.License != nil {
					t.Fatalf("TheAudioDB 的可选许可字段应为空：%+v", got)
				}
			}
			f.assertCount(t, tc.rows, "SELECT count(*) FROM release_external_descriptions WHERE release_id=$1", f.a)
			if tc.reorder {
				f.assertCount(t, 2, "SELECT count(DISTINCT operation_id) FROM release_external_descriptions WHERE release_id=$1 AND external_id='42'", f.a)
			}
			if tc.name == "fallback" {
				hits := u.hits.Load()
				f.clock.advance(t, 7*time.Hour)
				after := f.stateFor(t, "album_description", f.a)
				if after.Status != "done" || after.Generation != state.Generation || after.InputDigest != state.InputDigest || u.hits.Load() != hits {
					t.Fatalf("单语来源重新排队：状态 %+v → %+v，请求 %d → %d", state, after, hits, u.hits.Load())
				}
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

const descriptionPlugin = "plugin:liner-notes"

func descriptionManifest(id, version string) plugins.Manifest {
	return plugins.Manifest{ID: id, Name: "合成专辑介绍", Author: "ROOMusic", Version: version, ABI: plugins.ABIVersion,
		Upstreams: []plugins.Upstream{{ID: "main", BaseURL: "https://notes.example.org"}}}
}

func descriptionWASM(t *testing.T, dir string) []byte {
	t.Helper()
	return runtimetest.Build(t, filepath.Join(dir, "plugins"), "../../plugins/examples/lyrics-demo", "../plugins/testdata/album_description.go")
}

// 独立的插件目录和模拟上游，与阶段 A 的内置来源共用整理闸门。
func descriptionInstaller(t *testing.T, f *programFixture, handler http.HandlerFunc) func(string) string {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	dir := t.TempDir()
	store, err := plugins.Open(t.Context(), f.application.database, dir, server.URL, slog.New(slog.NewTextHandler(io.Discard, nil)), f.gate.Keys, func(items []*plugins.Source) {
		f.gate.ReplacePlugins(pluginRegistrations(items))
	})
	requireCurationOK(t, err)
	t.Cleanup(store.Close)
	wasm := descriptionWASM(t, dir)
	return func(version string) string {
		t.Helper()
		preview, err := store.Preview(t.Context(), demoPluginArchive(t, descriptionManifest("liner-notes", version), wasm))
		requireCurationOK(t, err)
		item, err := store.Install(t.Context(), preview.Token)
		requireCurationOK(t, err)
		return item.SHA256
	}
}

func writePluginDescription(w http.ResponseWriter, lang string, echo bool) {
	w.Header().Set("Content-Type", "application/json")
	names := ""
	if echo {
		names = `,"title":"ＡＬＢＵＭ a","artist":"ａｒｔｉｓｔ A"`
	}
	text := "插件介绍。"
	if lang == "en" {
		text = "Plugin introduction."
	}
	fmt.Fprintf(w, `{"text":%q,"lang":%q,"source_url":"https://notes.example.org/42","external_id":"entry-42"%s}`, text, lang, names)
}

func requireProgramDescription(t *testing.T, f *programFixture, status, source, basis, id string, rank, rows int) {
	t.Helper()
	state := f.stateFor(t, "album_description", f.a)
	got := readReleaseDescription(t, f.curationFixture).Description
	if state.Status != status || got == nil || got.Source != source || catalog.MediaRank(got.Source) != rank {
		t.Fatalf("状态 %s，介绍 %+v，期望 %s、%s、等级 %d", state.Status, got, status, source, rank)
	}
	f.assertCount(t, rows, `SELECT count(*) FROM release_external_descriptions WHERE release_id=$1 AND source=$2 AND basis_source=$3 AND basis_id=$4`, f.a, source, basis, id)
}

func TestPostgreSQLReleaseDescriptionPluginGroup(t *testing.T) {
	for _, tc := range []struct {
		name, wikiZH, wikiEN string
		offline, pluginFirst bool
	}{
		{"fallback", "", "", false, false},
		{"builtin", "", "English", false, false},
		{"retry", "", "English", true, false},
		{"reordered", "维基中文。", "English", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &descriptionUpstream{zh: tc.wikiZH, en: tc.wikiEN}
			u.offline.Store(tc.offline)
			f := newDescriptionProgram(t, u)
			_, album := f.tagged(t)
			album.Group.ID = descriptionMBID
			f.source.releases[album.ID] = album
			var zh, en atomic.Int64
			install := descriptionInstaller(t, f, func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if q.Get("release_group_mbid") != descriptionMBID || q.Get("release_mbid") != album.ID {
					t.Errorf("插件收到的发行不符 %v", q)
				}
				switch q.Get("lang") {
				case "zh":
					zh.Add(1)
				case "en":
					en.Add(1)
					if tc.name != "fallback" {
						http.NotFound(w, r)
						return
					}
				default:
					t.Errorf("插件收到意外语言 %v", q)
				}
				writePluginDescription(w, q.Get("lang"), false)
			})
			install("1")
			f.sourceEnabled(t, descriptionPlugin, true)
			if tc.pluginFirst {
				orders, err := f.gate.ListOrders(t.Context())
				requireCurationOK(t, err)
				for _, order := range orders {
					if order.Capability == sources.ReleaseDescriptionLookup {
						_, err = f.gate.SetOrder(t.Context(), "album_description", order.Version, []string{descriptionPlugin, "wikipedia", "theaudiodb"})
						requireCurationOK(t, err)
					}
				}
			}
			f.run(t)
			status, pluginRows := "done", 1
			var wantWikiZH, wantWikiEN, wantPluginEN int64 = 1, 1, 1
			switch tc.name {
			case "fallback":
				pluginRows = 2
			case "builtin":
				wantPluginEN = 0
			case "reordered":
				wantWikiZH = 0
			case "retry":
				status = "try_later"
				wantWikiEN = 0 // 中文请求触发同一来源的退避。
			}
			requireProgramDescription(t, f, status, descriptionPlugin, "musicbrainz", descriptionMBID, 2, pluginRows)
			if zh.Load() != 1 || en.Load() != wantPluginEN || u.zhHits.Load() != wantWikiZH || u.enHits.Load() != wantWikiEN {
				t.Fatalf("插件与维基请求数分别为中英 %d/%d、%d/%d，期望 1/%d、%d/%d", zh.Load(), en.Load(), u.zhHits.Load(), u.enHits.Load(), wantPluginEN, wantWikiZH, wantWikiEN)
			}
			requireMediaText(t, readReleaseDescription(t, f.curationFixture).Description, "zh", descriptionPlugin, "插件介绍。")
			switch tc.name {
			case "fallback":
				requireMediaText(t, readReleaseDescriptionInLanguage(t, f.curationFixture, "en").Description, "en", descriptionPlugin, "Plugin introduction.")
				f.undo(t, f.linkOwner(t, f.a))
				f.assertCount(t, 0, "SELECT count(*) FROM release_external_descriptions")
				f.assertCount(t, 0, "SELECT count(*) FROM curation_suppressions WHERE subject='album_description'")
			case "retry":
				requireMediaText(t, readReleaseDescriptionInLanguage(t, f.curationFixture, "en").Description, "zh", descriptionPlugin, "插件介绍。")
				u.offline.Store(false)
				f.clock.advance(t, 7*time.Hour)
				requireProgramDescription(t, f, "done", descriptionPlugin, "musicbrainz", descriptionMBID, 2, 1)
				requireMediaText(t, readReleaseDescriptionInLanguage(t, f.curationFixture, "en").Description, "en", "wikipedia", tc.wikiEN)
				if zh.Load() != 1 || en.Load() != 1 || u.zhHits.Load() != 2 || u.enHits.Load() != 1 {
					t.Fatalf("重试后插件与维基请求数分别为中英 %d/%d、%d/%d，期望 1/1、2/1", zh.Load(), en.Load(), u.zhHits.Load(), u.enHits.Load())
				}
			default:
				requireMediaText(t, readReleaseDescriptionInLanguage(t, f.curationFixture, "en").Description, "en", "wikipedia", tc.wikiEN)
			}
		})
	}
}

func TestPostgreSQLReleaseDescriptionPluginName(t *testing.T) {
	u := &descriptionUpstream{}
	f := newDescriptionProgram(t, u)
	var english atomic.Bool
	install := descriptionInstaller(t, f, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("title") != "Album A" || q.Get("artist") != "Artist A" || q.Get("release_group_mbid") != "" || q.Get("release_mbid") != "" || q.Get("album_id") != "" {
			t.Errorf("按名字请求的字段不符 %v", q)
		}
		if q.Get("lang") == "en" {
			english.Store(true)
		}
		writePluginDescription(w, q.Get("lang"), true)
	})
	install("1")
	f.sourceEnabled(t, descriptionPlugin, true)
	f.run(t)
	requireProgramDescription(t, f, "done", descriptionPlugin, "plugin", descriptionPlugin, 2, 2)
	if u.hits.Load() != 0 || !english.Load() {
		t.Fatalf("按名字应查询两种语言，内置请求 %d，查询英文 %t", u.hits.Load(), english.Load())
	}

	// 新增发行组对应只会撤下依据已过期的 MusicBrainz 介绍。
	linkDescriptionGroup(t, f.curationFixture, descriptionMBID)
	f.assertCount(t, 2, "SELECT count(*) FROM release_external_descriptions WHERE release_id=$1 AND source=$2", f.a, descriptionPlugin)
	f.clock.advance(t, 7*time.Hour)
	requireProgramDescription(t, f, "done", descriptionPlugin, "plugin", descriptionPlugin, 2, 2)
	if u.zhHits.Load() == 0 || u.enHits.Load() == 0 {
		t.Fatal("建立对应后未查询内置来源")
	}
}

func TestPostgreSQLReleaseDescriptionPluginRevert(t *testing.T) {
	f := newDescriptionProgram(t, &descriptionUpstream{})
	var zh, en atomic.Int64
	install := descriptionInstaller(t, f, func(w http.ResponseWriter, r *http.Request) {
		lang := r.URL.Query().Get("lang")
		switch lang {
		case "zh":
			zh.Add(1)
		case "en":
			en.Add(1)
		}
		writePluginDescription(w, lang, true)
	})
	install("1")
	f.sourceEnabled(t, descriptionPlugin, true)
	f.run(t)
	requireProgramDescription(t, f, "done", descriptionPlugin, "plugin", descriptionPlugin, 2, 2)
	if zh.Load() != 1 || en.Load() != 1 {
		t.Fatalf("双语插件首轮请求数为中文 %d、英文 %d，期望各一次", zh.Load(), en.Load())
	}
	before := f.stateFor(t, "album_description", f.a)
	owner := programString(t, f.application, "SELECT operation_id FROM release_external_descriptions WHERE release_id=$1 AND lang='zh'", f.a)
	undo := f.undo(t, owner)["operation_id"].(string)
	curationCRequireMarker(t, f.curationFixture, "release", f.a, "album_description", descriptionPlugin+"\x00entry-42", undo, map[string]string{"source": descriptionPlugin, "external_id": "entry-42"})
	requireMediaText(t, readReleaseDescription(t, f.curationFixture).Description, "en", descriptionPlugin, "Plugin introduction.")
	ownerEN := programString(t, f.application, "SELECT operation_id FROM release_external_descriptions WHERE release_id=$1 AND lang='en'", f.a)
	f.undo(t, ownerEN)
	const page = "https://notes.example.org/42"
	for _, lang := range []string{"zh", "en"} {
		result, err := f.writer.ApplyReleaseDescription(t.Context(), curation.ReleaseDescriptionRequest{
			ReleaseID: f.a, Key: uuid.New(), Description: sources.ReleaseDescription{ID: "entry-42", Lang: lang, Text: "合成插件介绍。",
				Attribution: sources.Attribution{Source: descriptionPlugin, SourceURL: page}},
		})
		requireExternalError(t, result, err, 409, "nothing_to_apply", "suppressed")
	}
	// 插件取回的正文可以命中缓存，用工作代次和摘要确认重新整理。
	f.clock.advance(t, 7*time.Hour)
	if state := f.stateFor(t, "album_description", f.a); state.Status != "done" || state.Generation <= before.Generation || state.InputDigest == before.InputDigest {
		t.Fatalf("完整投影应重新整理，状态 %+v → %+v", before, state)
	}
	f.assertCount(t, 0, "SELECT count(*) FROM release_external_descriptions")
}

func TestPostgreSQLReleaseDescriptionPluginIDs(t *testing.T) {
	const first = "/plugins/notes-one/main/album_description"
	const second = "/plugins/notes-two/main/album_description"
	f := newMediaFixture(t, func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case first:
			http.NotFound(w, r)
		case second:
			writePluginDescription(w, r.URL.Query().Get("lang"), true)
		default:
			return false
		}
		return true
	})
	wasm := descriptionWASM(t, f.dataDirectory)
	id, _ := f.oneTrack(t, "Album A", "曲目", "Artist A")
	for _, tc := range []struct{ plugin, album string }{{"notes-one", "album-1"}, {"notes-two", "album-2"}} {
		f.install(t, descriptionManifest(tc.plugin, "1"), wasm, sources.ReleaseDescriptionLookup)
		f.enable(t, "plugin:"+tc.plugin, true)
		f.link(t, "plugin:"+tc.plugin, "release", id, tc.album)
	}
	f.run(t)
	for path, album := range map[string]string{first: "album-1", second: "album-2"} {
		zh := url.Values{"release_group_mbid": {""}, "release_mbid": {""}, "album_id": {album}, "title": {"Album A"}, "artist": {"Artist A"}, "lang": {"zh"}}
		en := url.Values{"release_group_mbid": {""}, "release_mbid": {""}, "album_id": {album}, "title": {"Album A"}, "artist": {"Artist A"}, "lang": {"en"}}
		if q := f.queries(path); !reflect.DeepEqual(q, []url.Values{zh, en}) {
			t.Errorf("%s 收到 %v，期望 %v", path, q, []url.Values{zh, en})
		}
	}
	f.count(t, 2, `SELECT count(*) FROM release_external_descriptions WHERE release_id=$1 AND source='plugin:notes-two' AND basis_source='plugin' AND basis_id=source`, id)
}

func TestPostgreSQLReleaseDescriptionNoPlugin(t *testing.T) {
	f := newMediaFixture(t, nil)
	f.coverPlugin(t)
	id, _ := f.oneTrack(t, "Album A", "曲目", "Artist A")
	f.run(t)
	f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='album_description' AND target_id=$1 AND status='done'`, id)
	f.count(t, 0, "SELECT count(*) FROM release_external_descriptions")
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) != 0 {
		t.Fatalf("无发行组且插件只支持封面，出现意外请求 %v", f.requests)
	}
}

func TestPostgreSQLReleaseDescriptionPluginDigest(t *testing.T) {
	u := &descriptionUpstream{}
	f := newDescriptionProgram(t, u)
	var hits atomic.Int64
	install := descriptionInstaller(t, f, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.NotFound(w, r)
	})
	hash := install("1")
	f.run(t)
	check := func(step string, previous curation.WorkState, requests int64) curation.WorkState {
		t.Helper()
		state := f.stateFor(t, "album_description", f.a)
		if state.Status != "done" || state.InputDigest == previous.InputDigest || !state.UpdatedAt.After(previous.UpdatedAt) || hits.Load() != requests || u.hits.Load() != 0 {
			t.Fatalf("%s 后状态 %s，摘要 %s → %s，更新时间 %s → %s，插件请求 %d，期望 %d，内置请求 %d", step, state.Status, previous.InputDigest, state.InputDigest, previous.UpdatedAt, state.UpdatedAt, hits.Load(), requests, u.hits.Load())
		}
		return state
	}
	off := check("安装", curation.WorkState{}, 0)
	f.sourceEnabled(t, descriptionPlugin, true)
	f.clock.advance(t, time.Minute)
	on := check("启用", off, 2)
	// 升级会重置开关。固定重新启用的时间，只让包哈希影响摘要。
	var enabledAt time.Time
	requireCurationOK(t, f.application.database.QueryRow("SELECT updated_at FROM curation_source_settings WHERE source=$1", descriptionPlugin).Scan(&enabledAt))
	if install("2") == hash {
		t.Fatal("升级没有改变包哈希")
	}
	f.sourceEnabled(t, descriptionPlugin, true)
	mustExec(t, f.application, "UPDATE curation_source_settings SET updated_at=$2 WHERE source=$1", descriptionPlugin, enabledAt)
	f.clock.advance(t, 7*time.Hour)
	upgraded := check("升级", on, 4)
	f.sourceEnabled(t, descriptionPlugin, false)
	f.clock.advance(t, time.Minute)
	check("停用", upgraded, 4)
}
