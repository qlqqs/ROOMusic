package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func scanAutoLayerTags(t *testing.T, f *curationFixture, album, title string) {
	t.Helper()
	path := filepath.Join(f.application.allowedRoot, "自动层重扫", "01.flac")
	writeSyntheticTrack(t, path, 73, "ALBUM="+album, "ALBUMARTIST=合成艺人", "ARTIST=合成艺人", "TITLE="+title, "TRACKNUMBER=1")
	runScan(t, f.application, &f.admin)
}

func requireAutoLayerTitles(t *testing.T, f *curationFixture, release, track, album, title string) {
	t.Helper()
	var detail catalog.ReleaseDetail
	getJSON(t, f.application, &f.ordinary, "/api/v1/releases/"+release, &detail)
	if detail.Title != album || len(detail.Media) != 1 || len(detail.Media[0].Tracks) != 1 {
		t.Fatalf("发行标题 %q，介质 %+v，期望标题 %q 和一首曲目", detail.Title, detail.Media, album)
	}
	if got := detail.Media[0].Tracks[0]; got.ID != track || got.Title != title {
		t.Fatalf("曲目 %s 的标题 %q，期望 %s 的标题 %q", got.ID, got.Title, track, title)
	}
}

func TestPostgreSQL自动值随标签重扫作废且可撤销(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	scanAutoLayerTags(t, f, "原发行标题", "原曲目标题")
	release := programString(t, app, `SELECT id FROM releases WHERE relative_directory='自动层重扫'`)
	track, _ := externalTrack(t, app, release)
	releaseOp := f.apply(t, release, "fixture", "", map[string]any{"title": "自动发行标题"})
	trackOp := applyTrackAuto(t, f, trackAutoRequest(track, release, "fixture", "", map[string]any{"title": "自动曲目标题"}))
	requireAutoLayerTitles(t, f, release, track, "原发行标题", "原曲目标题")

	type operationItem struct {
		ID         string
		Type       string
		Changes    json.RawMessage
		Revertible bool
		Reverts    *string
	}
	list := func(want int) []operationItem {
		t.Helper()
		var page struct{ Items []operationItem }
		getJSON(t, app, &f.admin, "/api/v1/operations?provider=scan&release_id="+release, &page)
		if len(page.Items) != want {
			t.Fatalf("扫描作废记录有 %d 条，期望 %d 条", len(page.Items), want)
		}
		return page.Items
	}
	readEvidence := func() {
		t.Helper()
		_, err := f.writer.LoadCurationEvidence(t.Context(), []string{release})
		requireCurationOK(t, err)
	}
	readEvidence()
	list(0)
	scanAutoLayerTags(t, f, "新发行标题", "新曲目标题")
	// 重扫写入基础表，整理证据读取复核依据并登记作废。
	readEvidence()
	requireAutoLayerTitles(t, f, release, track, "新发行标题", "新曲目标题")
	b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1`, release)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NOT NULL AND track_id=$1`, track)
	checkSuppressions := func() {
		t.Helper()
		b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_suppressions WHERE target_id IN ($1,$2)`, release, track)
	}
	checkSuppressions()
	byType := map[string]operationItem{}
	for _, item := range list(2) {
		byType[item.Type] = item
	}
	groupID := programString(t, app, `SELECT group_id FROM releases WHERE id=$1`, release)
	var groups struct {
		Items []struct{ Item *operationItem }
	}
	getJSON(t, app, &f.admin, "/api/v1/operations/groups?release_id="+release+"&group_id="+groupID, &groups)
	grouped := map[string]operationItem{}
	for _, group := range groups.Items {
		if group.Item != nil {
			grouped[group.Item.ID] = *group.Item
		}
	}
	for _, tc := range []struct {
		kind, typ, owner, scanned, current, automatic string
		track                                         map[string]string
	}{
		{governance.TypeReleaseAutoInvalidation, operations.TypeReleaseAutoCorrection, releaseOp, "原发行标题", "新发行标题", "自动发行标题", nil},
		{governance.TypeTrackAutoInvalidation, governance.TypeTrackAutoCorrection, trackOp, "原曲目标题", "新曲目标题", "自动曲目标题", map[string]string{"id": track, "title": "新曲目标题"}},
	} {
		item := byType[tc.typ]
		if item.ID == "" || !item.Revertible || item.Reverts != nil {
			t.Fatalf("%s 应有可撤销的作废记录，实际 %+v", tc.typ, item)
		}
		want := map[string]any{"kind": tc.kind, "fields": []any{map[string]any{
			"field": "title",
			"before": map[string]any{
				"auto": map[string]any{"mode": "set", "value": tc.automatic, "operation_id": tc.owner,
					"writer_level": catalog.LevelProgramExternal, "scan_basis": tc.scanned},
				"effective": tc.current, "scan_value": tc.current,
			},
			"after": map[string]any{"auto": nil, "effective": tc.current, "scan_value": tc.current},
		}}}
		if tc.track != nil {
			want["track"] = tc.track
		}
		requireExternalJSON(t, item.Changes, want)
		requireExternalJSON(t, grouped[item.ID].Changes, want)
		f.undo(t, item.ID)
	}
	checkSuppressions()
	readEvidence()
	requireAutoLayerTitles(t, f, release, track, "新发行标题", "新曲目标题")
	b3RequireCount(t, app, 1, `SELECT count(*) FROM (SELECT * FROM catalog_automatic_values WHERE track_id IS NULL)
 WHERE release_id=$1 AND operation_id=$2 AND writer_level=4 AND scan_basis=to_jsonb('新发行标题'::text)`, release, releaseOp)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM (SELECT * FROM catalog_automatic_values WHERE track_id IS NOT NULL)
 WHERE track_id=$1 AND operation_id=$2 AND writer_level=4 AND scan_basis=to_jsonb('新曲目标题'::text)`, track, trackOp)
	list(2)
}

