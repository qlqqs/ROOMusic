package app

import (
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func batchGroupDefault(t *testing.T, f *curationFixture, batch string) (edition, operation string) {
	t.Helper()
	edition, _ = insertGroupedRelease(t, f.application, f.rootID, groupedRelease{
		title: "合成另一版本", artist: "Artist A", groupID: f.groupA, tracks: []string{"present"},
	})
	r := f.application.request(t, http.MethodPost, defaultPath(f.groupA), defaultBody(1, edition), &f.admin, idempotencyHeader(uuid.New()))
	if r.Code != http.StatusOK {
		t.Fatalf("写入同批专辑组操作 HTTP %d：%s", r.Code, r.Body)
	}
	operation = decodeJSONMap(t, r)["operation_id"].(string)
	mustExec(t, f.application, `UPDATE operations SET batch_id=$2 WHERE id=$1`, operation, batch)
	return edition, operation
}

func TestPostgreSQLOperationGroups(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	const path = "/api/v1/operations/groups"
	requireAPIError(t, app.request(t, http.MethodGet, path+"?limit=51", nil, nil, nil), http.StatusUnauthorized, "unauthorized")
	requireAPIError(t, app.request(t, http.MethodGet, path+"?limit=51", nil, &f.ordinary, nil), http.StatusForbidden, "forbidden")
	for _, query := range []string{"?limit=", "?limit=0", "?limit=51", "?limit=oops", "?limit=1&limit=2"} {
		requireAPIError(t, app.request(t, http.MethodGet, path+query, nil, &f.admin, nil), http.StatusBadRequest, "invalid_input")
	}
	for _, query := range []string{"?release_id=oops", "?group_id=oops", "?release_id=" + f.a + "&group_id=oops"} {
		requireAPIError(t, app.request(t, http.MethodGet, path+query, nil, &f.admin, nil), http.StatusBadRequest, "invalid_id")
	}
	type group struct {
		BatchID    *string                   `json:"batch_id"`
		ReleaseID  *string                   `json:"release_id"`
		Type       string                    `json:"type"`
		Count      int                       `json:"count"`
		CreatedAt  time.Time                 `json:"created_at"`
		EarliestAt time.Time                 `json:"earliest_at"`
		Fields     []operations.FieldSummary `json:"field_summary"`
		Revertable bool                      `json:"revertable"`
		Item       *struct {
			ID string `json:"id"`
		} `json:"item"`
	}
	type groupsResponse struct {
		Items []group `json:"items"`
		Total int     `json:"total"`
	}
	read := func(query string) groupsResponse {
		t.Helper()
		var reply groupsResponse
		getJSON(t, app, &f.admin, path+query, &reply)
		return reply
	}
	if empty := read(""); empty.Total != 0 || empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("空分组响应 %+v", empty)
	}

	shownTrack, _ := externalTrack(t, app, f.a)
	hiddenTrack := uuid.New()
	mustExec(t, app, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,source_identity)
		SELECT $1,medium_id,2,'原有文件曲名',artist,disc_number,source_root_id,$2,'present',now(),source_kind,$3 FROM tracks WHERE id=$4`,
		hiddenTrack, "synthetic/shadowed.flac", "synthetic:shadowed:"+hiddenTrack, shownTrack)
	scan := uuid.New()
	mustExec(t, app, `INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, scan)
	mustExec(t, app, `UPDATE tracks SET title='未知曲目' WHERE id=$1`, shownTrack)
	mustExec(t, app, `INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
		VALUES ($1,$3,'title','default_fallback',true,'未知曲目'),($2,$3,'title','tag',false,'原有文件曲名')`, shownTrack, hiddenTrack, scan)
	refreshFixtureLayers(t, app, f.a)

	batch := f.batch(t, "program")
	_, groupOp := batchGroupDefault(t, f, batch)
	shownOp := applyTrackAuto(t, f, trackAutoRequest(shownTrack, f.a, "musicbrainz", batch, map[string]any{"title": "显示的外部曲名"}))
	hiddenOp := applyTrackAuto(t, f, trackAutoRequest(hiddenTrack, f.a, "musicbrainz", batch, map[string]any{"title": "被文件盖住的曲名"}))
	otherOp := f.apply(t, f.b, "musicbrainz", batch, map[string]any{"label": "其他发行厂牌"})
	b3RequireCount(t, app, 1, `SELECT count(*) FROM track_effective WHERE id=$1 AND title='原有文件曲名'`, hiddenTrack)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM track_effective WHERE id=$1 AND title='显示的外部曲名'`, shownTrack)
	requireTrackAutoOwner(t, f, hiddenTrack, "title", "被文件盖住的曲名", hiddenOp)

	unbatchedA, revision := f.correct(t, f.a, 1, map[string]any{"label": setChange("人工厂牌")})
	unbatchedB, _ := f.correct(t, f.a, revision, map[string]any{"year": setChange(2001)})
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	stamp := func(id string, offset int) time.Time {
		t.Helper()
		at := base.Add(time.Duration(offset) * time.Minute)
		mustExec(t, app, `UPDATE operations SET created_at=$2 WHERE id=$1`, id, at)
		return at
	}
	earliest := stamp(shownOp, 1)
	stamp(groupOp, 2)
	unbatchedAt := stamp(unbatchedA, 3)
	latest := stamp(hiddenOp, 4)
	otherLatest := stamp(otherOp, 5)
	newest := stamp(unbatchedB, 6)

	onlyRelease := read("?release_id=" + f.a)
	if onlyRelease.Total != 3 || len(onlyRelease.Items) != 3 {
		t.Fatalf("仅发行分组 %+v", onlyRelease)
	}
	releaseBatch := onlyRelease.Items[1]
	wantTrack := []operations.FieldSummary{{Field: "title", Target: "track", Count: 2, ShownCount: 1}}
	if releaseBatch.BatchID == nil || *releaseBatch.BatchID != batch || releaseBatch.Count != 2 ||
		releaseBatch.Type != "track_auto_correction" || !reflect.DeepEqual(releaseBatch.Fields, wantTrack) {
		t.Fatalf("仅发行的批次应合并两条曲目并统计显示值，实际 %+v", releaseBatch)
	}

	onlyGroup := read("?group_id=" + f.groupA)
	if onlyGroup.Total != 1 || len(onlyGroup.Items) != 1 {
		t.Fatalf("仅专辑组分组 %+v", onlyGroup)
	}
	groupOnly := onlyGroup.Items[0]
	if groupOnly.Count != 1 || groupOnly.Type != operations.TypeReleaseGroupDefault || groupOnly.Fields == nil || len(groupOnly.Fields) != 0 ||
		groupOnly.ReleaseID != nil || groupOnly.Item == nil || groupOnly.Item.ID != groupOp {
		t.Fatalf("专辑组的单条记录应带操作详情，实际 %+v", groupOnly)
	}
	unionQuery := "?release_id=" + f.a + "&group_id=" + f.groupA
	union := read(unionQuery)
	if union.Total != 3 || len(union.Items) != 3 {
		t.Fatalf("并集分组 %+v", union)
	}
	first, mixed, last := union.Items[0], union.Items[1], union.Items[2]
	if first.BatchID != nil || first.Count != 1 || !first.CreatedAt.Equal(newest) || !first.EarliestAt.Equal(newest) ||
		first.Item == nil || first.Item.ID != unbatchedB ||
		last.BatchID != nil || last.Count != 1 || !last.CreatedAt.Equal(unbatchedAt) || !last.EarliestAt.Equal(unbatchedAt) ||
		last.Item == nil || last.Item.ID != unbatchedA {
		t.Fatalf("无批号的两条操作应各成一组，新组在前，实际 %+v", union.Items)
	}
	if mixed.BatchID == nil || *mixed.BatchID != batch || mixed.Count != 3 || mixed.Type != "mixed" ||
		!mixed.CreatedAt.Equal(latest) || !mixed.EarliestAt.Equal(earliest) || !mixed.Revertable || !reflect.DeepEqual(mixed.Fields, wantTrack) ||
		mixed.ReleaseID == nil || *mixed.ReleaseID != f.a || mixed.Item != nil {
		t.Fatalf("并集应合并批内曲目与专辑组，并按组内最新时间排序，实际 %+v", mixed)
	}
	if limited := read(unionQuery + "&limit=2"); limited.Total != 3 || !reflect.DeepEqual(limited.Items, union.Items[:2]) {
		t.Fatalf("limit 应限制组数并保留整组记录，实际 %+v", limited)
	}

	revision = 1
	for i := range 51 {
		var id string
		id, revision = f.correct(t, f.b, revision, map[string]any{"title": setChange(fmt.Sprintf("合成标题 %d", i+1))})
		stamp(id, -1-i)
	}
	defaultPage, maxPage := read(""), read("?limit=50")
	if defaultPage.Total != 54 || len(defaultPage.Items) != 8 || maxPage.Total != 54 || len(maxPage.Items) != 50 ||
		!reflect.DeepEqual(defaultPage.Items, maxPage.Items[:len(defaultPage.Items)]) {
		t.Fatalf("默认或最大展示上限不符，默认 %d/%d，最大 %d/%d", len(defaultPage.Items), defaultPage.Total, len(maxPage.Items), maxPage.Total)
	}
	globalBatch := maxPage.Items[1]
	if globalBatch.BatchID == nil || *globalBatch.BatchID != batch || globalBatch.Count != 4 || !globalBatch.CreatedAt.Equal(otherLatest) {
		t.Fatalf("全局分组应包括同批另一发行，实际 %+v", globalBatch)
	}
}

func TestPostgreSQLRevertBatchRelease(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	batch := f.batch(t, "program")
	track, _ := externalTrack(t, app, f.a)
	edition, groupOp := batchGroupDefault(t, f, batch)
	releaseOp := f.apply(t, f.a, "fixture", batch, map[string]any{"label": "发行 A 厂牌"})
	trackOp := applyTrackAuto(t, f, trackAutoRequest(track, f.a, "fixture", batch, map[string]any{"title": "合成自动曲名"}))
	stale := f.apply(t, f.a, "fixture", batch, map[string]any{"edition": "批次内版本"})
	other := f.apply(t, f.b, "fixture", batch, map[string]any{"label": "发行 B 厂牌"})
	replacement := f.apply(t, f.a, "fixture", "", map[string]any{"edition": "后来写入的版本"})

	// 列表能按关联发行查到这条记录，撤销范围仍以操作主目标为准。
	mustExec(t, app, `INSERT INTO operations_release_targets(operation_id,release_id) VALUES($1,$2)`, other, f.a)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM release_groups WHERE id=$1 AND default_release_id=$2`, f.groupA, edition)
	for _, invalid := range []curation.Scope{
		{Kind: "batch", ID: batch, ReleaseID: "无效标识"},
		{Kind: "provider", Provider: "fixture", ReleaseID: f.a},
	} {
		r := app.request(t, http.MethodPost, curationBase+"/reverts", map[string]any{"scope": invalid}, &f.admin, idempotencyHeader(uuid.New()))
		requireAPIError(t, r, http.StatusBadRequest, "invalid_input")
	}

	scope := curation.Scope{Kind: "batch", ID: batch, ReleaseID: f.a}
	wantSkipped := []curation.SkippedRevert{{OperationID: stale, Code: "revert_conflict"}}
	result := f.scope(t, scope, "", uuid.New(), "scoped-batch-revert")
	if result.Reverted != 3 || result.NextCursor != nil || !reflect.DeepEqual(result.Skipped, wantSkipped) {
		t.Fatalf("按发行撤销结果 %+v，期望撤销三条且跳过 %+v", result, wantSkipped)
	}
	b3RequireCount(t, app, 3, `SELECT count(*) FROM operations WHERE reverts_operation_id IN ($1,$2,$3)`, releaseOp, trackOp, groupOp)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id IN ($1,$2)`, other, stale)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM release_groups WHERE id=$1 AND default_release_id IS NULL`, f.groupA)
	f.textOwner(t, "label", "", "")
	f.textOwner(t, "edition", "后来写入的版本", replacement)
	requireTrackAutoOwner(t, f, track, "title", "", "")
	b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_automatic_values WHERE release_id=$1 AND track_id IS NULL AND field='label' AND operation_id=$2 AND text_value='发行 B 厂牌'`, f.b, other)

	scope.ReleaseID = ""
	result = f.scope(t, scope, "", uuid.New(), "unscoped-batch-revert")
	if result.Reverted != 1 || result.NextCursor != nil || !reflect.DeepEqual(result.Skipped, wantSkipped) {
		t.Fatalf("整批撤销剩余操作的结果 %+v", result)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, other)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_automatic_values WHERE release_id=$1 AND track_id IS NULL AND field='label'`, f.b)
	f.textOwner(t, "edition", "后来写入的版本", replacement)
}
