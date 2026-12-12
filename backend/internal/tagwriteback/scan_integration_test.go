package tagwriteback

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/fieldresolve"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/third_party/taglib"
)

type writebackFixture struct {
	db               *sql.DB
	lib              *library.Service
	service          *Service
	root, dir, actor string
	logs             bytes.Buffer
}

func newWritebackFixture(t *testing.T) *writebackFixture {
	t.Helper()
	ctx := t.Context()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "writeback_"))
	checkWriteback(t, err)
	t.Cleanup(func() { db.Close() })
	checkWriteback(t, testsupport.SetArtistProjectionVersionCurrent(ctx, db))
	data := t.TempDir()
	fixture := &writebackFixture{db: db, dir: t.TempDir(), actor: uuid.New(), service: New(db, data)}
	fixture.lib = library.NewService(ctx, db, data, slog.New(slog.NewJSONHandler(&fixture.logs, nil))).WithWriteQuietPeriod(0)
	fixture.exec(t, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'synthetic','synthetic','admin')`, fixture.actor)
	_, err = fixture.lib.AddRoot(ctx, library.RootOperation{ActorID: fixture.actor, IdempotencyKey: uuid.New(), RequestID: "writeback"}, fixture.dir, []string{data})
	checkWriteback(t, err)
	roots, err := fixture.lib.ListRoots(ctx)
	checkWriteback(t, err)
	if len(roots) != 1 || roots[0].TagWritebackEnabled {
		t.Fatalf("新目录状态错误 %+v", roots)
	}
	fixture.root = roots[0].ID
	return fixture
}

func (fixture *writebackFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	_, err := fixture.db.ExecContext(t.Context(), query, args...)
	checkWriteback(t, err)
}

func (fixture *writebackFixture) scalar(t *testing.T, query string, args ...any) string {
	t.Helper()
	var result string
	checkWriteback(t, fixture.db.QueryRowContext(t.Context(), query, args...).Scan(&result))
	return result
}

func (fixture *writebackFixture) scan(t *testing.T, mode string) int {
	t.Helper()
	ctx := t.Context()
	result, err := fixture.lib.StartScan(ctx, library.StartOptions{Mode: mode})
	checkWriteback(t, err)
	checkWriteback(t, fixture.lib.WaitForScans(ctx))
	scan, err := fixture.lib.GetScan(ctx, result.Scan.ID)
	checkWriteback(t, err)
	if !result.Started || scan.Status != "succeeded" {
		t.Fatalf("扫描失败 %+v\n%s", scan, fixture.logs.String())
	}
	for _, line := range bytes.Split(fixture.logs.Bytes(), []byte{'\n'}) {
		var entry struct {
			ID     string `json:"scan_run_id"`
			Parsed *int   `json:"files_parsed"`
		}
		if len(line) > 0 {
			checkWriteback(t, json.Unmarshal(line, &entry))
			if entry.ID == scan.ID && entry.Parsed != nil {
				return *entry.Parsed
			}
		}
	}
	t.Fatal("扫描日志缺少 files_parsed")
	return -1
}

func writeTone(t *testing.T, name string, number int, options ...string) {
	t.Helper()
	args := []string{"-v", "error", "-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=%d:duration=3", 300+number*100), "-metadata", "album=Original", "-metadata", "artist=Artist", "-metadata", fmt.Sprintf("title=Song %d", number), "-metadata", fmt.Sprintf("track=%d", number)}
	args = append(args, options...)
	output, err := exec.CommandContext(t.Context(), os.Getenv("ROOMUSIC_TEST_FFMPEG"), append(args, name)...).CombinedOutput()
	if err != nil {
		t.Fatalf("合成 %s 失败 %v %s", filepath.Ext(name), err, output)
	}
}

func (fixture *writebackFixture) correct(t *testing.T) BatchRequest {
	t.Helper()
	ctx := t.Context()
	var revision int64
	var release string
	checkWriteback(t, fixture.db.QueryRowContext(ctx, `SELECT id,edit_revision FROM releases`).Scan(&release, &revision))
	request := governance.CorrectionRequest{ReleaseID: release, ExpectedRevision: revision, Changes: map[string]governance.CorrectionChange{"title": {Mode: "set", Text: "Corrected"}, "genre": {Mode: "set", Genres: []string{"Jazz", "Soul"}}}}
	_, err := operations.Run(ctx, fixture.db, operations.Spec{ActorID: fixture.actor, Type: operations.TypeReleaseCorrection, Key: uuid.New(), Fingerprint: request.Fingerprint(), RequestID: "writeback"}, governance.CorrectionExecutor(request))
	checkWriteback(t, err)
	return BatchRequest{ReleaseIDs: []string{release}, RunID: uuid.New(), Limit: 20}
}

func (fixture *writebackFixture) album(t *testing.T) BatchRequest {
	t.Helper()
	for index := 1; index <= 2; index++ {
		writeTone(t, filepath.Join(fixture.dir, fmt.Sprintf("%02d.flac", index)), index)
	}
	fixture.scan(t, library.ScanModeFull)
	return fixture.correct(t)
}

func (fixture *writebackFixture) facts(t *testing.T, release string) map[string]string {
	t.Helper()
	ctx := t.Context()
	tx, err := fixture.db.BeginTx(ctx, nil)
	checkWriteback(t, err)
	defer tx.Rollback()
	checkWriteback(t, curation.ProjectCorrectionScopes(ctx, tx, []string{release}, nil))
	checkWriteback(t, tx.Commit())
	result := map[string]string{}
	for field, query := range map[string]string{
		"识别摘要": `SELECT curation_release_file_digest(id) FROM releases`,
		"修正范围": `SELECT jsonb_agg(source_digest ORDER BY directory_key)::text FROM curation_correction_scopes`,
		"候选签名": `SELECT jsonb_agg(signature ORDER BY candidate_key)::text FROM scan_candidate_states`,
		"扫描观察": `SELECT md5(jsonb_agg(row ORDER BY row)::text) FROM (SELECT to_jsonb(obs)-ARRAY['id','scan_run_id','observed_at'] AS row FROM track_observations obs) sub`,
		"曲目":   `SELECT md5(jsonb_agg(jsonb_build_array(id,title,artist,position,content_fingerprint) ORDER BY id)::text) FROM tracks`,
		"有效层":  `SELECT md5(jsonb_agg(jsonb_build_array(track_id,field,layer,source,value,shown,valid) ORDER BY track_id,field,layer,source,value)::text) FROM catalog_field_layers`,
	} {
		result[field] = fixture.scalar(t, query)
	}
	if got := fixture.scalar(t, `SELECT count(*) FROM curation_model_usage`); got != "0" {
		t.Errorf("模型使用记录 %s", got)
	}
	if got := fixture.scalar(t, `SELECT count(*) FROM catalog_field_layers WHERE layer='manual' AND valid AND shown AND
	 ((track_id IS NULL AND field IN ('title','genre')) OR (track_id IS NOT NULL AND field IN ('lyrics','artwork')))`); got != "4" {
		t.Errorf("有效手动修正数 %s", got)
	}
	candidates, err := catalog.NewStore(fixture.db).ListAnalysisCandidates(ctx, 2, 100, catalog.AnalysisCandidateFilter{})
	checkWriteback(t, err)
	if len(candidates) != 0 || fixture.scalar(t, `SELECT count(*) FROM tracks t JOIN track_embeddings e ON e.track_id=t.id JOIN track_acoustic_fingerprints a ON a.track_id=t.id
	 WHERE (e.source_size,e.source_modified_at,e.content_fingerprint)=(t.source_size,t.source_modified_at,t.content_fingerprint)
	 AND (a.source_size,a.source_modified_at,a.content_fingerprint)=(t.source_size,t.source_modified_at,t.content_fingerprint) AND a.status='done' AND e.status='done'`) != "2" {
		t.Errorf("分析失效，待分析 %v", candidates)
	}
	return result
}

func writebackPNG(t *testing.T, red uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	img.Set(0, 0, color.RGBA{R: red, A: 255})
	var buffer bytes.Buffer
	checkWriteback(t, png.Encode(&buffer, img))
	return buffer.Bytes()
}

func TestPostgreSQLTagWritebackScanRestore(t *testing.T) {
	fixture := newWritebackFixture(t)
	ctx := t.Context()
	service := fixture.service
	checkWriteback(t, fixture.lib.SaveTagWriteback(ctx, fixture.root, true))
	beforeImage, afterImage := writebackPNG(t, 20), writebackPNG(t, 220)
	paths := []string{filepath.Join(fixture.dir, "01.flac"), filepath.Join(fixture.dir, "02.flac")}
	var originals []tags
	for index, name := range paths {
		writeTone(t, name, index+1)
		if index == 0 {
			checkWriteback(t, taglib.WriteImage(name, beforeImage))
		}
		originals = append(originals, readTags(t, name))
	}
	fixture.scan(t, library.ScanModeFull)
	fixture.scan(t, library.ScanModeIncremental)
	release := fixture.scalar(t, `SELECT id FROM releases`)
	scanOnly, err := service.PreviewRelease(ctx, release)
	checkWriteback(t, err)
	if scanOnly.Summary.UnchangedFiles != 2 || len(scanOnly.Summary.Fields) != 0 {
		t.Fatalf("纯扫描值被写入 %+v", scanOnly)
	}
	batch := fixture.correct(t)
	store := artwork.NewStore(service.dataDirectory)
	stored, err := store.Prepare(afterImage)
	checkWriteback(t, err)
	var track string
	var revision int64
	checkWriteback(t, fixture.db.QueryRowContext(ctx, `SELECT id,edit_revision FROM tracks WHERE relative_path='01.flac'`).Scan(&track, &revision))
	request := governance.TrackCorrectionRequest{BindArtwork: store.BindManualRef, TrackID: track, ExpectedRevision: revision, Changes: map[string]governance.CorrectionChange{"lyrics": {Mode: "set", Text: "Test lyric"}, "artwork": {Mode: "set", Value: fieldresolve.ArtworkRef{Ref: stored.Key}}}}
	_, err = operations.Run(ctx, fixture.db, operations.Spec{ActorID: fixture.actor, Type: governance.TypeTrackCorrection, Key: uuid.New(), Fingerprint: request.Fingerprint(), RequestID: "writeback"}, governance.TrackCorrectionExecutor(request))
	checkWriteback(t, err)
	fixture.exec(t, `INSERT INTO track_analyses(track_id,analyzer_version,content_fingerprint,source_size,source_modified_at,status,waveform,duration_ms) SELECT id,2,content_fingerprint,source_size,source_modified_at,'done',decode('01','hex'),3000 FROM tracks;
	INSERT INTO track_embeddings(track_id,model,content_fingerprint,source_size,source_modified_at,status,embedding) SELECT id,'synthetic',content_fingerprint,source_size,source_modified_at,'done',decode(repeat('01',2560),'hex') FROM tracks;
	INSERT INTO track_acoustic_fingerprints(track_id,pipeline_version,content_fingerprint,source_size,source_modified_at,status,fingerprint,duration_seconds) SELECT id,1,content_fingerprint,source_size,source_modified_at,'done','sample',3 FROM tracks`)
	before := fixture.facts(t, release)
	assertFacts := func(stage string) {
		t.Helper()
		for key, value := range fixture.facts(t, release) {
			if value != before[key] {
				t.Errorf("%s %s 变化 %s → %s", stage, key, before[key], value)
			}
		}
	}
	preview, err := service.PreviewRelease(ctx, release)
	checkWriteback(t, err)
	summary, err := service.Summarize(ctx, batch.ReleaseIDs)
	checkWriteback(t, err)
	if !reflect.DeepEqual(summary, preview.Summary) || !maps.Equal(summary.Fields, map[string]int{"ALBUM": 2, "GENRE": 2, "ARTWORK": 1, "LYRICS": 1}) {
		t.Fatalf("汇总与预览不符 %+v %+v", summary, preview)
	}
	result, err := service.WriteBatch(ctx, batch)
	checkWriteback(t, err)
	if !reflect.DeepEqual(result.Summary, summary) || result.Summary.ChangedFiles != 2 {
		t.Fatalf("执行与预览不符 %+v", result)
	}
	for index, name := range paths {
		want := maps.Clone(originals[index])
		want["GENRE"] = []string{"Jazz", "Soul"}
		want["ALBUM"] = []string{"Corrected"}
		if index == 0 {
			want["LYRICS"] = []string{"Test lyric"}
		}
		if actual := readTags(t, name); !reflect.DeepEqual(actual, want) {
			t.Errorf("写入后标签 %v，期望 %v", actual, want)
		}
	}
	cover, err := taglib.ReadImage(paths[0])
	checkWriteback(t, err)
	if !bytes.Equal(cover, afterImage) {
		t.Error("新封面不一致")
	}
	assertFacts("写入后")
	if parsed := fixture.scan(t, library.ScanModeIncremental); parsed != 0 {
		t.Errorf("增量重解 %d 首", parsed)
	}
	assertFacts("增量扫描后")
	force := func(stage string) {
		fixture.exec(t, `DELETE FROM library_parse_cache`)
		if parsed := fixture.scan(t, library.ScanModeFull); parsed != 2 {
			t.Errorf("强制重解 %d 首", parsed)
		}
		assertFacts(stage)
	}
	force("强制重解后")
	again, err := service.WriteBatch(ctx, batch)
	checkWriteback(t, err)
	if again.Summary.UnchangedFiles != 2 {
		t.Fatalf("再次写入 %+v", again)
	}
	undo := batch
	undo.RestoreRunID, undo.RunID = batch.RunID, uuid.New()
	restored, err := service.RestoreBatch(ctx, undo)
	checkWriteback(t, err)
	if restored.Summary.ChangedFiles != 2 || fixture.scalar(t, `SELECT count(*) FROM tag_writeback_files`) != "0" {
		t.Fatalf("恢复结果 %+v", restored)
	}
	for index, name := range paths {
		if got := readTags(t, name); !reflect.DeepEqual(got, originals[index]) {
			t.Errorf("恢复后标签 %v，期望 %v", got, originals[index])
		}
	}
	cover, err = taglib.ReadImage(paths[0])
	checkWriteback(t, err)
	if !bytes.Equal(cover, beforeImage) {
		t.Error("原封面未恢复")
	}
	force("恢复后")
}

func TestPostgreSQLTagWritebackRecoveryAndExternalEdit(t *testing.T) {
	fixture := newWritebackFixture(t)
	ctx := t.Context()
	batch := fixture.album(t)
	checkWriteback(t, fixture.lib.SaveTagWriteback(ctx, fixture.root, true))
	interrupted := errors.New("替换后、提交前中断")
	batch.Checkpoint = func(context.Context, *sql.Tx, BatchResult) error { return interrupted }
	_, err := fixture.service.WriteBatch(ctx, batch)
	if !errors.Is(err, interrupted) || fixture.scalar(t, `SELECT count(*) FROM tag_writeback_files WHERE state='writing' AND pending->>'Temp' LIKE '.roomusic-tagwrite-%'`) != "2" {
		t.Fatalf("没有留下待恢复登记 %v", err)
	}
	first := filepath.Join(fixture.dir, "01.flac")
	second := filepath.Join(fixture.dir, "02.flac")
	temp := fixture.scalar(t, `SELECT pending->>'Temp' FROM tag_writeback_files WHERE relative_path='01.flac'`)
	checkWriteback(t, os.WriteFile(filepath.Join(fixture.dir, temp), readAudio(t, first), 0600))
	service := New(fixture.db, fixture.service.dataDirectory)
	checkWriteback(t, service.Cleanup(ctx))
	if fixture.scalar(t, `SELECT count(*) FROM tag_writeback_files WHERE state='done' AND pending IS NULL`) != "2" {
		t.Fatal("登记未补齐")
	}
	for _, path := range []string{first, second} {
		if !slices.Equal(readTags(t, path)["ALBUM"], []string{"Corrected"}) {
			t.Fatal("替换不完整")
		}
	}
	entries, err := os.ReadDir(fixture.dir)
	checkWriteback(t, err)
	if len(entries) != 2 {
		t.Fatalf("遗留副本 %v", entries)
	}
	checkWriteback(t, taglib.WriteTags(first, tags{"ALBUM": {"External"}}, 0))
	fixture.scan(t, library.ScanModeIncremental)
	if fixture.scalar(t, `SELECT count(*) FROM tracks`) != "2" || fixture.scalar(t, `SELECT observation->>'Album' FROM library_parse_cache WHERE relative_path='01.flac'`) != "External" || fixture.scalar(t, `SELECT state FROM tag_writeback_files WHERE relative_path='01.flac'`) != "superseded" {
		t.Fatal("外改未进入扫描观察或未标记失效")
	}
	ids, err := service.RestoreReleaseIDs(ctx, batch.RunID)
	checkWriteback(t, err)
	result, err := service.RestoreBatch(ctx, BatchRequest{RunID: uuid.New(), RestoreRunID: batch.RunID, ReleaseIDs: ids, Limit: 20})
	checkWriteback(t, err)
	if result.Summary.Skipped["superseded"] != 1 || result.Summary.ChangedFiles != 1 || !slices.Equal(readTags(t, first)["ALBUM"], []string{"External"}) || !slices.Equal(readTags(t, second)["ALBUM"], []string{"Original"}) {
		t.Fatalf("外改后恢复结果 %+v", result)
	}
}