func TestPostgreSQL没有扫描依据的旧自动值保留(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	scanAutoLayerTags(t, f, "原发行标题", "原曲目标题")
	release := programString(t, app, `SELECT id FROM releases WHERE relative_directory='自动层重扫'`)
	track, _ := externalTrack(t, app, release)
	releaseOp := f.apply(t, release, "fixture", "", map[string]any{"title": "旧自动发行标题"})
	trackOp := applyTrackAuto(t, f, trackAutoRequest(track, release, "fixture", "", map[string]any{"title": "旧自动曲目标题"}))
	// 模拟 0088 给已有自动值补列后的空值。
	mustExec(t, app, `UPDATE release_external_values SET writer_level=NULL, scan_basis=NULL WHERE release_id=$1`, release)
	mustExec(t, app, `UPDATE track_external_values SET writer_level=NULL, scan_basis=NULL WHERE track_id=$1`, track)

	scanAutoLayerTags(t, f, "新发行标题", "新曲目标题")
	b3RequireCount(t, app, 1, `SELECT count(*) FROM releases WHERE id=$1 AND title='新发行标题'`, release)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM tracks WHERE id=$1 AND title='新曲目标题'`, track)
	evidence, err := f.writer.LoadCurationEvidence(t.Context(), []string{release})
	requireCurationOK(t, err)
	if entry, found := evidence[release]; !found || entry.Automatic["title"] || len(entry.StaleAuto) != 0 {
		t.Fatalf("旧发行的整理证据未保留自动标题：%+v", entry)
	}
	requireAutoLayerTitles(t, f, release, track, "新发行标题", "新曲目标题")
	b3RequireCount(t, app, 1, `SELECT count(*) FROM (SELECT * FROM catalog_automatic_values WHERE track_id IS NULL)
 WHERE release_id=$1 AND operation_id=$2 AND writer_level IS NULL AND scan_basis IS NULL`, release, releaseOp)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM (SELECT * FROM catalog_automatic_values WHERE track_id IS NOT NULL)
 WHERE track_id=$1 AND operation_id=$2 AND writer_level IS NULL AND scan_basis IS NULL`, track, trackOp)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM operations WHERE target_id=$1 AND origin->>'provider'='scan'`, release)
}

const (
	emptyScanInvalidationSample   = "operations/groups-invalidation-empty-scan"
	emptyScanInvalidationLabel    = "扫描厂牌"
	emptyScanInvalidationProvider = "fixture-catalog"
)

func requireEmptyScanInvalidationBasis(t *testing.T, f *curationFixture, ownerID string) {
	t.Helper()
	app := f.application
	const owned = `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND operation_id=$2 AND source=$3`
	b3RequireCount(t, app, 1, owned+` AND field='label' AND scan_basis=to_jsonb($4::text)`, f.a, ownerID, emptyScanInvalidationProvider, emptyScanInvalidationLabel)
	b3RequireCount(t, app, 1, owned+` AND field='release_date' AND scan_basis IS NULL`, f.a, ownerID, emptyScanInvalidationProvider)
}

func seedLegacyEmptyScanInvalidation(t *testing.T, f *curationFixture) (ownerID, invalidationID string) {
	t.Helper()
	app := f.application
	mustExec(t, app, `UPDATE users SET username='curator' WHERE id=$1`, f.admin.id)
	mustExec(t, app, `UPDATE releases SET label=$2 WHERE id=$1`, f.a, emptyScanInvalidationLabel)
	refreshFixtureLayers(t, app, f.a)
	fields := map[string]catalog.CorrectionIntent{
		"label":        autoIntent("自动厂牌"),
		"release_date": autoIntent("2012-03-04"),
	}
	const level = catalog.LevelProgramExternal
	owner, err := operations.Run(t.Context(), app.database, operations.Spec{
		ActorID: f.admin.id, Type: operations.TypeReleaseAutoCorrection, Key: uuid.New(),
		Fingerprint: operations.Fingerprint([]any{f.a, fields}),
		Origin:      &operations.Origin{Source: "curation", ProviderKind: "source", Provider: emptyScanInvalidationProvider},
	}, func(ctx context.Context, tx *sql.Tx, id string) (operations.Outcome, error) {
		locked, err := governance.LockAutoRelease(ctx, tx, f.a)
		if err != nil {
			return operations.Outcome{}, err
		}
		if err := locked.SelectSource(ctx, emptyScanInvalidationProvider, level, fields); err != nil {
			return operations.Outcome{}, err
		}
		basis, err := locked.ScanBasis(ctx)
		if err != nil {
			return operations.Outcome{}, err
		}
		return locked.Write(ctx, id, fields, level, basis, "")
	})
	requireCurationOK(t, err)

	requireEmptyScanInvalidationBasis(t, f, owner.OperationID)
	// 复刻旧记录：厂牌前后态带扫描值，发行日期前后态都省略该键。
	invalidation := uuid.New()
	mustExec(t, app, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
	 expected_revision,result_revision,before_state,after_state,response,request_id,origin)
	 SELECT $2::uuid,actor_id,operation_type,target_type,target_id,$2::uuid,fingerprint,result_revision,result_revision+1,
	 jsonb_set(after_state,'{fields,label,scan_value}',to_jsonb($3::text)),
	 jsonb_build_object('fields',jsonb_build_object(
	   'label',jsonb_build_object('auto',NULL,'effective',$3::text,'scan_value',$3::text),
	   'release_date','{"auto":null,"effective":null}'::jsonb)),
	 jsonb_build_object('operation_id',$2::uuid),request_id,
	 '{"source":"curation","provider_kind":"source","provider":"scan","basis":"对应字段的扫描值已变化"}'::jsonb
	 FROM operations WHERE id=$1`, owner.OperationID, invalidation, emptyScanInvalidationLabel)
	mustExec(t, app, `DELETE FROM release_external_values WHERE release_id=$1 AND operation_id=$2`, f.a, owner.OperationID)
	mustExec(t, app, `UPDATE releases SET auto_revision=auto_revision+1 WHERE id=$1`, f.a)
	refreshFixtureLayers(t, app, f.a)
	return owner.OperationID, invalidation
}

