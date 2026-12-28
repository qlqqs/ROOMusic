package app

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const relaxedMatchPath = curationBase + "/relaxed-matches"

type relaxedMatchList struct {
	Items []struct {
		ReleaseID           string                  `json:"release_id"`
		GroupID             string                  `json:"group_id"`
		Title               string                  `json:"title"`
		Artist              string                  `json:"artist"`
		Artwork             *catalog.ReleaseArtwork `json:"artwork"`
		AcceptedDifferences []string                `json:"accepted_differences"`
		VersionUncertain    bool                    `json:"version_uncertain"`
		Level               string                  `json:"level"`
		CheckedAt           time.Time               `json:"checked_at"`
	}
	Pagination struct {
		Page     int `json:"page"`
		PageSize int `json:"page_size"`
		Total    int `json:"total"`
	}
}

type relaxedMatchFixture struct {
	*curationFixture
	checkedAt time.Time
}

func newRelaxedMatchFixture(t *testing.T) relaxedMatchFixture {
	t.Helper()
	f := newCurationFixture(t, WithIndexRefreshGap(0))
	f.enable(t)
	return relaxedMatchFixture{f, time.Date(2026, 1, 4, 10, 0, 0, 0, time.UTC)}
}

func (f relaxedMatchFixture) release(t *testing.T, n int) string {
	t.Helper()
	id, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{
		id: fmt.Sprintf("ac100000-0000-4000-8000-%012d", n), title: fmt.Sprintf("合成发行 %03d", n),
		artist: "扫描艺人", tracks: []string{"present"},
	})
	return id
}

func (f relaxedMatchFixture) match(t *testing.T, release, level, origin string, result curation.ReleaseMatchResult) string {
	t.Helper()
	ctx := t.Context()
	if result.CheckedAt == nil {
		result.CheckedAt = &f.checkedAt
	}
	result.Source, result.Status = "musicbrainz", "matched"
	source := curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成结构核对"}
	req := curation.LinkRequest{ReleaseID: release, ExternalSource: "musicbrainz", Method: "search",
		Confidence: "certain", Source: source, Key: uuid.New(),
		Links: []curation.LinkIntent{{ObjectType: level, ObjectID: release, ExternalID: uuid.New(), ExternalGroupID: uuid.New()}}}
	if level == "release_group_match" {
		req.Links[0].ExternalID, req.Links[0].ExternalGroupID = req.Links[0].ExternalGroupID, ""
	}
	if result.FoundViaHint {
		req.Method = "model"
		req.Source = curation.Source{Kind: "model", Provider: "fixture-model", Basis: "合成线索查证"}
	}
	if origin == "manual" {
		req.ConfirmedBy = f.admin.id
		origin = "curation"
	}
	var op string
	requireCurationOK(t, f.writer.MatchWrite(ctx, operations.Origin{Source: origin, ConfirmedBy: req.ConfirmedBy}, "", func(tx *sql.Tx, writer *curation.Writer) error {
		applied, err := writer.ApplyLinks(ctx, req)
		if err != nil {
			return err
		}
		op = applied.OperationID
		return curation.SaveReleaseMatchResult(ctx, tx, release, result)
	}))
	if !uuid.Valid(op) {
		t.Fatalf("发行 %s 缺少对应操作", release)
	}
	return op
}

func (f relaxedMatchFixture) field(t *testing.T, release, owner, name, value string) string {
	t.Helper()
	applied, err := f.writer.Apply(t.Context(), curation.Request{
		ReleaseID: release, Key: uuid.New(),
		Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成字段", MatchOperationID: owner},
		Fields: map[string]catalog.CorrectionIntent{name: autoIntent(value)},
	})
	requireCurationOK(t, err)
	return applied.OperationID
}

