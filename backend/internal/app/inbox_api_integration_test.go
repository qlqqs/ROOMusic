package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const inboxPath = "/api/v1/admin/inbox"
const inboxSamples = "inbox"
const inboxUsername = "合成待处理管理员"

type inboxActor struct {
	Kind  string
	User  *struct{ ID, Username string }
	Model *string
}

func requireInboxActor(t *testing.T, raw json.RawMessage, kind, admin, model string) {
	t.Helper()
	var actor inboxActor
	requireCurationOK(t, json.Unmarshal(raw, &actor))
	var keys map[string]json.RawMessage
	requireCurationOK(t, json.Unmarshal(raw, &keys))
	if len(keys) != 3 || keys["user"] == nil || keys["model"] == nil || actor.Kind != kind ||
		(kind == "user" && (actor.User == nil || actor.User.ID != admin || actor.User.Username != inboxUsername)) ||
		(kind != "user" && actor.User != nil) ||
		(kind == "model" && (actor.Model == nil || *actor.Model != model)) ||
		(kind != "model" && actor.Model != nil) {
		t.Fatalf("处理者 %s，期望 %s、用户 %s、模型 %s", raw, kind, admin, model)
	}
}

type inboxTestItem struct {
	Key, Kind string
	GroupID   string `json:"group_id"`
	At        time.Time
	Release   *struct{ ID, Title string }
	Claim     map[string]any
	Artist    map[string]any
	Open      *struct {
		Source *struct {
			State      string
			Candidates int
		}
		Fields, Plugin    int
		Grouping          bool
		MissingTracks     int  `json:"missing_tracks"`
		CorrectionShelved bool `json:"correction_shelved"`
	}
	Done []struct {
		Category string
		Count    int
		At       time.Time
		By       json.RawMessage
	}
}

type inboxTestPage struct {
	Items      []inboxTestItem
	Summary    map[string]map[string]int
	Pagination struct {
		Page  int
		Size  int `json:"page_size"`
		Total int
	}
}

func readInbox(t *testing.T, app *integrationTestApplication, admin *integrationTestUser, query string) (inboxTestPage, *httptest.ResponseRecorder) {
	t.Helper()
	r := app.request(t, http.MethodGet, inboxPath+query, nil, admin, nil)
	requireStewardAPIStatus(t, r, http.StatusOK)
	var page inboxTestPage
	requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &page))
	if page.Items == nil {
		t.Fatalf("待处理列表缺少 items 数组：%s", r.Body)
	}
	return page, r
}

func requireInboxKeys(t *testing.T, page inboxTestPage, keys ...string) {
	t.Helper()
	got := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		got = append(got, item.Key)
	}
	if !slices.Equal(got, keys) {
		t.Fatalf("待处理键 %v，期望 %v", got, keys)
	}
}

func inboxSampleRecorder(t *testing.T, app *integrationTestApplication, user integrationTestUser) *apiSampleRecorder {
	t.Helper()
	recorder := newAPISampleRecorder(t, app)
	recorder.scope = inboxSamples
	recorder.forbid(user.token)
	recorder.forbid(app.dataDirectory)
	return recorder
}

func seedInboxPluginResult(t *testing.T, app *integrationTestApplication, id, source, status string, at time.Time) {
	t.Helper()
	digest := programString(t, app, `SELECT curation_release_file_digest($1)`, id)
	requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, curation.WorkState{
		Subject: "plugin_release", TargetID: id, RuleVersion: program.MatchRuleVersion, FileDigest: digest, Status: "done", Generation: 4,
	}))
	requireCurationOK(t, curation.SaveReleaseMatchResult(t.Context(), app.database, id, curation.ReleaseMatchResult{
		Source: source, Status: status, CheckedAt: &at,
	}))
}

