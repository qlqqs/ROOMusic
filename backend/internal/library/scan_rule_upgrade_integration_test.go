package library

import (
	"context"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/library/parser"
)

func TestPostgreSQLScanRuleUpgradeStartsWholeLibraryIncrementalScan(t *testing.T) {
	for _, tc := range []struct {
		name  string
		query string
	}{
		{"解析版本", "UPDATE scan_schedule SET parser_version=parser_version-1 WHERE id=1"},
		{"归组版本", "UPDATE scan_schedule SET grouping_version=grouping_version-1 WHERE id=1"},
		{"旧库缺版本", "UPDATE scan_schedule SET parser_version=NULL,grouping_version=NULL WHERE id=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLibraryFixture(t)
			s := scannerTestApplication(f)
			ctx := t.Context()
			first, second := insertScannerRoot(t, f, "first"), insertScannerRoot(t, f, "second")
			writeDirectoryTrack(t, first, "Album/01.flac", "First", 1)
			writeDirectoryTrack(t, second, "Album/01.flac", "Second", 2)
			_, err := s.SaveScanSchedule(ctx, ScanSchedule{Enabled: false, Hour: 4})
			directoryOK(t, err)
			directoryOK(t, RecoverInterruptedScans(ctx, f.database))
			assertDatabaseCount(t, f, "SELECT COUNT(*) FROM scan_runs", 0)

			boundaryCompletedScan(t, s)
			directoryExec(t, f, tc.query)
			writeDirectoryTrack(t, first, "Album/02.flac", "First", 3)
			writeDirectoryTrack(t, second, "Album/02.flac", "Second", 4)
			directoryOK(t, RecoverInterruptedScans(ctx, f.database))
			directoryOK(t, RecoverInterruptedScans(ctx, f.database))
			scan, err := s.ActiveScan(ctx)
			directoryOK(t, err)
			if scan == nil || scan.Trigger != ScanTriggerUpgrade || scan.Mode != ScanModeIncremental {
				t.Fatalf("启动恢复后的活动扫描 = %+v，期望升级触发的增量扫描", scan)
			}
			assertDatabaseCount(t, f, "SELECT COUNT(*) FROM scan_runs WHERE id=$1 AND whole_library AND upgrade_pending", 1, scan.ID)

			schedulerCtx, stopScheduler := context.WithCancel(ctx)
			schedulerDone := make(chan struct{})
			go func() {
				defer close(schedulerDone)
				s.RunScanScheduler(schedulerCtx, time.UTC)
			}()
			t.Cleanup(func() { stopScheduler(); <-schedulerDone })
			waitDirectoryCondition(t, "升级扫描完成", func() bool {
				result, err := s.GetScan(ctx, scan.ID)
				directoryOK(t, err)
				return result.Status != "running"
			})
			waitDirectoryScan(t, s, scan.ID, "succeeded")
			assertDatabaseCount(t, f, "SELECT COUNT(*) FROM tracks WHERE source_status='present' AND source_root_id IN ($1,$2)", 4, first.ID, second.ID)
			assertDatabaseCount(t, f, "SELECT COUNT(*) FROM scan_schedule WHERE id=1 AND parser_version=$1 AND grouping_version=$2", 1, parser.CommonVersion, ingest.GroupingVersion)
			directoryOK(t, RecoverInterruptedScans(ctx, f.database))
			assertDatabaseCount(t, f, "SELECT COUNT(*) FROM scan_runs WHERE trigger_kind='upgrade'", 1)
		})
	}
}

func TestPostgreSQLScanRuleUpgradeBlocksCurationUntilScanFinishes(t *testing.T) {
	f := newLibraryFixture(t)
	s := scannerTestApplication(f)
	ctx := t.Context()
	insertScannerRoot(t, f, "upgrade-curation")
	boundaryCompletedScan(t, s)
	directoryExec(t, f, "UPDATE scan_schedule SET parser_version=0 WHERE id=1")
	directoryOK(t, RecoverInterruptedScans(ctx, f.database))

	writer := curation.NewWriter(f.database, s.dataDirectory, s.logger)
	_, err := writer.SetSettings(ctx, addCleanupUser(t, f), true)
	directoryOK(t, err)
	passedScanGate := make(chan struct{}, 1)
	proceed := make(chan time.Time, 1)
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	worker := program.NewWorker(f.database, writer, curation.NewSources(f.database), func(ctx context.Context) (bool, error) {
		scan, err := s.ActiveScan(ctx)
		return scan != nil, err
	}, s.logger, program.Options{
		After: func(time.Duration) <-chan time.Time { return proceed },
		ConfirmScan: func(context.Context) error {
			passedScanGate <- struct{}{}
			stopWorker()
			return context.Canceled
		},
	})
	go func() {
		defer close(workerDone)
		worker.Run(workerCtx)
	}()
	t.Cleanup(func() { stopWorker(); <-workerDone })
	waitDirectoryCondition(t, "整理工作者等待尚未执行的升级扫描", func() bool {
		return worker.State() == "waiting_for_scan"
	})
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM scan_runs WHERE status='running' AND upgrade_pending", 1)

	result, err := s.StartScan(ctx, StartOptions{Mode: ScanModeIncremental, Trigger: ScanTriggerUpgrade})
	directoryOK(t, err)
	if !result.Started {
		t.Fatalf("未开始升级扫描：%+v", result)
	}
	waitDirectoryScan(t, s, result.Scan.ID, "succeeded")
	proceed <- time.Now()
	select {
	case <-passedScanGate:
	case <-time.After(10 * time.Second):
		t.Fatalf("升级扫描已完成，整理工作者仍为 %q", worker.State())
	}
}
