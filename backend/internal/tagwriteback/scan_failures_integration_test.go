package tagwriteback

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/third_party/taglib"
)

type writebackTrace func(pgx.TraceQueryStartData)

func (trace writebackTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, query pgx.TraceQueryStartData) context.Context {
	trace(query)
	return ctx
}

func (writebackTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func tracedWritebackFixture(t *testing.T, trace writebackTrace) *writebackFixture {
	t.Helper()
	address := postgrestest.NewSchema(t, "writeback_trace_")
	fixture := writebackFixtureAt(t, address)
	config, err := pgx.ParseConfig(address)
	checkWriteback(t, err)
	config.Tracer = trace
	config.DefaultQueryExecMode = pgx.QueryExecModeDescribeExec
	db := stdlib.OpenDB(*config)
	t.Cleanup(func() { db.Close() })
	data := fixture.service.dataDirectory
	fixture.service = New(db, data)
	fixture.lib = library.NewService(t.Context(), db, data, slog.New(slog.NewJSONHandler(&fixture.logs, nil))).WithWriteQuietPeriod(0)
	checkWriteback(t, fixture.lib.SaveTagWriteback(t.Context(), fixture.root, true))
	return fixture
}

func TestPostgreSQLTagWritebackIdentityChangedDuringScan(t *testing.T) {
	var name, replacement string
	var swapped atomic.Bool
	fixture := tracedWritebackFixture(t, func(query pgx.TraceQueryStartData) {
		if strings.Contains(query.SQL, "SELECT relative_path,original_observation,written_observation") && swapped.CompareAndSwap(false, true) {
			if err := os.Rename(replacement, name); err != nil {
				t.Error(err)
			}
		}
	})
	batch := fixture.album(t)
	_, err := fixture.service.writeBatch(t.Context(), batch)
	checkWriteback(t, err)
	name = filepath.Join(fixture.dir, "01.flac")
	replacement = filepath.Join(t.TempDir(), "replacement.flac")
	checkWriteback(t, os.WriteFile(replacement, readAudio(t, name), 0600))
	info, err := os.Stat(name)
	checkWriteback(t, err)
	modified := info.ModTime().Add(-time.Minute)
	for _, path := range []string{name, replacement} {
		checkWriteback(t, os.Chtimes(path, modified, modified))
	}
	fixture.exec(t, `DELETE FROM library_parse_cache`)
	fixture.scan(t, library.ScanModeFull)
	if !swapped.Load() || fixture.scalar(t, `SELECT count(*) FROM scan_diagnostics WHERE relative_path='01.flac' AND kind='incomplete_file'`) != "1" {
		t.Fatal("未命中两次读取之间的文件替换")
	}
	if fixture.scalar(t, `SELECT count(*) FROM tag_writeback_files JOIN tag_writeback_baselines USING(root_id,relative_path) WHERE state='done'`) != "2" {
		t.Fatal("暂时无法核对文件却删除了登记或基线")
	}
	fixture.scan(t, library.ScanModeFull)
	if fixture.scalar(t, `SELECT observation->>'Album' FROM library_parse_cache WHERE relative_path='01.flac'`) != "Original" {
		t.Fatal("稳定后重扫未识别自身写入")
	}
}

func TestPostgreSQLTagWritebackUnreadableFrontCover(t *testing.T) {
	fixture := newWritebackFixture(t)
	ctx := t.Context()
	checkWriteback(t, fixture.lib.SaveTagWriteback(ctx, fixture.root, true))
	name := filepath.Join(fixture.dir, "01.flac")
	frames := make([]byte, 4096)
	checkWriteback(t, os.WriteFile(name, parsertest.FLACWithAudio(t, [16]byte{}, frames, "ALBUM=Original"), 0600))
	fixture.scan(t, library.ScanModeFull)
	stored, err := artwork.NewStore(fixture.service.dataDirectory).Prepare(writebackPNG(t, 128))
	checkWriteback(t, err)
	fixture.exec(t, `UPDATE catalog_field_layers SET shown=false WHERE field='artwork'`)
	fixture.exec(t, `INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
	 SELECT id,'artwork','manual','',1,jsonb_build_object('ref',$1::text),true,true FROM releases`, stored.Key)
	result, err := fixture.service.writeBatch(ctx, batchRequest{RunID: uuid.New(), ReleaseIDs: []string{fixture.scalar(t, `SELECT id FROM releases`)}, Limit: 20})
	checkWriteback(t, err)
	if result.Summary.Fields["ARTWORK"] != 1 {
		t.Fatalf("未成功写入前封面 %+v", result)
	}
	complete := readAudio(t, name)
	empty := parsertest.FLACPicture(3, "image/png", 64, 64, nil)
	checkWriteback(t, os.WriteFile(name, append(parsertest.FLACWithPictures(empty), frames...), 0600))
	props, err := taglib.ReadProperties(name)
	checkWriteback(t, err)
	image, err := taglib.ReadImage(name)
	checkWriteback(t, err)
	if library.FrontCoverIndex(props) >= len(props.Images) || len(image) != 0 {
		t.Fatal("未构造出有前封面描述但无图片数据的文件")
	}
	fixture.scan(t, library.ScanModeFull)
	if fixture.scalar(t, `SELECT count(*) FROM scan_diagnostics WHERE kind='incomplete_file'`) != "1" ||
		fixture.scalar(t, `SELECT state FROM tag_writeback_files JOIN tag_writeback_baselines USING(root_id,relative_path)`) != "done" {
		t.Fatal("读不到前封面时没有暂缓或错误作废了登记")
	}
	checkWriteback(t, os.WriteFile(name, complete, 0600))
	image, err = taglib.ReadImage(name)
	checkWriteback(t, err)
	if fixture.scalar(t, `SELECT written_tags#>>'{ARTWORK,0}' FROM tag_writeback_files`) != digest(image) {
		t.Fatal("重现的前封面与写入登记摘要不符")
	}
	fixture.scan(t, library.ScanModeFull)
	if fixture.scalar(t, `SELECT state FROM tag_writeback_files`) != "done" {
		t.Fatal("完整前封面重现后未保留登记")
	}
}

func TestPostgreSQLTagWritebackRootAlbumFallback(t *testing.T) {
	fixture := newWritebackFixture(t)
	ctx := t.Context()
	checkWriteback(t, fixture.lib.SaveTagWriteback(ctx, fixture.root, true))
	name := filepath.Join(fixture.dir, "01.flac")
	raw := parsertest.FLACWithAudio(t, [16]byte{1}, make([]byte, 4096), "TITLE=Original", "ARTIST=Artist")
	checkWriteback(t, os.WriteFile(name, raw, 0600))
	fixture.scan(t, library.ScanModeFull)
	fixture.exec(t, `UPDATE catalog_field_layers SET shown=false WHERE field='title' AND track_id IS NOT NULL;
	 INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown)
	 SELECT m.release_id,t.id,'title','manual','',1,'"Edited"',true,true FROM tracks t JOIN media m ON t.medium_id=m.id`)
	batch := batchRequest{RunID: uuid.New(), ReleaseIDs: []string{fixture.scalar(t, `SELECT id FROM releases`)}, Limit: 20}
	result, err := fixture.service.writeBatch(ctx, batch)
	checkWriteback(t, err)
	if result.Summary.Fields["TITLE"] != 1 || result.Summary.Fields["ALBUM"] != 0 {
		t.Fatalf("未只写曲目标题 %+v", result)
	}
	unchanged := unchangedFiles(t, name)
	fixture.exec(t, `DELETE FROM library_parse_cache`)
	fixture.scan(t, library.ScanModeFull)
	unchanged()
	if fixture.scalar(t, `SELECT state FROM tag_writeback_files`) != "done" || fixture.scalar(t, `SELECT observation->>'Title' FROM library_parse_cache`) != "Original" {
		t.Fatalf("未外改的根目录曲目被当成新事实：%s", fixture.scalar(t, `SELECT jsonb_build_object('state',state,'original_album',original_observation->>'Album',
		 'written_album',written_observation->>'Album','scan_album',observation->>'Album','scan_title',observation->>'Title')::text
		 FROM tag_writeback_files JOIN library_parse_cache USING(root_id,relative_path)`))
	}
}

func TestPostgreSQLTagWritebackBlobRecovery(t *testing.T) {
	fixture := newWritebackFixture(t)
	ctx := t.Context()
	checkWriteback(t, fixture.lib.SaveTagWriteback(ctx, fixture.root, true))
	name := filepath.Join(fixture.dir, "01.flac")
	writeTone(t, name, 1)
	cover := writebackPNG(t, 64)
	checkWriteback(t, taglib.WriteImage(name, cover))
	fixture.scan(t, library.ScanModeFull)
	batch := fixture.correct(t)
	_, err := fixture.service.writeBatch(ctx, batch)
	checkWriteback(t, err)
	key := fixture.scalar(t, `SELECT original_cover FROM tag_writeback_files`)
	data := fixture.service.dataDirectory
	dir := filepath.Join(data, library.WritebackCovers)
	stale, other := filepath.Join(dir, blobTempPrefix+uuid.New()), filepath.Join(dir, blobTempPrefix+"unrelated")
	for _, path := range []string{stale, other, filepath.Join(dir, key)} {
		checkWriteback(t, os.WriteFile(path, cover[:8], 0600))
	}
	checkWriteback(t, fixture.service.Cleanup(ctx))
	if _, err := os.Stat(stale); !errors.Is(err, fs.ErrNotExist) || !bytes.Equal(readAudio(t, other), cover[:8]) {
		t.Fatal("启动清理没有只删除登记格式的临时文件")
	}
	if _, err := library.ReadWritebackCover(data, key); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("损坏摘要未报错 %v", err)
	}
	fixture.exec(t, `DELETE FROM library_parse_cache`)
	fixture.scan(t, library.ScanModeFull)
	if fixture.scalar(t, `SELECT count(*) FROM scan_diagnostics WHERE kind='artwork_unreadable'`) == "0" || fixture.scalar(t, `SELECT state FROM tag_writeback_files`) != "done" {
		t.Fatal("无法读取原图时未记录诊断或错误作废了登记")
	}
	service, unlock, err := fixture.service.claim(ctx)
	checkWriteback(t, err)
	defer unlock()
	repaired, err := service.storeBlob(cover)
	checkWriteback(t, err)
	actual, err := library.ReadWritebackCover(data, key)
	checkWriteback(t, err)
	if repaired != key || !bytes.Equal(actual, cover) {
		t.Fatal("未用完整原图修复摘要文件")
	}
}

