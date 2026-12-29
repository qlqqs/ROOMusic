package library

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
)

// stagingPipeline 直接驱动遍历阶段的写入，不经过解析。
type stagingPipeline struct {
	*scanPipeline
	t       *testing.T
	fixture *libraryFixture
	stats   *incrementalStats
}

func newStagingPipeline(t *testing.T, f *libraryFixture, name string) stagingPipeline {
	t.Helper()
	root, scanID := insertScannerRoot(t, f, name), insertRunningScan(t, f)
	service, stats := scannerTestApplication(f), &incrementalStats{}
	executor := uncancelableScanExecutor{f.database}
	cache := newParseCache(service, executor, scanID, root.ID, StartOptions{Mode: ScanModeIncremental}, stats)
	pipeline := newScanPipeline(t.Context(), service, executor, scanID, root, cache, nil, func(err error) { t.Errorf("本根被判为不完整：%v", err) })
	t.Cleanup(pipeline.pool.Close)
	return stagingPipeline{pipeline, t, f, stats}
}

func (p stagingPipeline) add(observations ...ingest.SourceObservation) {
	p.t.Helper()
	for _, o := range observations {
		source := stagedSource{relative: o.RelativePath, parent: o.RelativePath, observedSize: 1, heldKind: ingest.HeldFile, message: "无法暂存音频观察"}
		if o.CueSheetPath != "" {
			source = stagedSource{relative: o.CueSheetPath, observedSize: 1, heldKind: ingest.HeldCueSheet, message: "无法暂存 CUE 观察"}
		}
		directoryOK(p.t, p.stage(source, o))
	}
}

func (p stagingPipeline) flush() {
	p.t.Helper()
	directoryOK(p.t, p.staged.flush(p.t.Context()))
}

func (p stagingPipeline) texts(query string) []string {
	p.t.Helper()
	rows, err := p.fixture.database.Query(query, p.scanID)
	directoryOK(p.t, err)
	values, err := readScanDirectories(rows)
	directoryOK(p.t, err)
	return values
}

// requireStaged 核对暂存行；带星号的行保留了内嵌封面或延迟标记。
func (p stagingPipeline) requireStaged(want ...string) {
	p.t.Helper()
	if got := p.texts(`SELECT relative_path||CASE WHEN observation ? 'artwork' OR observation ? 'artwork_deferred' THEN '*' ELSE '' END
		FROM scan_observations WHERE scan_run_id=$1 ORDER BY relative_path COLLATE "C"`); !slices.Equal(got, want) {
		p.t.Errorf("暂存行 = %q，期望 %q", got, want)
	}
}

func (p stagingPipeline) requireRejected(held, diagnostics []string) {
	p.t.Helper()
	if got := p.texts(`SELECT kind||':'||relative_path FROM scan_held_sources WHERE scan_run_id=$1 ORDER BY kind,relative_path`); !slices.Equal(got, held) {
		p.t.Errorf("保住的来源 = %q，期望 %q", got, held)
	}
	if got := p.texts(`SELECT kind||':'||COALESCE(relative_path,'') FROM scan_diagnostics WHERE scan_run_id=$1 ORDER BY created_at,relative_path`); !slices.Equal(got, diagnostics) {
		p.t.Errorf("诊断 = %q，期望 %q", got, diagnostics)
	}
}

// rejectStaging 让指定路径的暂存行触发数据错误。
func rejectStaging(t *testing.T, f *libraryFixture, path string) {
	t.Helper()
	directoryExec(t, f, `CREATE FUNCTION reject_staging() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF NEW.relative_path=TG_ARGV[0] THEN RAISE EXCEPTION '合成的暂存拒绝'; END IF; RETURN NEW; END $$;
		CREATE TRIGGER reject_staging BEFORE INSERT ON scan_observations FOR EACH ROW EXECUTE FUNCTION reject_staging('`+path+`')`)
}

func coveredObservation(scope, album string, position int) ingest.SourceObservation {
	o := batchObservation(scope, album, fmt.Sprintf("曲 %d", position), position)
	o.Codec, o.Artwork, o.ArtworkMIME = "flac", jpegArtworkOfWidth(byte(position)), "image/jpeg"
	return o
}

