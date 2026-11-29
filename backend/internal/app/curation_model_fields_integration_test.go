package app

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLModelCorrectionMetadataFields(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	release, track := seedCorrectionRelease(t, f.application, f.rootID, "字段修正目录", "字段修正专辑")
	mustExec(t, f.application, `UPDATE releases SET year=2024 WHERE id=$1`, release)
	mustExec(t, f.application, `UPDATE tracks SET scan_tags='{"comments":[
		{"key":"COPYRIGHT","value":"℗ 2024 Sony Music - Japan"},
		{"key":"COMMENT","value":"Genre: Soul；Jazz"},
		{"key":"COMMENT","value":"soul"},
		{"key":"COMMENT","value":"发行：2024-02"},
		{"key":"COMMENT","value":"ISRC: QM-Z9X-24-00001"}]}' WHERE id=$1`, track)
	projectCorrections(t, f.application, release)
	run, item := claimCorrection(t, f.writer)
	file := item.Releases[0].Files[0].ID
	type proposal struct{ field, value, tag, quote string }
	proposals := []proposal{
		{"label", "Sony Music - Japan", "COPYRIGHT", "℗ 2024 Sony Music - Japan"},
		{"genre", "Soul", "COMMENT", "Soul"},
		{"genre", "Jazz", "COMMENT", "Jazz"},
		{"genre", "soul", "COMMENT", "soul"},
		{"release_date", "2024-02", "COMMENT", "2024-02"},
		{"isrc", "QM-Z9X-24-00001", "COMMENT", "QM-Z9X-24-00001"},
	}
	fields := make([]curation.FillField, 0, len(proposals))
	for _, p := range proposals {
		target := release
		if p.field == "isrc" {
			target = file
		}
		fields = append(fields, curation.FillField{Target: target, Field: p.field, Value: p.value,
			Source: curation.FillCitation{File: file, Tag: p.tag, Quote: p.quote}})
	}
	checks := curation.CheckFillFields(item, fields)
	for _, check := range checks {
		if !check.Accepted || !check.Different || check.Reason != "" {
			t.Errorf("字段建议应通过且与扫描值不同：%+v", check)
		}
	}
	requireCurationOK(t, f.writer.CompleteCorrection(t.Context(), run, f.batch(t, "model"), f.admin.id, "mock-model", item, checks))

	for _, want := range []struct{ field, trackID, value string }{
		{"label", "", `"Sony Music - Japan"`},
		{"genre", "", `["Soul","Jazz"]`},
		{"release_date", "", `"2024-02"`},
		{"isrc", track, `["QMZ9X2400001"]`},
	} {
		t.Run(want.field, func(t *testing.T) {
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM catalog_field_layers
				WHERE release_id=$1 AND track_id IS NOT DISTINCT FROM nullif($2,'')::uuid
				AND layer='model' AND field=$3 AND valid AND shown AND value=$4::jsonb`, release, want.trackID, want.field, want.value)
		})
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM (
		SELECT jsonb_agg(value ORDER BY id) AS vals,jsonb_agg(sources->0->>'quote' ORDER BY id) AS quotes
		FROM curation_correction_values WHERE release_id=$1 AND field='genre' AND jsonb_array_length(sources)=1
	) s WHERE vals='["Soul","Jazz","soul"]'::jsonb AND quotes=vals`, release)

	listed := modelCorrectionListFields(t, f, release, "active")
	wantListed := []modelCorrectionListField{
		{Field: "isrc", TrackID: track, After: "QM-Z9X-24-00001", Active: true},
		{Field: "release_date", After: "2024-02", Active: true},
		{Field: "genre", After: "soul", Active: true},
		{Field: "genre", After: "Jazz", Active: true},
		{Field: "genre", After: "Soul", Active: true},
		{Field: "label", After: "Sony Music - Japan", Active: true},
	}
	if !slices.Equal(listed, wantListed) {
		t.Errorf("修正列表字段为 %+v，期望 %+v", listed, wantListed)
	}
}

func TestPostgreSQLModelCorrectionFillScanSeeds(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	release, track := seedCorrectionRelease(t, f.application, f.rootID, "扫描种子目录", "扫描种子专辑")
	mustExec(t, f.application, `UPDATE releases SET year=2024,label='合成厂牌',genres=ARRAY['Soul','Jazz'],album_types=ARRAY['EP'] WHERE id=$1`, release)
	seedModelCorrectionScanRows(t, f, release, "2024-02", "JP")
	mustExec(t, f.application, `UPDATE tracks SET scan_tags='{"comments":[
		{"key":"COMMENT","value":"合成厂牌"},{"key":"COMMENT","value":"新厂牌"},
		{"key":"COMMENT","value":"Soul; Jazz; Rock"},
		{"key":"COMMENT","value":"2024-02"},{"key":"COMMENT","value":"2024-02-29"},
		{"key":"COMMENT","value":"EP"},{"key":"COMMENT","value":"Album"},
		{"key":"COMMENT","value":"JP"},{"key":"COMMENT","value":"US"}]}' WHERE id=$1`, track)
	projectCorrections(t, f.application, release)
	_, item := claimCorrection(t, f.writer)
	input := item.Releases[0]
	for field, value := range map[string]string{"label": "合成厂牌", "genre": "Soul; Jazz", "release_date": "2024-02", "album_type": "EP", "region": "JP"} {
		if got := input.Scan[field]; got != value {
			t.Errorf("扫描种子 %s = %q，期望 %q", field, got, value)
		}
	}
	current := map[string]string{"label": "合成厂牌", "release_date": "2024-02", "album_type": "EP", "region": "JP"}
	alternatives := map[string]string{"label": "新厂牌", "release_date": "2024-02-29", "album_type": "Album", "region": "US"}
	for _, tc := range []struct {
		name      string
		values    map[string]string
		genres    []string
		different bool
	}{
		{"相同", current, []string{"Soul", "Jazz"}, false},
		{"不同", alternatives, []string{"Soul", "Rock"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := input.Files[0].ID
			field := func(name, value string) curation.FillField {
				return curation.FillField{Target: release, Field: name, Value: value,
					Source: curation.FillCitation{File: file, Tag: "COMMENT", Quote: value}}
			}
			var proposals []curation.FillField
			for name, value := range tc.values {
				proposals = append(proposals, field(name, value))
			}
			for _, value := range tc.genres {
				proposals = append(proposals, field("genre", value))
			}
			for _, check := range curation.CheckFillFields(item, proposals) {
				if !check.Accepted || check.Different != tc.different {
					t.Errorf("字段 %s 值 %q 应通过核对且 Different=%t，实际 %+v", check.Field, check.Value, tc.different, check)
				}
			}
		})
	}
}

func TestPostgreSQLModelCorrectionDisplayClues(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	release, track := seedCorrectionRelease(t, f.application, f.rootID, "版本线索目录", "版本线索专辑")
	seedModelCorrectionScanRows(t, f, release, "2024", "US")
	mustExec(t, f.application, `UPDATE releases SET album_types=ARRAY['Album'],media_type='cd' WHERE id=$1`, release)
	mustExec(t, f.application, `UPDATE tracks SET scan_tags='{"comments":[
		{"key":"COMMENT","value":"现场版"},{"key":"COMMENT","value":"JP"},{"key":"COMMENT","value":"Vinyl"}]}' WHERE id=$1`, track)
	projectCorrections(t, f.application, release)
	run, item := claimCorrection(t, f.writer)
	file := item.Releases[0].Files[0].ID
	clues := []struct{ field, value, listedValue, display, displayValue string }{
		{"album_type", "现场版", "现场版", "album_types", `["Album","Live"]`},
		{"region", "JP", "JP", "country", `"JP"`},
		{"medium", "Vinyl", "vinyl", "media_type", `"vinyl"`},
	}
	var fields []curation.FillField
	for _, clue := range clues {
		fields = append(fields, curation.FillField{Target: release, Field: clue.field, Value: clue.value,
			Source: curation.FillCitation{File: file, Tag: "COMMENT", Quote: clue.value}})
	}
	batch := f.batch(t, "model")
	completeCorrection(t, f, run, batch, item, fields...)
	assertActive := func(t *testing.T, active bool) {
		t.Helper()
		state := "inactive"
		if active {
			state = "active"
		}
		listed := modelCorrectionListFields(t, f, release, state)
		if len(listed) != len(clues) {
			t.Errorf("%s 列表返回 %+v，期望 %d 个字段", state, listed, len(clues))
		}
		for _, clue := range clues {
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM catalog_field_layers
				WHERE release_id=$1 AND field=$2 AND layer='model' AND valid=$3 AND shown=$3 AND value=$4::jsonb`, release, clue.display, active, clue.displayValue)
			want := modelCorrectionListField{Field: clue.field, After: clue.listedValue, Active: active}
			if !slices.Contains(listed, want) {
				t.Errorf("%s 列表返回 %+v，缺少 %+v", state, listed, want)
			}
		}
	}
	t.Run("模型值有效", func(t *testing.T) { assertActive(t, true) })
	mustExec(t, f.application, `UPDATE releases SET album_types=ARRAY['Single'],media_type='web' WHERE id=$1`, release)
	mustExec(t, f.application, `UPDATE model_correction_scan_fixture SET value='"GB"' WHERE release_id=$1 AND field='country'`, release)
	refreshFixtureLayers(t, f.application, release)
	t.Run("扫描依据变更", func(t *testing.T) { assertActive(t, false) })
	mustExec(t, f.application, `UPDATE releases SET album_types=ARRAY['Album'],media_type='cd' WHERE id=$1`, release)
	mustExec(t, f.application, `UPDATE model_correction_scan_fixture SET value='"US"' WHERE release_id=$1 AND field='country'`, release)
	refreshFixtureLayers(t, f.application, release)
	t.Run("扫描依据恢复", func(t *testing.T) { assertActive(t, true) })

	response := correctionOK(t, correctionPost(t, f, correctionAPI+"/revert", uuid.New(), map[string]string{"scope": "release", "release_id": release}))
	if response["reverted"] != float64(1) || len(response["skipped"].([]any)) != 0 {
		t.Fatalf("撤销发行修正返回 %+v，期望撤销一次且无跳过", response)
	}
	t.Run("撤销后失效", func(t *testing.T) { assertActive(t, false) })
	b3RequireCount(t, f.application, len(clues), `SELECT count(*) FROM curation_suppressions WHERE target_type='release' AND target_id=$1`, release)
	for _, clue := range clues {
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_suppressions WHERE target_type='release'
			AND target_id=$1 AND subject=$2 AND value->>'mode'='set' AND value->'value'=$3::jsonb`, release, clue.display, clue.displayValue)
	}
	correctionOK(t, correctionPost(t, f, curationBase+"/releases/"+release+"/correction", uuid.New(), nil))
	run, item = claimCorrection(t, f.writer)
	completeCorrection(t, f, run, batch, item, fields...)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1 AND withdrawn_by IS NULL`, release)
}

type modelCorrectionListField struct {
	Field   string `json:"field"`
	TrackID string `json:"track_id"`
	After   string `json:"after"`
	Active  bool   `json:"active"`
}

func modelCorrectionListFields(t *testing.T, f *curationFixture, release, state string) []modelCorrectionListField {
	t.Helper()
	var response struct {
		Items []struct {
			ReleaseID string                     `json:"release_id"`
			Fields    []modelCorrectionListField `json:"fields"`
		} `json:"items"`
	}
	getJSON(t, f.application, &f.admin, correctionAPI+"?state="+state, &response)
	if len(response.Items) != 1 || response.Items[0].ReleaseID != release {
		t.Errorf("%s 修正列表为 %+v，期望仅有发行 %s", state, response.Items, release)
		return nil
	}
	return response.Items[0].Fields
}

func seedModelCorrectionScanRows(t *testing.T, f *curationFixture, release, date, country string) {
	t.Helper()
	// 日期和地区的扫描写入由 0127 提供。测试在取值层的扫描入口注入这两行。
	mustExec(t, f.application, `CREATE TABLE model_correction_scan_fixture(release_id uuid,field text,value jsonb,PRIMARY KEY(release_id,field));
		DO $$ BEGIN
			EXECUTE format($view$CREATE OR REPLACE VIEW catalog_layer_values AS
				SELECT base.* FROM (%s) base WHERE NOT (layer='scan' AND track_id IS NULL AND EXISTS (
					SELECT FROM model_correction_scan_fixture s WHERE (s.release_id,s.field)=(base.release_id,base.field)))
				UNION ALL SELECT release_id,NULL::uuid,field,'scan','tag',value,NULL::jsonb,value,NULL::uuid,NULL::jsonb
				FROM model_correction_scan_fixture$view$, rtrim(pg_get_viewdef('catalog_layer_values'::regclass), E';\n '));
		END $$`)
	mustExec(t, f.application, `INSERT INTO model_correction_scan_fixture(release_id,field,value)
		VALUES($1,'release_date',to_jsonb($2::text)),($1,'country',to_jsonb($3::text))`, release, date, country)
}
