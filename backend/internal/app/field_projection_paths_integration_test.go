package app

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type projectedField struct {
	release, track, field string
}

type expectedFieldLayer struct {
	layer, value string
	valid, shown bool
}

func (f projectedField) requireLayer(t *testing.T, app *integrationTestApplication, want expectedFieldLayer) {
	t.Helper()
	var value string
	var valid, shown bool
	err := app.database.QueryRowContext(t.Context(), `SELECT value::text,valid,shown FROM catalog_field_layers
		WHERE release_id=$1 AND track_id IS NOT DISTINCT FROM nullif($2,'')::uuid AND field=$3 AND layer=$4`,
		f.release, f.track, f.field, want.layer).Scan(&value, &valid, &shown)
	encoded, marshalErr := json.Marshal(want.value)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	expected := string(encoded)
	if want.value == "" && want.layer == "manual" {
		expected = "null"
	}
	if err != nil || value != expected || valid != want.valid || shown != want.shown {
		t.Errorf("%+v 的 %s 层为 (%s, valid=%t, shown=%t, err=%v)，期望 (%s, valid=%t, shown=%t)",
			f, want.layer, value, valid, shown, err, expected, want.valid, want.shown)
	}
}

func (f projectedField) requireNoLayer(t *testing.T, app *integrationTestApplication, layer string) {
	t.Helper()
	b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_field_layers
		WHERE release_id=$1 AND track_id IS NOT DISTINCT FROM nullif($2,'')::uuid AND field=$3 AND layer=$4`,
		f.release, f.track, f.field, layer)
}

func (f projectedField) requireDisplay(t *testing.T, app *integrationTestApplication, layer, want string) {
	t.Helper()
	f.requireLayer(t, app, expectedFieldLayer{layer, want, true, true})
	query := `SELECT to_jsonb(v)->>$2 FROM release_effective v WHERE id=$1`
	id := f.release
	if f.track != "" {
		query = `SELECT to_jsonb(v)->>$2 FROM track_effective v WHERE id=$1`
		id = f.track
	}
	var got sql.NullString
	err := app.database.QueryRowContext(t.Context(), query, id, f.field).Scan(&got)
	if err != nil || got.String != want || got.Valid != (want != "") {
		t.Errorf("%+v 的有效视图为 (%+v, %v)，期望 %q", f, got, err, want)
	}
}

func projectionTrack(t *testing.T, app *integrationTestApplication, release string) string {
	t.Helper()
	return programString(t, app, `SELECT t.id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1`, release)
}

func requireProjectionResponse(t *testing.T, status int, body string) {
	t.Helper()
	if status != http.StatusOK {
		t.Fatalf("操作返回 HTTP %d，响应 %s", status, body)
	}
}

func TestPostgreSQLFieldProjectionManualTriggers(t *testing.T) {
	f := newCurationFixture(t)
	release, track := seedCorrectionRelease(t, f.application, f.rootID, "人工路径", "扫描专辑")
	mustExec(t, f.application, `UPDATE releases SET label='扫描厂牌' WHERE id=$1`, release)
	mustExec(t, f.application, `UPDATE tracks SET lyrics='扫描歌词',lyrics_source='vorbis_lyrics' WHERE id=$1`, track)
	for _, tc := range []struct {
		field                 projectedField
		path, scanned, manual string
	}{
		{projectedField{release, "", "label"}, "/api/v1/releases/" + release + "/corrections", "扫描厂牌", "人工厂牌"},
		{projectedField{release, track, "lyrics"}, trackCorrectionPath(track), "扫描歌词", "人工歌词"},
	} {
		t.Run(tc.field.field, func(t *testing.T) {
			revision := 1
			patch := func(t *testing.T, intent any) string {
				t.Helper()
				resp := f.application.request(t, http.MethodPatch, tc.path, correctionBody(revision, map[string]any{tc.field.field: intent}), &f.admin, idempotencyHeader(uuid.New()))
				requireProjectionResponse(t, resp.Code, resp.Body.String())
				got := decodeJSONMap(t, resp)
				revision = int(got["revision"].(float64))
				return got["operation_id"].(string)
			}
			t.Run("set", func(t *testing.T) {
				patch(t, setChange(tc.manual))
				tc.field.requireDisplay(t, f.application, "manual", tc.manual)
			})
			t.Run("null", func(t *testing.T) {
				patch(t, nullChange)
				tc.field.requireDisplay(t, f.application, "manual", "")
				tc.field.requireLayer(t, f.application, expectedFieldLayer{"scan", tc.scanned, true, false})
			})
			var clear string
			t.Run("clear", func(t *testing.T) {
				clear = patch(t, clearChange)
				tc.field.requireDisplay(t, f.application, "scan", tc.scanned)
				tc.field.requireNoLayer(t, f.application, "manual")
			})
			t.Run("revert", func(t *testing.T) {
				f.undo(t, clear)
				tc.field.requireDisplay(t, f.application, "manual", "")
			})
		})
	}
}

func TestPostgreSQLFieldProjectionExternalTriggers(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	release, track := seedCorrectionRelease(t, f.application, f.rootID, "外部路径", "外部测试")
	releaseField := projectedField{release, "", "label"}
	trackField := projectedField{release, track, "title"}
	mustExec(t, f.application, `UPDATE tracks SET title='Track 01' WHERE id=$1`, track)
	var releaseOp, trackOp string
	t.Run("write", func(t *testing.T) {
		releaseOp = f.apply(t, release, "musicbrainz", "", map[string]any{"label": "外部厂牌"})
		op, err := f.writer.ApplyTrack(t.Context(), curation.TrackRequest{
			ReleaseID: release, TrackID: track, Key: uuid.New(),
			Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成曲位"},
			Fields: map[string]catalog.CorrectionIntent{"title": autoIntent("外部曲名")},
		})
		requireCurationOK(t, err)
		if !uuid.Valid(op.OperationID) {
			t.Fatalf("外部曲目写入回执 %+v", op)
		}
		trackOp = op.OperationID
		releaseField.requireDisplay(t, f.application, "external", "外部厂牌")
		trackField.requireDisplay(t, f.application, "external", "外部曲名")
		evidence, err := f.writer.LoadCurationEvidence(t.Context(), []string{release})
		requireCurationOK(t, err)
		if entry := evidence[release]; entry.Label != "" || len(entry.Tracks) != 1 || entry.Tracks[0].Title != "Track 01" {
			t.Errorf("识别证据应忽略显示中的外部字段，实际厂牌 %q、曲目 %+v", entry.Label, entry.Tracks)
		}
	})
	t.Run("revert", func(t *testing.T) {
		f.undo(t, trackOp)
		f.undo(t, releaseOp)
		releaseField.requireNoLayer(t, f.application, "external")
		trackField.requireNoLayer(t, f.application, "external")
		trackField.requireDisplay(t, f.application, "scan", "Track 01")
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND label IS NULL`, release)
	})
}

