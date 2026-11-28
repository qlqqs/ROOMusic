package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLFieldProjectionMusicBrainzSnapshotLifecycle(t *testing.T) {
	sample := stewardMatchAlbum("全字段合成发行", 2)
	remote := sample.External.Releases[0]
	composer, work := uuid.New(), uuid.New()
	credit := map[string]any{"role": "composer", "name": "合成作曲者", "mbid": composer}
	f := newStewardMatchFixture(t, []metricSample{sample}, func(mock http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.TrimSuffix(r.URL.Path, "/") != "/musicbrainz/ws/2/release/"+remote.ID {
				mock.ServeHTTP(w, r)
				return
			}
			res := httptest.NewRecorder()
			mock.ServeHTTP(res, r)
			var body map[string]any
			if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &body) != nil {
				t.Errorf("合成发行详情返回 %d：%s", res.Code, res.Body.String())
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			body["date"], body["country"], body["status"], body["barcode"] = "2019-02-03", "JP", "Official", "0012345678905"
			body["disambiguation"], body["packaging"] = "合成珍藏版", "Digipak"
			body["text-representation"] = map[string]string{"language": "jpn", "script": "Jpan"}
			body["genres"] = []map[string]string{{"name": "ambient"}}
			body["label-info"] = []map[string]any{{"catalog-number": "SYN-123", "label": map[string]string{"name": "全字段厂牌"}}}
			group := body["release-group"].(map[string]any)
			group["first-release-date"], group["primary-type"], group["secondary-types"] = "2018-02", "Album", []string{"Live"}
			group["genres"] = []map[string]string{{"name": "art pop"}}
			medium := body["media"].([]any)[0].(map[string]any)
			medium["format"], medium["discs"] = "CD", []map[string]string{{"id": "synthetic-disc"}}
			tracks := medium["tracks"].([]any)
			sharedRecording := remote.Tracks[0].ID
			for i, value := range tracks {
				track := value.(map[string]any)
				track["artist-credit"] = body["artist-credit"]
				track["length"] = remote.Tracks[i].Length
				recording := track["recording"].(map[string]any)
				recording["id"], recording["title"] = sharedRecording, "共享录音名"
				recording["isrcs"] = []string{"JPAAA1900001"}
				recording["relations"] = []map[string]any{{
					"type": "performance", "work": map[string]any{"id": work, "title": "合成作品",
						"relations": []map[string]any{{"type": "composer", "artist": map[string]string{"id": composer, "name": "合成作曲者"}}}},
				}}
			}
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(body); err != nil {
				t.Error(err)
			}
		})
	})
	f.enable(t)
	app := f.application
	entry := stewardMatchScan(t, app, sample)
	release := entry.ids[0]
	rf := projectedField{release, "", "label"}
	ctx := t.Context()
	requireValues := func(t *testing.T, table, key, id, snapshot string, want map[string]any) {
		t.Helper()
		raw := programString(t, app, `SELECT coalesce(jsonb_object_agg(field,value),'{}'::jsonb)::text FROM `+table+
			` WHERE `+key+`=$1 AND source='musicbrainz' AND snapshot_id=$2`, id, snapshot)
		encoded, err := json.Marshal(want)
		requireCurationOK(t, err)
		var got, expected map[string]any
		requireCurationOK(t, json.Unmarshal([]byte(raw), &got))
		requireCurationOK(t, json.Unmarshal(encoded, &expected))
		if !reflect.DeepEqual(got, expected) {
			for field, value := range expected {
				if !reflect.DeepEqual(got[field], value) {
					t.Errorf("%s %s 的 %s = %#v，期望 %#v", table, id, field, got[field], value)
				}
			}
			for field := range got {
				if _, ok := expected[field]; !ok {
					t.Errorf("%s %s 多出字段 %s", table, id, field)
				}
			}
		}
		b3RequireCount(t, app, len(want), `SELECT count(*) FROM `+table+` WHERE `+key+`=$1 AND source='musicbrainz'`, id)
	}
	for _, action := range []string{"revert", "invalidate"} {
		t.Run(action, func(t *testing.T) {
			var markers struct{ Items []curation.Suppression }
			getJSON(t, app, &f.admin, curationBase+"/suppressions?release_id="+release, &markers)
			for _, marker := range markers.Items {
				clearCurationSuppression(t, f.curationFixture, marker.ID)
			}
			out, err := f.selectExternal(ctx, f.input(t, sample), uuid.New())
			requireCurationOK(t, err)
			if out.Level != "release" || out.MatchedMBID != remote.ID || !uuid.Valid(out.OperationID) {
				t.Fatalf("期望具体发行匹配，实际 %+v", out)
			}
			snapshot := programString(t, app, `SELECT s.id FROM external_snapshots s
				JOIN curation_release_match_results m ON m.snapshot_id=s.id WHERE m.release_id=$1 AND s.source='musicbrainz'
				AND s.entity_type='release' AND s.entity_id=$2 AND s.body->>'packaging'='Digipak'`, release, remote.ID)
			requireValues(t, "release_external_values", "release_id", release, snapshot, map[string]any{
				"title": remote.Title, "album_artist": sample.Local.Artist, "release_date": "2019-02-03", "year": 2019,
				"country": "JP", "status": "Official", "barcode": "0012345678905", "label": "全字段厂牌", "catalog_number": "SYN-123",
				"edition": "合成珍藏版", "packaging": "Digipak", "language": "jpn", "script": "Jpan", "genre": []string{"ambient", "art pop"},
				"album_types": []string{"Album", "Live"}, "release_group_title": remote.GroupTitle, "first_release_date": "2018-02",
				"media_formats": []string{"CD"}, "disc_ids": []string{"synthetic-disc"},
			})
			for i, track := range entry.tracks {
				r := remote.Tracks[i]
				requireValues(t, "track_external_values", "track_id", track, snapshot, map[string]any{
					"title": r.Title, "artist": sample.Local.Artist, "track_number": string(rune('1' + i)), "disc_number": 1, "duration_ms": r.Length,
					"isrc": []string{"JPAAA1900001"}, "recording_title": "共享录音名", "role_credits": []any{credit},
					"works": []any{map[string]any{"title": "合成作品", "mbid": work, "credits": []any{credit}}},
				})
			}
			rf.requireDisplay(t, app, "external", "全字段厂牌")
			track := entry.tracks[0]
			workField := projectedField{release, track, "works"}
			b3RequireCount(t, app, 1, `SELECT count(*) FROM track_effective WHERE id=$1 AND work_title='合成作品'`, track)
			_, rev, _ := f.state(t, release)
			manual, _ := f.correct(t, release, int(rev), map[string]any{"title": setChange("人工标题留存")})
			modelRequest := autoRequest(release, "library_evidence", "", map[string]any{"edition": "模型版本留存"})
			modelRequest.Source.Kind, modelRequest.Source.WriterLevel = "model", catalog.LevelModelReference
			model, err := f.writer.Apply(ctx, modelRequest)
			requireCurationOK(t, err)
			if !uuid.Valid(model.OperationID) {
				t.Fatalf("未写入模型层：%+v", model)
			}
			if action == "revert" {
				f.undo(t, out.OperationID)
				b3RequireCount(t, app, 0, `SELECT count(*) FROM external_links WHERE operation_id=$1`, out.OperationID)
			} else {
				tx, err := app.database.BeginTx(ctx, nil)
				requireCurationOK(t, err)
				defer tx.Rollback()
				prior, err := curation.RemoveLink(ctx, tx, "musicbrainz", "release", release)
				requireCurationOK(t, err)
				if prior == nil || prior.ExternalID != remote.ID {
					t.Fatalf("失效撤回应删除原对应，实际 %+v", prior)
				}
				requireCurationOK(t, tx.Commit())
			}
			for _, track := range entry.tracks {
				requireValues(t, "track_external_values", "track_id", track, snapshot, map[string]any{})
				b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_field_layers WHERE track_id=$1 AND layer='external' AND source='musicbrainz'`, track)
			}
			requireValues(t, "release_external_values", "release_id", release, snapshot, map[string]any{})
			workField.requireNoLayer(t, app, "external")
			rf.requireNoLayer(t, app, "external")
			b3RequireCount(t, app, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND label IS NULL`, release)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM track_effective WHERE id=$1 AND work_title IS NULL`, track)
			projectedField{release, "", "title"}.requireDisplay(t, app, "manual", "人工标题留存")
			projectedField{release, "", "edition"}.requireDisplay(t, app, "model", "模型版本留存")
			b3RequireCount(t, app, 1, `SELECT count(*) FROM external_snapshots WHERE id=$1`, snapshot)
			// 清理场景自己写入的覆盖，下一次匹配继续使用同一份原始扫描依据。
			f.undo(t, manual)
			f.undo(t, model.OperationID)
		})
	}
}

func TestPostgreSQLFieldProjectionMusicBrainzSnapshotDateAfterRescan(t *testing.T) {
	const external = "2026-11-18"
	for _, tc := range []struct {
		scan, shownLayer, shownDate, reason string
	}{
		{scan: "2026", shownLayer: "external", shownDate: external, reason: "less_precise"},
		{scan: "2025", shownLayer: "scan", shownDate: "2025"},
	} {
		t.Run(tc.scan, func(t *testing.T) {
			sample := stewardMatchAlbum("合成重扫发行", 2)
			sample.External.Releases[0].Date = external
			f := newStewardMatchFixture(t, []metricSample{sample}, nil)
			f.enable(t)
			app, ctx := f.application, t.Context()
			input := f.input(t, sample)
			release := input.ReleaseID
			field := projectedField{release, "", "release_date"}
			field.requireNoLayer(t, app, "scan")

			match, err := f.selectExternal(ctx, input, uuid.New())
			requireCurationOK(t, err)
			if match.Level != "release" || match.MatchedMBID != input.MBID || !uuid.Valid(match.OperationID) {
				t.Fatalf("期望具体发行匹配，实际 %+v", match)
			}
			snapshot := programString(t, app, `SELECT snapshot_id FROM release_external_values
				WHERE release_id=$1 AND field='release_date' AND source='musicbrainz' AND scan_basis='null'::jsonb`, release)
			if !uuid.Valid(snapshot) {
				t.Fatalf("无扫描日期时写入的外部日期缺少快照，实际 %q", snapshot)
			}
			field.requireLayer(t, app, expectedFieldLayer{"external", external, true, true})

			sample.Local.Tags = map[string]string{"DATE": tc.scan}
			writeMetricSample(t, app.allowedRoot, sample)
			runScan(t, app, &f.admin)
			if got := f.input(t, sample).ReleaseID; got != release {
				t.Fatalf("重扫后发行编号为 %s，期望 %s", got, release)
			}
			b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_layer_values
				WHERE release_id=$1 AND track_id IS NULL AND field='release_date'
				AND layer='scan' AND scan_basis=to_jsonb($2::text)`, release, tc.scan)
			entries, err := catalog.LoadCurationEvidence(ctx, app.database, []string{release})
			requireCurationOK(t, err)
			if stale := entries[release].StaleAuto; len(stale) != 0 {
				t.Fatalf("重扫后快照字段不应进入作废列表，实际 %+v", stale)
			}
			_, err = f.writer.LoadCurationEvidence(ctx, []string{release})
			requireCurationOK(t, err)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM release_external_values
				WHERE release_id=$1 AND field='release_date' AND source='musicbrainz' AND snapshot_id=$2
				AND value=to_jsonb($3::text) AND scan_basis='null'::jsonb`, release, snapshot, external)
			field.requireLayer(t, app, expectedFieldLayer{"external", external, true, tc.shownLayer == "external"})
			field.requireLayer(t, app, expectedFieldLayer{"scan", tc.scan, true, tc.shownLayer == "scan"})

			var detail catalog.ReleaseDetail
			releasePath := "/api/v1/releases/" + release
			getJSON(t, app, &f.admin, releasePath, &detail)
			if detail.ReleaseDate == nil || *detail.ReleaseDate != tc.shownDate {
				t.Errorf("详情发行日期为 %+v，期望 %q", detail.ReleaseDates, tc.shownDate)
			}
			if tc.reason != "" {
				var provenance catalog.FieldProvenance
				for _, value := range detail.Provenance {
					if value.Field == "release_date" && value.TrackID == "" {
						provenance = value
						break
					}
				}
				if provenance.Layer != "external" || len(provenance.Overridden) != 1 {
					t.Fatalf("期望外部日期与一条扫描来历，实际 %+v", provenance)
				}
				scan := provenance.Overridden[0]
				if scan.Layer != "scan" || !scan.Valid || scan.Reason != tc.reason {
					t.Errorf("期望有效扫描来历带 %q 原因，实际 %+v", tc.reason, scan)
				}
			}

			f.undo(t, match.OperationID)
			b3RequireCount(t, app, 0, `SELECT count(*) FROM external_links
				WHERE object_type='release' AND object_id=$1 AND source='musicbrainz'`, release)
			b3RequireCount(t, app, 0, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND snapshot_id=$2`, release, snapshot)
			field.requireNoLayer(t, app, "external")
			field.requireLayer(t, app, expectedFieldLayer{"scan", tc.scan, true, true})
		})
	}
}
