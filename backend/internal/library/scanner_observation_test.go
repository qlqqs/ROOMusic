package library

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/library/parser"
)

type failingScanExecutor struct {
	err error
}

func (executor failingScanExecutor) BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error) {
	return nil, executor.err
}

func (executor failingScanExecutor) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return nil, executor.err
}

func (executor failingScanExecutor) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, executor.err
}

func (executor failingScanExecutor) QueryRowContext(context.Context, string, ...any) *sql.Row {
	return nil
}

type cleanupFailureScanExecutor struct {
	database            *sql.DB
	cleanupCalls        int
	initialCleanupError error
	exitCleanupError    error
	exitCommits         int
	exitRollbacks       int
	diagnosticError     error
	diagnosticKinds     []string
	diagnosticMessages  []string
}

func newCleanupFailureScanExecutor(t *testing.T, fixture cleanupFailureScanExecutor) *cleanupFailureScanExecutor {
	t.Helper()
	fixture.database = sql.OpenDB(cleanupScanTestDriver{executor: &fixture})
	t.Cleanup(func() {
		if err := fixture.database.Close(); err != nil {
			t.Error(err)
		}
	})
	return &fixture
}

func (executor *cleanupFailureScanExecutor) BeginTx(ctx context.Context, options *sql.TxOptions) (*sql.Tx, error) {
	if executor.database == nil {
		return nil, errors.New("unexpected transaction")
	}
	return executor.database.BeginTx(ctx, options)
}

func (executor *cleanupFailureScanExecutor) ExecContext(_ context.Context, query string, arguments ...any) (sql.Result, error) {
	if strings.HasPrefix(query, "DELETE FROM scan_observations") {
		executor.cleanupCalls++
		return nil, executor.initialCleanupError
	}
	if strings.HasPrefix(query, "DELETE FROM scan_held_sources") {
		return nil, nil
	}
	if strings.HasPrefix(query, "INSERT INTO scan_diagnostics") {
		if len(arguments) >= 3 {
			if kind, ok := arguments[2].(string); ok {
				executor.diagnosticKinds = append(executor.diagnosticKinds, kind)
			}
		}
		if len(arguments) >= 4 {
			if message, ok := arguments[3].(string); ok {
				executor.diagnosticMessages = append(executor.diagnosticMessages, message)
			}
		}
		if executor.diagnosticError != nil {
			return nil, executor.diagnosticError
		}
		return driver.RowsAffected(1), nil
	}
	return nil, errors.New("unexpected statement")
}

func (executor *cleanupFailureScanExecutor) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, errors.New("unexpected query")
}

func (executor *cleanupFailureScanExecutor) QueryRowContext(context.Context, string, ...any) *sql.Row {
	return nil
}

type cleanupScanTestDriver struct {
	executor *cleanupFailureScanExecutor
}

func (d cleanupScanTestDriver) Connect(context.Context) (driver.Conn, error) {
	return cleanupScanTestConn(d), nil
}

func (d cleanupScanTestDriver) Driver() driver.Driver { return d }

func (cleanupScanTestDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("use the test connector")
}

type cleanupScanTestConn struct {
	executor *cleanupFailureScanExecutor
}

func (cleanupScanTestConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepared statement")
}

func (cleanupScanTestConn) Close() error { return nil }

func (c cleanupScanTestConn) Begin() (driver.Tx, error) { return c, nil }

func (c cleanupScanTestConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	switch {
	case strings.HasPrefix(query, "SET LOCAL statement_timeout="), strings.HasPrefix(query, "DELETE FROM scan_held_sources"):
		return driver.RowsAffected(0), nil
	case strings.HasPrefix(query, "DELETE FROM scan_observations"):
		return driver.RowsAffected(0), c.executor.exitCleanupError
	default:
		return nil, errors.New("unexpected cleanup transaction statement")
	}
}

func (c cleanupScanTestConn) Commit() error {
	c.executor.exitCommits++
	return nil
}

