package app

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type manualValueTarget struct {
	app             *integrationTestApplication
	admin           *integrationTestUser
	id, path, query string
}

func manualValueTargets(t *testing.T) (release, track manualValueTarget) {
	t.Helper()
	f := newTrackCorrectionFixture(t, "present")
	trackID := f.trackIDs[0]
	mustExec(t, f.app, `UPDATE releases SET label='扫描厂牌',media_type='cd' WHERE id=$1`, f.releaseID)
	mustExec(t, f.app, `UPDATE tracks SET lyrics='扫描歌词',lyrics_source='vorbis_lyrics' WHERE id=$1`, trackID)
	refreshFixtureLayers(t, f.app, f.releaseID)
	return manualValueTarget{f.app, &f.admin, f.releaseID, "/api/v1/releases/" + f.releaseID + "/corrections",
			`SELECT mode,value::text FROM release_corrections WHERE release_id=$1 AND field=$2`},
		manualValueTarget{f.app, &f.admin, trackID, trackCorrectionPath(trackID),
			`SELECT mode,value::text FROM track_corrections WHERE track_id=$1 AND field=$2`}
}

func (target manualValueTarget) state(t *testing.T) governance.CorrectionState {
	t.Helper()
	var state governance.CorrectionState
	getJSON(t, target.app, target.admin, target.path, &state)
	return state
}

func (target manualValueTarget) patch(t *testing.T, revision int, changes map[string]any) governance.CorrectionResult {
	t.Helper()
	response := target.app.request(t, http.MethodPatch, target.path,
		correctionBody(revision, changes), target.admin, idempotencyHeader(uuid.New()))
	if response.Code != http.StatusOK {
		t.Fatalf("PATCH %s 得到 HTTP %d，期望 200，响应 %s", target.path, response.Code, response.Body)
	}
	var result governance.CorrectionResult
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || !uuid.Valid(result.OperationID) {
		t.Fatalf("修正回执无效 %s，错误 %v", response.Body, err)
	}
	return result
}

func manualValueField(t *testing.T, fields []governance.CorrectionField, name string) governance.CorrectionField {
	t.Helper()
	for _, field := range fields {
		if field.Field == name {
			return field
		}
	}
	t.Fatalf("响应缺少字段 %q", name)
	return governance.CorrectionField{}
}

func assertManualJSON(t *testing.T, description string, got, want any) {
	t.Helper()
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("%s = %s，期望 %s", description, gotJSON, wantJSON)
	}
}

func (target manualValueTarget) assertField(t *testing.T, state governance.CorrectionState, name, mode string, want any) {
	t.Helper()
	field := manualValueField(t, state.Fields, name)
	shown := want
	if name == "role_credits" {
		// 人工行控制署名拆分，显示保留扫描原文。
		shown = field.ScanValue
	}
	assertManualJSON(t, name+" 的有效值", field.EffectiveValue, shown)
	var storedMode string
	var storedValue sql.NullString
	err := target.app.database.QueryRowContext(t.Context(), target.query, target.id, name).Scan(&storedMode, &storedValue)
	if mode == "" {
		if field.Correction != nil || err != sql.ErrNoRows {
			t.Errorf("%s 清除后应没有修正和人工行，实际修正 %+v，人工行 mode=%q value=%+v，查询错误 %v",
				name, field.Correction, storedMode, storedValue, err)
		}
		return
	}
	if field.Correction == nil || field.Correction.Mode != mode {
		t.Errorf("%s 的修正为 %+v，期望 %s", name, field.Correction, mode)
	} else {
		assertManualJSON(t, name+" 的修正值", field.Correction.Value, want)
	}
	if err != nil || storedMode != mode || storedValue.Valid != (mode == "set") {
		t.Errorf("%s 的人工行 mode=%q value=%+v，期望 mode=%q 且 SQL NULL=%t，查询错误 %v",
			name, storedMode, storedValue, mode, mode == "null", err)
	} else if mode == "set" {
		var value any
		if err := json.Unmarshal([]byte(storedValue.String), &value); err != nil {
			t.Fatal(err)
		}
		assertManualJSON(t, name+" 的人工表值", value, want)
	}
}