func TestPostgreSQLFieldProjectionScopeTriggers(t *testing.T) {
	for _, action := range []string{"withdraw", "reproject"} {
		t.Run(action, func(t *testing.T) {
			f := newCurationFixture(t)
			f.enable(t)
			release, track := seedCorrectionRelease(t, f.application, f.rootID, "模型目录标题", "扫描专辑")
			const original = "合成曲 (Live) [FLAC]"
			mustExec(t, f.application, `UPDATE releases SET label='扫描厂牌' WHERE id=$1`, release)
			mustExec(t, f.application, `UPDATE tracks SET title=$2 WHERE id=$1`, track, original)
			runID := uuid.New()
			mustExec(t, f.application, `INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, runID)
			mustExec(t, f.application, `INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
				VALUES($1,$2,'title','tag',false,$3)`, track, runID, original)
			rf, tf := projectedField{release, "", "title"}, projectedField{release, track, "title"}
			projectCorrections(t, f.application, release)
			run, item := claimCorrection(t, f.writer)
			file := item.Releases[0].Files[0]
			const modelTrack = "合成曲 (Live)"
			completeCorrection(t, f, run, f.batch(t, "model"), item, correctionPathAlbum(item.Releases[0]),
				curation.FillField{Target: file.ID, Field: "title", Value: modelTrack, Source: curation.FillCitation{File: file.ID, Tag: "title", Quote: original}})
			rf.requireDisplay(t, f.application, "model", "模型目录标题")
			tf.requireDisplay(t, f.application, "model", modelTrack)

			if action == "withdraw" {
				result := correctionOK(t, correctionPost(t, f, correctionAPI+"/revert", uuid.New(), map[string]string{"scope": "all"}))
				if result["reverted"] != float64(1) {
					t.Fatalf("应撤回一个模型修正范围，实际 %v", result)
				}
			} else {
				mustExec(t, f.application, `UPDATE releases SET relative_directory='更新后的出处目录' WHERE id=$1`, release)
				mustExec(t, f.application, `UPDATE tracks SET relative_path='更新后的出处目录/合成曲.flac' WHERE id=$1`, track)
				projectCorrections(t, f.application, release)
			}
			rf.requireDisplay(t, f.application, "scan", "扫描专辑")
			tf.requireDisplay(t, f.application, "scan", original)
			rf.requireLayer(t, f.application, expectedFieldLayer{"model", "模型目录标题", false, false})
			tf.requireLayer(t, f.application, expectedFieldLayer{"model", modelTrack, false, false})
		})
	}
}

func TestPostgreSQLFieldProjectionRescanEvidence(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	root := createLibraryDirectory(t, app, "projection-scan")
	file := filepath.Join(root, "album", "01.flac")
	write := func(title, label string) {
		t.Helper()
		writeSyntheticTrack(t, file, 55, "TITLE="+title, "ARTIST=合成艺人", "ALBUM=真实扫描入口",
			"ALBUMARTIST=合成艺人", "LABEL="+label, "COMMENT=Deluxe Edition", "TRACKNUMBER=1")
	}
	write("首轮曲名", "首轮厂牌")
	resp := app.request(t, http.MethodPost, "/api/v1/library-roots", map[string]string{"path": root}, &f.admin, idempotencyHeader(uuid.New()))
	if resp.Code != http.StatusCreated {
		t.Fatalf("登记合成库返回 HTTP %d，响应 %s", resp.Code, resp.Body)
	}
	runScan(t, app, &f.admin)
	release := programString(t, app, `SELECT id FROM releases WHERE title='真实扫描入口'`)
	track := projectionTrack(t, app, release)
	labelField, trackField := projectedField{release, "", "label"}, projectedField{release, track, "title"}
	labelField.requireDisplay(t, app, "scan", "首轮厂牌")
	trackField.requireDisplay(t, app, "scan", "首轮曲名")

	req := autoRequest(release, "library_evidence", "", map[string]any{"label": "模型厂牌"})
	req.Source.Kind, req.Source.WriterLevel = "model", catalog.LevelModelReference
	applied, err := f.writer.Apply(t.Context(), req)
	requireCurationOK(t, err)
	if !uuid.Valid(applied.OperationID) {
		t.Fatalf("模型厂牌回执 %+v", applied)
	}
	external := f.apply(t, release, "musicbrainz", "", map[string]any{"label": "外部厂牌"})
	labelField.requireDisplay(t, app, "model", "模型厂牌")
	labelField.requireLayer(t, app, expectedFieldLayer{"external", "外部厂牌", true, false})
	b3RequireCount(t, app, 1, `SELECT count(*) FROM release_unscoped_model_values WHERE release_id=$1 AND field='label' AND value='"模型厂牌"'`, release)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND field='label' AND source='musicbrainz' AND value='"外部厂牌"'`, release)

	write("重扫曲名", "重扫厂牌")
	runScan(t, app, &f.admin)
	labelField.requireDisplay(t, app, "scan", "重扫厂牌")
	trackField.requireDisplay(t, app, "scan", "重扫曲名")
	labelField.requireLayer(t, app, expectedFieldLayer{"model", "模型厂牌", false, false})
	labelField.requireLayer(t, app, expectedFieldLayer{"external", "外部厂牌", false, false})
	before, err := catalog.LoadCurationEvidence(t.Context(), app.database, []string{release})
	requireCurationOK(t, err)
	stale := before[release].StaleAuto
	if len(stale) != 2 {
		t.Fatalf("过期厂牌应按模型和外部字段的原操作各返回一条，实际 %+v", stale)
	}
	wantOwners := map[string]bool{applied.OperationID: true, external: true}
	for _, candidate := range stale {
		owner := candidate.Owners["label"]
		if candidate.TrackID != "" || len(candidate.Owners) != 1 || !wantOwners[owner] {
			t.Errorf("过期厂牌候选不符，实际 %+v，仍期望原操作 %v", candidate, wantOwners)
		}
		delete(wantOwners, owner)
	}

	evidence, err := f.writer.LoadCurationEvidence(t.Context(), []string{release})
	requireCurationOK(t, err)
	if got := evidence[release].Label; got != "重扫厂牌" {
		t.Errorf("重扫后识别证据厂牌为 %q，期望 %q", got, "重扫厂牌")
	}
	if stale := evidence[release].StaleAuto; len(stale) != 0 {
		t.Errorf("登记作废后仍有过期候选：%+v", stale)
	}
	b3RequireCount(t, app, 0, `SELECT count(*) FROM release_unscoped_model_values WHERE release_id=$1 AND field='label'`, release)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND field='label'`, release)
}

func TestPostgreSQLFieldProjectionStandaloneWriter(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	track := projectionTrack(t, app, f.a)
	owner, _ := f.correct(t, f.a, 1, map[string]any{"year": setChange(2019)})
	for _, tc := range []struct {
		key   governance.LayerField
		field projectedField
		value string
	}{
		{governance.LayerField{Target: "release", ID: f.a, Field: "label", Layer: "external", Source: "fixture"}, projectedField{f.a, "", "label"}, "独立写入厂牌"},
		{governance.LayerField{Target: "track", ID: track, Field: "lyrics", Layer: "external", Source: "fixture"}, projectedField{f.a, track, "lyrics"}, "独立写入歌词"},
	} {
		t.Run(tc.key.Target, func(t *testing.T) {
			write := func(t *testing.T, change governance.LayerChange) {
				t.Helper()
				tx, err := app.database.BeginTx(t.Context(), nil)
				requireCurationOK(t, err)
				defer tx.Rollback()
				_, suppressed, err := governance.WriteLayerValue(t.Context(), tx, change)
				requireCurationOK(t, err)
				if suppressed {
					t.Fatal("合成字段不应被抑制")
				}
				requireCurationOK(t, tx.Commit())
			}
			value, err := json.Marshal(tc.value)
			requireCurationOK(t, err)
			write(t, governance.LayerChange{LayerField: tc.key, Next: &governance.LayerValue{
				Mode: "set", Value: value, OperationID: owner, ScanBasis: json.RawMessage("null"),
				WriterLevel: catalog.LevelProgramExternal,
			}})
			tc.field.requireDisplay(t, app, "external", tc.value)
			write(t, governance.LayerChange{LayerField: tc.key, UndoOwner: owner})
			tc.field.requireNoLayer(t, app, "external")
			query := `SELECT count(*) FROM release_effective WHERE id=$1 AND label IS NULL`
			if tc.key.Target == "track" {
				query = `SELECT count(*) FROM track_effective WHERE id=$1 AND lyrics IS NULL`
			}
			b3RequireCount(t, app, 1, query, tc.key.ID)
		})
	}
}

func TestPostgreSQLFieldProjectionEmptyScopeCompletionAndRetry(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	const title = "合成版本 (Instrumental Edition) - EP"
	release, _ := seedCorrectionRelease(t, app, f.rootID, "空范围完成", title)
	edition := projectedField{release, "", "edition"}
	projectCorrections(t, app, release)
	run, item := claimCorrection(t, f.writer)
	t.Run("complete", func(t *testing.T) {
		completeCorrection(t, f, run, f.batch(t, "model"), item)
		edition.requireNoLayer(t, app, "program")
		b3RequireCount(t, app, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title=$2 AND edition IS NULL`, release, title)
	})
	t.Run("retry", func(t *testing.T) {
		n, err := f.writer.RetryCorrections(t.Context(), f.admin.id, uuid.New(), release)
		requireCurationOK(t, err)
		if n != 1 {
			t.Fatalf("期望一个范围重新等待，实际 %d", n)
		}
		edition.requireDisplay(t, app, "program", "Instrumental Edition")
	})
}