func TestPostgreSQLInboxAPISamples(t *testing.T) {
	f := newRelaxedMatchFixture(t)
	app := f.application
	mustExec(t, app, `UPDATE users SET username=$2 WHERE id=$1`, f.admin.id, inboxUsername)
	samples := inboxSampleRecorder(t, app, f.admin)
	plugins := identificationFixture{pluginTestHost: &pluginTestHost{integrationTestApplication: app, admin: f.admin}}
	plugins.addPlugin(t, identFirst, "1.0.0")
	plugins.addPlugin(t, identSecond, "1.0.0")

	objectKeys := seedInboxObjects(t, f)
	seedInboxDone(t, f)
	sourceA, sourceB, unidentified := f.release(t, 1), f.release(t, 2), f.release(t, 3)
	hiddenByPlugin, hiddenByMB, failed := f.release(t, 4), f.release(t, 5), f.release(t, 6)
	testsupport.PendingArtworkFixture(t, app.database, sourceA, sourceB, hiddenByPlugin, hiddenByMB, failed)
	since := f.checkedAt.Add(-time.Hour)
	requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, curation.WorkState{
		Subject: "release", TargetID: failed, RuleVersion: program.MatchRuleVersion, MatchRuleVersion: program.MatchRuleVersion, Status: "query_error",
		Result: c9JSON(map[string]any{"retry": map[string]any{"kind": "album", "source": "musicbrainz", "reason": "invalid_response", "since": since, "failed_at": f.checkedAt}}),
	}))
	for _, id := range []string{sourceA, sourceB, hiddenByPlugin} {
		seedUnmatchedResult(t, app, id, &f.checkedAt)
	}
	seedInboxPluginResult(t, app, sourceA, identFirst, "unmatched", f.checkedAt)
	seedInboxPluginResult(t, app, sourceA, identSecond, "conflict", f.checkedAt)
	mustExec(t, app, `UPDATE curation_release_match_results SET candidates='[{},{}]' WHERE release_id=$1 AND source=$2`, sourceA, identSecond)
	seedInboxPluginResult(t, app, hiddenByPlugin, identFirst, "matched", f.checkedAt)
	seedInboxPluginResult(t, app, hiddenByMB, identFirst, "unmatched", f.checkedAt)
	requireCurationOK(t, curation.SaveReleaseMatchResult(t.Context(), app.database, hiddenByMB, curation.ReleaseMatchResult{Source: "musicbrainz", Status: "matched"}))
	mustExec(t, app, `INSERT INTO release_attachments(release_id,relative_path,kind,image_format,width,height) VALUES ($1,'b/booklet.png','image','png',7,9)`, f.b)
	testsupport.CompleteAttentionFixture(t, app.database, f.b, unidentified)
	seedUnidentifiedMetadataIssue(t, app, unidentified)
	mustExec(t, app, `UPDATE catalog_attention_items SET detected_at=$2 WHERE release_id=$1`, unidentified, f.checkedAt.Add(time.Hour))

	open, response := readInbox(t, app, &f.admin, "")
	samples.record("inbox/open", response, 200)
	wantSummary := map[string]map[string]int{
		"open": {"all": 10, "artwork": 2, "source": 4, "fields": 1, "grouping": 1, "missing_tracks": 1, "correction_shelved": 1, "claim": 1, "artist": 4, "report": 0},
		"done": {"all": 7, "reviewed": 2, "ignored": 1, "relaxed": 2, "corrected": 2},
	}
	if !reflect.DeepEqual(open.Summary, wantSummary) || open.Pagination.Page != 1 || open.Pagination.Size != 50 || open.Pagination.Total != wantSummary["open"]["all"] ||
		len(open.Items) != open.Pagination.Total {
		t.Fatalf("待处理分页或汇总为 %+v，期望 %v", open, wantSummary)
	}
	for i, item := range open.Items {
		if item.At.IsZero() || item.Done != nil ||
			(i > 0 && (open.Items[i-1].At.Before(item.At) || (open.Items[i-1].At.Equal(item.At) && open.Items[i-1].Key >= item.Key))) {
			t.Fatalf("待处理顺序或状态有误：%+v", open.Items)
		}
	}
	sourceKeys := []string{"release:" + unidentified, "release:" + sourceA, "release:" + sourceB, "release:" + failed}
	for _, category := range []string{"source", "fields", "artwork", "grouping", "missing_tracks", "correction_shelved", "claim", "artist"} {
		t.Run(category, func(t *testing.T) {
			page, response := readInbox(t, app, &f.admin, "?view=open&category="+category)
			samples.record("inbox/open-"+category, response, 200)
			if !reflect.DeepEqual(page.Summary, wantSummary) || page.Pagination.Total != wantSummary["open"][category] {
				t.Fatalf("%s 分页或汇总为 %+v", category, page)
			}
			switch category {
			case "source":
				requireInboxKeys(t, page, sourceKeys...)
				for i, state := range []string{"unidentified", "conflict", "unmatched", "query_error"} {
					s := page.Items[i].Open.Source
					if s == nil || s.State != state || s.Candidates != []int{0, 2, 0, 0}[i] {
						t.Fatalf("%s 来源状态：%+v", page.Items[i].Key, s)
					}
				}
			case "artwork":
				requireInboxKeys(t, page, "release:"+f.b, "release:"+unidentified)
			case "claim", "artist":
				assertInboxObjects(t, f, page, category, objectKeys)
			default:
				requireInboxKeys(t, page, "release:"+f.b)
				item := page.Items[0]
				if item.Kind != "release" || item.Release == nil || item.Release.ID != f.b || item.Release.Title != "Album B" ||
					item.GroupID != f.groupB || item.Open == nil || item.Open.Fields != 2 || item.Open.Plugin != 0 || !item.Open.Grouping ||
					item.Open.MissingTracks != 1 || !item.Open.CorrectionShelved || item.Open.Source != nil {
					t.Fatalf("发行问题结构：%+v", item)
				}
			}
		})
	}
	for i := range len(sourceKeys) + 1 {
		page, _ := readInbox(t, app, &f.admin, fmt.Sprintf("?category=source&page=%d&page_size=1", i+1))
		if !reflect.DeepEqual(page.Summary, wantSummary) || page.Pagination.Page != i+1 || page.Pagination.Size != 1 || page.Pagination.Total != len(sourceKeys) {
			t.Fatalf("第 %d 页：%+v", i+1, page)
		}
		want := sourceKeys[i:min(i+1, len(sourceKeys))]
		requireInboxKeys(t, page, want...)
	}

	recordInboxDone(t, f, samples, wantSummary, objectKeys["ignored"])
	for _, query := range []string{"?view=other", "?view=", "?view=open&view=done", "?category=other", "?view=done&category=source", "?category=source&category=fields"} {
		requireAPIError(t, app.request(t, "GET", inboxPath+query, nil, &f.admin, nil), 400, "invalid_filter")
	}
	for _, query := range []string{"?page=0", "?page=no", "?page_size=-1", "?page_size=101"} {
		requireAPIError(t, app.request(t, "GET", inboxPath+query, nil, &f.admin, nil), 400, "invalid_pagination")
	}
	requireAPIError(t, app.request(t, "GET", inboxPath, nil, nil, nil), 401, "unauthorized")
	requireAPIError(t, app.request(t, "GET", inboxPath, nil, &f.ordinary, nil), 403, "forbidden")
	recordInboxReportSamples(t, f, samples)
	samples.finish()
}