func TestPostgreSQLManualDisplayFieldCorrections(t *testing.T) {
	release, track := manualValueTargets(t)
	data := externalFixturePNG(t, 4, 4)
	key := fmt.Sprintf("%x.png", sha256.Sum256(data))
	dir := filepath.Join(release.app.dataDirectory, "artwork")
	requireCurationOK(t, os.MkdirAll(dir, 0750))
	requireCurationOK(t, os.WriteFile(filepath.Join(dir, key), data, 0640))
	type fieldCase struct {
		name        string
		input, want any
		required    bool
	}
	for _, group := range []struct {
		name   string
		target manualValueTarget
		fields []fieldCase
	}{
		{"release", release, []fieldCase{
			{"title", "  人工   发行标题  ", "人工 发行标题", true},
			{"album_title", "  人工显示标题  ", "人工显示标题", false},
			{"album_artist", "  人工专辑艺人  ", "人工专辑艺人", true},
			{"label", "  人工厂牌  ", "人工厂牌", false},
			{"catalog_number", "  CAT-001  ", "CAT-001", false},
			{"barcode", "  0123456789012  ", "0123456789012", false},
			{"edition", "  再版  ", "再版", false},
			{"media_type", "  WEB_DL  ", "web", false},
			{"source_type", "  cue  ", "cue", false},
			{"country", "  JP  ", "JP", false},
			{"status", "  Official  ", "Official", false},
			{"packaging", "  Jewel Case  ", "Jewel Case", false},
			{"language", "  jpn  ", "jpn", false},
			{"script", "  Jpan  ", "Jpan", false},
			{"release_group_title", "  人工发行组标题  ", "人工发行组标题", false},
			{"year", 2024, 2024, false},
			{"release_date", "2024-02-29", "2024-02-29", false},
			{"first_release_date", "1996-03", "1996-03", false},
			{"genre", []string{" Jazz ", "jazz", "Classical"}, []string{"Jazz", "Classical"}, false},
			{"album_types", []string{"live", " ep ", "Live"}, []string{"EP", "Live"}, false},
			{"media_formats", []string{"Vinyl", "", "CD", "Vinyl"}, []string{"Vinyl", "", "CD", "Vinyl"}, false},
			{"disc_ids", []string{"DiscB", "DiscA"}, []string{"DiscB", "DiscA"}, false},
			{"artwork", map[string]any{"ref": key}, map[string]any{"ref": key}, false},
		}},
		{"track", track, []fieldCase{
			{"title", "  人工曲名  ", "人工曲名", true},
			{"artist", "  人工曲目艺人  ", "人工曲目艺人", true},
			{"track_number", "  A2  ", "A2", false},
			{"lyrics", "第一行  保留空格\r\n\r\n第二段", "第一行  保留空格\n\n第二段", false},
			{"recording_title", "  人工录音标题  ", "人工录音标题", false},
			{"disc_number", 2, 2, false},
			{"duration_ms", 180123, 180123, false},
			{"isrc", []string{"JPAAA2400001", "JPAAA2400002"}, []string{"JPAAA2400001", "JPAAA2400002"}, false},
			{"role_credits", []map[string]any{
				{"role": " COMPOSER ", "name": " 合成作曲者 ", "mbid": "b1000000-0000-4000-8000-000000000001"},
				{"role": "Lyricist", "name": "合成作词者"},
			}, []map[string]any{
				{"role": "composer", "name": "合成作曲者", "mbid": "b1000000-0000-4000-8000-000000000001"},
				{"role": "lyricist", "name": "合成作词者"},
			}, false},
			{"works", []map[string]any{
				{"title": "合成作品", "credits": []map[string]any{{"role": "ARRANGER", "name": "合成编曲者"}}},
				{"title": "第二部作品", "mbid": "b1000000-0000-4000-8000-000000000002", "credits": []any{}},
			}, []map[string]any{
				{"title": "合成作品", "credits": []map[string]any{{"role": "arranger", "name": "合成编曲者"}}},
				{"title": "第二部作品", "mbid": "b1000000-0000-4000-8000-000000000002", "credits": []any{}},
			}, false},
			{"artwork", map[string]any{"ref": key}, map[string]any{"ref": key}, false},
		}},
	} {
		t.Run(group.name, func(t *testing.T) {
			initial := group.target.state(t)
			for _, tc := range group.fields {
				t.Run(tc.name, func(t *testing.T) {
					baseline := manualValueField(t, initial.Fields, tc.name)
					state := group.target.state(t)
					result := group.target.patch(t, int(state.Revision), map[string]any{tc.name: setChange(tc.input)})
					state = group.target.state(t)
					if state.Revision != result.Revision {
						t.Errorf("GET 版本 = %d，期望 PATCH 版本 %d", state.Revision, result.Revision)
					}
					group.target.assertField(t, state, tc.name, "set", tc.want)
					if !tc.required {
						group.target.patch(t, int(state.Revision), map[string]any{tc.name: nullChange})
						state = group.target.state(t)
						group.target.assertField(t, state, tc.name, "null", nil)
					}
					group.target.patch(t, int(state.Revision), map[string]any{tc.name: clearChange})
					group.target.assertField(t, group.target.state(t), tc.name, "", baseline.EffectiveValue)
				})
			}
		})
	}
}