func cueObservation(position int) ingest.SourceObservation {
	o := coveredObservation("Set", "分轨", position)
	o.RelativePath, o.SourceKind = fmt.Sprintf("Set/disc.cue#%02d", position), "cue_virtual"
	o.CueSheetPath, o.CueParentRelativePath, o.CueReferencedFile = "Set/disc.cue", "Set/image.flac", "image.flac"
	o.CueIndexPresent, o.CueIndexFrames = true, position*75
	return o
}

// 整批失败后逐条重写：只有存不进去的那条被扣下，它占用的封面范围让给下一条。
func TestPostgreSQLScanStagingBatchRejectsOnlyBadRow(t *testing.T) {
	f := newLibraryFixture(t)
	p := newStagingPipeline(t, f, "staging-reject")
	rejectStaging(t, f, "Album/02.flac")
	p.add(batchObservation("Album", "专辑", "无封面", 1), coveredObservation("Album", "专辑", 2), coveredObservation("Album", "专辑", 3),
		coveredObservation("Album", "专辑", 4), coveredObservation("Other", "另一张", 1))
	p.requireStaged()
	p.flush()
	p.requireStaged("Album/01.flac", "Album/03.flac*", "Album/04.flac", "Other/01.flac*")
	p.requireRejected([]string{"file:Album/02.flac"}, []string{"staging_write_failure:Album/02.flac"})
	// 登记与暂存表一致，后面的批次不会再留一份。
	p.add(coveredObservation("Album", "专辑", 5), coveredObservation("Other", "另一张", 2))
	p.flush()
	p.requireStaged("Album/01.flac", "Album/03.flac*", "Album/04.flac", "Album/05.flac", "Other/01.flac*", "Other/02.flac")
}

// 单条超过大小上限时同批其余照常写入：标签本身过大的在编码时拒绝，加上封面才过大的在写入时拒绝。
func TestPostgreSQLScanStagingBatchRejectsOversizedRow(t *testing.T) {
	f := newLibraryFixture(t)
	for name, sizes := range map[string][2]int{"标签过大": {25 << 20, 1}, "加封面过大": {8 << 20, 13 << 20}} {
		t.Run(name, func(t *testing.T) {
			p := newStagingPipeline(t, f, "oversized-"+fmt.Sprint(sizes[0]))
			big := coveredObservation("Album", "专辑", 2)
			big.Lyrics, big.Artwork = strings.Repeat("a", sizes[0]), bytes.Repeat([]byte{1}, sizes[1])
			p.add(batchObservation("Album", "专辑", "无封面", 1), big, coveredObservation("Album", "专辑", 3))
			p.flush()
			p.requireStaged("Album/01.flac", "Album/03.flac*")
			p.requireRejected([]string{"file:Album/02.flac"}, []string{"staging_write_failure:Album/02.flac"})
		})
	}
}

// 一条虚拟轨存不进去时整张 sheet 撤回：同批后面的虚拟轨不写，库里有分轨时它的整轨也不另算一首，
// sheet 占用的封面范围让给后来者。
func TestPostgreSQLScanStagingBatchWithdrawsRejectedSheet(t *testing.T) {
	f := newLibraryFixture(t)
	p := newStagingPipeline(t, f, "staging-sheet")
	directoryExec(t, f, `WITH g AS (INSERT INTO release_groups(id) VALUES(gen_random_uuid()) RETURNING id),
		r AS (INSERT INTO releases(id,group_id,title,artist,source_root_id) SELECT gen_random_uuid(),id,'分轨','Artist','`+p.root.ID+`' FROM g RETURNING id),
		m AS (INSERT INTO media(id,release_id,position) SELECT gen_random_uuid(),id,1 FROM r RETURNING id)
		INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_kind,cue_sheet_path,cue_parent_relative_path,observed_at)
		SELECT gen_random_uuid(),id,1,'旧分轨','Artist','`+p.root.ID+`','Set/disc.cue#01','cue_virtual','Set/disc.cue','Set/image.flac',now() FROM m`)
	auditDirectoryStaging(t, f)
	rejectStaging(t, f, "Set/disc.cue#02")
	p.add(batchObservation("Set", "分轨", "同目录散轨", 9), cueObservation(1), cueObservation(2), cueObservation(3))
	image := coveredObservation("Set", "分轨", 1)
	image.RelativePath = "Set/image.flac"
	p.add(image, coveredObservation("Set", "分轨", 8))
	p.flush()
	p.requireStaged("Set/08.flac*", "Set/09.flac")
	p.requireRejected([]string{"cue_sheet:Set/disc.cue", "file:Set/image.flac"}, []string{"staging_write_failure:Set/disc.cue"})
	// 审计只留下已提交的写入：#01 写过又撤回，#03 与整轨没有写过。
	requireDirectoryPruningPaths(t, f, p.scanID, p.root, "Set/08.flac", "Set/09.flac", "Set/disc.cue#01")
}