func TestPostgreSQLTagWritebackExternalEditPages(t *testing.T) {
	var pages atomic.Int32
	fixture := tracedWritebackFixture(t, func(query pgx.TraceQueryStartData) {
		if strings.Contains(query.SQL, "UPDATE tag_writeback_files SET state='superseded'") {
			pages.Add(1)
		}
	})
	const count = 66
	names := make([]string, count)
	for index := range names {
		names[index] = filepath.Join(fixture.dir, fmt.Sprintf("%02d.flac", index+1))
		raw := parsertest.FLACWithAudio(t, [16]byte{byte(index + 1)}, make([]byte, 4096), "ALBUM=Original", "ARTIST=Artist", fmt.Sprintf("TITLE=Song %d", index+1), fmt.Sprintf("TRACKNUMBER=%d", index+1))
		checkWriteback(t, os.WriteFile(names[index], raw, 0600))
	}
	fixture.scan(t, library.ScanModeFull)
	batch := fixture.correct(t)
	for {
		result, err := fixture.service.writeBatch(t.Context(), batch)
		checkWriteback(t, err)
		if result.Done {
			break
		}
		batch.Cursor = result.Next
	}
	if fixture.scalar(t, `SELECT count(*) FROM tag_writeback_files WHERE state='done'`) != "66" {
		t.Fatal("批量写入未覆盖全部文件")
	}
	for _, name := range names[:count-1] {
		checkWriteback(t, taglib.WriteTags(name, tags{"ALBUM": {"External"}}, 0))
	}
	fixture.scan(t, library.ScanModeFull)
	if pages.Load() != 2 || fixture.scalar(t, `SELECT count(*) FROM tag_writeback_files WHERE state='superseded'`) != "65" ||
		fixture.scalar(t, `SELECT string_agg(relative_path,',') FROM tag_writeback_baselines`) != "66.flac" ||
		fixture.scalar(t, `SELECT count(*) FROM library_parse_cache WHERE observation->>'Album'='External'`) != "65" {
		t.Fatalf("65 个外改文件应分两页失效并保留未改文件，实际更新 %d 页", pages.Load())
	}
}