func (c cleanupScanTestConn) Rollback() error {
	c.executor.exitRollbacks++
	return nil
}

func TestBuildCueVirtualObservationClonesMutableProvenancePerTrack(t *testing.T) {
	parent := parser.AudioObservation{
		Title:       "image",
		Artist:      "未知艺术家",
		Album:       "Album",
		TrackNumber: 1,
		DiscNumber:  1,
		SourceKind:  "flac_vorbis_comment",
		InferredFields: map[string]bool{
			"title":        true,
			"artist":       true,
			"album":        true,
			"track_number": true,
			"disc_number":  true,
		},
	}
	document := parser.CueDocument{Title: "CUE Album"}
	first := buildCueVirtualObservation(parent, document, parser.CueTrack{
		Number:           1,
		Title:            "First",
		Artist:           "First Artist",
		PerformerPresent: true,
		ReferencedFile:   "image.flac",
		IndexPresent:     true,
	}, "Album/album.cue")
	second := buildCueVirtualObservation(parent, document, parser.CueTrack{
		Number:         2,
		ReferencedFile: "image.flac",
		IndexFrames:    750,
		IndexPresent:   true,
	}, "Album/album.cue")

	if !parent.InferredFields["title"] || !parent.InferredFields["artist"] || !parent.InferredFields["album"] || !parent.InferredFields["track_number"] {
		t.Fatalf("first CUE track mutated its parent facts: %+v", parent.InferredFields)
	}
	if first.InferredFields["title"] || first.InferredFields["artist"] || first.InferredFields["album"] || first.InferredFields["track_number"] {
		t.Fatalf("explicit first-track CUE facts remained inferred: %+v", first)
	}
	if !second.InferredFields["title"] || !second.InferredFields["artist"] || second.InferredFields["album"] || second.InferredFields["track_number"] {
		t.Fatalf("first-track facts contaminated the second CUE track: %+v", second)
	}
	if first.FieldSources["title"] != "cue_track" || second.FieldSources["title"] != "filename_fallback" || second.FieldSources["track_number"] != "cue_track" {
		t.Fatalf("unexpected per-track provenance: first=%+v second=%+v", first.FieldSources, second.FieldSources)
	}
	if first.TrackNumber != 1 || second.TrackNumber != 2 || first.CueParentRelativePath != "Album/image.flac" || second.CueParentRelativePath != "Album/image.flac" {
		t.Fatalf("CUE identity facts were not preserved: first=%+v second=%+v", first, second)
	}

	first.InferredFields["sentinel"] = true
	first.FieldSources["sentinel"] = "first"
	if parent.InferredFields["sentinel"] || second.InferredFields["sentinel"] || second.FieldSources["sentinel"] != "" {
		t.Fatal("CUE observations still share mutable provenance maps")
	}
}

