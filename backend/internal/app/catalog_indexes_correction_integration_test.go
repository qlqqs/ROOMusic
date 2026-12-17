package app

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/migrations"
)

// 0176 的 progress 与收件箱均按来源行筛选有效且有变化的修正。
const legacyCurrentCorrections = `WITH current_values AS (
	SELECT v.release_id,v.operation_id FROM curation_correction_values v JOIN curation_eligible_releases e ON e.id=v.release_id
	LEFT JOIN curation_correction_scopes s ON s.directory_key=v.directory_key
		AND s.source_digest=v.source_digest AND v.release_id=ANY(s.release_ids)
	WHERE NOT (v.before_value IS NOT DISTINCT FROM v.value AND v.album_types IS NULL
		AND NOT EXISTS(SELECT FROM local_credit_parts p WHERE p.operation_id=v.operation_id
			AND p.target_id=coalesce(v.track_id,v.release_id)
			AND p.role=CASE v.field WHEN 'artist' THEN 'track_artist' ELSE v.field END AND jsonb_array_length(p.parts)>1))
	AND v.withdrawn_by IS NULL AND s.directory_key IS NOT NULL
	AND s.operation_id IS NOT DISTINCT FROM v.operation_id AND v.field<>'group'
	AND NOT EXISTS(SELECT FROM release_corrections m WHERE v.track_id IS NULL AND m.release_id=v.release_id
		AND m.field=coalesce(v.display_field,CASE v.field WHEN 'alias' THEN 'album_artist' END))
	AND NOT EXISTS(SELECT FROM track_corrections m WHERE m.track_id=v.track_id
		AND m.field=coalesce(v.display_field,CASE v.field WHEN 'alias' THEN 'artist' END))
	AND (v.display_field IS NULL OR EXISTS(SELECT FROM catalog_field_layers f WHERE f.release_id=v.release_id
		AND f.track_id IS NOT DISTINCT FROM v.track_id AND f.field=v.display_field
		AND f.operation_id=v.operation_id AND f.layer='model' AND f.valid))
) `