func (f relaxedMatchFixture) revertMatch(t *testing.T, key, scope, cursor string) *httptest.ResponseRecorder {
	t.Helper()
	body := map[string]string{"scope": scope}
	if cursor != "" {
		body["cursor"] = cursor
	}
	return f.application.request(t, http.MethodPost, relaxedMatchPath+"/revert", body, &f.admin,
		map[string]string{"Idempotency-Key": key, "X-Request-ID": sampleRequestID})
}

func requireRelaxedRevert(t *testing.T, response *httptest.ResponseRecorder, releases, operations int) curation.RelaxedRevertResult {
	t.Helper()
	if response.Code != http.StatusOK {
		t.Fatalf("撤销匹配返回 HTTP %d：%s", response.Code, response.Body)
	}
	var result curation.RelaxedRevertResult
	requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &result))
	if result.AffectedReleases != releases || result.Reverted != operations || result.Skipped == nil {
		t.Fatalf("撤销响应 %s，期望发行 %d、操作 %d，并含跳过数组", response.Body, releases, operations)
	}
	return result
}

func (f relaxedMatchFixture) counts(t *testing.T, all, uncertain int) {
	t.Helper()
	var counts map[string]int
	getJSON(t, f.application, &f.admin, relaxedMatchPath+"/counts", &counts)
	if !reflect.DeepEqual(counts, map[string]int{"all": all, "version_uncertain": uncertain}) {
		t.Fatalf("放宽匹配计数 %v，期望全部 %d、版本存疑 %d", counts, all, uncertain)
	}
}

func (f relaxedMatchFixture) suppressions(t *testing.T, release string, want int) {
	t.Helper()
	if got := countRows(t, f.application, `SELECT count(*) FROM curation_suppressions WHERE target_id=$1`, release); got != want {
		t.Fatalf("发行 %s 留下 %d 条抑制标记，期望 %d", release, got, want)
	}
}