func TestBuildCueVirtualObservationClassifiesCatalog(t *testing.T) {
	for _, tc := range []struct {
		name, catalog       string
		wantBarcode, wantID string
	}{
		{"有效 EAN-13", "0123456789012", "0123456789012", ""},
		{"有效 UPC-A", "036000291452", "036000291452", ""},
		{"EAN-13 校验位不符", "0123456789013", "", "0123456789013"},
		{"UPC-A 校验位不符", "036000291453", "", "036000291453"},
		{"位数不足", "01234567890", "", "01234567890"},
		{"非纯数字", "01234567890X2", "", "01234567890X2"},
		{"真实编号", "H-011", "", "H-011"},
		{"全零 EAN-13", "0000000000000", "", ""},
		{"全零 UPC-A", "000000000000", "", ""},
		{"短全零", "00", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := parser.CueDocument{Catalog: tc.catalog}
			got := buildCueVirtualObservation(parser.AudioObservation{}, doc, parser.CueTrack{Number: 1}, "Album/album.cue")
			if got.Barcode != tc.wantBarcode || got.CatalogNumber != tc.wantID {
				t.Errorf("条码、编号 = %q、%q，期望 %q、%q", got.Barcode, got.CatalogNumber, tc.wantBarcode, tc.wantID)
			}
			if (got.FieldSources["barcode"] == "cue_sheet") != (tc.wantBarcode != "") ||
				(got.FieldSources["catalog_number"] == "cue_sheet") != (tc.wantID != "") {
				t.Errorf("CATALOG 字段来源错误：%+v", got.FieldSources)
			}
		})
	}
	t.Run("全零保留父文件标签", func(t *testing.T) {
		parent := parser.AudioObservation{Barcode: "036000291452", Catalog: "H-011", SourceKind: "flac_vorbis_comment"}
		got := buildCueVirtualObservation(parent, parser.CueDocument{Catalog: "0000000000000"}, parser.CueTrack{Number: 1}, "Album/album.cue")
		if got.Barcode != parent.Barcode || got.CatalogNumber != parent.Catalog ||
			got.FieldSources["barcode"] == "cue_sheet" || got.FieldSources["catalog_number"] == "cue_sheet" {
			t.Errorf("全零 CATALOG 覆盖了父文件字段：%q、%q，来源 %+v", got.Barcode, got.CatalogNumber, got.FieldSources)
		}
	})
}

func TestBuildCueVirtualObservationDistinguishesSheetAndTrackPerformer(t *testing.T) {
	parent := parser.AudioObservation{Artist: "未知艺术家", InferredFields: map[string]bool{"artist": true}}
	document := parser.CueDocument{Artist: "Sheet Artist"}
	sheetPerformer := buildCueVirtualObservation(parent, document, parser.CueTrack{
		Number:         1,
		Artist:         "Sheet Artist",
		SheetArtist:    "Sheet Artist",
		ReferencedFile: "image.flac",
		IndexPresent:   true,
	}, "Album/album.cue")
	trackPerformer := buildCueVirtualObservation(parent, document, parser.CueTrack{
		Number:           2,
		Artist:           "Track Artist",
		PerformerPresent: true,
		SheetArtist:      "Sheet Artist",
		ReferencedFile:   "image.flac",
		IndexPresent:     true,
	}, "Album/album.cue")
	if sheetPerformer.Artist != "Sheet Artist" || sheetPerformer.FieldSources["artist"] != "cue_sheet" {
		t.Fatalf("sheet performer provenance = %+v", sheetPerformer)
	}
	if trackPerformer.Artist != "Track Artist" || trackPerformer.FieldSources["artist"] != "cue_track" {
		t.Fatalf("track performer provenance = %+v", trackPerformer)
	}
}

func TestCueReferenceCompletionAndStagingPolicy(t *testing.T) {
	testCases := []struct {
		name   string
		status string
		index  bool
		held   bool
		staged bool
	}{
		{name: "present with index", status: "present", index: true, staged: true},
		{name: "present without index", status: "present", index: false},
		{name: "missing parent", status: "missing", index: true},
		{name: "unsafe parent", status: "unsafe", index: true, held: true},
		{name: "unchecked parent", status: "unchecked", index: true, held: true},
		{name: "unknown status", status: "", index: true, held: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			track := parser.CueTrack{ReferenceStatus: testCase.status, IndexPresent: testCase.index}
			if got := cueReferenceNeedsHold(testCase.status); got != testCase.held {
				t.Fatalf("cueReferenceNeedsHold(%q) = %t, want %t", testCase.status, got, testCase.held)
			}
			if got := cueTrackCanBeStaged(track); got != testCase.staged {
				t.Fatalf("cueTrackCanBeStaged(%+v) = %t, want %t", track, got, testCase.staged)
			}
		})
	}
}