func recordInboxReportSamples(t *testing.T, f relaxedMatchFixture, samples *apiSampleRecorder) {
	app := f.application
	ctx := t.Context()
	service := newIssueReports(app.database, config.Server{}, &diagnostics.Service{})
	now := time.Now()
	conversation, err := service.Reserve(ctx, f.admin.id, "dev", "sample", now.Add(-time.Hour), now.Add(time.Hour))
	requireCurationOK(t, err)
	file := service.Tools()[1].Handler
	caller := tool.Caller{User: identity.User{ID: f.admin.id, Role: "admin"}, Source: tool.SourceDiagnosis, ConversationID: conversation}
	raw, err := file(ctx, caller, json.RawMessage(`{"verdict":"environment","title":"音乐目录只读","what_happened":"扫描无法写入音乐目录。","fix":{"kind":"on_server","steps":["检查测试挂载配置"],"commands":["mount"]}}`))
	requireCurationOK(t, err)
	var report struct{ ID string }
	requireCurationOK(t, json.Unmarshal(raw, &report))
	path := "/api/v1/admin/steward/reports/" + report.ID
	_, response := readInbox(t, app, &f.admin, "?category=report")
	samples.record("inbox/open-report", response, 200)
	samples.record("inbox/report-fix", app.request(t, "GET", path, nil, &f.admin, nil), 200)
	_, err = file(ctx, caller, json.RawMessage(`{"verdict":"bug","title":"扫描结束失败","what_happened":"扫描未写入终态。","duplicates":[{"number":42,"title":"扫描未结束","state":"open"}]}`))
	requireCurationOK(t, err)
	samples.record("inbox/report-opened", app.request(t, "POST", path+"/opened", nil, &f.admin, nil), 200)
	samples.record("inbox/report-closed", app.request(t, "POST", path+"/close", nil, &f.admin, nil), 200)
}