// 撤回读取期间变化的来源时，攒着还没写的观察与缓存先落库，撤回后封面归新来者。
func TestPostgreSQLScanStagingBatchDiscardsPendingSources(t *testing.T) {
	f := newLibraryFixture(t)
	for _, tc := range []struct {
		name    string
		discard func(p stagingPipeline) error
		held    []string
	}{
		{"文件变化", func(p stagingPipeline) error {
			writeFixtureFile(t, p.root, "Album/01.flac", []byte("合成"))
			info, err := os.Stat(filepath.Join(p.root.Path, "Album/01.flac"))
			directoryOK(t, err)
			p.cache.write(t.Context(), scanAudio{relative: "Album/01.flac", info: info}, "v1", []byte(`{}`))
			err = p.applyAudio("Album/01.flac", &scanAudio{relative: "Album/01.flac", info: info, prepared: true, err: ingest.ErrSourceChanged})
			// 撤回同时删掉这个文件已经写入的缓存。
			assertDatabaseCount(t, f, `SELECT count(*) FROM library_parse_cache WHERE root_id=$1`, 0, p.root.ID)
			if len(p.cache.writes.items) != 0 {
				t.Error("撤回后仍攒着旧缓存")
			}
			return err
		}, []string{"file:Album/01.flac"}},
		{"CUE 父音频", func(p stagingPipeline) error { return p.holdCueParents("Album/disc.cue", []string{"Album/01.flac"}) },
			[]string{"file:Album/01.flac"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newStagingPipeline(t, f, tc.name)
			p.add(coveredObservation("Album", "专辑", 1), coveredObservation("Album", "专辑", 2))
			directoryOK(t, tc.discard(p))
			p.requireStaged("Album/02.flac")
			p.requireRejected(tc.held, nil)
			p.add(coveredObservation("Album", "专辑", 3), coveredObservation("Album", "专辑", 4))
			p.flush()
			p.requireStaged("Album/02.flac", "Album/03.flac*", "Album/04.flac")
		})
	}
}

// commitCounter 数出写过暂存或解析缓存的提交，并记下改写变化表的 UPDATE。
type commitCounter struct {
	mu       sync.Mutex
	open     map[*pgx.Conn]map[string]bool
	commits  map[string]int
	rewrites int
}

func (c *commitCounter) TraceQueryStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	statement := strings.ToLower(strings.TrimSpace(data.SQL))
	tables := c.open[conn]
	switch {
	case strings.HasPrefix(statement, "begin"):
		c.open[conn] = map[string]bool{}
	case statement == "commit":
		for table := range tables {
			c.commits[table]++
		}
		delete(c.open, conn)
	case statement == "rollback":
		delete(c.open, conn)
	}
	for _, table := range []string{"scan_observations", "library_parse_cache"} {
		if strings.Contains(statement, "insert into "+table) {
			if tables == nil {
				c.commits[table]++
			} else {
				tables[table] = true
			}
		}
	}
	if strings.Contains(statement, "update scan_catalog_changes") {
		c.rewrites++
	}
	return ctx
}

