package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

const artistCandidateURL = "/api/v1/artist-candidates"

func artistCandidatePage(t *testing.T, body map[string]any, kind string, page, size, total, count int, summary [3]int) []any {
	t.Helper()
	wantPage := map[string]any{"page": float64(page), "page_size": float64(size), "total": float64(total)}
	wantSummary := map[string]any{"name": float64(summary[0]), "same_external": float64(summary[1]), "identity": float64(summary[2])}
	if !reflect.DeepEqual(body["pagination"], wantPage) || !reflect.DeepEqual(body["summary"], wantSummary) {
		t.Fatalf("分页或待处理计数不符：%v，期望 %v、%v", body, wantPage, wantSummary)
	}
	items := artistSampleItems(t, body, count)
	for _, item := range items {
		row := item.(map[string]any)
		if row["kind"] != kind || (kind != "name" && !reflect.DeepEqual(row["key_pairs"], []any{})) {
			t.Fatalf("候选类别或名字键对不符：%v", row)
		}
	}
	return items
}

func getArtistCandidatePage(f *artistSamples, query string) map[string]any {
	f.t.Helper()
	response := f.call(http.MethodGet, artistCandidateURL+query, nil, &f.admin)
	requireStewardAPIStatus(f.t, response, http.StatusOK)
	return decodeJSONMap(f.t, response)
}

func seedCandidateArtist(t *testing.T, env *groupEnvironment, n int, name, sourceStatus string) (artist, release, group string) {
	t.Helper()
	seed := artistSamples{t: t, app: env.application}
	seed.identity(n, name)
	release, group = insertGroupedRelease(t, env.application, env.rootID, groupedRelease{
		title: "合成专辑 " + name, artist: name, tracks: []string{sourceStatus},
	})
	mustExec(t, env.application, `UPDATE releases SET album_artist=artist WHERE id=$1`, release)
	return seed.id(n), release, group
}

func seedVerificationCandidate(t *testing.T, app *integrationTestApplication, release, kind, status, resolution string, evidence any, at time.Time) string {
	t.Helper()
	id := uuid.New()
	raw, err := json.Marshal(evidence)
	requireCurationOK(t, err)
	mustExec(t, app, `INSERT INTO curation_pending_items(id,target_type,target_id,kind,status,resolution,rule_version,input_digest,evidence,updated_at)
 VALUES($1,'release',$2,$3,$4,NULLIF($5,''),2,$1::uuid::text,$6,$7)`, id, release, kind, status, resolution, raw, at)
	return id
}

func seedArtistIdentityCandidate(t *testing.T, f *artistSamples, artist string, at time.Time) string {
	t.Helper()
	conversation, err := runtime.NewStore(f.app.database).CreateCurationConversation(t.Context(), f.admin.id, "合成身份候选", "sample-model")
	requireCurationOK(t, err)
	item := uuid.New()
	mustExec(t, f.app, `INSERT INTO curation_pending_items(id,target_type,artist_id,kind,status,rule_version,input_digest,evidence,conversation_id,claimed_at)
 VALUES($1,'artist',$2,'artist_identity','in_progress',1,'candidate-sample','{}',$3,now())`, item, artist, conversation.ID)
	input, err := json.Marshal(map[string]any{
		"item_id": item, "source": "musicbrainz", "external_id": artistMediaMBID,
		"basis": map[string]any{
			"note":      "两份演出名录都使用这个署名。",
			"citations": []string{"https://artists.example.org/z-profile", "https://artists.example.org/a-program"},
		},
	})
	requireCurationOK(t, err)
	writer := curation.NewWriter(f.app.database, f.app.dataDirectory, nil)
	id, err := writer.RecordSuggestion(t.Context(), curation.ModelException{
		PendingItemID: item, ConversationID: &conversation.ID, Tool: "resolve_artist_identity", Provider: "sample-model", Input: input,
		Preview: json.RawMessage(`{"changes":[{"field":"artist_link","after":{"name":"纸屿"}}]}`),
	})
	requireCurationOK(t, err)
	mustExec(t, f.app, `UPDATE curation_model_exceptions SET created_at=$2 WHERE id=$1`, id, at)
	return id
}