func seedInboxObjects(t *testing.T, f relaxedMatchFixture) map[string]string {
	t.Helper()
	app := f.application
	f.correct(t, f.a, 1, map[string]any{"title": setChange("合成待认领发行")})
	mustExec(t, app, `UPDATE tracks SET source_status='missing',observed_at='2026-01-02T00:00:00Z' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.a)
	mustExec(t, app, `INSERT INTO release_grouping_evidence(release_id,candidate_kind,rule_id,source_refs,reason)
		VALUES($1,'same_dir_split','organizer_v2','["b/01.flac","b/02.flac"]','same_directory_conflict')`, f.b)
	mustExec(t, app, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
		SELECT gen_random_uuid(),media.id,9,'合成缺失曲目','Artist B',1,$2,'b/09.flac','missing','2026-01-02T00:00:00Z','physical'
		FROM media WHERE media.release_id=$1`, f.b, f.rootID)
	seedShelvedMetadataIssue(t, app, f.b)

	artists := &artistSamples{t: t, app: app, admin: f.admin}
	a, releaseA, _ := seedCandidateArtist(t, f.groupEnvironment, 21, "潮岸合奏", "present")
	b, releaseB, _ := seedCandidateArtist(t, f.groupEnvironment, 22, "山径独奏", "present")
	c, _, _ := seedCandidateArtist(t, f.groupEnvironment, 23, "港湾三重奏", "present")
	d, _, _ := seedCandidateArtist(t, f.groupEnvironment, 24, "岛屿乐团", "present")
	artists.publish()
	track, _ := externalTrack(t, app, releaseA)
	for _, pair := range [][2]string{{a, b}, {c, d}} {
		mustExec(t, app, `INSERT INTO artist_candidate_signals(left_key_id,right_key_id,kind,release_id,track_id,role,left_name,right_name)
			SELECT l.id,r.id,'album_track_one_to_one',$3,$4,'album_artist',a.initial_name,b.initial_name
			FROM artist_name_keys l JOIN artists a ON a.id=l.initial_artist_id, artist_name_keys r JOIN artists b ON b.id=r.initial_artist_id
			WHERE a.id=$1 AND b.id=$2`, pair[0], pair[1], releaseA, track)
	}
	// 同一外部编号的艺人对不能与名称忽略互相抑制。
	linkArtistMedia(t, app, b, artistMediaMBID)
	linkArtistMedia(t, app, c, artistMediaMBID)
	mustExec(t, app, `UPDATE external_links SET created_at='2026-01-03T00:00:00Z' WHERE object_type='artist'`)
	exception := seedArtistIdentityCandidate(t, artists, c, f.checkedAt.Add(-time.Hour))
	pending := seedVerificationCandidate(t, app, releaseB, "verify_artist_merge", "shelved", "",
		curation.VerificationCandidate{ReleaseID: releaseB, ArtistA: b, ArtistB: a, Before: "山径独奏", After: "潮岸合奏", Field: "artist_merge", ExternalID: artistMediaMBID},
		f.checkedAt.Add(-2*time.Hour))
	items := getArtistCandidatePage(artists, "")["items"].([]any)
	i := slices.IndexFunc(items, func(item any) bool {
		return item.(map[string]any)["left"].(map[string]any)["id"] == c
	})
	if i < 0 {
		t.Fatalf("缺少合成的名称候选：%v", items)
	}
	r := artists.call("POST", "/api/v1/artists/"+c+"/candidate-ignore", map[string]any{
		"expected_revision": artists.revision(c), "other_artist_id": d, "other_expected_revision": artists.revision(d),
		"key_pairs": items[i].(map[string]any)["key_pairs"], "ignored": true,
	}, &f.admin)
	requireStewardAPIStatus(t, r, 200)
	operation := decodeJSONMap(t, r)["operation_id"].(string)
	ignored := getArtistCandidatePage(artists, "?ignored=true")["items"].([]any)
	if len(ignored) != 1 {
		t.Fatalf("已忽略名称候选：%v", ignored)
	}
	info := ignored[0].(map[string]any)["ignored"].(map[string]any)
	if info["operation_id"] != operation || info["at"] == "" {
		t.Fatalf("忽略详情：%v", info)
	}
	by, err := json.Marshal(info["by"])
	requireCurationOK(t, err)
	requireInboxActor(t, by, "user", f.admin.id, "")
	return map[string]string{
		"name": "artist:name:" + a + ":" + b, "same_external": "artist:same_external:" + artistMediaMBID,
		"resolve_artist_identity": "artist:identity:exception:" + exception, "verify_artist_merge": "artist:identity:pending:" + pending,
		"ignored": "artist:name:" + c + ":" + d,
	}
}