func TestCanonicalCreditObservationsAreStableAndDeduplicated(t *testing.T) {
	got := metadata.CanonicalCredits([]metadata.Credit{
		{Role: " Producer ", Name: " Producer One "},
		{Role: "composer", Name: "Composer Two"},
		{Role: "COMPOSER", Name: "Composer One"},
		{Role: "composer", Name: "Composer One"},
		{Role: "", Name: "ignored"},
	})
	want := []metadata.Credit{
		{Role: "composer", Name: "Composer One", Source: "tag"},
		{Role: "composer", Name: "Composer Two", Source: "tag"},
		{Role: "producer", Name: "Producer One", Source: "tag"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("canonical credits = %+v，期望 %+v", got, want)
	}
}

func TestScanRootFailsWhenInitialStagingCleanupFails(t *testing.T) {
	expected := errors.New("cleanup failed")
	application := &Service{}
	err := application.scanRoot(context.Background(), failingScanExecutor{err: expected}, "scan-id", registeredRoot{ID: "root-id", Path: t.TempDir()})
	if !errors.Is(err, expected) {
		t.Fatalf("initial staging cleanup error was discarded: %v", err)
	}
}

func TestScanRootRecordsInitialStagingCleanupFailure(t *testing.T) {
	cleanupError := errors.New("initial cleanup failed")
	executor := &cleanupFailureScanExecutor{initialCleanupError: cleanupError}

	err := (&Service{}).scanRoot(context.Background(), executor, "scan-id", registeredRoot{ID: "root-id", Path: t.TempDir()})
	if !errors.Is(err, cleanupError) {
		t.Fatalf("initial staging cleanup error was discarded: %v", err)
	}
	if executor.cleanupCalls != 1 {
		t.Fatalf("staging cleanup calls = %d, want 1", executor.cleanupCalls)
	}
	if strings.Join(executor.diagnosticKinds, ",") != "staging_write_failure" {
		t.Fatalf("diagnostic kinds = %v", executor.diagnosticKinds)
	}
}

func TestScanRootPreservesEarlyFailureWhenExitStagingCleanupFails(t *testing.T) {
	cleanupError := errors.New("exit cleanup failed")
	executor := newCleanupFailureScanExecutor(t, cleanupFailureScanExecutor{exitCleanupError: cleanupError})
	missingRoot := filepath.Join(t.TempDir(), "missing")

	err := (&Service{}).scanRoot(context.Background(), executor, "scan-id", registeredRoot{ID: "root-id", Path: missingRoot})
	if !errors.Is(err, cleanupError) || !strings.Contains(err.Error(), "root unavailable") {
		t.Fatalf("scan root did not preserve both failures: %v", err)
	}
	if executor.exitCommits != 0 || executor.exitRollbacks != 1 {
		t.Fatalf("退出清理事务提交 %d 次、回滚 %d 次，期望仅回滚一次", executor.exitCommits, executor.exitRollbacks)
	}
	if strings.Join(executor.diagnosticKinds, ",") != "root_unavailable,staging_write_failure" {
		t.Fatalf("diagnostic kinds = %v", executor.diagnosticKinds)
	}
}

func TestScanRootReturnsDiagnosticPersistenceFailure(t *testing.T) {
	diagnosticError := errors.New("diagnostic insert failed")
	executor := newCleanupFailureScanExecutor(t, cleanupFailureScanExecutor{diagnosticError: diagnosticError})
	root := t.TempDir()
	writeFixtureFile(t, registeredRoot{Path: root}, "broken.cue", []byte("TRACK broken AUDIO\n"))

	err := (&Service{}).scanRoot(context.Background(), executor, "scan-id", registeredRoot{ID: "root-id", Path: root})
	if !errors.Is(err, diagnosticError) {
		t.Fatalf("diagnostic persistence error was discarded: %v", err)
	}
	if strings.Join(executor.diagnosticKinds, ",") != "unsupported_cue" {
		t.Fatalf("diagnostic kinds = %v", executor.diagnosticKinds)
	}
	if executor.exitCommits != 1 || executor.exitRollbacks != 0 {
		t.Fatalf("退出清理事务提交 %d 次、回滚 %d 次，期望仅提交一次", executor.exitCommits, executor.exitRollbacks)
	}
}