func TestPostgreSQL旧作废记录补齐空扫描值且可撤销(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	ownerID, invalidation := seedLegacyEmptyScanInvalidation(t, f)

	type operationItem struct {
		ID         string
		Revertible bool
		Changes    struct {
			Kind   string
			Fields []struct {
				Field         string
				Before, After struct {
					Scan json.RawMessage `json:"scan_value"`
				}
			}
		}
	}
	requireInvalidation := func(t *testing.T, items []operationItem) {
		t.Helper()
		for _, item := range items {
			if item.ID != invalidation {
				continue
			}
			if item.Changes.Kind != governance.TypeReleaseAutoInvalidation || !item.Revertible || len(item.Changes.Fields) != 2 {
				t.Fatalf("应有两个字段且可撤销的发行作废记录，实际 %+v", item)
			}
			want := map[string]string{"label": `"` + emptyScanInvalidationLabel + `"`, "release_date": "null"}
			for _, field := range item.Changes.Fields {
				scan, ok := want[field.Field]
				if !ok || string(field.Before.Scan) != scan || string(field.After.Scan) != scan {
					t.Errorf("%s 前后态的 scan_value 为 %q 和 %q，期望均为 %s", field.Field, field.Before.Scan, field.After.Scan, scan)
				}
				delete(want, field.Field)
			}
			return
		}
		t.Fatalf("响应缺少作废记录 %s", invalidation)
	}

	var list struct{ Items []operationItem }
	getJSON(t, app, &f.admin, "/api/v1/operations?release_id="+f.a, &list)
	t.Run("操作列表", func(t *testing.T) { requireInvalidation(t, list.Items) })

	samples := newAPISampleRecorder(t, app)
	samples.scope = emptyScanInvalidationSample
	samples.forbid(f.admin.token)
	samples.forbid(app.dataDirectory)
	response := app.request(t, http.MethodGet, "/api/v1/operations/groups?release_id="+f.a+"&group_id="+f.groupA, nil, &f.admin, nil)
	samples.record(emptyScanInvalidationSample, response, http.StatusOK)
	var groups struct {
		Items []struct{ Item *operationItem }
	}
	if err := json.Unmarshal(response.Body.Bytes(), &groups); err != nil {
		t.Fatal(err)
	}
	var groupedItems []operationItem
	for _, group := range groups.Items {
		if group.Item != nil {
			groupedItems = append(groupedItems, *group.Item)
		}
	}
	t.Run("操作分组", func(t *testing.T) { requireInvalidation(t, groupedItems) })

	t.Run("撤销预览", func(t *testing.T) {
		steward := newStewardAPIFixture(t, app, f.admin)
		conversation := steward.conversation(t, "assistant")
		const revertTool = "revert_operation"
		response := steward.askTool(t, conversation, revertTool, map[string]any{"operation_id": invalidation})
		event := stewardAPIEvent(t, response, func(e runtime.Event) bool { return e.Plan != nil })
		if len(event.Plan.Items) != 1 || event.Plan.Items[0].Tool != revertTool {
			t.Fatalf("预期一项撤销预览，实际 %+v", event.Plan.Items)
		}
		changes := event.Plan.Items[0].Changes
		for _, change := range changes {
			if change.Field == "release_date" {
				if change.Before != nil || change.After != "2012-03-04" {
					t.Fatalf("发行日期预览为 %v → %v，期望从空值恢复为 2012-03-04", change.Before, change.After)
				}
				return
			}
		}
		t.Fatalf("撤销预览缺少发行日期，实际 %+v", changes)
	})

	f.undo(t, invalidation)
	requireEmptyScanInvalidationBasis(t, f, ownerID)
	if !t.Failed() {
		samples.finish()
	}
}