func assertInboxObjects(t *testing.T, f relaxedMatchFixture, page inboxTestPage, category string, artistKeys map[string]string) {
	t.Helper()
	if category == "claim" {
		requireInboxKeys(t, page, "claim:"+f.a)
		var claims struct{ Items []map[string]any }
		getJSON(t, f.application, &f.admin, "/api/v1/release-claims", &claims)
		item := page.Items[0]
		if len(claims.Items) != 1 || item.Kind != "claim" || item.Open != nil || item.Done != nil || item.Release != nil ||
			!reflect.DeepEqual(item.Claim, claims.Items[0]) {
			t.Fatalf("认领条目与认领队列不符：%+v，原条目 %v", item, claims.Items)
		}
		return
	}
	if len(page.Items) != 4 {
		t.Fatalf("预期名称、同外部编号和两种身份建议：%+v", page.Items)
	}
	queues := map[string][]map[string]any{}
	for _, kind := range []string{"name", "same_external", "identity"} {
		var list struct{ Items []map[string]any }
		getJSON(t, f.application, &f.admin, artistCandidateURL+"?kind="+kind, &list)
		queues[kind] = list.Items
	}
	for _, item := range page.Items {
		kind, _ := item.Artist["kind"].(string)
		keyKind := kind
		if kind == "identity" {
			keyKind, _ = item.Artist["identity"].(map[string]any)["kind"].(string)
		}
		if item.Kind != "artist" || item.Open != nil || item.Done != nil || item.Release != nil || item.Key != artistKeys[keyKind] ||
			!slices.ContainsFunc(queues[kind], func(original map[string]any) bool { return reflect.DeepEqual(original, item.Artist) }) {
			t.Fatalf("艺人条目与候选队列不符：%+v", item)
		}
	}
}