func TestPostgreSQLTagWritebackBatchQueries(t *testing.T) {
	var queries atomic.Int32
	fixture := tracedWritebackFixture(t, func(pgx.TraceQueryStartData) { queries.Add(1) })
	for index := range 21 {
		album := fmt.Sprintf("Album %02d", index)
		dir := filepath.Join(fixture.dir, album)
		checkWriteback(t, os.Mkdir(dir, 0700))
		raw := parsertest.FLACWithAudio(t, [16]byte{byte(index + 1)}, make([]byte, 4096), "ALBUM="+album, "TITLE=Song", "ARTIST=Artist", "TRACKNUMBER=1")
		checkWriteback(t, os.WriteFile(filepath.Join(dir, "01.flac"), raw, 0600))
	}
	fixture.scan(t, library.ScanModeFull)
	fixture.exec(t, `UPDATE catalog_field_layers SET shown=false WHERE field='title' AND track_id IS NULL;
	 INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
	 SELECT id,'title','manual','',1,to_jsonb('Edited '||title),true,true FROM releases`)
	ids := strings.Split(fixture.scalar(t, `SELECT string_agg(id::text,',' ORDER BY id) FROM releases`), ",")
	if len(ids) != 21 {
		t.Fatalf("预期 21 个发行，实际 %d", len(ids))
	}
	measure := func(ids []string) int32 {
		t.Helper()
		queries.Store(0)
		result, err := fixture.service.writeBatch(t.Context(), batchRequest{RunID: uuid.New(), ReleaseIDs: ids, Limit: 20})
		checkWriteback(t, err)
		if !result.Done || result.Summary.ChangedFiles != len(ids) || result.Summary.Releases != len(ids) {
			t.Fatalf("未在同一批写完 %+v", result.Summary)
		}
		return queries.Load()
	}
	single, full := measure(ids[:1]), measure(ids[1:])
	t.Logf("跨发行单批 SQL：1 文件 %d 次，20 文件 %d 次", single, full)
	if single == 0 || full > single+2 {
		t.Fatal("整批 SQL 未保持固定开销")
	}
}