func externalCandidateRow(t *testing.T, item any, mbid, a, b string, albumsA, albumsB int, code, message string) {
	t.Helper()
	row := item.(map[string]any)["same_external"].(map[string]any)
	artists := row["artists"].([]any)
	if row["external_id"] != mbid || len(artists) != 2 {
		t.Fatalf("外部编号或艺人数量错误：%v", row)
	}
	for i, want := range []struct {
		id     string
		albums int
	}{{a, albumsA}, {b, albumsB}} {
		artist := artists[i].(map[string]any)
		if artist["id"] != want.id || artist["name"] == "" || artist["album_count"] != float64(want.albums) || artist["available"] != true {
			t.Fatalf("艺人摘要或顺序错误：%v，期望 %v", artist, want)
		}
	}
	if code == "" {
		if blocked, exists := row["blocked"]; !exists || blocked != nil {
			t.Fatalf("证据充分时应返回 blocked=null：%v", row)
		}
		return
	}
	if want := (map[string]any{"code": code, "message": message}); !reflect.DeepEqual(row["blocked"], want) {
		t.Fatalf("阻止原因错误：%v，期望 %v", row["blocked"], want)
	}
}

func externalCandidateIgnore(f *artistSamples, a, b, mbid string) map[string]any {
	return map[string]any{"expected_revision": f.revision(a), "other_artist_id": b, "other_expected_revision": f.revision(b),
		"external_id": mbid, "key_pairs": []any{}, "ignored": true}
}