func TestPostgreSQLCurationRelaxedMatches(t *testing.T) {
	f := newRelaxedMatchFixture(t)
	textOnly := f.release(t, 1)
	group := f.release(t, 2)
	barcode := f.release(t, 3)
	wantArtwork := seedCurationListArtwork(t, f.application, barcode)
	catalogNumber := f.release(t, 4)
	mediaFormat := f.release(t, 5)
	earlier := f.checkedAt.Add(-time.Hour)
	f.match(t, textOnly, "release", "curation", curation.ReleaseMatchResult{
		AcceptedDifferences: []string{"title_mismatch"}, FoundViaHint: true,
	})
	f.match(t, group, "release_group_match", "curation", curation.ReleaseMatchResult{MultipleEditions: true})
	barOwner := f.match(t, barcode, "release", "curation", curation.ReleaseMatchResult{
		AcceptedDifferences: []string{"barcode_mismatch", "label_mismatch"}, CheckedAt: &earlier,
	})
	f.field(t, barcode, barOwner, "album_artist", "有效专辑艺人")
	f.field(t, barcode, barOwner, "edition", "合成再版")
	track, _ := externalTrack(t, f.application, barcode)
	_, err := f.writer.ApplyTrack(t.Context(), curation.TrackRequest{TrackID: track, ReleaseID: barcode, Key: uuid.New(),
		Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成曲目署名", MatchOperationID: barOwner},
		Fields: map[string]catalog.CorrectionIntent{"artist": autoIntent("有效曲目艺人")},
	})
	requireCurationOK(t, err)
	f.match(t, catalogNumber, "release", "curation", curation.ReleaseMatchResult{AcceptedDifferences: []string{"catalog_mismatch"}, CheckedAt: &earlier})
	f.match(t, mediaFormat, "release", "curation", curation.ReleaseMatchResult{AcceptedDifferences: []string{"media_format_mismatch"}, CheckedAt: &earlier})
	f.match(t, f.release(t, 6), "release_group_match", "curation", curation.ReleaseMatchResult{})
	f.match(t, f.release(t, 7), "release", "curation", curation.ReleaseMatchResult{})
	for i, origin := range []string{"manual", "chat", "mcp"} {
		f.match(t, f.release(t, 8+i), "release", origin, curation.ReleaseMatchResult{AcceptedDifferences: []string{"barcode_mismatch"}})
	}
	hidden := f.release(t, 11)
	f.match(t, hidden, "release", "curation", curation.ReleaseMatchResult{AcceptedDifferences: []string{"barcode_mismatch"}})
	mustExec(t, f.application, `UPDATE tracks SET source_status='missing' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, hidden)
	rebound := f.release(t, 12)
	old := f.match(t, rebound, "release", "curation", curation.ReleaseMatchResult{AcceptedDifferences: []string{"barcode_mismatch"}})
	f.undo(t, old)
	f.match(t, rebound, "release", "manual", curation.ReleaseMatchResult{AcceptedDifferences: []string{"barcode_mismatch"}})

	// 已建立外部组级对应的发行仍应返回最新的本地专辑组。
	_, groupRevision, _ := f.state(t, group)
	f.join(t, group, int(groupRevision), f.groupB)

	f.counts(t, 5, 4)
	check := func(path string, page, size, total int, wantIDs ...string) relaxedMatchList {
		t.Helper()
		var got relaxedMatchList
		getJSON(t, f.application, &f.admin, relaxedMatchPath+path, &got)
		var ids []string
		for _, item := range got.Items {
			ids = append(ids, item.ReleaseID)
		}
		if got.Items == nil || got.Pagination.Page != page || got.Pagination.PageSize != size || got.Pagination.Total != total || !slices.Equal(ids, wantIDs) {
			t.Fatalf("列表 %s 返回 %+v，期望第 %d 页、大小 %d、总计 %d、发行 %v", path, got, page, size, total, wantIDs)
		}
		for _, item := range got.Items {
			currentGroup, _, _ := f.state(t, item.ReleaseID)
			if item.GroupID != currentGroup {
				t.Fatalf("发行 %s 的列表组 ID 为 %q，当前所属组为 %q", item.ReleaseID, item.GroupID, currentGroup)
			}
		}
		return got
	}
	p1 := check("?page_size=2", 1, 2, 5, textOnly, group)
	if row := p1.Items[0]; row.Title != "合成发行 001" || row.Artist != "扫描艺人" || row.Artwork != nil || row.VersionUncertain || row.Level != "release" ||
		!row.CheckedAt.Equal(f.checkedAt) || !slices.Equal(row.AcceptedDifferences, []string{"title_mismatch"}) {
		t.Fatalf("文字差异行 %+v", row)
	}
	if row := p1.Items[1]; !row.VersionUncertain || row.Level != "release_group" || row.AcceptedDifferences == nil || len(row.AcceptedDifferences) != 0 {
		t.Fatalf("多版认组行 %+v", row)
	}
	p2 := check("?scope=all&page=2&page_size=2", 2, 2, 5, barcode, catalogNumber)
	if row := p2.Items[0]; row.Artist != "有效专辑艺人" || row.Artwork == nil || *row.Artwork != wantArtwork || !row.VersionUncertain || row.Level != "release" ||
		!row.CheckedAt.Equal(earlier) || !slices.Equal(row.AcceptedDifferences, []string{"barcode_mismatch", "label_mismatch"}) {
		t.Fatalf("版次差异行 %+v", row)
	}
	check("?scope=version_uncertain&page=2&page_size=2", 2, 2, 4, catalogNumber, mediaFormat)
	check("?scope=version_uncertain&page=3&page_size=2", 3, 2, 4)

	key := uuid.New()
	first := f.revertMatch(t, key, "version_uncertain", "")
	result := requireRelaxedRevert(t, first, 4, 7)
	if result.NextCursor != nil || len(result.Skipped) != 0 {
		t.Fatalf("意外的撤销续页或跳过：%+v", result)
	}
	f.counts(t, 1, 0)
	for id, want := range map[string]int{barcode: 3, group: 1, catalogNumber: 1, mediaFormat: 1, textOnly: 0} {
		f.suppressions(t, id, want)
	}
	if replay := f.revertMatch(t, key, "version_uncertain", ""); replay.Code != first.Code || replay.Body.String() != first.Body.String() {
		t.Fatalf("同键重放改变原响应：%s / %s", first.Body, replay.Body)
	}
	requireAPIError(t, f.revertMatch(t, key, "all", ""), 409, "idempotency_conflict")
	allKey := uuid.New()
	all := f.revertMatch(t, allKey, "all", "")
	requireRelaxedRevert(t, all, 1, 1)
	f.suppressions(t, textOnly, 1)
	f.counts(t, 0, 0)
	if replay := f.revertMatch(t, allKey, "all", ""); replay.Code != all.Code || replay.Body.String() != all.Body.String() {
		t.Fatalf("全部撤销同键重放改变原响应：%s / %s", all.Body, replay.Body)
	}
	requireAPIError(t, f.revertMatch(t, allKey, "version_uncertain", ""), 409, "idempotency_conflict")
	requireRelaxedRevert(t, f.revertMatch(t, uuid.New(), "all", ""), 0, 0)
}

func TestPostgreSQLCurationRelaxedMatchAccess(t *testing.T) {
	f := newRelaxedMatchFixture(t)
	app := f.application
	body := map[string]string{"scope": "all"}
	for _, endpoint := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, relaxedMatchPath + "/counts", nil},
		{http.MethodGet, relaxedMatchPath, nil},
		{http.MethodPost, relaxedMatchPath + "/revert", body},
	} {
		headers := idempotencyHeader(uuid.New())
		requireAPIError(t, app.request(t, endpoint.method, endpoint.path, endpoint.body, nil, headers), 401, "unauthorized")
		requireAPIError(t, app.request(t, endpoint.method, endpoint.path, endpoint.body, &f.ordinary, headers), 403, "forbidden")
		headers["Origin"] = "https://foreign.invalid"
		response := app.request(t, endpoint.method, endpoint.path, endpoint.body, &f.admin, headers)
		if endpoint.method == http.MethodPost {
			requireAPIError(t, response, 403, "origin_forbidden")
		} else if response.Code != http.StatusOK {
			t.Fatalf("GET %s 返回 HTTP %d：%s", endpoint.path, response.Code, response.Body)
		}
	}
	for _, query := range []string{"?page=0", "?page_size=0", "?page_size=101"} {
		requireAPIError(t, app.request(t, http.MethodGet, relaxedMatchPath+query, nil, &f.admin, nil), 400, "invalid_pagination")
	}
	requireAPIError(t, app.request(t, http.MethodGet, relaxedMatchPath+"?scope=unknown", nil, &f.admin, nil), 400, "invalid_input")
	requireAPIError(t, f.revertMatch(t, "invalid", "all", ""), 400, "invalid_input")
	requireAPIError(t, f.revertMatch(t, uuid.New(), "", ""), 400, "invalid_input")
	requireAPIError(t, f.revertMatch(t, uuid.New(), "unknown", ""), 400, "invalid_input")
	requireAPIError(t, f.revertMatch(t, uuid.New(), "all", "100"), 400, "invalid_input")
	requireAPIError(t, app.request(t, http.MethodPost, relaxedMatchPath+"/revert", []string{"all"}, &f.admin, idempotencyHeader(uuid.New())), 400, "invalid_json")
	if got := countRows(t, app, `SELECT count(*) FROM curation_match_revert_receipts`); got != 0 {
		t.Fatalf("被拒请求留下 %d 张收据", got)
	}
	mustExec(t, app, `ALTER VIEW curation_edition_matches RENAME TO fixture_unavailable_edition_matches`)
	requireAPIError(t, app.request(t, http.MethodGet, relaxedMatchPath+"/counts", nil, &f.admin, nil), 503, "database_unavailable")
	requireAPIError(t, app.request(t, http.MethodGet, relaxedMatchPath, nil, &f.admin, nil), 503, "database_unavailable")
	requireAPIError(t, f.revertMatch(t, uuid.New(), "all", ""), 503, "database_unavailable")
}

func recordRelaxedMatchSamples(t *testing.T, samples *apiSampleRecorder) {
	t.Helper()
	f := newRelaxedMatchFixture(t)
	samples.forbid(f.admin.token)
	const sampleBase = "curation/relaxed-matches/"
	var ids, owners []string
	for i := 1; i <= 102; i++ {
		id := f.release(t, i)
		result := curation.ReleaseMatchResult{AcceptedDifferences: []string{"catalog_mismatch"}}
		if i == 1 {
			result.FoundViaHint = true
		}
		ids = append(ids, id)
		owners = append(owners, f.match(t, id, "release", "curation", result))
	}
	textOnly := f.release(t, 103)
	f.match(t, textOnly, "release", "curation", curation.ReleaseMatchResult{AcceptedDifferences: []string{"title_mismatch"}})
	seedCurationListArtwork(t, f.application, ids[2])
	conflict := f.field(t, ids[0], owners[0], "edition", "原自动版本")
	differentOwner := f.field(t, ids[0], "", "edition", "新自动版本")
	requireCurationOK(t, curation.SaveWorkState(t.Context(), f.application.database, curation.WorkState{
		Subject: "release", TargetID: ids[0], Status: "matched", RuleVersion: program.MatchRuleVersion, MatchRuleVersion: program.MatchRuleVersion,
	}))

	for _, s := range []struct {
		name, suffix string
		releaseIDs   []string
	}{
		{"counts", "/counts", nil},
		{"all-page", "?scope=all&page=52&page_size=2", []string{textOnly}},
		{"version-uncertain-page", "?scope=version_uncertain&page=2&page_size=2", ids[2:4]},
	} {
		// 先登记原样本中的发行编号，使新增的组编号排在它们之后。
		samples.record(sampleBase+s.name, f.application.request(t, http.MethodGet, relaxedMatchPath+s.suffix, nil, &f.admin, nil), http.StatusOK, s.releaseIDs...)
	}
	detail := f.application.request(t, http.MethodGet, curationBase+"/releases/"+ids[0]+"/match-results", nil, &f.admin, nil)
	samples.record("curation/match-results-relaxed-hint", detail, http.StatusOK)
	var match struct {
		Recheckable bool                          `json:"recheckable"`
		Results     []curation.ReleaseMatchResult `json:"results"`
	}
	requireCurationOK(t, json.Unmarshal(detail.Body.Bytes(), &match))
	if len(match.Results) != 1 || !match.Recheckable || match.Results[0].Status != "matched" || !match.Results[0].FoundViaHint ||
		!slices.Equal(match.Results[0].AcceptedDifferences, []string{"catalog_mismatch"}) {
		t.Fatalf("按线索查证的匹配详情不完整：%s", detail.Body)
	}

	concurrent := func(keyA, keyB, scope, cursor string) [2]*httptest.ResponseRecorder {
		t.Helper()
		start := make(chan struct{})
		done := make(chan *httptest.ResponseRecorder, 2)
		for _, key := range []string{keyA, keyB} {
			go func() {
				<-start
				done <- f.revertMatch(t, key, scope, cursor)
			}()
		}
		close(start)
		return [2]*httptest.ResponseRecorder{<-done, <-done}
	}

	key := uuid.New()
	first := concurrent(key, key, "version_uncertain", "")
	p1 := requireRelaxedRevert(t, first[0], 100, 100)
	if p1.NextCursor == nil || *p1.NextCursor != "100" || !slices.Equal(p1.Skipped, []curation.SkippedRevert{{OperationID: conflict, Code: "revert_conflict"}}) ||
		first[1].Code != first[0].Code || first[1].Body.String() != first[0].Body.String() {
		t.Fatalf("首屏跳过、续页或同键并发重放错误：%s / %s", first[0].Body, first[1].Body)
	}
	samples.record(sampleBase+"revert-with-skipped", first[0], http.StatusOK)
	f.suppressions(t, ids[0], 1)
	if owner := programString(t, f.application, `SELECT operation_id FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND field='edition'`, ids[0]); owner != differentOwner {
		t.Fatalf("跳过冲突后当前字段持有者 %s，期望 %s", owner, differentOwner)
	}
	f.counts(t, 3, 2)

	// 续页只处理首屏快照中的对应操作，期间添入或替换的对应都留给新的请求。
	f.undo(t, owners[100])
	newMatch := curation.ReleaseMatchResult{AcceptedDifferences: []string{"catalog_mismatch"}}
	f.match(t, ids[100], "release", "curation", newMatch)
	added := f.release(t, 104)
	f.match(t, added, "release", "curation", newMatch)
	// 准备这两条对应的清扫后状态，保留夹具中用于核对的抑制条目。
	mustExec(t, f.application, `DELETE FROM curation_release_match_results WHERE match_operation_id IN ($1,$2)`, owners[1], owners[100])
	mustExec(t, f.application, `UPDATE curation_suppressions SET operation_id=NULL
		WHERE operation_id IN (SELECT id FROM operations WHERE reverts_operation_id IN ($1,$2))`, owners[1], owners[100])
	mustExec(t, f.application, `UPDATE operations SET created_at='2000-01-01T00:00:00Z' WHERE id IN ($1,$2)`, owners[1], owners[100])
	mustExec(t, f.application, `SELECT curation_prune_swept_operations('2000-01-01T00:00:00Z')`)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM operations WHERE id IN ($1,$2) OR reverts_operation_id IN ($1,$2)`, owners[1], owners[100])
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_match_revert_receipts
		WHERE actor_id=$1 AND request_key=$2 AND processed=100 AND cardinality(match_ids)=102
		AND match_ids[2] IS NULL AND match_ids[101] IS NULL AND match_ids[102]=$3`, f.admin.id, key, owners[101])
	cursor := *p1.NextCursor
	second := f.revertMatch(t, key, "version_uncertain", cursor)
	p2 := requireRelaxedRevert(t, second, 1, 1)
	if p2.NextCursor != nil || len(p2.Skipped) != 0 {
		t.Fatalf("最后一页响应异常：%s", second.Body)
	}
	samples.record(sampleBase+"revert-next-page", second, http.StatusOK)
	for _, page := range []struct {
		cursor string
		want   *httptest.ResponseRecorder
	}{{"", first[0]}, {cursor, second}} {
		if replay := f.revertMatch(t, key, "version_uncertain", page.cursor); replay.Code != page.want.Code || replay.Body.String() != page.want.Body.String() {
			t.Fatalf("游标 %q 重放：%s / %s", page.cursor, page.want.Body, replay.Body)
		}
	}
	conflictingScope := f.revertMatch(t, key, "all", "")
	requireAPIError(t, conflictingScope, http.StatusConflict, "idempotency_conflict")
	samples.record(sampleBase+"idempotency-conflict", conflictingScope, http.StatusConflict)
	f.counts(t, 3, 2)
	f.suppressions(t, ids[100], 1)
	f.suppressions(t, ids[101], 1)
	f.suppressions(t, added, 0)
	f.suppressions(t, textOnly, 0)

	parallel := concurrent(uuid.New(), uuid.New(), "all", "")
	var affected, reverted int
	for _, response := range parallel {
		if response.Code != http.StatusOK {
			t.Fatalf("不同键并发撤销失败：HTTP %d %s", response.Code, response.Body)
		}
		var result curation.RelaxedRevertResult
		requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &result))
		affected += result.AffectedReleases
		reverted += result.Reverted
	}
	if affected != 3 || reverted != 3 {
		t.Fatalf("不同键并发撤销累计发行 %d、操作 %d，均应为 3", affected, reverted)
	}
	f.counts(t, 0, 0)
	f.suppressions(t, ids[100], 2)
	f.suppressions(t, added, 1)
	f.suppressions(t, textOnly, 1)
}