func TestPostgreSQLCatalogIndexesCorrectionSummaryAndInboxParity(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	first, track := seedCorrectionRelease(t, app, f.rootID, "修正目录甲", "扫描专辑甲")
	second, _ := seedCorrectionRelease(t, app, f.rootID, "修正目录乙", "扫描专辑乙")
	podcast, podcastTrack := seedCorrectionRelease(t, app, f.rootID, "播客修正目录", "合成播客")
	for _, release := range []string{first, second, podcast} {
		projectCorrections(t, app, release)
		run, item := claimCorrection(t, f.writer)
		completeCorrection(t, f, run, f.batch(t, "model"), item, correctionPathAlbum(item.Releases[0]))
	}
	// 播客仍可见，但不在可整理集合内。收件箱与进度统计的输入集合不同。
	mustExec(t, app, `UPDATE tracks SET scan_tags='{"podcast":true}' WHERE id=$1`, podcastTrack)
	// 同一操作再写一个有效曲目字段，另放两个应排除的曲目字段。
	mustExec(t, app, `INSERT INTO curation_correction_values(directory_key,source_digest,release_id,track_id,field,before_value,value,sources,display_field,operation_id)
		SELECT directory_key,source_digest,release_id,$2,sample.field,'扫描',sample.value,'[]',sample.display_field,operation_id
		FROM curation_correction_values v CROSS JOIN (VALUES ('artist','修正','artist'),('title','修正','title'),('alias','扫描',NULL))
			sample(field,value,display_field) WHERE v.release_id=$1 AND v.field='album'`, first, track)
	mustExec(t, app, `INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown,operation_id)
		SELECT release_id,track_id,display_field,'model','synthetic',30,to_jsonb(value),field='artist',false,operation_id
		FROM curation_correction_values WHERE track_id=$1 AND display_field IS NOT NULL`, track)

	before, err := app.database.BeginTx(t.Context(), nil)
	requireCurationOK(t, err)
	defer before.Rollback()
	down, err := migrations.Files.ReadFile("0177_catalog_query_indexes.down.sql")
	requireCurationOK(t, err)
	// 0189 给视图增加了 source_created_at 列，CREATE OR REPLACE VIEW 无法删除该列。
	_, err = before.ExecContext(t.Context(), "DROP VIEW track_effective")
	requireCurationOK(t, err)
	_, err = before.ExecContext(t.Context(), string(down))
	requireCurationOK(t, err)

	var legacy curation.CorrectionSummary
	requireCurationOK(t, before.QueryRowContext(t.Context(), legacyCurrentCorrections+
		`SELECT count(DISTINCT release_id),count(*) FROM current_values`).Scan(&legacy.CorrectedReleases, &legacy.WrittenFields))
	if want := (curation.CorrectionSummary{CorrectedReleases: 2, WrittenFields: 3}); legacy != want {
		t.Fatalf("0176 进度统计为 %+v，夹具期望 %+v", legacy, want)
	}

	type handledResult struct {
		Count int
		At    time.Time
		By    inboxActor
	}
	oldHandled := make(map[string]handledResult)
	legacyInbox := strings.Replace(legacyCurrentCorrections, "curation_eligible_releases", "("+catalog.VisibleReleaseIDsSQL+")", 1)
	rows, err := before.QueryContext(t.Context(), legacyInbox+`
		SELECT h.release_id::text,count(*) n,max(o.created_at) at,
		(array_agg(`+operations.HandledBySQL+` ORDER BY o.created_at DESC,o.id))[1] AS by
		FROM current_values h JOIN operations o ON o.id=h.operation_id GROUP BY h.release_id`)
	requireCurationOK(t, err)
	for rows.Next() {
		var release string
		var item handledResult
		var actor []byte
		requireCurationOK(t, rows.Scan(&release, &item.Count, &item.At, &actor))
		requireCurationOK(t, json.Unmarshal(actor, &item.By))
		oldHandled[release] = item
	}
	requireCurationOK(t, rows.Err())
	if len(oldHandled) != 3 || oldHandled[first].Count != 2 || oldHandled[second].Count != 1 || oldHandled[podcast].Count != 1 {
		t.Fatalf("0176 收件箱计数未命中合成数据：%+v", oldHandled)
	}
	requireCurationOK(t, before.Rollback())

	var result map[string]int
	getJSON(t, app, &f.admin, correctionAPI+"/summary", &result)
	if want := (map[string]int{"corrected_releases": legacy.CorrectedReleases, "written_fields": legacy.WrittenFields}); !reflect.DeepEqual(result, want) {
		t.Errorf("summary 返回 %v，0176 进度统计为 %v", result, want)
	}
	var progress struct{ Correction map[string]any }
	getJSON(t, app, &f.admin, curationBase+"/progress", &progress)
	if len(progress.Correction) == 0 {
		t.Fatal("进度响应未返回 correction")
	}
	for key := range result {
		if _, ok := progress.Correction[key]; ok {
			t.Errorf("进度仍返回 %s", key)
		}
	}
	requireAPIError(t, app.request(t, http.MethodGet, correctionAPI+"/summary", nil, nil, nil), http.StatusUnauthorized, "unauthorized")

	page, _ := readInbox(t, app, &f.admin, "?view=done&category=corrected")
	if page.Summary["done"]["corrected"] != len(oldHandled) || page.Pagination.Total != len(oldHandled) || len(page.Items) != len(oldHandled) {
		t.Fatalf("收件箱分类有 %d 项、分页 %d、返回 %d，0176 有 %d 项",
			page.Summary["done"]["corrected"], page.Pagination.Total, len(page.Items), len(oldHandled))
	}
	for _, item := range page.Items {
		if item.Release == nil || len(item.Done) != 1 || item.Done[0].Category != "corrected" {
			t.Fatalf("收件箱发行格式错误：%+v", item)
		}
		detail := item.Done[0]
		want, ok := oldHandled[item.Release.ID]
		var actor inboxActor
		requireCurationOK(t, json.Unmarshal(detail.By, &actor))
		if !ok || detail.Count != want.Count || !detail.At.Equal(want.At) || !reflect.DeepEqual(actor, want.By) {
			t.Errorf("发行 %s 的收件箱字段数、时间或处理者与 0176 不同，得到 %+v，期望 %+v", item.Release.ID, detail, want)
		}
		delete(oldHandled, item.Release.ID)
	}
}