func TestPostgreSQLFieldProjectionMissingScan(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	root := createLibraryDirectory(t, app, "projection-missing")
	path := filepath.Join(root, "missing", "01.flac")
	writeSyntheticTrack(t, path, 71, "TITLE=将缺失的曲目", "ALBUM=将缺失的发行", "ARTIST=合成艺人", "TRACKNUMBER=1")
	writeSyntheticTrack(t, filepath.Join(root, "keeper", "01.flac"), 72, "TITLE=保留曲目", "ALBUM=保留发行", "ARTIST=合成艺人", "TRACKNUMBER=1")
	createRoot(t, app, admin, root, uuid.New())
	runScan(t, app, &admin)
	release := programString(t, app, `SELECT id FROM releases WHERE title='将缺失的发行'`)
	track := projectionTrack(t, app, release)
	// 模拟旧库中尚未生成的缓存。第二轮只会对账缺失文件，无法通过正常扫描入库刷新这个发行。
	mustExec(t, app, `DELETE FROM catalog_field_layers WHERE release_id=$1`, release)
	requireCurationOK(t, os.Remove(path))
	runScan(t, app, &admin)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM track_effective WHERE id=$1 AND source_status='missing'`, track)
	projectedField{release, "", "title"}.requireDisplay(t, app, "scan", "将缺失的发行")
	projectedField{release, track, "title"}.requireDisplay(t, app, "scan", "将缺失的曲目")
}

func TestPostgreSQLFieldProjectionMissingLegacyTrigger(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	track, title := externalTrack(t, app, f.a)
	scan := uuid.New()
	mustExec(t, app, `UPDATE tracks SET observed_at=now()-interval '1 day' WHERE id=$1`, track)
	mustExec(t, app, `INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, scan)
	mustExec(t, app, `DELETE FROM catalog_field_layers WHERE release_id=$1`, f.a)
	tx, err := app.database.BeginTx(t.Context(), nil)
	requireCurationOK(t, err)
	defer tx.Rollback()
	requireCurationOK(t, ingest.MarkMissingSourcesWithFeedback(t.Context(), tx, scan, []string{f.rootID}, nil))
	requireCurationOK(t, tx.Commit())
	b3RequireCount(t, app, 1, `SELECT count(*) FROM track_effective WHERE id=$1 AND source_status='missing'`, track)
	projectedField{f.a, "", "title"}.requireDisplay(t, app, "scan", "Album A")
	projectedField{f.a, track, "title"}.requireDisplay(t, app, "scan", title)
}
