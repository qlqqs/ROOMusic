package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLAdoptNames(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	track, scanTitle := externalTrack(t, app, f.a)
	releaseLink := curationCLink("release", f.a, uuid.New())
	trackLink := curationCLink("track", track, uuid.New())
	basis := curationCApplyLinks(t, f, curationCLinkRequest(f.a, "", releaseLink, trackLink)).OperationID
	const albumArtist, trackTitle, trackArtist = "外部专辑艺人", "外部曲名", "外部曲目艺人"
	seed := func(link curation.LinkIntent, targetType, field, value string) {
		t.Helper()
		mustExec(t, app, `INSERT INTO curation_match_names
			(release_id,target_type,target_id,field,mb_value,external_id,basis_link_id,basis_operation_id)
			SELECT $1,$2,l.object_id,$3,$4,l.external_id,l.id,l.operation_id FROM external_links l
			WHERE l.object_type=$5 AND l.object_id=$6 AND l.operation_id=$7`,
			f.a, targetType, field, value, link.ObjectType, link.ObjectID, basis)
	}
	seed(releaseLink, "release", "title", "Album A")
	seed(releaseLink, "release", "album_artist", albumArtist)
	seed(trackLink, "track", "title", trackTitle)
	seed(trackLink, "track", "artist", trackArtist)

	readNames := func() []catalog.MatchName {
		t.Helper()
		var detail struct {
			Names []catalog.MatchName `json:"musicbrainz_names"`
		}
		getJSON(t, app, &f.admin, "/api/v1/releases/"+f.a, &detail)
		return detail.Names
	}
	names := readNames()
	if len(names) != 3 {
		t.Fatalf("同值专辑名应从建议中省略，实际建议 %+v", names)
	}
	items := make([]curation.AdoptName, len(names))
	for i, name := range names {
		if !name.CanAdopt || name.EffectiveValue == name.MusicBrainzValue || name.BasisOperationID != basis {
			t.Fatalf("名称建议 %+v", name)
		}
		items[i] = curation.AdoptName{TargetID: name.TargetID, Field: name.Field, Basis: name.BasisOperationID, Revision: name.Revision}
	}
	if items[0].TargetID != f.a || items[1].TargetID != track || items[2].TargetID != track {
		t.Fatalf("夹具需先写发行，再尝试曲目的两个字段，实际 %+v", items)
	}

	state := func() string {
		t.Helper()
		// 比较实际行与投影，确认失败未改写值、版本、批次或操作日志。
		return programString(t, app, `SELECT jsonb_build_object(
			'batches', (SELECT jsonb_agg(x ORDER BY id) FROM curation_batches x),
			'operations', (SELECT jsonb_agg(x ORDER BY id) FROM operations x),
			'release', (SELECT to_jsonb(x) FROM releases x WHERE id=$1),
			'track', (SELECT to_jsonb(x) FROM tracks x WHERE id=$2),
			'release_corrections', (SELECT jsonb_agg(x ORDER BY field) FROM release_corrections x WHERE release_id=$1),
			'track_corrections', (SELECT jsonb_agg(x ORDER BY field) FROM track_corrections x WHERE track_id=$2),
			'layers', (SELECT jsonb_agg(x ORDER BY track_id,field,layer,source) FROM catalog_field_layers x WHERE release_id=$1))::text`, f.a, track)
	}
	path := curationBase + "/releases/" + f.a + "/adopt-names"
	write := func(user *integrationTestUser, key string, input []curation.AdoptName) *httptest.ResponseRecorder {
		t.Helper()
		return app.request(t, http.MethodPost, path, map[string]any{"items": input}, user, idempotencyHeader(key))
	}
	initial := state()
	key := uuid.New()
	stale := slices.Clone(items)
	stale[1].Basis = uuid.New()
	oldRevision := slices.Clone(items)
	oldRevision[1].Revision++
	mixedRevisions := slices.Clone(items)
	mixedRevisions[2].Revision++
	for _, tc := range []struct {
		name, code string
		input      []curation.AdoptName
		failedItem int
	}{
		{"依据过期", "item_stale", stale, 1},
		{"曲目修订号已变化", "revision_conflict", oldRevision, 1},
		{"同曲目的第二项修订号不符", "revision_conflict", mixedRevisions, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := write(&f.admin, key, tc.input)
			requireAPIError(t, response, http.StatusConflict, tc.code)
			item := items[tc.failedItem]
			want := map[string]any{"target_id": item.TargetID, "field": item.Field}
			if details := decodeJSONMap(t, response)["error"].(map[string]any)["details"]; !reflect.DeepEqual(details, want) {
				t.Errorf("错误定位 = %v，期望 %v", details, want)
			}
			if got := state(); got != initial {
				t.Fatal("失败请求改变了批次、操作记录、字段或版本")
			}
		})
	}
	tooMany := make([]curation.AdoptName, 501)
	for i := range tooMany {
		tooMany[i] = items[0]
		tooMany[i].TargetID = uuid.New()
	}
	duplicate := items[0]
	duplicate.TargetID = strings.ToUpper(duplicate.TargetID)
	for _, invalid := range [][]curation.AdoptName{{}, tooMany, {items[0], duplicate}} {
		requireAPIError(t, write(&f.admin, key, invalid), http.StatusBadRequest, "invalid_input")
	}
	requireAPIError(t, write(&f.ordinary, key, items), http.StatusForbidden, "forbidden")
	if got := state(); got != initial {
		t.Fatal("非法请求改变了批次、操作记录、字段或版本")
	}

	adopted := write(&f.admin, key, items)
	if adopted.Code != http.StatusOK {
		t.Fatalf("整组采用 HTTP %d：%s", adopted.Code, adopted.Body)
	}
	var receipt struct {
		BatchID string `json:"batch_id"`
		Count   int    `json:"count"`
		Items   []struct {
			TargetID       string `json:"target_id"`
			Field          string `json:"field"`
			EffectiveValue string `json:"effective_value"`
			OperationID    string `json:"operation_id"`
			Revision       int64  `json:"revision"`
		} `json:"items"`
	}
	requireCurationOK(t, json.Unmarshal(adopted.Body.Bytes(), &receipt))
	if !uuid.Valid(receipt.BatchID) || receipt.Count != len(items) || len(receipt.Items) != len(items) {
		t.Fatalf("整组收据 %+v，期望 %d 项和有效批号", receipt, len(items))
	}
	for i, row := range receipt.Items {
		input := items[i]
		if row.TargetID != input.TargetID || row.Field != input.Field || row.EffectiveValue != names[i].MusicBrainzValue ||
			row.Revision != input.Revision+1 || !uuid.Valid(row.OperationID) {
			t.Errorf("收据第 %d 项 %+v，期望采用 %+v", i, row, names[i])
		}
	}
	releaseOp, trackOp := receipt.Items[0].OperationID, receipt.Items[1].OperationID
	if releaseOp == trackOp || trackOp != receipt.Items[2].OperationID {
		t.Fatalf("每个目标应写一条操作，实际 %+v", receipt.Items)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_batches WHERE id=$1 AND tier='manual' AND closed_at IS NOT NULL`, receipt.BatchID)
	b3RequireCount(t, app, 2, `SELECT count(*) FROM operations WHERE batch_id=$1`, receipt.BatchID)
	b3RequireCount(t, app, 2, `SELECT count(*) FROM operations WHERE batch_id=$1 AND id IN ($2,$3)`, receipt.BatchID, releaseOp, trackOp)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title='Album A' AND album_artist=$2`, f.a, albumArtist)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM track_effective WHERE id=$1 AND title=$2 AND artist=$3`, track, trackTitle, trackArtist)
	if got := readNames(); got == nil || len(got) != 0 {
		t.Fatalf("采用后应返回空数组，实际 %+v", got)
	}

	committed := state()
	same := slices.Clone(items)
	for i := range same {
		same[i].TargetID = strings.ToUpper(same[i].TargetID)
		same[i].Basis = strings.ToUpper(same[i].Basis)
	}
	replay := write(&f.admin, strings.ToUpper(key), same)
	if replay.Code != http.StatusOK || !jsonResponsesEqual(t, replay, adopted) {
		t.Fatalf("同义重放 HTTP %d：%s，原收据 %s", replay.Code, replay.Body, adopted.Body)
	}
	requireAPIError(t, write(&f.admin, key, items[:1]), http.StatusConflict, "idempotency_conflict")
	if got := state(); got != committed {
		t.Fatal("同键请求改变了已提交的状态")
	}

	scope := curation.Scope{Kind: "batch", ID: receipt.BatchID, ReleaseID: f.a}
	undo := f.scope(t, scope, "", uuid.New(), "manual-adopt-revert")
	if undo.Reverted != 2 || undo.Skipped == nil || len(undo.Skipped) != 0 || undo.NextCursor != nil {
		t.Fatalf("手动采用批的撤销结果 %+v", undo)
	}
	b3RequireCount(t, app, 0, `SELECT count(*) FROM release_corrections WHERE release_id=$1`, f.a)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM track_corrections WHERE track_id=$1`, track)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM track_effective WHERE id=$1 AND title=$2 AND artist='Artist A'`, track, scanTitle)
	if got := readNames(); len(got) != len(items) {
		t.Fatalf("撤销后应重新显示有差异的建议，实际 %+v", got)
	}
}

func TestPostgreSQLMatchReleaseSummary(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	at := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	saveSnapshot := func(id, externalID, body string) {
		t.Helper()
		mustExec(t, app, `INSERT INTO external_snapshots (id,source,entity_type,entity_id,request,body,fetched_at)
			VALUES ($1,'musicbrainz','release',$2,'合成发行快照',$3::jsonb,$4)`, id, externalID, body, at)
	}
	saveResult := func(releaseID, source, status, snapshot string) {
		t.Helper()
		requireCurationOK(t, curation.SaveReleaseMatchResult(t.Context(), app.database, releaseID, curation.ReleaseMatchResult{
			Source: source, Status: status, SnapshotID: snapshot, CheckedAt: &at,
		}))
	}
	read := func(releaseID string) map[string]map[string]any {
		t.Helper()
		var reply struct {
			Results []map[string]any `json:"results"`
		}
		getJSON(t, app, &f.admin, curationBase+"/releases/"+releaseID+"/match-results", &reply)
		rows := make(map[string]map[string]any, len(reply.Results))
		for _, row := range reply.Results {
			rows[row["source"].(string)] = row
		}
		return rows
	}
	assertSummary := func(row map[string]any, want map[string]any) {
		t.Helper()
		if row["status"] != "matched" || !reflect.DeepEqual(row["release_summary"], want) {
			t.Fatalf("对应摘要 = %+v，期望 %+v", row, want)
		}
	}

	externalID, snapshotID := uuid.New(), uuid.New()
	req := curationCLinkRequest(f.a, "", curationCLink("release", f.a, externalID))
	req.External = curation.ExternalSummary{Title: "操作记录专辑名", Date: "2005", LocalDiscCount: 2, LocalTrackCount: 7}
	op := curationCApplyLinks(t, f, req).OperationID
	saveSnapshot(snapshotID, externalID, `{
		"title":"快照专辑名","date":"2006","country":"GB",
		"artist-credit":[{"name":"快照艺人","joinphrase":" & "},{"artist":{"name":"第二艺人"}}],
		"label-info":[{"label":{"name":"同一厂牌"}},{"label":{"name":"同一厂牌"}}],
		"media":[{"track-count":3},{"tracks":[{},{}]}]
	}`)
	saveResult(f.a, "musicbrainz", "matched", "")
	saveResult(f.a, "plugin:synthetic-conflict", "conflict", snapshotID)
	saveResult(f.a, "plugin:synthetic-unmatched", "unmatched", snapshotID)
	rows := read(f.a)
	if len(rows) != 3 {
		t.Fatalf("期望三个来源的对应结论，实际 %+v", rows)
	}
	want := map[string]any{
		"external_id": externalID, "title": "操作记录专辑名", "artist": "快照艺人 & 第二艺人", "label": "同一厂牌",
		"date": "2005", "country": "GB", "disc_count": float64(2), "track_count": float64(5),
		"local_disc_count": float64(2), "local_track_count": float64(7), "method": "barcode",
	}
	assertSummary(rows["musicbrainz"], want)
	for _, status := range []string{"conflict", "unmatched"} {
		row := rows["plugin:synthetic-"+status]
		if _, has := row["release_summary"]; row["status"] != status || has {
			t.Errorf("%s 结论应省略 release_summary，实际 %+v", status, row)
		}
	}

	// 模拟旧版写入的操作，其本地碟曲统计键不存在。
	mustExec(t, app, `UPDATE operations SET after_state=after_state #- '{external,local_disc_count}' #- '{external,local_track_count}' WHERE id=$1`, op)
	want["local_disc_count"], want["local_track_count"] = nil, nil
	assertSummary(read(f.a)["musicbrainz"], want)

	group := curationCLinkRequest(f.b, "", curationCLink("release_group_match", f.b, uuid.New()))
	group.Method = "artist_credit"
	group.External = curation.ExternalSummary{Title: "外部专辑组", Artist: "外部组艺人", LocalDiscCount: 1, LocalTrackCount: 1}
	curationCApplyLinks(t, f, group)
	saveResult(f.b, "musicbrainz", "matched", snapshotID)
	assertSummary(read(f.b)["musicbrainz"], map[string]any{
		"external_id": nil, "title": "外部专辑组", "artist": "外部组艺人", "label": nil,
		"date": nil, "country": nil, "disc_count": nil, "track_count": nil,
		"local_disc_count": float64(1), "local_track_count": float64(1), "method": "artist_credit",
	})
}