func recordExpandedArtistCandidateSamples(t *testing.T, samples *apiSampleRecorder) {
	t.Helper()
	env := newGroupEnvironment(t)
	f := &artistSamples{t: t, app: env.application, samples: samples, admin: env.admin, member: env.ordinary}
	samples.forbid(env.admin.token)
	samples.forbid(env.ordinary.token)
	samples.forbid(env.application.allowedRoot)
	samples.forbid(env.application.dataDirectory)

	a, releaseA, groupA := seedCandidateArtist(t, env, 21, "潮岸合奏", "present")
	b, releaseB, groupB := seedCandidateArtist(t, env, 22, "山径独奏", "present")
	missing, releaseMissing, _ := seedCandidateArtist(t, env, 23, "云塔乐团", "missing")
	identityArtist, _, _ := seedCandidateArtist(t, env, 24, "港湾三重奏", "present")
	redirected, _, _ := seedCandidateArtist(t, env, 25, "海上三重奏", "present")
	mergeTarget, _, _ := seedCandidateArtist(t, env, 26, "星野乐社", "present")
	f.publish()
	linkArtistMedia(t, f.app, a, artistMediaMBID)
	linkArtistMedia(t, f.app, b, artistMediaMBID)
	linkArtistMedia(t, f.app, missing, artistMediaMBID)

	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	exception := seedArtistIdentityCandidate(t, f, identityArtist, at.Add(time.Hour))
	seedArtistIdentityCandidate(t, f, missing, at.Add(4*time.Hour))
	mergeResponse := f.call("POST", "/api/v1/artists/"+mergeTarget+"/merge", map[string]any{
		"expected_revision": f.revision(mergeTarget), "source_artist_id": redirected, "source_expected_revision": f.revision(redirected),
	}, &f.admin)
	requireStewardAPIStatus(t, mergeResponse, 200)
	// 人工合并会关闭已有例外。补一条历史开放记录，单独验证列表仍过滤重定向身份。
	seedArtistIdentityCandidate(t, f, redirected, at.Add(5*time.Hour))
	b3RequireCount(t, f.app, 3, `SELECT count(*) FROM curation_model_exceptions WHERE tool='resolve_artist_identity' AND status='open'`)
	track, trackTitle := externalTrack(t, f.app, releaseA)
	local := map[string]any{"artist_id": a, "name": "潮岸合奏", "role": "track_artist", "position": float64(1), "track_id": track}
	credit := map[string]any{"release_id": releaseA, "local": local,
		"external": map[string]any{"provider": "musicbrainz", "artist_id": artistMediaMBID, "primary_name": "Tide Ensemble", "credit_name": "Tide Ensemble", "aliases": []any{"Tide"}, "country": "JP"},
		"basis":    map[string]any{"rule": "credit_position", "level": "release"}, "decision_reason": "仅署名位置一致"}
	merge := curation.VerificationCandidate{ReleaseID: releaseB, ArtistA: b, ArtistB: a, Before: "山径独奏", After: "潮岸合奏", Field: "artist_merge", ExternalID: artistMediaMBID}
	seedVerificationCandidate(t, f.app, releaseA, "verify_artist_credit", "resolved", "undetermined", credit, at.Add(2*time.Hour))
	mergeOpen := seedVerificationCandidate(t, f.app, releaseB, "verify_artist_merge", "shelved", "", merge, at)
	creditShelved := seedVerificationCandidate(t, f.app, releaseA, "verify_artist_credit", "shelved", "", credit, at.Add(-time.Hour))
	seedVerificationCandidate(t, f.app, releaseB, "verify_artist_merge", "resolved", "undetermined", merge, at.Add(-2*time.Hour))
	seedVerificationCandidate(t, f.app, releaseB, "verify_artist_merge", "resolved", "different", merge, at.Add(3*time.Hour))
	seedVerificationCandidate(t, f.app, releaseMissing, "verify_artist_credit", "resolved", "undetermined", map[string]string{"release_id": releaseMissing}, at.Add(3*time.Hour))
	merge.ArtistB = missing
	seedVerificationCandidate(t, f.app, releaseB, "verify_artist_merge", "resolved", "undetermined", merge, at.Add(3*time.Hour))

	summary := [3]int{0, 1, 3}
	// 三类共用准备状态及筛选规则，错误样本也走真实 handler。
	for _, tc := range []struct {
		name, query, code string
		status            int
		user              *integrationTestUser
	}{
		{"unauthorized", "?kind=same_external", "unauthorized", 401, nil},
		{"forbidden", "?kind=identity", "forbidden", 403, &f.member},
		{"invalid-kind", "?kind=other", "invalid_filter", 400, &f.admin},
		{"invalid-ignored-kind", "?kind=identity&ignored=true", "invalid_filter", 400, &f.admin},
		{"invalid-pagination", "?kind=same_external&page_size=101", "invalid_pagination", 400, &f.admin},
	} {
		response := f.call("GET", artistCandidateURL+tc.query, nil, tc.user)
		requireAPIError(t, response, tc.status, tc.code)
		samples.record("governance/artist-candidates-"+tc.name, response, tc.status)
	}
	for _, query := range []string{"?kind=", "?kind=name&kind=name", "?kind=name&kind=identity", "?kind=same_external&ignored=true"} {
		requireAPIError(t, f.call("GET", artistCandidateURL+query, nil, &f.admin), 400, "invalid_filter")
	}

	before := countRows(t, f.app, `SELECT count(*) FROM operations`)
	external := f.get("governance/artist-candidates-same-external", artistCandidateURL+"?kind=same_external")
	item := artistCandidatePage(t, external, "same_external", 1, 50, 1, 1, summary)[0]
	externalCandidateRow(t, item, artistMediaMBID, a, b, 1, 1, "no_strong_evidence", "两位艺人没有唯一且一致的 MusicBrainz 对应。")
	empty := f.get("governance/artist-candidates-same-external-out-of-range", artistCandidateURL+"?kind=same_external&page=2&page_size=1")
	artistCandidatePage(t, empty, "same_external", 2, 1, 1, 0, summary)

	identity := f.get("governance/artist-candidates-identity", artistCandidateURL+"?kind=identity")
	items := artistCandidatePage(t, identity, "identity", 1, 50, 3, 3, summary)
	wantException := map[string]any{
		"kind": "resolve_artist_identity", "exception_id": exception, "artist": map[string]any{"id": identityArtist, "name": "港湾三重奏"},
		"source": "musicbrainz", "external_id": artistMediaMBID, "note": "两份演出名录都使用这个署名。",
		"evidence": map[string]any{}, "reason_code": "no_evidence", "reasons": []any{},
		"changes": []any{map[string]any{"field": "artist_link", "after": map[string]any{"name": "纸屿"}}},
		"citations": []any{
			map[string]any{"url": "https://artists.example.org/z-profile", "title": ""},
			map[string]any{"url": "https://artists.example.org/a-program", "title": ""},
		},
	}
	if row := items[0].(map[string]any)["identity"]; !reflect.DeepEqual(row, wantException) {
		t.Fatalf("网页身份建议错误：%v，期望 %v", row, wantException)
	}
	creditArtist := map[string]any{"id": a, "name": "潮岸合奏"}
	mergeArtists := []any{map[string]any{"id": b, "name": "山径独奏"}, creditArtist}
	for _, tc := range []struct {
		index                                  int
		id, kind, state, release, group, title string
		artists                                []any
	}{
		{1, mergeOpen, "verify_artist_merge", "shelved", releaseB, groupB, "合成专辑 山径独奏", mergeArtists},
		{2, creditShelved, "verify_artist_credit", "shelved", releaseA, groupA, "合成专辑 潮岸合奏", []any{creditArtist}},
	} {
		want := map[string]any{"kind": tc.kind, "pending_item_id": tc.id, "state": tc.state, "artists": tc.artists,
			"release": map[string]any{"id": tc.release, "group_id": tc.group, "title": tc.title}}
		if tc.kind == "verify_artist_credit" {
			local["track_title"] = trackTitle
			want["local"], want["external"], want["basis"], want["decision_reason"] = local, credit["external"], credit["basis"], credit["decision_reason"]
		} else {
			want["basis"], want["external_id"] = map[string]any{"field": "artist_merge"}, artistMediaMBID
			want["artist_a"], want["artist_b"], want["before"], want["after"] = b, a, "山径独奏", "潮岸合奏"
		}
		if row := items[tc.index].(map[string]any)["identity"]; !reflect.DeepEqual(row, want) {
			t.Fatalf("署名核对错误：%v，期望 %v", row, want)
		}
	}
	for page, want := range [][]any{items[:2], items[2:], {}} {
		body := getArtistCandidatePage(f, fmt.Sprintf("?kind=identity&page=%d&page_size=2", page+1))
		got := artistCandidatePage(t, body, "identity", page+1, 2, 3, len(want), summary)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("混合排序第 %d 页：%v，期望 %v", page+1, got, want)
		}
	}
	if countRows(t, f.app, `SELECT count(*) FROM operations`) != before || f.revision(a) != 1 || f.revision(b) != 1 {
		t.Fatal("读取候选写入了操作或版本")
	}
	b3RequireCount(t, f.app, 0, `SELECT count(*) FROM curation_suppressions`)

	ignorePath := "/api/v1/artists/" + a + "/candidate-ignore"
	request := externalCandidateIgnore(f, a, b, artistMediaMBID)
	request["external_id"] = uuid.New()
	f.error("governance/artist-candidate-external-scope-changed", "POST", ignorePath, request, 409, "artist_scope_changed")
	request["external_id"] = artistMediaMBID
	result := f.record("governance/artist-ignore-same-external", "POST", ignorePath, request, 200)
	artistCandidatePage(t, getArtistCandidatePage(f, "?kind=same_external"), "same_external", 1, 50, 0, 0, [3]int{0, 0, 3})
	f.record("operations/artist-candidate-external-ignore-reverted", "POST", "/api/v1/operations/"+result["operation_id"].(string)+"/revert", nil, 200)
	artistCandidatePage(t, getArtistCandidatePage(f, "?kind=same_external"), "same_external", 1, 50, 1, 1, summary)
}

