package curation

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLDirectoryStatesFreshRedoSweep(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "roomusic_redo_directories_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := testsupport.SetArtistProjectionVersionCurrent(ctx, db); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(want int, query string, args ...any) {
		t.Helper()
		var got int
		if err := db.QueryRowContext(ctx, query, args...).Scan(&got); err != nil || got != want {
			t.Fatalf("查询 %q 得到 %d，期望 %d，错误 %v", query, got, want, err)
		}
	}
	affected, unrelated := uuid.New(), uuid.New()
	for index, rootID := range []string{affected, unrelated} {
		rootPath := t.TempDir()
		exec(`INSERT INTO library_roots(id,path,status) VALUES($1,$2,'active')`, rootID, rootPath)
		if err := os.Mkdir(filepath.Join(rootPath, "Album"), 0o755); err != nil {
			t.Fatal(err)
		}
		audio := parsertest.FLACWithAudio(t, [16]byte{byte(index + 1)}, []byte{byte(index + 1)},
			"TITLE=Track", "ALBUM=Album", "ARTIST=Artist", "TRACKNUMBER=1")
		if err := os.WriteFile(filepath.Join(rootPath, "Album", "01.flac"), audio, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := library.NewService(ctx, db, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil))).WithWriteQuietPeriod(0)
	scan := func(mode string) string {
		t.Helper()
		start, err := s.StartScan(ctx, library.StartOptions{Mode: mode})
		if err != nil || !start.Started {
			t.Fatalf("启动扫描 = %+v，错误 %v", start, err)
		}
		if err := s.WaitForScans(ctx); err != nil {
			t.Fatal(err)
		}
		done, err := s.GetScan(ctx, start.Scan.ID)
		if err != nil || done.Status != "succeeded" {
			t.Fatalf("扫描终态 = %+v，错误 %v", done, err)
		}
		return done.ID
	}
	initial := scan(library.ScanModeFull)
	const signatures = `SELECT count(*) FROM library_directory_states WHERE root_id=$1 AND scan_run_id=$2 AND signature IS NOT NULL`
	count(2, signatures, affected, initial)
	count(2, signatures, unrelated, initial)

	actor, operation := uuid.New(), uuid.New()
	exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,'redo-admin','synthetic','admin')`, actor)
	exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id)
		SELECT $1,$2,'local_model_grouping','release',id,gen_random_uuid(),'redo-group',1,2,'{}','{}','{}','redo-test'
		FROM releases WHERE source_root_id=$3`, operation, actor, affected)
	exec(`INSERT INTO local_model_groupings(root_id,directory_key,operation_id,source_digest,directories,assignments,other_paths)
		VALUES($1,'Album',$2,'synthetic',ARRAY['Album'],'[]','{}')`, affected, operation)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	stamp := time.Now()
	runner := &RedoRunner{}
	if err := runner.sweepFreshRedo(ctx, tx, &redoRow{stamp: &stamp}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	count(0, `SELECT count(*) FROM local_model_groupings WHERE root_id=$1`, affected)
	count(0, `SELECT count(*) FROM library_directory_states WHERE root_id=$1 AND signature IS NOT NULL`, affected)
	count(2, signatures, unrelated, initial)

	// 全库重做接下来通常发起全量。这里单独启动增量来验证清扫本身使签名失效。
	followup := scan(library.ScanModeIncremental)
	count(2, signatures, affected, followup)
	count(2, signatures, unrelated, initial)
	count(1, `SELECT count(*) FROM library_parse_cache WHERE root_id=$1 AND seen_scan_id=$2`, affected, followup)
	count(1, `SELECT count(*) FROM library_parse_cache WHERE root_id=$1 AND seen_scan_id=$2`, unrelated, initial)
}