func TestPostgreSQLManualCorrectionDatePrecision(t *testing.T) {
	release, _ := manualValueTargets(t)
	for _, field := range []string{"release_date", "first_release_date"} {
		t.Run(field, func(t *testing.T) {
			for _, value := range []string{"2024", "2024-02", "2024-02-29"} {
				t.Run(value, func(t *testing.T) {
					release.patch(t, int(release.state(t).Revision), map[string]any{field: setChange(value)})
					release.assertField(t, release.state(t), field, "set", value)
				})
			}
		})
	}
}

func TestPostgreSQLManualCorrectionValueValidation(t *testing.T) {
	release, track := manualValueTargets(t)
	type invalidCase struct {
		name, field string
		change      any
	}
	for _, group := range []struct {
		name   string
		target manualValueTarget
		cases  []invalidCase
	}{
		{"release", release, []invalidCase{
			{"title_null", "title", nullChange},
			{"album_artist_null", "album_artist", nullChange},
			{"year_as_string", "year", setChange("2024")},
			{"impossible_day", "release_date", setChange("2023-02-29")},
			{"impossible_month", "first_release_date", setChange("2024-13")},
			{"date_as_number", "release_date", setChange(2024)},
			{"formats_as_string", "media_formats", setChange("CD")},
			{"null_disc_slot", "media_formats", setChange([]any{"CD", nil})},
			{"artwork_as_string", "artwork", setChange("manual/cover")},
		}},
		{"track", track, []invalidCase{
			{"title_null", "title", nullChange},
			{"artist_null", "artist", nullChange},
			{"disc_number_as_string", "disc_number", setChange("2")},
			{"duration_as_fraction", "duration_ms", setChange(180.5)},
			{"credit_without_name", "role_credits", setChange([]map[string]any{{"role": "composer"}})},
			{"work_without_title", "works", setChange([]map[string]any{{"credits": []any{}}})},
			{"work_with_invalid_credit", "works", setChange([]map[string]any{
				{"title": "合成作品", "credits": []map[string]any{{"role": "composer"}}},
			})},
			{"artwork_without_ref", "artwork", setChange(map[string]any{})},
		}},
	} {
		t.Run(group.name, func(t *testing.T) {
			before := group.target.state(t)
			for _, tc := range group.cases {
				t.Run(tc.name, func(t *testing.T) {
					response := group.target.app.request(t, http.MethodPatch, group.target.path,
						correctionBody(int(before.Revision), map[string]any{tc.field: tc.change}), group.target.admin, idempotencyHeader(uuid.New()))
					requireAPIError(t, response, http.StatusBadRequest, "invalid_correction")
				})
			}
			if after := group.target.state(t); !reflect.DeepEqual(after, before) {
				t.Errorf("拒绝请求后状态由 %+v 变为 %+v", before, after)
			}
		})
	}
}