func TestPostgreSQLArtistCandidateExternalLifecycle(t *testing.T) {
	env := newGroupEnvironment(t)
	f := &artistSamples{t: t, app: env.application, admin: env.admin}
	a, _, _ := seedCandidateArtist(t, env, 21, "潮岸合奏", "present")
	b, _, _ := seedCandidateArtist(t, env, 22, "山径独奏", "present")
	c, _, _ := seedCandidateArtist(t, env, 23, "原野乐社", "present")
	redirected, _, _ := seedCandidateArtist(t, env, 24, "湖心三重奏", "present")
	// 专辑艺人与曲目艺人分别是前两位，两人因此有一对名字候选。
	shared, _ := insertGroupedRelease(t, env.application, env.rootID, groupedRelease{title: "合成合作专辑", artist: "山径独奏", tracks: []string{"present"}})
	mustExec(t, f.app, `UPDATE releases SET album_artist='潮岸合奏' WHERE id=$1`, shared)
	refreshFixtureLayers(t, f.app, shared)
	f.publish()
	linkArtistMedia(t, f.app, a, artistMediaMBID)
	linkArtistMedia(t, f.app, b, artistMediaMBID)
	linkArtistMedia(t, f.app, redirected, artistMediaMBID)
	merge := func(target, source string) string {
		t.Helper()
		body := map[string]any{"expected_revision": f.revision(target), "source_artist_id": source, "source_expected_revision": f.revision(source)}
		r := f.call("POST", "/api/v1/artists/"+target+"/merge", body, &f.admin)
		requireStewardAPIStatus(t, r, 200)
		return decodeJSONMap(t, r)["operation_id"].(string)
	}
	originalMerge := merge(c, redirected)
	albums, names := map[string]int{a: 2, b: 2, c: 2}, 1
	pairs := func(want ...[2]string) {
		t.Helper()
		body := getArtistCandidatePage(f, "?kind=same_external")
		rows := artistCandidatePage(t, body, "same_external", 1, 50, len(want), len(want), [3]int{names, len(want), 0})
		for i, pair := range want {
			externalCandidateRow(t, rows[i], artistMediaMBID, pair[0], pair[1], albums[pair[0]], albums[pair[1]], "no_strong_evidence", "两位艺人没有唯一且一致的 MusicBrainz 对应。")
		}
	}
	ab, ac, bc := [2]string{a, b}, [2]string{a, c}, [2]string{b, c}
	pairs(ab, ac, bc)
	t.Run("非法艺人编号抑制记录保持未匹配", func(t *testing.T) {
		mustExec(t, f.app, `INSERT INTO curation_suppressions(target_type,target_id,subject,value_hash,value,created_by)
 SELECT 'artist',$1,'artist_merge',invalid,jsonb_build_object('artist_id',invalid),$2
 FROM unnest(ARRAY['invalid-uuid',' '||$3::text]) invalid`, a, f.admin.id, b)
		pairs(ab, ac, bc)
	})
	// 旧名字键忽略也抑制同一外部艺人，另外两对仍留在列表。
	path := "/api/v1/artists/" + a + "/candidate-ignore"
	ignoreNames := func(ignored bool) {
		t.Helper()
		requireStewardAPIStatus(t, f.call("POST", path, map[string]any{"expected_revision": f.revision(a), "other_artist_id": b, "other_expected_revision": f.revision(b),
			"key_pairs": []any{map[string]any{"left_key_id": f.key(a), "right_key_id": f.key(b)}}, "ignored": ignored}, &f.admin), 200)
	}
	ignoreNames(true)
	names = 0
	pairs(ac, bc)
	ignoreNames(false)
	names = 1
	pairs(ab, ac, bc)
	// 名字候选用完，合作专辑的曲目缺失，后面只剩同一外部艺人。
	mustExec(t, f.app, `UPDATE tracks SET source_status='missing' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, shared)
	albums[a], albums[b], names = 1, 1, 0
	pairs(ab, ac, bc)

	request := externalCandidateIgnore(f, a, b, artistMediaMBID)
	key := uuid.New()
	ignore := func(request map[string]any, key string) map[string]any {
		t.Helper()
		r := f.call("POST", path, request, &f.admin, idempotencyHeader(key))
		requireStewardAPIStatus(t, r, 200)
		return decodeJSONMap(t, r)
	}
	receipt := ignore(request, key)
	pairs(ac, bc)
	if replay := ignore(request, key); !reflect.DeepEqual(replay, receipt) {
		t.Fatalf("幂等重放回执错误：%v，期望 %v", replay, receipt)
	}
	op := receipt["operation_id"].(string)
	b3RequireCount(t, f.app, 1, `SELECT count(*) FROM curation_suppressions WHERE operation_id=$1 AND target_id=$2 AND subject='artist_merge' AND value->>'artist_id'=$3`, op, a, b)
	requireAPIError(t, f.call("POST", path, request, &f.admin), 409, "revision_conflict")
	requireStewardAPIStatus(t, f.call("POST", "/api/v1/operations/"+op+"/revert", nil, &f.admin), 200)
	pairs(ab, ac, bc)

	request = externalCandidateIgnore(f, a, b, artistMediaMBID)
	mustExec(t, f.app, `UPDATE external_links SET external_id=$2 WHERE object_type='artist' AND object_id=$1`, b, uuid.New())
	requireAPIError(t, f.call("POST", path, request, &f.admin), 409, "artist_scope_changed")
	pairs(ac)
	mustExec(t, f.app, `UPDATE external_links SET external_id=$2 WHERE object_type='artist' AND object_id=$1`, b, artistMediaMBID)
	op = ignore(request, uuid.New())["operation_id"].(string)

	// 模拟标记先被清除，再由另一条操作建立。旧撤销不应删除后来的标记。
	mustExec(t, f.app, `DELETE FROM curation_suppressions WHERE operation_id=$1`, op)
	undoPath := "/api/v1/operations/" + op + "/revert"
	requireAPIError(t, f.call("POST", undoPath, nil, &f.admin), 409, "revert_conflict")
	writer := curation.NewWriter(f.app.database, f.app.dataDirectory, nil)
	tx, err := f.app.database.BeginTx(t.Context(), nil)
	requireCurationOK(t, err)
	defer tx.Rollback()
	requireCurationOK(t, writer.SuppressArtistMerge(t.Context(), tx, a, b, originalMerge, f.admin.id))
	requireCurationOK(t, tx.Commit())
	requireAPIError(t, f.call("POST", undoPath, nil, &f.admin), 409, "revert_conflict")
	b3RequireCount(t, f.app, 1, `SELECT count(*) FROM curation_suppressions WHERE operation_id=$1 AND subject='artist_merge'`, originalMerge)
	pairs(ac, bc)

	merge(c, b)
	albums[c]++
	pairs()
	mustExec(t, f.app, `DELETE FROM curation_suppressions WHERE operation_id=$1 AND subject='artist_merge'`, originalMerge)
	pairs(ac)
	merge(a, c)
	pairs()
}

// 采纳开始与放弃只改建议的状态，不推进修订号，“身份”计数仍要立即跟上。
func TestPostgreSQLArtistCandidateIdentityCountFollowsSuggestionState(t *testing.T) {
	env := newGroupEnvironment(t)
	f := &artistSamples{t: t, app: env.application, admin: env.admin}
	first, _, _ := seedCandidateArtist(t, env, 21, "港湾三重奏", "present")
	second, _, _ := seedCandidateArtist(t, env, 22, "星野乐社", "present")
	f.publish()
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	newer := seedArtistIdentityCandidate(t, f, first, at.Add(time.Hour))
	older := seedArtistIdentityCandidate(t, f, second, at)
	listed := func(step string, want ...string) {
		t.Helper()
		for _, kind := range []string{"identity", "name"} {
			count := len(want)
			if kind == "name" {
				count = 0
			}
			items := artistCandidatePage(t, getArtistCandidatePage(f, "?kind="+kind), kind, 1, 50, count, count, [3]int{0, 0, len(want)})
			for i, item := range items {
				if got := item.(map[string]any)["identity"].(map[string]any)["exception_id"]; got != want[i] {
					t.Errorf("%s：第 %d 条建议 %v，期望 %s", step, i+1, got, want[i])
				}
			}
		}
	}
	writer := curation.NewWriter(f.app.database, f.app.dataDirectory, nil)
	listed("两条建议待决定", newer, older)
	requireCurationOK(t, writer.ClaimException(t.Context(), newer, f.admin.id))
	listed("开始采纳较新的一条", older)
	requireCurationOK(t, writer.ReopenException(t.Context(), newer, f.admin.id))
	listed("放弃采纳", newer, older)
	requireCurationOK(t, writer.ClaimException(t.Context(), older, f.admin.id))
	listed("开始采纳较旧的一条", newer)
}

func TestPostgreSQLArtistCandidateExternalMergeEvidence(t *testing.T) {
	f := newArtistMergeFixture(t)
	api := &artistSamples{t: t, app: f.application, admin: f.admin}
	a, b := min(f.primary, f.alias), max(f.primary, f.alias)
	row := func() any {
		t.Helper()
		body := getArtistCandidatePage(api, "?kind=same_external")
		rows := artistSampleItems(t, body, 1)
		return rows[0]
	}
	linkArtistMedia(t, f.application, a, f.mbid)
	linkArtistMedia(t, f.application, b, f.mbid)
	_, err := f.writer.MergeArtists(t.Context(), f.mergeRequest(t, a, b))
	curationCRequireProblem(t, err, 409, "no_strong_evidence")
	externalCandidateRow(t, row(), f.mbid, a, b, 1, 1, "no_strong_evidence", "两位艺人没有唯一且一致的 MusicBrainz 对应。")
	mustExec(t, f.application, `DELETE FROM external_links WHERE object_type='artist' AND object_id IN ($1,$2)`, a, b)
	f.seedEvidence(t)
	externalCandidateRow(t, row(), f.mbid, a, b, 1, 1, "", "")
	mustExec(t, f.application, `INSERT INTO artist_credits(id,track_id,role,name_id,position,layer)
 SELECT gen_random_uuid(),$1,'track_artist',n.id,2,'scan' FROM artist_names n
 JOIN artist_name_keys k ON k.id=n.key_id WHERE k.initial_artist_id=$2 LIMIT 1`, f.track, f.primary)
	externalCandidateRow(t, row(), f.mbid, a, b, 1, 1, "no_strong_evidence", "两位艺人曾在同一首曲目上并列署名。")
	mustExec(t, f.application, `DELETE FROM artist_credits WHERE track_id=$1 AND position=2`, f.track)

	mustExec(t, f.application, `INSERT INTO artist_name_keys(id,normalization_version,normalized_key,key_hash,initial_artist_id)
 SELECT gen_random_uuid(),1,'candidate-bulk-'||n,sha256(convert_to('candidate-bulk-'||n,'UTF8')),$1::uuid FROM generate_series(1,1000) n`, f.alias)
	blocked := row().(map[string]any)["same_external"].(map[string]any)["blocked"].(map[string]any)
	message, _ := blocked["message"].(string)
	if blocked["code"] != "artist_scope_too_large" || strings.TrimSpace(message) == "" {
		t.Fatalf("合并范围超限未列出原因：%v", blocked)
	}
	mustExec(t, f.application, `DELETE FROM artist_name_keys WHERE normalized_key LIKE 'candidate-bulk-%'`)

	// 真实人工拆分保留外部对应，同时阻止自动合并。
	f.manualMerge(t, f.primary, f.alias)
	scope := map[string]any{"mode": "aliases", "name_key_ids": []string{api.key(f.alias)}}
	preview := f.postArtist(t, f.primary, "split-preview", scope)
	scope["basis"], scope["expected_revision"] = preview["basis"], f.revision(t, f.primary)
	scope["target"] = map[string]any{"kind": "restore", "artist_id": f.alias, "expected_revision": f.revision(t, f.alias)}
	f.postArtist(t, f.primary, "split", scope)
	body := getArtistCandidatePage(api, "?kind=same_external")
	blockedRow := artistSampleItems(t, body, 1)[0]
	externalCandidateRow(t, blockedRow, f.mbid, a, b, 1, 1, "manual_structure", "两位艺人已标记为分别保留。")
}