func seedInboxDone(t *testing.T, f relaxedMatchFixture) {
	t.Helper()
	app := f.application
	for i, origin := range []string{"chat", "mcp"} {
		id, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: "合成核对 " + origin, artist: "合成乐团", tracks: []string{"present"}})
		testsupport.PendingArtworkFixture(t, app.database, id)
		testsupport.CompleteAttentionFixture(t, app.database, id)
		seedUnidentifiedMetadataIssue(t, app, id)
		var detail governance.ReleaseIssues
		getJSON(t, app, &f.admin, "/api/v1/releases/"+id+"/issues", &detail)
		if detail.Unidentified == nil {
			t.Fatalf("未生成 %s 的合成问题", origin)
		}
		r := app.request(t, "POST", issueReviewPath(id), reviewBody(detail.Revision, "unidentified", detail.Unidentified.Basis), &f.admin, idempotencyHeader(uuid.New()))
		requireStewardAPIStatus(t, r, 200)
		op := decodeJSONMap(t, r)["operation_id"].(string)
		mustExec(t, app, `UPDATE operations SET origin=jsonb_build_object('source',$2::text),created_at=$3 WHERE id=$1`, op, origin, f.checkedAt.Add(time.Duration(i)*time.Minute))
	}
	for i := range 2 {
		id := f.release(t, 10+i)
		op := f.match(t, id, "release", "curation", curation.ReleaseMatchResult{AcceptedDifferences: []string{"title_mismatch"}})
		mustExec(t, app, `UPDATE operations SET created_at=$2 WHERE id=$1`, op, f.checkedAt.Add(time.Duration(i+2)*time.Minute))
	}
	for i := range 2 {
		dir := fmt.Sprintf("合成修正目录 %d", i+1)
		id, _ := seedCorrectionRelease(t, app, f.rootID, dir, "合成扫描标题")
		refreshCorrectionArtists(t, f.curationFixture, id)
		projectCorrections(t, app, id)
		run, item := claimCorrection(t, f.writer)
		completeCorrection(t, f.curationFixture, run, f.batch(t, "model"), item, correctionPathAlbum(item.Releases[0]))
		mustExec(t, app, `UPDATE operations SET created_at=$2 WHERE id IN (SELECT operation_id FROM curation_correction_values WHERE release_id=$1)`, id, f.checkedAt.Add(time.Duration(i+4)*time.Minute))
	}
}

func recordInboxDone(t *testing.T, f relaxedMatchFixture, samples *apiSampleRecorder, summary map[string]map[string]int, ignoredKey string) {
	t.Helper()
	app := f.application
	for _, tc := range []struct{ category, actor string }{{"", ""}, {"reviewed", "steward"}, {"ignored", "user"}, {"relaxed", "program"}, {"corrected", "model"}} {
		query, name, countKey := "?view=done", "inbox/done", "all"
		if tc.category != "" {
			query += "&category=" + tc.category
			name += "-" + tc.category
			countKey = tc.category
		}
		page, response := readInbox(t, app, &f.admin, query)
		samples.record(name, response, 200)
		if !reflect.DeepEqual(page.Summary, summary) || page.Pagination.Total != summary["done"][countKey] || len(page.Items) != page.Pagination.Total {
			t.Fatalf("%s 分页或汇总为 %+v", name, page)
		}
		for _, item := range page.Items {
			if item.Open != nil || len(item.Done) == 0 || item.At.IsZero() {
				t.Fatalf("已处理条目结构：%+v", item)
			}
			if tc.category == "" {
				continue
			}
			d := item.Done[0]
			if len(item.Done) != 1 || d.Category != tc.category || d.Count != 1 || !d.At.Equal(item.At) ||
				(tc.category == "ignored" && item.Key != ignoredKey) {
				t.Fatalf("%s 已处理条目：%+v", tc.category, item)
			}
			requireInboxActor(t, d.By, tc.actor, f.admin.id, "mock-model")
		}
		if tc.category == "relaxed" || tc.category == "corrected" {
			path := map[string]string{"relaxed": relaxedMatchPath, "corrected": correctionAPI}[tc.category]
			id := page.Items[0].Release.ID
			var result struct {
				Items []struct {
					ReleaseID string `json:"release_id"`
				}
				Pagination struct{ Total int }
				Summary    map[string]int
			}
			getJSON(t, app, &f.admin, path+"?release_id="+id, &result)
			if result.Pagination.Total != 1 || len(result.Items) != 1 || result.Items[0].ReleaseID != id {
				t.Fatalf("%s 未按发行过滤：%+v", path, result)
			}
			if tc.category == "corrected" && !reflect.DeepEqual(result.Summary, map[string]int{"active": 1, "inactive": 0}) {
				t.Fatalf("修正摘要未按发行过滤：%v", result.Summary)
			}
			requireAPIError(t, app.request(t, "GET", path+"?release_id=invalid", nil, &f.admin, nil), 400, "invalid_input")
		}
	}
}