func TestPostgreSQLManualCorrectionLegacyAlbumType(t *testing.T) {
	environment := newCorrectionsEnvironment(t)
	target := manualValueTarget{environment.application, &environment.admin, environment.releaseID,
		"/api/v1/releases/" + environment.releaseID + "/corrections",
		`SELECT mode,value::text FROM release_corrections WHERE release_id=$1 AND field=$2`}
	t.Run("request_alias", func(t *testing.T) {
		result := target.patch(t, 1, map[string]any{"album_type": setChange([]string{" live ", "ep"})})
		patched := manualValueField(t, result.Fields, "album_types")
		assertManualJSON(t, "PATCH 的 album_types", patched.EffectiveValue, []string{"EP", "Live"})
		state := target.state(t)
		target.assertField(t, state, "album_types", "set", []string{"EP", "Live"})
		for _, fields := range [][]governance.CorrectionField{result.Fields, state.Fields} {
			for _, field := range fields {
				if field.Field == "album_type" {
					t.Error("响应应只使用统一字段名 album_types")
				}
			}
		}
	})
	t.Run("both_keys", func(t *testing.T) {
		before := target.state(t)
		body := correctionBody(int(before.Revision), map[string]any{
			"album_type": setChange([]string{"EP"}), "album_types": setChange([]string{"EP"}),
		})
		requireAPIError(t, environment.patch(t, &environment.admin, target.id, uuid.New(), body), http.StatusBadRequest, "invalid_correction")
		if after := target.state(t); !reflect.DeepEqual(after, before) {
			t.Errorf("双键请求改变了状态，实际版本 %d，期望 %d", after.Revision, before.Revision)
		}
	})
}

func TestPostgreSQLManualCorrectionReplaysLegacyFingerprint(t *testing.T) {
	environment := newCorrectionsEnvironment(t)
	releaseID := environment.releaseID
	operationID, key := uuid.New(), uuid.New()
	// 用升级前的规范 JSON 生成固定格式的旧指纹。
	canonical := fmt.Sprintf(`{"changes":{"album_type":{"mode":"set","value":["EP"]}},"expected_revision":1,"release_id":%q,"type":"release_correction"}`, releaseID)
	fingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte(canonical)))
	receipt := fmt.Sprintf(`{"operation_id":%q,"release_id":%q,"revision":2,"fields":[{"field":"album_type","scan_value":null,"correction":{"mode":"set","value":["EP"]},"auto":null,"effective_value":["EP"],"uncertain":false}]}`,
		operationID, releaseID)
	var expectedReceipt map[string]any
	if err := json.Unmarshal([]byte(receipt), &expectedReceipt); err != nil {
		t.Fatal(err)
	}
	mustExec(t, environment.application, `INSERT INTO operations
		(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
		VALUES($1,$2,'release_correction','release',$3,$4,$5,1,2,'{}','{}',$6::jsonb,'legacy-receipt')`,
		operationID, environment.admin.id, releaseID, key, fingerprint, receipt)
	mustExec(t, environment.application, `INSERT INTO release_corrections(release_id,field,mode,value,operation_id)
		VALUES($1,'album_types','set','["EP"]',$2)`, releaseID, operationID)
	mustExec(t, environment.application, `UPDATE releases SET edit_revision=2 WHERE id=$1`, releaseID)
	for _, field := range []string{"album_type", "album_types"} {
		t.Run(field, func(t *testing.T) {
			response := environment.patch(t, &environment.admin, releaseID, key, correctionBody(1, map[string]any{
				field: setChange([]string{"ep"}),
			}))
			if response.Code != http.StatusOK {
				t.Fatalf("使用 %s 重放旧收据得到 HTTP %d，期望 200，响应 %s", field, response.Code, response.Body)
			}
			assertManualJSON(t, "重放的旧收据", decodeJSONMap(t, response), expectedReceipt)
			if operations, corrections, revision := environment.counts(t); operations != 1 || corrections != 1 || revision != 2 {
				t.Errorf("重放后的操作数、人工行数、版本为 %d、%d、%d，期望 1、1、2", operations, corrections, revision)
			}
		})
	}
}