func TestPostgreSQLTagWritebackExternalMetadata(t *testing.T) {
	for _, ext := range []string{"wav", "aiff"} {
		t.Run(ext, func(t *testing.T) {
			fixture := newWritebackFixture(t)
			ctx := t.Context()
			checkWriteback(t, fixture.lib.SaveTagWriteback(ctx, fixture.root, true))
			name := filepath.Join(fixture.dir, "01."+ext)
			writeTone(t, name, 1)
			fixture.scan(t, library.ScanModeFull)
			batch := fixture.correct(t)
			result, err := fixture.service.writeBatch(ctx, batch)
			checkWriteback(t, err)
			if result.Summary.ChangedFiles != 1 || result.Summary.Fields["TITLE"] != 0 {
				t.Fatalf("写入结果错误 %+v", result)
			}
			checkWriteback(t, taglib.WriteTags(name, tags{"TITLE": {"External"}}, 0))
			before := unchangedFiles(t, name)
			fixture.scan(t, library.ScanModeFull)
			batch.RestoreRunID, batch.RunID = batch.RunID, uuid.New()
			result, err = fixture.service.restoreBatch(ctx, batch)
			checkWriteback(t, err)
			if result.Summary.Skipped["superseded"] != 1 || result.Summary.ChangedFiles != 0 || !slices.Equal(readTags(t, name)["TITLE"], []string{"External"}) {
				t.Fatalf("未保留外部修改的标题 %+v", result)
			}
			before()
		})
	}
}
