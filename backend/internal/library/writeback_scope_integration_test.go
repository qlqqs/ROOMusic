package library_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/tagwriteback"
	"github.com/qlqq/roomusic/backend/third_party/taglib"
)

type baselineTrace struct {
	mu          sync.Mutex
	directories []string
	rows        int64
}

func (trace *baselineTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if !strings.Contains(data.SQL, "FROM tag_writeback_baselines") || !strings.Contains(data.SQL, "b.physical_ns") {
		return ctx
	}
	if len(data.Args) == 0 {
		return context.WithValue(ctx, trace, "")
	}
	directory, _ := data.Args[len(data.Args)-1].(string)
	return context.WithValue(ctx, trace, directory)
}

func (trace *baselineTrace) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if args, ok := ctx.Value(trace).(string); ok {
		trace.mu.Lock()
		defer trace.mu.Unlock()
		trace.directories = append(trace.directories, args)
		trace.rows += data.CommandTag.RowsAffected()
	}
}

func TestPostgreSQLTagWritebackDirectoryScope(t *testing.T) {
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	url := postgrestest.NewSchema(t, "writeback_scope_")
	db, err := postgres.Open(ctx, url)
	check(err)
	defer db.Close()
	check(testsupport.SetArtistProjectionVersionCurrent(ctx, db))
	rootID, dir, data := uuid.New(), t.TempDir(), t.TempDir()
	_, err = db.ExecContext(ctx, `INSERT INTO library_roots(id,path,revision,tag_writeback_enabled) VALUES($1,$2,1,true)`, rootID, dir)
	check(err)
	for index, album := range []string{"A", "B", "C"} {
		check(os.Mkdir(filepath.Join(dir, album), 0700))
		raw := parsertest.FLACWithAudio(t, [16]byte{byte(index + 1)}, make([]byte, 4096), "TITLE=Song", "ALBUM="+album, "ARTIST=Artist", "TRACKNUMBER=1")
		check(os.WriteFile(filepath.Join(dir, album, "01.flac"), raw, 0600))
	}
	scan := func(service *library.Service, options library.StartOptions) {
		t.Helper()
		result, err := service.StartScan(ctx, options)
		check(err)
		check(service.WaitForScans(ctx))
		state, err := service.GetScan(ctx, result.Scan.ID)
		check(err)
		if !result.Started || state.Status != "succeeded" {
			t.Fatalf("扫描失败 %+v", state)
		}
	}
	scan(library.NewService(ctx, db, data, slog.Default()).WithWriteQuietPeriod(0), library.StartOptions{Mode: library.ScanModeFull})
	_, err = db.ExecContext(ctx, `UPDATE catalog_field_layers SET shown=false WHERE field='title' AND track_id IS NULL;
	 INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
	 SELECT id,'title','manual','',1,to_jsonb('Edited '||title),true,true FROM releases`)
	check(err)
	var ids string
	check(db.QueryRowContext(ctx, `SELECT string_agg(id::text,',') FROM releases`).Scan(&ids))
	actor := uuid.New()
	_, err = db.ExecContext(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'synthetic','synthetic','admin')`, actor)
	check(err)
	runner := tagwriteback.NewRunner(tagwriteback.New(db, data))
	result, err := runner.Start(ctx, actor, uuid.New(), "ui", "write", tagwriteback.Scope{Type: "releases", ReleaseIDs: strings.Split(ids, ",")})
	check(err)
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	go runner.Run(runCtx)
	deadline := time.Now().Add(10 * time.Second)
	for result.State == "running" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		result, err = runner.Get(ctx, result.ID)
		check(err)
	}
	stop()
	if result.State != "succeeded" || result.ChangedFiles != 3 {
		t.Fatalf("未写入三个目录 %+v", result)
	}
	check(taglib.WriteTags(filepath.Join(dir, "B", "01.flac"), map[string][]string{"ALBUM": {"External edit"}}, 0))
	config, err := pgx.ParseConfig(url)
	check(err)
	trace := &baselineTrace{}
	config.Tracer = trace
	traced := stdlib.OpenDB(*config)
	defer traced.Close()
	scan(library.NewService(ctx, traced, data, slog.Default()).WithWriteQuietPeriod(0), library.WritebackDirectoryOptionsForTest(rootID, "B"))
	trace.mu.Lock()
	defer trace.mu.Unlock()
	if len(trace.directories) != 1 || trace.directories[0] != "B" || trace.rows != 1 {
		t.Errorf("目录基线查询 %v，返回 %d 行", trace.directories, trace.rows)
	}
	var retained string
	check(db.QueryRowContext(ctx, `SELECT string_agg(directory,',' ORDER BY directory) FROM tag_writeback_baselines`).Scan(&retained))
	if retained != "A,C" {
		t.Errorf("外改后剩余基线 %s", retained)
	}
}