func TestPostgreSQLManualCorrectionRevertExtendedFields(t *testing.T) {
	release, track := manualValueTargets(t)
	credits := func(name string) []map[string]any {
		return []map[string]any{{"role": "composer", "name": name}}
	}
	works := func(title string) []map[string]any {
		return []map[string]any{{"title": title, "credits": credits("合成作曲者")}}
	}
	for _, tc := range []struct {
		name                  string
		target                manualValueTarget
		initial, middle, last map[string]any
		restored              map[string]any
	}{
		{"release", release,
			map[string]any{"country": setChange("JP")},
			map[string]any{"country": setChange("CA"), "status": nullChange},
			map[string]any{"country": setChange("DE"), "status": setChange("Official"), "packaging": setChange("Jewel Case")},
			map[string]any{"country": "CA"}},
		{"track", track,
			map[string]any{"role_credits": setChange(credits("甲")), "works": setChange(works("第一部"))},
			map[string]any{"role_credits": setChange(credits("乙")), "works": setChange(works("第二部")), "lyrics": nullChange},
			map[string]any{"role_credits": setChange(credits("丙")), "works": setChange(works("第三部")),
				"lyrics": setChange("新歌词"), "recording_title": setChange("新录音标题")},
			map[string]any{"role_credits": credits("乙"), "works": works("第二部")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			revert := func(operationID string) {
				t.Helper()
				response := tc.target.app.request(t, http.MethodPost, revertPath(operationID), nil, tc.target.admin, idempotencyHeader(uuid.New()))
				requireAPIError(t, response, http.StatusConflict, "revert_conflict")
			}
			tc.target.patch(t, 1, tc.initial)
			middle := tc.target.patch(t, 2, tc.middle)
			latest := tc.target.patch(t, 3, tc.last)
			newestState := tc.target.state(t)
			revert(middle.OperationID)
			if after := tc.target.state(t); !reflect.DeepEqual(after, newestState) {
				t.Errorf("拒绝撤销中间操作后状态改变，实际版本 %d，期望 %d", after.Revision, newestState.Revision)
			}

			response := tc.target.app.request(t, http.MethodPost, revertPath(latest.OperationID), nil, tc.target.admin, idempotencyHeader(uuid.New()))
			if response.Code != http.StatusOK {
				t.Fatalf("撤销最新操作得到 HTTP %d，期望 200，响应 %s", response.Code, response.Body)
			}
			state := tc.target.state(t)
			if state.Revision != 5 {
				t.Errorf("撤销后版本 = %d，期望 5", state.Revision)
			}
			for field, want := range tc.restored {
				tc.target.assertField(t, state, field, "set", want)
			}
			if tc.name == "release" {
				tc.target.assertField(t, state, "status", "null", nil)
				tc.target.assertField(t, state, "packaging", "", nil)
			} else {
				tc.target.assertField(t, state, "lyrics", "null", nil)
				tc.target.assertField(t, state, "recording_title", "", nil)
			}
			// 撤销也推进版本，之前的操作即使恢复了值仍不可撤销。
			revert(middle.OperationID)
		})
	}
}