func (*commitCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// 300 个文件只提交几次；随后有增有改有删的一轮里，报告的六个计数与变化表逐行分类相同，终态不改写变化表。
func TestPostgreSQLScanStagingBatchCommitsAndReport(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "staging-commits")
	const albums, tracks = 30, 10
	write := func(album, track int, title string) {
		writeAudio(t, root, fmt.Sprintf("Album %02d/%02d.flac", album, track),
			audioFile{seed: byte(album*tracks + track), title: title, album: fmt.Sprintf("Album %02d", album), track: track})
	}
	for album := range albums {
		for track := 1; track <= tracks; track++ {
			write(album, track, fmt.Sprintf("Track %d", track))
		}
	}
	config, err := pgx.ParseConfig(f.databaseURL)
	directoryOK(t, err)
	counter := &commitCounter{open: map[*pgx.Conn]map[string]bool{}, commits: map[string]int{}}
	config.Tracer = counter
	database := stdlib.OpenDB(*config)
	t.Cleanup(func() { directoryOK(t, database.Close()) })
	directoryExec(t, f, `CREATE TABLE test_change_rewrites(kind text);
		CREATE FUNCTION test_record_rewrite() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO test_change_rewrites VALUES(NEW.entity_kind); RETURN NULL; END $$;
		CREATE TRIGGER test_record_rewrite AFTER UPDATE ON scan_catalog_changes FOR EACH ROW EXECUTE FUNCTION test_record_rewrite()`)
	service := NewService(t.Context(), database, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil))).WithWriteQuietPeriod(0)
	scan := func() string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		defer cancel()
		started, err := service.StartScan(ctx)
		if err != nil || !started.Started {
			t.Fatalf("启动扫描：started=%v err=%v", started.Started, err)
		}
		directoryOK(t, service.WaitForScans(ctx))
		result, err := service.GetScan(ctx, started.Scan.ID)
		directoryOK(t, err)
		if result.Status != "succeeded" || result.Diagnostics.Total != 0 {
			t.Fatalf("扫描未完整成功：%+v", result)
		}
		return result.ID
	}
	requireReport := func(scanID string, want [6]int) {
		t.Helper()
		var reported, classified [6]int
		directoryOK(t, f.database.QueryRow(`SELECT albums_added,albums_updated,albums_missing,tracks_added,tracks_updated,tracks_missing
			FROM scan_reports WHERE scan_run_id=$1`, scanID).Scan(&reported[0], &reported[1], &reported[2], &reported[3], &reported[4], &reported[5]))
		directoryOK(t, f.database.QueryRow(`SELECT count(*) FILTER (WHERE entity_kind='album' AND class='added'),
			count(*) FILTER (WHERE entity_kind='album' AND class='updated'),count(*) FILTER (WHERE entity_kind='album' AND class='missing'),
			count(*) FILTER (WHERE entity_kind='track' AND class='added'),count(*) FILTER (WHERE entity_kind='track' AND class='updated'),
			count(*) FILTER (WHERE entity_kind='track' AND class='missing')
			FROM (SELECT entity_kind,CASE WHEN NOT existed_before THEN 'added' WHEN present_before AND NOT present_after THEN 'missing' ELSE 'updated' END AS class
				FROM scan_catalog_changes WHERE scan_run_id=$1) c`, scanID).
			Scan(&classified[0], &classified[1], &classified[2], &classified[3], &classified[4], &classified[5]))
		if reported != want || classified != want {
			t.Errorf("专辑与曲目的增、改、消失：报告 %v，逐行分类 %v，期望 %v", reported, classified, want)
		}
	}

	first := scan()
	assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE source_root_id=$1 AND source_status='present'`, albums*tracks, root.ID)
	assertDatabaseCount(t, f, `SELECT count(*) FROM library_parse_cache WHERE root_id=$1 AND seen_scan_id=$2`, albums*tracks, root.ID, first)
	t.Logf("300 个文件的提交次数：%v", counter.commits)
	for table, commits := range counter.commits {
		if commits > 5 {
			t.Errorf("%s 提交了 %d 次", table, commits)
		}
	}
	if len(counter.commits) != 2 {
		t.Errorf("没有数到两类写入：%v", counter.commits)
	}
	requireReport(first, [6]int{albums, 0, 0, albums * tracks, 0, 0})

	// 改两张各一首，删一整张和另一张的一首，加一张。
	write(0, 1, "改过的标题")
	write(1, 2, "改过的标题")
	directoryOK(t, os.RemoveAll(filepath.Join(root.Path, "Album 02")))
	directoryOK(t, os.Remove(filepath.Join(root.Path, "Album 03/10.flac")))
	write(albums, 1, "新曲")
	requireReport(scan(), [6]int{1, 3, 1, 1, 2, tracks + 1})
	if counter.rewrites != 0 {
		t.Errorf("汇总仍改写变化表 %d 次", counter.rewrites)
	}
	assertDatabaseCount(t, f, `SELECT count(*) FROM test_change_rewrites WHERE kind='track'`, 0)
}

// cancelOnDirectory 在遍历进入指定目录、预取解析缓存时取消扫描。
type cancelOnDirectory struct {
	*sql.DB
	directory string
	cancel    context.CancelFunc
}

func (db cancelOnDirectory) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if strings.Contains(query, "FROM library_parse_cache") && len(args) > 1 && args[1] == db.directory {
		db.cancel()
	}
	return db.DB.QueryContext(ctx, query, args...)
}

// 遍历中途取消时，已经读完的文件仍写入暂存与解析缓存，下次扫描不必重读。
func TestPostgreSQLScanStagingBatchCancelKeepsApplied(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "staging-cancel")
	for i := 1; i <= 10; i++ {
		writeAudio(t, root, fmt.Sprintf("A/%02d.flac", i), audioFile{seed: byte(i), title: "已读", album: "A", track: i})
		writeAudio(t, root, fmt.Sprintf("B/%02d.flac", i), audioFile{seed: byte(20 + i), title: "未读", album: "B", track: i})
	}
	auditDirectoryStaging(t, f)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	scanID := insertRunningScan(t, f)
	err := scannerTestApplication(f).WithScanConcurrency(1).scanRoot(ctx, cancelOnDirectory{f.database, "B", cancel}, scanID, root)
	if err == nil || ctx.Err() == nil {
		t.Fatalf("扫描没有被取消：%v", err)
	}
	read := func(query string, args ...any) []string {
		rows, err := f.database.Query(query, args...)
		directoryOK(t, err)
		paths, err := readScanDirectories(rows)
		directoryOK(t, err)
		return paths
	}
	staged := read(`SELECT path FROM test_directory_staging WHERE scan_id=$1 ORDER BY path`, scanID)
	cached := read(`SELECT relative_path FROM library_parse_cache WHERE root_id=$1 ORDER BY relative_path`, root.ID)
	// 单个 worker 的窗口是两个文件，进入 B 时 A 至少已应用八个。
	if len(staged) < 8 || len(staged) > 10 || !slices.Equal(staged, cached) {
		t.Errorf("取消前应用的观察 = %q，解析缓存 = %q", staged, cached)
	}
	assertDatabaseCount(t, f, `SELECT count(*) FROM scan_observations WHERE scan_run_id=$1`, 0, scanID)
}

// 解析缓存攒批后与逐条写入相同；还没写入的条目查得到，同一路径以最后一次为准。
func TestPostgreSQLScanParseCacheBatchMatchesRowWrites(t *testing.T) {
	f := newLibraryFixture(t)
	batch, legacy := insertScannerRoot(t, f, "cache-batch"), insertScannerRoot(t, f, "cache-legacy")
	scanID, ctx := insertRunningScan(t, f), t.Context()
	var logs bytes.Buffer
	service := NewService(ctx, f.database, t.TempDir(), slog.New(slog.NewTextHandler(&logs, nil)))
	stats := &incrementalStats{}
	cache := newParseCache(service, f.database, scanID, batch.ID, StartOptions{Mode: ScanModeIncremental}, stats)
	cache.enterDirectory(ctx, "Album")
	type write struct {
		path, version, payload string
		size                   int
	}
	writes := []write{
		{"Album/01.flac", "c1.flac1", `{"title":"一","format":"flac"}`, 10},
		{"Album/02.flac", unknownFormatCacheVersion, `{}`, 20},
		{"Album/01.flac", "c1.flac2", `{"format":"flac","title":"一改"}`, 30},
		{"根目录.flac", "c1.flac1", `{"title":"别的目录"}`, 40},
		{"Album/03.flac", "c1.flac1", `{"title":"三"}`, 50},
	}
	audio := func(w write) scanAudio {
		writeFixtureFile(t, batch, w.path, make([]byte, w.size))
		info, err := os.Stat(filepath.Join(batch.Path, w.path))
		directoryOK(t, err)
		return scanAudio{relative: w.path, info: info}
	}
	want := map[string]write{}
	for _, w := range writes {
		a := audio(w)
		cache.write(ctx, a, w.version, []byte(w.payload))
		want[w.path] = w
		_, err := f.database.Exec(`INSERT INTO library_parse_cache
			(root_id,relative_path,directory,source_size,source_modified_at,parser_version,observation,seen_scan_id)
			VALUES($1::uuid,$2,$3,$4,$5,$6,$7::jsonb,$8::uuid)
			ON CONFLICT(root_id,relative_path) DO UPDATE SET directory=EXCLUDED.directory,source_size=EXCLUDED.source_size,
			source_modified_at=EXCLUDED.source_modified_at,parser_version=EXCLUDED.parser_version,
			observation=EXCLUDED.observation,seen_scan_id=EXCLUDED.seen_scan_id,updated_at=NOW()`,
			legacy.ID, w.path, ingest.DirectoryOf(w.path), a.info.Size(), a.info.ModTime().UTC().Truncate(time.Microsecond), w.version, w.payload, scanID)
		directoryOK(t, err)
	}
	lookup := func(stage string) {
		t.Helper()
		for path, w := range want {
			entry, ok := cache.lookup(ctx, path)
			if !ok || entry.version != w.version || entry.size != int64(w.size) {
				t.Errorf("%s查 %s = %+v ok=%v，期望版本 %s、大小 %d", stage, path, entry, ok, w.version, w.size)
			}
		}
		if _, ok := cache.lookup(ctx, "Album/没有.flac"); ok {
			t.Errorf("%s查到不存在的条目", stage)
		}
	}
	assertDatabaseCount(t, f, `SELECT count(*) FROM library_parse_cache WHERE root_id=$1`, 0, batch.ID)
	lookup("写入前")
	cache.flushWrites(ctx)
	lookup("写入后")
	if stats.parseCacheWrites != int64(len(writes)) {
		t.Errorf("写入计数 = %d，逐条为 %d", stats.parseCacheWrites, len(writes))
	}
	assertDatabaseCount(t, f, `SELECT count(*) FROM library_parse_cache WHERE root_id=$1`, len(want), batch.ID)
	// 两边的修改时间都来自同一次取状态。
	assertDatabaseCount(t, f, `SELECT count(*) FROM library_parse_cache a FULL JOIN (SELECT * FROM library_parse_cache WHERE root_id=$2) b
		ON a.relative_path=b.relative_path WHERE (a.root_id IS NULL OR a.root_id=$1)
		AND (to_jsonb(a)-ARRAY['root_id','updated_at']) IS DISTINCT FROM (to_jsonb(b)-ARRAY['root_id','updated_at'])`, 0, batch.ID, legacy.ID)

	// 一条写不进去只告警一次，其余照常写入并计数。
	for _, w := range []write{{"Album/04.flac", "v", `{}`, 1}, {"Album/05.flac", "v", `不是 JSON`, 1}, {"Album/06.flac", "v", `{}`, 1}} {
		cache.write(ctx, audio(w), w.version, []byte(w.payload))
	}
	cache.flushWrites(ctx)
	if stats.parseCacheWrites != int64(len(writes)+2) || strings.Count(logs.String(), "library.scan.parse_cache_failed") != 1 {
		t.Errorf("一条失败后写入计数 = %d，日志 %s", stats.parseCacheWrites, logs.String())
	}
	assertDatabaseCount(t, f, `SELECT count(*) FROM library_parse_cache WHERE root_id=$1 AND relative_path IN ('Album/04.flac','Album/06.flac')`, 2, batch.ID)
	if _, ok := cache.lookup(ctx, "Album/05.flac"); ok {
		t.Error("写入失败的条目仍能命中")
	}
}