func TestPostgreSQL旧作废记录补入扫描日期后不可撤销(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	_, invalidation := seedLegacyEmptyScanInvalidation(t, f)
	mustExec(t, app, `INSERT INTO release_scan_values(release_id,field,value) VALUES($1,'release_date','"2024-02-09"')`, f.a)
	refreshFixtureLayers(t, app, f.a)

	var list struct {
		Items []struct {
			ID         string
			Revertible *bool
		}
	}
	getJSON(t, app, &f.admin, "/api/v1/operations?provider=scan&release_id="+f.a, &list)
	if len(list.Items) != 1 || list.Items[0].ID != invalidation {
		t.Fatalf("应只找到作废记录 %s，实际 %+v", invalidation, list.Items)
	}
	if item := list.Items[0]; item.Revertible == nil || *item.Revertible {
		t.Fatalf("补入扫描日期后的作废记录 %s 应返回 revertible=false", invalidation)
	}
	requireAPIError(t, f.revert(t, &f.admin, invalidation, uuid.New()), http.StatusConflict, "revert_conflict")
	b3RequireCount(t, app, 0, `SELECT count(*) FROM release_external_values WHERE release_id=$1`, f.a)
}

func TestPostgreSQL自动写入四级先后矩阵(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	levels := []catalog.AutoWriterLevel{catalog.LevelModelLocal, catalog.LevelModelReference, catalog.LevelModelExternal, catalog.LevelProgramExternal}
	for index, low := range levels {
		for _, high := range levels[index:] {
			t.Run(fmt.Sprintf("%d级到%d级", low, high), func(t *testing.T) {
				release, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: t.Name(), artist: "合成艺人", tracks: []string{"present"}})
				track, _ := externalTrack(t, app, release)
				for _, target := range []struct {
					name, id, extra, ownerSQL string
					apply                     func(*testing.T, curation.Source, map[string]any) (curation.Applied, error)
				}{
					{"发行", release, "edition", `SELECT count(*) FROM catalog_owned_field_values WHERE track_id IS NULL AND release_id=$1 AND field='title'
 AND value=to_jsonb($2::text) AND operation_id=$3 AND writer_level=$4`, func(t *testing.T, source curation.Source, values map[string]any) (curation.Applied, error) {
						req := autoRequest(release, source.Provider, "", values)
						req.Source = source
						return f.writer.Apply(t.Context(), req)
					}},
					{"曲目", track, "artist", `SELECT count(*) FROM catalog_owned_field_values WHERE track_id IS NOT NULL AND track_id=$1 AND field='title'
 AND value=to_jsonb($2::text) AND operation_id=$3 AND writer_level=$4`, func(t *testing.T, source curation.Source, values map[string]any) (curation.Applied, error) {
						req := trackAutoRequest(track, release, source.Provider, "", values)
						req.Source = source
						return f.writer.ApplyTrack(t.Context(), req)
					}},
				} {
					t.Run(target.name, func(t *testing.T) {
						source := func(level catalog.AutoWriterLevel) curation.Source {
							kind := "model"
							if level == catalog.LevelProgramExternal {
								kind = "source"
							}
							return curation.Source{Kind: kind, Provider: "fixture", WriterLevel: level}
						}
						writeTitle := func(level catalog.AutoWriterLevel, title string) string {
							t.Helper()
							got, err := target.apply(t, source(level), map[string]any{"title": title})
							requireCurationOK(t, err)
							if !slices.Equal(got.Written, []string{"title"}) || len(got.Skipped) != 0 {
								t.Fatalf("%d 级写入返回 %+v", level, got)
							}
							b3RequireCount(t, app, 1, target.ownerSQL, target.id, title, got.OperationID, level)
							return got.OperationID
						}
						writeTitle(low, "首次标题")
						owner := writeTitle(high, "替换标题")
						if low == high {
							return
						}

						newOwner := writeTitle(low, "再次写入")
						otherLayer := (low <= catalog.LevelModelReference) != (high <= catalog.LevelModelReference)
						want := 0
						if otherLayer {
							want = 1
						}
						b3RequireCount(t, app, want, target.ownerSQL, target.id, "替换标题", owner, high)
						f.undo(t, newOwner)
						b3RequireCount(t, app, 1, target.ownerSQL, target.id, "替换标题", owner, high)
					})
				}
			})
		}
	}
}