func TestPostgreSQLInboxCorrectedExcludesVerbatim(t *testing.T) {
	f := newCurationFixture(t, WithIndexRefreshGap(0))
	f.enable(t)
	app := f.application
	release, _ := seedCorrectionRelease(t, app, f.rootID, "原样修正目录", "扫描专辑")
	projectCorrections(t, app, release)
	run, item := claimCorrection(t, f.writer)
	completeCorrection(t, f, run, f.batch(t, "model"), item, correctionPathAlbum(item.Releases[0]))
	const query = "?view=done&category=corrected"
	page, _ := readInbox(t, app, &f.admin, query)
	requireInboxKeys(t, page, "release:"+release)
	if page.Pagination.Total != 1 || page.Summary["done"]["corrected"] != 1 {
		t.Fatalf("生效修正应计入已修正，实际 %+v", page)
	}

	// 保留当前范围与操作，只把该字段改为历史原样抄写。
	mustExec(t, app, `UPDATE curation_correction_values SET before_value=value WHERE release_id=$1`, release)
	page, _ = readInbox(t, app, &f.admin, query)
	requireInboxKeys(t, page)
	if page.Pagination.Total != 0 || page.Summary["done"]["corrected"] != 0 {
		t.Fatalf("只有原样抄写的发行不计入已修正，实际 %+v", page)
	}
}

func TestPostgreSQLInboxStewardTool(t *testing.T) {
	f := newCurationFixture(t)
	seedUnmatchedResult(t, f.application, f.a, nil)
	model := newStewardAPIFixture(t, f.application, f.admin)
	conversation := model.conversation(t, "assistant")
	const tool = "api_list_inbox"
	model.askSteps(t, conversation, "列出待处理的外部来源",
		stewardAPIStep{"find_api", map[string]any{"page": "待处理", "query": "list_inbox"}},
		stewardAPIStep{"call_api", map[string]any{"tool": tool, "input": map[string]any{"view": "open", "category": "source", "page_size": 1}}},
	)
	search := model.call(t, conversation, "find_api")
	stewardAPICallOutput(t, search)
	var found struct{ Items []apitools.Endpoint }
	requireCurationOK(t, json.Unmarshal(search.Output, &found))
	if !slices.ContainsFunc(found.Items, func(endpoint apitools.Endpoint) bool { return endpoint.Tool == tool }) {
		t.Fatalf("待处理工具不可发现：%s", search.Output)
	}
	call := model.call(t, conversation, tool)
	stewardAPICallOutput(t, call)
	var page inboxTestPage
	requireCurationOK(t, json.Unmarshal(call.Output, &page))
	requireInboxKeys(t, page, "release:"+f.a)
	if page.Pagination.Total != 1 || page.Pagination.Size != 1 || page.Summary["open"]["source"] != 1 || page.Items[0].Open.Source.State != "unmatched" {
		t.Fatalf("待处理工具返回错误：%s", call.Output)
	}
}
