// Package library 拥有目录与扫描能力：登记目录路径校验、只读来源发现、扫描运行与取消、把观察交给 catalog 暂存、
// 诊断、中断恢复与仅在完整成功后才执行的 missing 对账。它不含 HTTP，也从不写音乐库。
package library

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"maps"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/library/parser"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/unicode/norm"
)

type registeredRoot struct {
	state              *rootDirectoryScan
	published          *publishedUpload
	revision           int64
	baseline, lastPoll sql.NullTime
	interval           int
	directories        []string
	ID, Path           string
	Exclusions         []string
	filter             scanFilter
}

type scanExecutor interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type uncancelableScanExecutor struct{ scanExecutor }

// 扫描取消在短事务之间生效。事务中的 SQL 共用独立上下文，以保住持有扫描协调锁的连接。
func withScanTransaction(ctx context.Context, work func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := work(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	return ctx.Err()
}

func (executor uncancelableScanExecutor) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return executor.scanExecutor.ExecContext(context.WithoutCancel(ctx), query, args...)
}

func (executor uncancelableScanExecutor) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return executor.scanExecutor.QueryContext(context.WithoutCancel(ctx), query, args...)
}

func (executor uncancelableScanExecutor) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return executor.scanExecutor.QueryRowContext(context.WithoutCancel(ctx), query, args...)
}

type trackSourceIdentity struct {
	RootID       string
	RelativePath string
}

func createTrackSourceIdentity(rootID, relativePath string) (trackSourceIdentity, error) {
	rawPath := strings.ReplaceAll(strings.TrimSpace(relativePath), "\\", "/")
	cleanedPath := pathpkg.Clean(rawPath)
	if rootID == "" || cleanedPath == "." || strings.IndexByte(rawPath, 0) >= 0 || strings.HasPrefix(rawPath, "/") || strings.HasPrefix(rawPath, "//") || len(rawPath) >= 2 && rawPath[1] == ':' || cleanedPath == ".." || strings.HasPrefix(cleanedPath, "../") {
		return trackSourceIdentity{}, fmt.Errorf("invalid source relative path")
	}
	return trackSourceIdentity{RootID: rootID, RelativePath: cleanedPath}, nil
}

type scanOutcome struct {
	Complete bool
	Canceled bool
	Failed   bool
}

const scanFinalizeTimeout = 120 * time.Minute

var errArtworkSource = errors.New("artwork source failure")
var errArtworkBinding = errors.New("artwork binding failure")
var errStagingCleanup = errors.New("staging cleanup failure")

func terminalScanStatus(outcome scanOutcome) string {
	if outcome.Canceled {
		return "canceled"
	}
	if outcome.Failed {
		return "failed"
	}
	if !outcome.Complete {
		return "incomplete"
	}
	return "succeeded"
}

func scanStatusAllowsMissingReconciliation(status string) bool {
	return status == "succeeded"
}

func (service *Service) runScan(scanID string, execution *scanExecution, mode string, targets scanTargets) {
	scanContext, cancel := context.WithCancel(service.scanContext)
	pollDone := make(chan struct{})
	stopReason := make(chan error, 1)
	go service.pollScanCancellation(scanContext, scanID, cancel, pollDone, stopReason)
	defer func() {
		cancel()
		<-pollDone
		if err := execution.close(context.Background()); err != nil {
			service.logger.Error("scan coordination release failed", "event", "library.scan.coordination_failed", "scan_run_id", scanID, "error", err)
		}
		service.scanMutex.Lock()
		if service.runningScan == scanID {
			service.runningScan = ""
		}
		service.scanMutex.Unlock()
		wakeWatch(service.watch.refresh)
	}()
	if err := withStagingCleanup(execution.connection, service.stagingCleanupBudget, clearTerminalStaging); err != nil {
		service.logger.Warn("终态扫描遗留暂存清理失败", "event", "library.scan.staging_cleanup_failed", "module", "library", "scan_run_id", scanID, "error", err)
	}
	executor := uncancelableScanExecutor{scanExecutor: execution.connection}
	options := StartOptions{Mode: mode}
	if service.fileIDKeys != nil {
		options.fileIDKeys = service.fileIDKeys()
	}
	roots, loadError := service.loadRegisteredRoots(scanContext, executor)
	if loadError == nil {
		roots, loadError = scopedRoots(scanContext, executor, roots, targets)
	}
	outcome := scanOutcome{Complete: loadError == nil, Failed: loadError != nil}
	if loadError != nil {
		roots = nil
	}
	feedback := newScanFeedback(service, executor, scanID, roots)
	if loadError == nil && !service.countScanRoots(scanContext, executor, scanID, roots, feedback) {
		outcome.Complete = false
	}
	if loadError == nil && scanContext.Err() == nil {
		loadError = prepareDirectoryTargets(scanContext, executor, scanID, roots, options, feedback)
		if loadError != nil {
			outcome.Complete = false
			outcome.Failed = true
			roots = nil
		}
	}
	rootIDs := make([]string, 0, len(roots))
	for index, root := range roots {
		if scanContext.Err() != nil {
			outcome.Complete = false
			break
		}
		if root.directories == nil || len(root.directories) != 0 || root.published != nil {
			rootIDs = append(rootIDs, root.ID)
		}
		feedback.selectRoot(index, root)
		feedback.weight = feedback.counts[index].files
		if feedback.progress.FilesTotal != nil && *feedback.progress.FilesTotal == 0 {
			feedback.weight = 1
		}
		feedback.phase(scanContext, "reading_tags", feedback.counts[index].files)
		if rootError := service.scanRootWithOptions(scanContext, execution.connection, scanID, root, options, feedback); rootError != nil {
			outcome.Complete = false
			service.logger.Error("scan root incomplete", "event", "library.scan.root_incomplete", "scan_run_id", scanID, "root_id", root.ID, "error", rootError)
			if errors.Is(rootError, errStagingCleanup) {
				break
			}
		} else if root.wholeRequest() {
			feedback.completedWholeRoots = append(feedback.completedWholeRoots, root)
		}
		if scanContext.Err() == nil {
			feedback.fraction(1, 1)
			feedback.base += feedback.weight
			feedback.flush(scanContext, true)
		}
	}
	if scanContext.Err() != nil {
		outcome.Complete = false
		outcome.Failed = false
		select {
		case err := <-stopReason:
			if errors.Is(err, errScanCancellationRequested) {
				outcome.Canceled = true
			} else {
				service.logger.Error("scan cancellation polling failed", "event", "library.scan.coordination_failed", "scan_run_id", scanID, "error", err)
			}
		default:
			// 应用停机只表示本次扫描未完成；只有观察到持久化取消请求才写入 canceled。
		}
	}
	if loadError != nil {
		if diagnosticError := service.recordDiagnosticWith(context.Background(), execution.connection, scanID, "", "database_error", "无法读取已注册目录"); diagnosticError != nil {
			outcome.Failed = true
		}
	}
	finalizeTimeout := service.scanFinalizeTimeout
	if finalizeTimeout == 0 {
		finalizeTimeout = scanFinalizeTimeout
	}
	finalizeContext, finalizeCancel := context.WithTimeout(context.Background(), finalizeTimeout)
	defer finalizeCancel()
	if scanContext.Err() == nil && outcome.Complete {
		feedback.progress.Phase = "saving"
		feedback.progress.Unit = "scopes"
		feedback.progress.PercentBP = 9900
		feedback.root.Index = nil
		feedback.root.ID = nil
		feedback.root.Name = nil
	}
	feedback.logProgressError(feedback.writeProgress(finalizeContext))
	status, updateError := service.finalizeScan(finalizeContext, execution.connection, scanID, rootIDs, outcome, feedback)
	if updateError != nil {
		service.logger.Error("scan terminal status persistence failed", "event", "library.scan.terminal_write_failed", "scan_run_id", scanID, "error", updateError)
		recovered, err := service.persistScanInterruption(scanID, "finalize_failed", false)
		if err != nil {
			service.logger.Error("scan finalization recovery failed", "event", "library.scan.finalize_recovery_failed", "scan_run_id", scanID, "error", err)
			return
		}
		if recovered {
			service.logger.Info("scan recovered after finalization failure", "event", "library.scan.finalize_recovered", "scan_run_id", scanID, "outcome", "incomplete")
		} else {
			service.logger.Info("scan finalization recovery skipped because the scan is no longer running", "event", "library.scan.finalize_recovery_skipped", "scan_run_id", scanID)
		}
		return
	}
	service.logger.Info("scan completed", "event", "library.scan.completed", "scan_run_id", scanID, "outcome", status)
}

var errScanCancellationRequested = errors.New("scan cancellation requested")

func (service *Service) pollScanCancellation(ctx context.Context, scanID string, cancel context.CancelFunc, done chan<- struct{}, stopReason chan<- error) {
	defer close(done)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			var requested bool
			err := service.database.QueryRowContext(ctx, "SELECT cancel_requested_at IS NOT NULL FROM scan_runs WHERE id=$1::uuid AND status='running'", scanID).Scan(&requested)
			if errors.Is(err, sql.ErrNoRows) {
				stopReason <- errors.New("active scan row disappeared")
				cancel()
				return
			}
			if err != nil {
				stopReason <- err
				cancel()
				return
			}
			if requested {
				stopReason <- errScanCancellationRequested
				cancel()
				return
			}
		}
	}
}

func (service *Service) finalizeScan(ctx context.Context, connection *sql.Conn, scanID string, rootIDs []string, outcome scanOutcome, feedbacks ...*scanFeedback) (string, error) {
	transaction, err := connection.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer transaction.Rollback()
	if err := ingest.LockProjectionWrites(ctx, transaction); err != nil {
		return "", err
	}
	var existingStatus string
	var cancelRequestedAt sql.NullTime
	if err := transaction.QueryRowContext(ctx, "SELECT status,cancel_requested_at FROM scan_runs WHERE id=$1::uuid FOR UPDATE", scanID).Scan(&existingStatus, &cancelRequestedAt); err != nil {
		return "", err
	}
	if existingStatus != "running" {
		return existingStatus, transaction.Commit()
	}
	status := terminalScanStatus(outcome)
	if cancelRequestedAt.Valid {
		status = "canceled"
	}
	feedback := feedbackArg(feedbacks)
	if scanStatusAllowsMissingReconciliation(status) && len(rootIDs) > 0 {
		var changes *ingest.ScanFeedback
		if feedback != nil {
			changes = feedback.changes
		}
		var directories []byte
		if feedback != nil {
			directories = feedback.coverage.json()
		}
		if err := ingest.MarkMissingInDirectories(ctx, transaction, scanID, rootIDs, directories, changes); err != nil {
			return "", err
		}
	}
	if err := finishCurationObservation(ctx, transaction, scanID, rootIDs, feedback, status == "succeeded"); err != nil {
		return "", err
	}
	var errorMessage any
	if status == "failed" {
		errorMessage = "scan_failed"
	} else if status == "incomplete" {
		errorMessage = "scan_incomplete"
	}
	if feedback != nil && (status == "succeeded" || status == "incomplete") {
		for _, root := range feedback.completedWholeRoots {
			// 其他根失败时仍可重探已有基线的根。首次监听只在整次成功后开启。
			if status == "incomplete" && !root.baseline.Valid {
				continue
			}
			if _, err := transaction.ExecContext(ctx, `UPDATE library_roots SET watch_baseline_at=now() WHERE id=$1 AND revision=$2 AND status='active'`, root.ID, root.revision); err != nil {
				return "", err
			}
			if status == "succeeded" {
				if err := root.publishDirectories(ctx, transaction, scanID); err != nil {
					return "", err
				}
			}
		}
	}
	if status == "succeeded" {
		if _, err := transaction.ExecContext(ctx, `UPDATE scan_schedule SET parser_version=$2,grouping_version=$3 WHERE id=1
		 AND EXISTS (SELECT FROM scan_runs WHERE id=$1 AND whole_library)`, scanID, parser.CommonVersion, ingest.GroupingVersion); err != nil {
			return "", err
		}
	}
	if err := finalizeScanFeedback(ctx, transaction, scanID, status, errorMessage, feedback); err != nil {
		return "", err
	}
	if err := transaction.Commit(); err != nil {
		return "", err
	}
	return status, nil
}

func (service *Service) loadRegisteredRoots(context context.Context, executor scanExecutor) ([]registeredRoot, error) {
	rows, err := executor.QueryContext(context, `SELECT r.id::text,r.path,r.revision,r.watch_baseline_at,r.last_poll_started_at,r.poll_interval_minutes,to_json(COALESCE(array_agg(e.relative_path ORDER BY e.relative_path COLLATE "C") FILTER (WHERE e.relative_path IS NOT NULL),ARRAY[]::text[]))
 FROM library_roots r LEFT JOIN library_root_exclusions e ON e.root_id=r.id
 WHERE r.status='active' GROUP BY r.id ORDER BY r.path,r.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	roots := []registeredRoot{}
	for rows.Next() {
		var root registeredRoot
		var exclusions []byte
		if err := rows.Scan(&root.ID, &root.Path, &root.revision, &root.baseline, &root.lastPoll, &root.interval, &exclusions); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(exclusions, &root.Exclusions); err != nil {
			return nil, err
		}
		root.filter = newScanFilter(root.Exclusions)
		roots = append(roots, root)
	}
	return roots, rows.Err()
}

func (service *Service) scanRoot(ctx context.Context, executor scanExecutor, scanID string, root registeredRoot, feedbacks ...*scanFeedback) error {
	return service.scanRootWithOptions(ctx, executor, scanID, root, StartOptions{Mode: ScanModeIncremental}, feedbacks...)
}

func (service *Service) scanRootWithOptions(ctx context.Context, connection scanExecutor, scanID string, root registeredRoot, options StartOptions, feedbacks ...*scanFeedback) (returnError error) {
	executor := uncancelableScanExecutor{connection}
	stats := &incrementalStats{}
	defer service.logIncrementalSummary(scanID, root.ID, options.Mode, stats)
	cache := &parseCache{service: service, executor: executor, scanID: scanID, rootID: root.ID, mode: options.Mode, stats: stats, fileIDKeys: options.fileIDKeys}
	feedback := feedbackArg(feedbacks)
	// 遍历前必须清理同一扫描重试留下的旧行，否则旧 observation 会混入本次候选。
	if err := ingest.ClearStagedObservations(ctx, executor, scanID, root.ID); err != nil {
		cleanupError := fmt.Errorf("%w: %w", errStagingCleanup, err)
		if diagnosticError := service.recordDiagnosticWith(ctx, executor, scanID, "", "staging_write_failure", "无法清理扫描暂存观察"); diagnosticError != nil {
			cleanupError = errors.Join(cleanupError, fmt.Errorf("record staging cleanup diagnostic: %w", diagnosticError))
		}
		return cleanupError
	}
	defer func() {
		cleanupError := withStagingCleanup(connection, service.stagingCleanupBudget, func(ctx context.Context, tx stagingCleanupTx) error {
			return ingest.ClearStagedObservations(ctx, tx, scanID, root.ID)
		})
		if cleanupError == nil {
			return
		}
		cleanupError = fmt.Errorf("%w: %w", errStagingCleanup, cleanupError)
		if diagnosticError := service.recordDiagnosticWith(ctx, executor, scanID, "", "staging_write_failure", "无法清理扫描暂存观察"); diagnosticError != nil {
			cleanupError = errors.Join(cleanupError, fmt.Errorf("record staging cleanup diagnostic: %w", diagnosticError))
		}
		returnError = errors.Join(returnError, cleanupError)
	}()
	if !registeredRootAvailable(root.Path) {
		if diagnosticError := service.recordDiagnosticWith(ctx, executor, scanID, "", "root_unavailable", "注册目录当前不可用"); diagnosticError != nil {
			return fmt.Errorf("record unavailable root diagnostic: %w", diagnosticError)
		}
		return errors.New("root unavailable")
	}
	if root.state != nil && root.directories != nil && len(root.directories) == 0 {
		return service.checkEmptyRoot(ctx, executor, scanID, root, &scanPipeline{})
	}
	complete := feedback == nil || feedback.counts[feedback.current].complete
	var processingError error
	processingErrorCount := 0
	captureProcessingError := func(err error) {
		if err != nil && processingErrorCount < 8 {
			processingError = errors.Join(processingError, err)
			processingErrorCount++
		}
	}
	filter := root.filter
	if filter.exclusions == nil {
		filter = newScanFilter(root.Exclusions)
	}
	pipeline := newScanPipeline(ctx, service, executor, scanID, root, cache, feedback, func(err error) {
		complete = false
		captureProcessingError(err)
	})
	defer pipeline.scheduleWaitingFiles()
	defer pipeline.pool.Close()
	var lyricsIndex sidecarLyricsIndex
	err := root.walkScan(ctx, executor, scanID, feedback, func(path string, entry fs.DirEntry, walkError error) error {
		if err := ctx.Err(); err != nil {
			complete = false
			return err
		}
		relative := safeRelativePath(root.Path, path)
		slot := scanSlot{relative: relative, observedSize: -1}
		held := func(kind, message, heldKind string) error {
			slot.diagnostics = []scanDiagnostic{{kind, message}}
			slot.heldKind = heldKind
			return pipeline.submit(slot)
		}
		if walkError != nil {
			if path == root.Path {
				slot.diagnostics = []scanDiagnostic{{"root_unavailable", "注册目录当前不可用"}}
				slot.terminalError = errors.New("root unavailable during traversal")
				return pipeline.submit(slot)
			}
			slot.walkError = true
			if entry != nil && entry.IsDir() {
				return held("walk_error", "文件夹读不了", ingest.HeldDirectory)
			}
			return held("permission_error", "无法读取文件", ingest.HeldFile)
		}
		if entry.IsDir() {
			// 注册根自身不参与过滤。
			if relative == "" {
				cache.enterDirectory(ctx, relative)
				return nil
			}
			if filter.skipDir(relative, entry.Name()) {
				_, slot.excluded = filter.exclusions[relative]
				if err := pipeline.submit(slot); err != nil {
					return err
				}
				return fs.SkipDir
			}
			cache.enterDirectory(ctx, relative)
			return nil
		}
		if filter.skipFile(entry.Name()) {
			return nil
		}
		extension := strings.ToLower(filepath.Ext(path))
		if extension != ".cue" && !isScannableAudio(extension) {
			return nil
		}
		slot.seen, slot.processed = true, true
		cache.enterDirectory(ctx, ingest.DirectoryOf(relative))
		heldKind := ingest.HeldFile
		if extension == ".cue" {
			heldKind = ingest.HeldCueSheet
		}
		if entry.Type()&os.ModeSymlink != 0 {
			target, targetError := filepath.EvalSymlinks(path)
			if targetError != nil || !isWithin(root.Path, target) {
				return held("broken_or_escaped_link", "文件链接目标不可安全读取", heldKind)
			}
		}
		fileInfo, statError := os.Stat(path)
		if statError != nil {
			return held("permission_error", "无法读取文件", heldKind)
		}
		if !fileInfo.Mode().IsRegular() {
			return held("non_regular_file", "音频来源不是普通文件", heldKind)
		}
		slot.observedSize = fileInfo.Size()
		if extension == ".cue" {
			feedback.observeFile(root.ID, relative, fileInfo.Size(), false, false)
			slot, err := pipeline.prepareCue(slot, path)
			if err != nil {
				return err
			}
			return pipeline.submit(slot)
		}
		audio, err := pipeline.prepareAudio(path, relative, fileInfo)
		if err != nil {
			return err
		}
		if audio.waitUntil.IsZero() {
			audio.externalLyrics = lyricsIndex.read(root.Path, path, filter)
		}
		slot.audio = []scanAudio{audio}
		return pipeline.submit(slot)
	})
	if err == nil {
		err = pipeline.pool.Drain()
	} else {
		pipeline.pool.Close()
	}
	if ctx.Err() == nil {
		cache.flushSeen(ctx)
	}
	if err != nil {
		complete = false
		captureProcessingError(err)
	}
	if ctx.Err() == nil && err == nil {
		if feedback != nil {
			if feedback.progress.Completed != feedback.counts[feedback.current].files {
				feedback.progress.FilesChanged = true
			}
			feedback.phase(ctx, "organizing", 1)
		}
		if !registeredRootAvailable(root.Path) {
			return errors.Join(errors.New("root unavailable before organizing"), service.recordDiagnosticWith(ctx, executor, scanID, "", "root_unavailable", "注册目录当前不可用"))
		}
		if err := service.checkEmptyRoot(ctx, executor, scanID, root, pipeline); err != nil {
			return err
		}
		if root.wholeRequest() && !pipeline.walkErrorSeen {
			cache.cleanup(ctx, root.directories)
		}
		if alignErr := ingest.AlignCueStagingScopes(ctx, executor, scanID, root.ID); alignErr != nil {
			complete = false
			captureProcessingError(alignErr)
			if diagnosticError := service.recordDiagnosticWith(ctx, executor, scanID, "", "staging_write_failure", "无法对齐 CUE 父来源"); diagnosticError != nil {
				captureProcessingError(diagnosticError)
			}
		}
		feedback.organizingProgress(ctx, 1, organizingSteps)
		if markErr := ingest.AlignDiscStagingScopes(ctx, executor, scanID, root.ID); markErr != nil {
			complete = false
			captureProcessingError(markErr)
			if diagnosticError := service.recordDiagnosticWith(ctx, executor, scanID, "", "staging_write_failure", "无法对齐碟父目录范围"); diagnosticError != nil {
				captureProcessingError(diagnosticError)
			}
		}
		feedback.organizingProgress(ctx, 2, organizingSteps)
		if complete {
			if err := ingest.AlignModelStagingScopes(ctx, executor, scanID, root.ID); err != nil {
				complete = false
				captureProcessingError(err)
			}
		}
		feedback.organizingProgress(ctx, organizingAlignmentSteps, organizingSteps)
		if len(pipeline.incompleteDirs) > 0 {
			// 与目录补扫共用多碟、CUE 和已有分组的范围，避免只保存半张专辑。
			dirs, err := root.expandDirectories(ctx, executor, scanTarget{directories: slices.Collect(maps.Keys(pipeline.incompleteDirs))})
			if err == nil {
				err = ingest.HoldIncompleteDirectories(ctx, executor, scanID, root.ID, dirs)
			}
			if err != nil {
				return errors.Join(err, pipeline.diagnose("", "staging_write_failure", "无法暂缓不完整文件所在目录"))
			}
		}
		// 先规划曲目身份（遍历已经结束，complete 即遍历证据是否完整）；规划失败时暂存行没有完整的规划，不能写入。
		planned, planProblem := service.planRootIdentities(ctx, executor, scanID, root, complete, options.Mode, feedback)
		if planProblem != nil {
			complete = false
			captureProcessingError(planProblem)
		}
		// 读取失败的来源已登记保住；有效候选仍按原规划写入，基础设施失败仍禁止负向对账。
		if feedback != nil && ctx.Err() == nil {
			feedback.progress.Completed = 1
			feedback.fraction(4, 5)
			feedback.flush(ctx, true)
		}
		if planned {
			if !registeredRootAvailable(root.Path) {
				return errors.Join(errors.New("root unavailable before saving"), service.recordDiagnosticWith(ctx, executor, scanID, "", "root_unavailable", "注册目录当前不可用"))
			}
			if feedback != nil {
				total, countErr := ingest.CountPlannedScopes(ctx, executor, scanID, root.ID)
				if countErr != nil {
					// scope 总数仅服务进度；未知时冻结快照，不能跳过目录保存或污染报告健康。
					feedback.progressUnavailable = true
					if service.logger != nil {
						service.logger.Warn("扫描保存进度总数读取失败", "event", "library.scan.progress_count_failed", "scan_run_id", scanID)
					}
				} else {
					feedback.phase(ctx, "saving", total)
				}
			}
			if evidenceErr := service.persistStagedCandidatesWithOptions(ctx, executor, scanID, root, options, stats, feedback); evidenceErr != nil {
				complete = false
				captureProcessingError(evidenceErr)
				kind, message := candidatePersistenceDiagnostic(evidenceErr)
				if diagnosticError := service.recordDiagnosticWith(ctx, executor, scanID, "", kind, message); diagnosticError != nil {
					captureProcessingError(diagnosticError)
				}
			}
			feedback.checkHeldFiles(root)
			if root.wholeRequest() && !pipeline.walkErrorSeen && ctx.Err() == nil {
				if err := ingest.CleanupCandidateStates(ctx, executor, scanID, root.ID, root.directories); err != nil {
					service.warnCandidateState(scanID, root.ID, "cleanup")
				}
			}
			if ctx.Err() == nil {
				if _, err := ingest.TouchHeldSources(ctx, executor, scanID, root.ID); err != nil {
					complete = false
					captureProcessingError(err)
					captureProcessingError(service.recordDiagnosticWith(ctx, executor, scanID, "", "catalog_write_failure", "无法更新保住来源的观察时间"))
				}
			}
			if ctx.Err() == nil {
				transferErr := withScanTransaction(ctx, func(txCtx context.Context) error {
					return service.transferEmptiedAlbumFavorites(txCtx, executor, scanID, root.ID)
				})
				if transferErr != nil && !errors.Is(transferErr, context.Canceled) && service.logger != nil {
					service.logger.Warn("扫描专辑收藏转移失败", "event", "library.scan.favorite_transfer_failed", "module", "library", "scan_run_id", scanID)
				}
			}
		}
	}
	if ctx.Err() != nil {
		complete = false
		captureProcessingError(ctx.Err())
	}
	if !complete {
		return errors.Join(errors.New("incomplete root"), processingError)
	}
	root.excludeUnstableDirectories(pipeline, feedback)
	return nil
}

// CUE 父文件缺失或没有 INDEX 是确定且不阻断其它来源的观察：跳过不可用虚拟轨，
// unsafe/unchecked 则保住该 sheet 的已有虚拟轨，但不阻断其它来源对账。
func cueReferenceNeedsHold(status string) bool {
	return status != "present" && status != "missing"
}

func cueTrackCanBeStaged(track parser.CueTrack) bool {
	return track.ReferenceStatus == "present" && track.IndexPresent
}

func buildPhysicalSourceObservation(observation parser.AudioObservation, relativePath string, fileIDKeys ...string) ingest.SourceObservation {
	// 播放按既有 MP3 物理格式键分派，标签版本记在逐字段观察。
	sourceKind := observation.SourceKind
	if sourceKind == "mp3_id3v1" {
		sourceKind = "mp3_id3v2"
	}
	albumTypes, _ := catalog.NormalizeAlbumTypes(observation.AlbumTypeTags)
	return ingest.SourceObservation{
		Format: observation.Format, ScanTags: observation.ScanTags,
		RelativePath: relativePath, Directory: ingest.DirectoryOf(relativePath),
		Title: observation.Title, Album: observation.Album,
		Artist: observation.Artist, AlbumArtist: observation.AlbumArtist,
		SourceType: observation.SourceType, MediaType: observation.MediaType, MediumTitle: observation.MediumTitle,
		Country: observation.Country, Status: observation.Status, Language: observation.Language, Script: observation.Script,
		AlbumTypes: albumTypes, Genres: append([]string(nil), observation.Genres...),
		Identifiers: observation.Identifiers, FileIDs: observation.FileIDs, CatalogNumber: observation.Catalog,
		Work: observation.Work, MovementName: observation.MovementName, MovementNumber: observation.MovementNumber,
		Edition: observation.Edition, Label: observation.Label, Barcode: observation.Barcode, Year: observation.Year,
		TrackNumber: observation.TrackNumber, DiscNumber: observation.DiscNumber, VinylSide: observation.VinylSide,
		SourceKind: sourceKind, LegacyText: observation.LegacyText,
		InferredFields: observation.InferredFields, FieldSources: observationFieldSources(observation),
		DurationSeconds: observation.DurationSeconds, Codec: observation.Codec, Compilation: observation.Compilation,
		BitDepth: observation.BitDepth, SampleRate: observation.SampleRate, Channels: observation.Channels, Bitrate: observation.Bitrate,
		Artwork: observation.Artwork, ArtworkMIME: observation.ArtworkMIME, ArtworkRelativePath: relativePath,
		ParserVersion:     parser.CacheVersion(observation.Format, fileIDKeys...),
		Credits:           append([]metadata.Credit(nil), observation.Credits...),
		ArtistTagEvidence: append([]metadata.ArtistTagEvidence(nil), observation.ArtistTagEvidence...),
		Lyrics:            observation.Lyrics, LyricsSource: observation.LyricsSource, ContentFingerprint: observation.ContentFingerprint,
	}
}

// isCueCatalogBarcode 校验 UPC-A 或 EAN-13。保留条码的前导零。
func isCueCatalogBarcode(value string) bool {
	if len(value) != 12 && len(value) != 13 {
		return false
	}
	sum, weight := 0, 1
	for index := len(value) - 1; index >= 0; index-- {
		digit := value[index]
		if digit < '0' || digit > '9' {
			return false
		}
		sum += int(digit-'0') * weight
		weight = 4 - weight
	}
	return sum%10 == 0
}

func buildCueVirtualObservation(parent parser.AudioObservation, document parser.CueDocument, cue parser.CueTrack, sheetRelativePath string, fileIDKeys ...string) ingest.SourceObservation {
	observation := parent
	observation.InferredFields = cloneBoolMap(parent.InferredFields)
	observation.SourceKind = "cue_virtual"
	observation.TrackNumber = cue.Number
	fieldSources := observationFieldSources(parent)
	if sheetTitle := firstNonEmpty(cue.SheetTitle, document.Title); sheetTitle != "" {
		observation.Album = sheetTitle
		delete(observation.InferredFields, "album")
		fieldSources["album"] = "cue_sheet"
	}
	if sheetArtist := firstNonEmpty(cue.SheetArtist, document.Artist); sheetArtist != "" {
		observation.AlbumArtist = sheetArtist
		fieldSources["album_artist"] = "cue_sheet"
	}
	genres := metadata.SplitGenres(cue.Genre)
	if len(genres) == 0 {
		genres = metadata.SplitGenres(document.Genre)
	}
	if len(genres) > 0 {
		observation.Genres = genres
		fieldSources["genre"] = "cue_sheet"
	}
	observation.ISRC = cue.ISRC
	if catalog := firstNonEmpty(cue.Catalog, document.Catalog); strings.Trim(catalog, "0") != "" {
		if isCueCatalogBarcode(catalog) {
			observation.Barcode = catalog
			delete(observation.InferredFields, "barcode")
			fieldSources["barcode"] = "cue_sheet"
		} else {
			observation.Catalog = catalog
			delete(observation.InferredFields, "catalog_number")
			fieldSources["catalog_number"] = "cue_sheet"
		}
	}
	if cue.ISRC != "" {
		fieldSources["isrc"] = "cue_track"
	}
	if parsedYear := parser.ParseYear(firstNonEmpty(cue.Date, document.Date)); parsedYear > 0 {
		observation.Year = parsedYear
		fieldSources["year"] = "cue_sheet"
	}
	if cue.DurationSeconds > 0 {
		observation.DurationSeconds = cue.DurationSeconds
	}
	if cue.Title != "" {
		observation.Title = cue.Title
		delete(observation.InferredFields, "title")
		fieldSources["title"] = "cue_track"
	}
	if cueArtist := firstNonEmpty(cue.Artist, cue.SheetArtist, document.Artist); cueArtist != "" {
		observation.Artist = cueArtist
		delete(observation.InferredFields, "artist")
		fieldSources["artist"] = "cue_sheet"
		if cue.PerformerPresent {
			fieldSources["artist"] = "cue_track"
		}
	}
	delete(observation.InferredFields, "track_number")
	fieldSources["track_number"] = "cue_track"

	observation.LegacyText = maps.Clone(parent.LegacyText)
	for field := range observation.LegacyText {
		if fieldSources[field] != "garbled" {
			delete(observation.LegacyText, field)
		}
	}
	if parent.ScanTags != nil && len(parent.ScanTags.LegacyArtistParts) > 0 {
		tags := *parent.ScanTags
		tags.LegacyArtistParts = maps.Clone(tags.LegacyArtistParts)
		for field := range tags.LegacyArtistParts {
			if fieldSources[field] != "garbled" {
				delete(tags.LegacyArtistParts, field)
			}
		}
		observation.ScanTags = &tags
	}
	referencedIdentity := ingest.NormalizedPath(cue.ReferencedFile)
	parentRelative := ingest.NormalizedPath(filepath.ToSlash(filepath.Join(filepath.Dir(sheetRelativePath), referencedIdentity)))
	virtualPath := sheetRelativePath + "#track-" + strconv.Itoa(cue.Number) + "@" + parentRelative + "#index-" + strconv.Itoa(cue.IndexFrames)
	var identifiers []metadata.Identifier
	for _, id := range parent.Identifiers {
		switch id.Kind {
		case metadata.IdentifierMBRelease, metadata.IdentifierMBReleaseGroup, metadata.IdentifierMBAlbumArtist, metadata.IdentifierMBDisc:
			identifiers = append(identifiers, id)
		}
	}
	albumTypes, _ := catalog.NormalizeAlbumTypes(observation.AlbumTypeTags)
	evidence := cueArtistTagEvidence(parent, document, cue, fieldSources)
	if !observation.InferredFields["title"] {
		observation.ScanTags = observation.ScanTags.WithTitleFeaturedArtist(observation.Title, observation.Artist, evidence)
	}
	return ingest.SourceObservation{
		Format: observation.Format, ScanTags: observation.ScanTags,
		LegacyText:            observation.LegacyText,
		Identifiers:           identifiers,
		FileIDs:               parent.FileIDs,
		RelativePath:          virtualPath,
		Directory:             ingest.DirectoryOf(sheetRelativePath),
		Title:                 observation.Title,
		Album:                 observation.Album,
		AlbumArtist:           observation.AlbumArtist,
		Artist:                observation.Artist,
		SourceType:            observation.SourceType,
		MediaType:             observation.MediaType,
		Country:               observation.Country,
		Status:                observation.Status,
		Language:              observation.Language,
		Script:                observation.Script,
		MediumTitle:           observation.MediumTitle,
		AlbumTypes:            albumTypes,
		Genres:                append([]string(nil), observation.Genres...),
		CatalogNumber:         observation.Catalog,
		Work:                  observation.Work,
		MovementName:          observation.MovementName,
		MovementNumber:        observation.MovementNumber,
		Edition:               observation.Edition,
		Label:                 observation.Label,
		Barcode:               observation.Barcode,
		Year:                  observation.Year,
		TrackNumber:           observation.TrackNumber,
		DiscNumber:            observation.DiscNumber,
		SourceKind:            observation.SourceKind,
		InferredFields:        observation.InferredFields,
		FieldSources:          fieldSources,
		DurationSeconds:       observation.DurationSeconds,
		Codec:                 observation.Codec,
		BitDepth:              observation.BitDepth,
		SampleRate:            observation.SampleRate,
		Channels:              observation.Channels,
		Bitrate:               observation.Bitrate,
		CueSheetPath:          sheetRelativePath,
		CueParentRelativePath: parentRelative,
		CueReferencedFile:     parentRelative,
		CueIndexFrames:        cue.IndexFrames,
		CueIndexPresent:       cue.IndexPresent,
		CueEndFrames:          cue.EndFrames,
		CueEndPresent:         cue.EndPresent,
		CueISRC:               cue.ISRC,
		Artwork:               parent.Artwork,
		ArtworkMIME:           parent.ArtworkMIME,
		ArtworkRelativePath:   parentRelative,
		ParserVersion:         parser.CacheVersion(parent.Format, fileIDKeys...),
		ContentFingerprint:    parent.ContentFingerprint,
		ArtistTagEvidence:     evidence,
	}
}

// cueArtistTagEvidence 只把实际用于虚拟轨署名的来源带入；被 CUE 覆盖的父标签不冒充本轨证据。
func cueArtistTagEvidence(parent parser.AudioObservation, document parser.CueDocument, cue parser.CueTrack, sources map[string]string) []metadata.ArtistTagEvidence {
	var evidence []metadata.ArtistTagEvidence
	for _, entry := range parent.ArtistTagEvidence {
		if entry.Role == "track_artist" && sources["artist"] != "cue_track" && sources["artist"] != "cue_sheet" ||
			entry.Role == "album_artist" && sources["album_artist"] != "cue_sheet" {
			evidence = append(evidence, entry)
		}
	}
	evidence = append(evidence, document.ArtistTagEvidence...)
	evidence = append(evidence, cue.ArtistTagEvidence...)
	if sources["artist"] == "cue_sheet" {
		for _, entry := range document.ArtistTagEvidence {
			entry.Role = "track_artist"
			evidence = append(evidence, entry)
		}
	}
	return evidence
}

func registeredRootAvailable(root string) bool {
	absolute, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return false
	}
	info, err := os.Lstat(absolute)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return false
	}
	real, err := filepath.EvalSymlinks(absolute)
	return err == nil && filepath.Clean(real) == absolute
}

func candidatePersistenceDiagnostic(err error) (string, string) {
	if errors.Is(err, errArtworkBinding) {
		return "artwork_failure", "封面处理失败"
	}
	return "catalog_write_failure", "无法保存整理证据"
}

const (
	maxRipLogHeaderBytes = 64 << 10
	maxRipLogDiagnostics = 20
)

// stageObservation 先校验并规范化观察里的相对路径与 CUE 引用（路径安全属于 library），再交给 catalog 写入暂存表。
func stageObservation(ctx context.Context, executor scanExecutor, scanID, rootID string, observation ingest.SourceObservation) error {
	if err := metadata.ValidateArtistTagEvidence(observation.ArtistTagEvidence); err != nil {
		return err
	}
	identity, err := createTrackSourceIdentity(rootID, observation.RelativePath)
	if err != nil {
		return err
	}
	observation.RelativePath = identity.RelativePath
	for _, reference := range []string{observation.CueSheetPath, observation.CueParentRelativePath, observation.ArtworkRelativePath} {
		if reference == "" {
			continue
		}
		if _, err := createTrackSourceIdentity(rootID, reference); err != nil {
			return fmt.Errorf("invalid staged CUE reference: %w", err)
		}
	}
	return ingest.StageObservation(ctx, executor, scanID, rootID, observation)
}

func (service *Service) persistStagedCandidates(ctx context.Context, executor scanExecutor, scanID string, root registeredRoot, stats *incrementalStats, feedbacks ...*scanFeedback) error {
	return service.persistStagedCandidatesWithOptions(ctx, executor, scanID, root, StartOptions{Mode: ScanModeIncremental}, stats, feedbacks...)
}

func (service *Service) persistStagedCandidatesWithOptions(ctx context.Context, executor scanExecutor, scanID string, root registeredRoot, options StartOptions, stats *incrementalStats, feedbacks ...*scanFeedback) error {
	feedback := feedbackArg(feedbacks)
	var firstErr error
	lastScope := ""
	for {
		scopePage := ingest.StagedScopes
		if feedback != nil {
			scopePage = ingest.PlannedStagedScopes
		}
		scopes, err := scopePage(ctx, executor, scanID, root.ID, lastScope)
		if err != nil {
			return err
		}
		if len(scopes) == 0 {
			break
		}
		for _, scope := range scopes {
			if err := ctx.Err(); err != nil {
				return err
			}
			observations, loadErr := ingest.LoadStagedScope(ctx, executor, scanID, root.ID, scope)
			if loadErr != nil {
				if firstErr == nil {
					firstErr = loadErr
				}
				feedback.scopeDone(ctx)
				continue
			}
			attachmentsByDir := map[string]attachmentDirectory{}
			candidates := ingest.OrganizeObservations(observations)
			versionBatches := map[string][]ingest.OrganizedCandidate{}
			for _, candidate := range candidates {
				if candidate.VersionGroup != "" {
					versionBatches[candidate.VersionGroup] = append(versionBatches[candidate.VersionGroup], candidate)
				}
			}
			groupIDs := map[string]string{}
			groupErrors := map[string]error{}
			for _, candidate := range candidates {
				versionGroup := candidate.VersionGroup
				if versionGroup != "" {
					if _, planned := groupIDs[versionGroup]; !planned && groupErrors[versionGroup] == nil {
						groupIDs[versionGroup], groupErrors[versionGroup] = ingest.PlannedVersionGroup(ctx, executor, scanID, root.ID, versionBatches[versionGroup])
					}
					if groupErr := groupErrors[versionGroup]; groupErr != nil {
						if firstErr == nil {
							firstErr = groupErr
						}
						continue
					}
					candidate.JoinGroupID = groupIDs[versionGroup]
				}
				feedback.checkCandidate(root, candidate)
				directory := candidateAttachments(root, candidate, attachmentsByDir)
				signature, signatureErr := signatureWithAttachments(root, candidate, directory)
				candidateKey := ingest.CandidateIdentity(root.ID, candidate.Anchor)
				if signatureErr == nil && options.Mode == ScanModeIncremental {
					trackIDs, unchanged, stateErr := ingest.CandidateUnchanged(ctx, executor, scanID, root.ID, candidateKey, signature)
					if stateErr != nil {
						service.warnCandidateState(scanID, root.ID, "read")
					} else if unchanged {
						if touchErr := ingest.TouchTracks(ctx, executor, trackIDs); touchErr != nil {
							if firstErr == nil {
								firstErr = touchErr
							}
						} else {
							stats.candidatesSkipped++
						}
						// 沿用候选的组已由 PlannedVersionGroup 提供；不进入写入与收藏转移记账。
						continue
					}
				}
				ripLogRefs, diagnostics := discoverCandidateRipLogEvidence(root, candidate)
				ingest.ApplyRipLogEvidence(&candidate, ripLogRefs)
				for _, diagnostic := range diagnostics {
					if diagnosticErr := service.recordDiagnosticWith(ctx, executor, scanID, diagnostic.RelativePath, diagnostic.Kind, diagnostic.Message); diagnosticErr != nil && firstErr == nil {
						firstErr = diagnosticErr
					}
				}
				attachments, attachmentErr := directory.read(root)
				if attachmentErr != nil {
					signatureErr = attachmentErr
					if diagErr := service.recordDiagnosticWith(ctx, executor, scanID, candidate.Anchor.Scope, "attachment_unreadable", "无法读取专辑附属文件"); diagErr != nil && firstErr == nil {
						firstErr = diagErr
					}
				}
				releaseID, persistErr := service.persistOneCandidate(ctx, executor, scanID, root, candidate, stats, attachments, feedback)
				if persistErr != nil && !errors.Is(persistErr, ingest.ErrSourceChanged) && firstErr == nil {
					firstErr = persistErr
				}
				if persistErr == nil && signatureErr == nil {
					if err := ingest.RecordCandidateState(ctx, executor, root.ID, candidateKey, releaseID, signature); err != nil {
						service.warnCandidateState(scanID, root.ID, "record")
					}
				}
				// 封面失败不撤销已提交的发行，后续版本仍须加入它的组。
				if versionGroup != "" && groupIDs[versionGroup] == "" && releaseID != "" {
					groupIDs[versionGroup], groupErrors[versionGroup] = ingest.ReleaseGroupOf(ctx, executor, releaseID)
					if groupErr := groupErrors[versionGroup]; groupErr != nil && firstErr == nil {
						firstErr = groupErr
					}
				}
			}
			feedback.scopeDone(ctx)
		}
		lastScope = scopes[len(scopes)-1]
	}
	return firstErr
}

func (service *Service) warnCandidateState(scanID, rootID, operation string) {
	if service.logger != nil {
		service.logger.Warn("候选状态不可用", "event", "library.scan.candidate_state_failed", "module", "library",
			"scan_run_id", scanID, "library_root_id", rootID, "operation", operation)
	}
}

type ripLogDiagnostic struct {
	RelativePath string
	Kind         string
	Message      string
}

func discoverCandidateRipLogEvidence(root registeredRoot, candidate ingest.OrganizedCandidate) ([]string, []ripLogDiagnostic) {
	directories := candidateSourceDirectories(candidate)
	references := make([]string, 0)
	diagnostics := make([]ripLogDiagnostic, 0)
	appendDiagnostic := func(relativePath, kind, message string) {
		if len(diagnostics) < maxRipLogDiagnostics {
			diagnostics = append(diagnostics, ripLogDiagnostic{RelativePath: relativePath, Kind: kind, Message: message})
		}
	}
	for _, directory := range directories {
		fullDirectory := root.Path
		if directory != "" {
			identity, err := createTrackSourceIdentity(root.ID, directory+"/.roomusic-directory")
			if err != nil {
				continue
			}
			fullDirectory = filepath.Join(root.Path, filepath.Dir(filepath.FromSlash(identity.RelativePath)))
		}
		info, err := os.Lstat(fullDirectory)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() || !isWithin(root.Path, fullDirectory) {
			continue
		}
		entries, err := os.ReadDir(fullDirectory)
		if err != nil {
			appendDiagnostic(directory, "rip_log_unreadable", "无法读取抓轨日志所在目录")
			continue
		}
		for _, entry := range entries {
			if len(references) == ingest.MaxGroupingEvidenceRefs {
				break
			}
			if !strings.EqualFold(filepath.Ext(entry.Name()), ".log") || entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			relativePath := ingest.NormalizedPath(filepath.ToSlash(filepath.Join(directory, entry.Name())))
			if _, err := createTrackSourceIdentity(root.ID, relativePath); err != nil {
				continue
			}
			logPath := filepath.Join(fullDirectory, entry.Name())
			logInfo, err := os.Lstat(logPath)
			if err != nil {
				appendDiagnostic(relativePath, "rip_log_unreadable", "无法读取抓轨日志")
				continue
			}
			if logInfo.Mode()&os.ModeSymlink != 0 || !logInfo.Mode().IsRegular() || !isWithin(root.Path, logPath) {
				continue
			}
			matched, err := hasExplicitRipLogSignature(logPath)
			if err != nil {
				appendDiagnostic(relativePath, "rip_log_unreadable", "无法读取抓轨日志")
				continue
			}
			if matched {
				references = append(references, relativePath)
			}
		}
	}
	return references, diagnostics
}

func candidateSourceDirectories(candidate ingest.OrganizedCandidate) []string {
	seen := map[string]bool{}
	directories := make([]string, 0)
	add := func(value string) {
		value = ingest.NormalizedPath(value)
		if seen[value] {
			return
		}
		seen[value] = true
		directories = append(directories, value)
	}
	add(candidate.Anchor.Scope)
	for _, tracks := range candidate.Mediums {
		for _, track := range tracks {
			directory := track.Observation.Directory
			if directory == "" {
				directory = ingest.DirectoryOf(track.Observation.RelativePath)
			}
			add(directory)
		}
	}
	sort.Strings(directories)
	return directories
}

func hasExplicitRipLogSignature(path string) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false, err
	}
	header, err := io.ReadAll(io.LimitReader(file, maxRipLogHeaderBytes))
	if err != nil {
		return false, err
	}
	if bytes.HasPrefix(header, []byte{0xff, 0xfe}) || bytes.HasPrefix(header, []byte{0xfe, 0xff}) {
		header, err = unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder().Bytes(header)
		if err != nil {
			return false, err
		}
	}
	header = bytes.ToLower(header)
	return bytes.Contains(header, []byte("exact audio copy")) || bytes.Contains(header, []byte("x lossless decoder")), nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func observationFieldSources(observation parser.AudioObservation) map[string]string {
	sources := map[string]string{}
	if observation.SourceKind == "mp3_id3v1" {
		for _, field := range []string{"title", "artist", "album", "year", "track_number", "genre"} {
			sources[field] = observation.SourceKind
		}
	}
	for field, inferred := range observation.InferredFields {
		if !inferred {
			continue
		}
		switch field {
		case "album":
			sources[field] = "folder_fallback"
		case "title":
			sources[field] = "filename_fallback"
		case "artist":
			sources[field] = "display_fallback"
		default:
			sources[field] = "default_fallback"
		}
	}
	if observation.ScanTags != nil {
		for field := range observation.ScanTags.LegacyArtistParts {
			sources[field] = "garbled"
		}
	}
	for field := range observation.LegacyText {
		sources[field] = "garbled"
	}
	if observation.VinylSide > 0 {
		sources["track_number"] = "vinyl_side"
		if observation.InferredFields["disc_number"] {
			sources["disc_number"] = "vinyl_side"
		}
	}
	return sources
}

// persistOneCandidate 用 catalog 的独立短事务写入一个候选；封面在事务提交后为该 Release 绑定，
// 封面失败以 errArtworkBinding 包装返回。曲目沿用还是新建由规划决定，见 planRootIdentities。
func (service *Service) persistOneCandidate(ctx context.Context, executor scanExecutor, scanID string, root registeredRoot, candidate ingest.OrganizedCandidate, stats *incrementalStats, attachments []ingest.Attachment, feedbacks ...*scanFeedback) (string, error) {
	feedback := feedbackArg(feedbacks)
	var changes *ingest.ScanFeedback
	if feedback != nil {
		changes = feedback.changes
	}
	var releaseID string
	err := withScanTransaction(ctx, func(txCtx context.Context) error {
		var err error
		releaseID, err = ingest.PersistCandidateAttachments(txCtx, executor, scanID, root.ID, candidate, changes, attachments)
		if err == nil {
			stats.candidatesWritten++
		}
		return err
	})
	if err != nil {
		return "", err
	}
	if artworkErr := service.saveArtworkForRelease(ctx, executor, scanID, releaseID, root, candidate, stats, changes); artworkErr != nil {
		return releaseID, fmt.Errorf("%w: %w", errArtworkBinding, artworkErr)
	}
	return releaseID, nil
}

func safeRelativePath(root, path string) string {
	relative, err := filepath.Rel(root, path)
	if err != nil || relative == "." {
		return ""
	}
	return filepath.ToSlash(relative)
}
func isWithin(root, path string) bool {
	rootReal, rootError := filepath.EvalSymlinks(root)
	pathReal, pathError := filepath.EvalSymlinks(path)
	return rootError == nil && pathError == nil && (pathReal == rootReal || strings.HasPrefix(pathReal, rootReal+string(filepath.Separator)))
}

// saveArtworkForRelease 依次尝试精确名、内嵌与附属图片。
// 来源全部不可读时记诊断并保留原关系；受管存储与关联失败仍向上返回。
func (service *Service) saveArtworkForRelease(ctx context.Context, executor scanExecutor, scanID, releaseID string, root registeredRoot, candidate ingest.OrganizedCandidate, stats *incrementalStats, feedbacks ...*ingest.ScanFeedback) error {
	data, sourceType, err := service.selectArtwork(ctx, executor, scanID, root, candidate, stats)
	if errors.Is(err, errArtworkSource) {
		return service.recordDiagnosticWith(ctx, executor, scanID, candidate.Anchor.Scope, "artwork_unreadable", "封面文件读不了")
	}
	if err != nil {
		return err
	}
	store := artwork.NewStore(service.dataDirectory)
	var feedback artwork.ScanFeedback
	if len(feedbacks) > 0 && feedbacks[0] != nil {
		feedback = feedbacks[0]
	}
	return withScanTransaction(ctx, func(txCtx context.Context) error {
		if len(data) == 0 {
			return store.RemoveWithFeedback(txCtx, executor, releaseID, feedback)
		}
		return store.SaveWithFeedback(txCtx, executor, releaseID, data, sourceType, feedback)
	})
}

// selectArtwork 只读取来源，存储失败不参与候选回退。
func (service *Service) selectArtwork(ctx context.Context, executor scanExecutor, scanID string, root registeredRoot, candidate ingest.OrganizedCandidate, stats *incrementalStats) ([]byte, string, error) {
	var firstErr error
	noteError := func(err error) {
		if firstErr == nil {
			firstErr = err
		}
	}
	tryEmbedded := func() ([]byte, error) {
		for _, observation := range candidate.EmbeddedArtworks() {
			data := observation.Artwork
			if observation.ArtworkDeferred {
				stats.artworkDeferredLoads++
				var err error
				var modified time.Time
				err = executor.QueryRowContext(ctx, `SELECT source_modified_at FROM scan_observations WHERE scan_run_id=$1 AND root_id=$2 AND fingerprint_path=$3 LIMIT 1`, scanID, root.ID, observation.ArtworkRelativePath).Scan(&modified)
				if err != nil {
					return nil, err
				}
				data, _, err = readDeferredArtwork(root, observation.ArtworkRelativePath, modified)
				if errors.Is(err, ingest.ErrSourceChanged) {
					return nil, err
				}
				if err != nil {
					noteError(err)
					if err := service.recordDiagnosticWith(ctx, executor, scanID, observation.ArtworkRelativePath, "artwork_unreadable", "封面文件读不了"); err != nil {
						return nil, err
					}
					continue
				}
			}
			if _, err := artwork.ValidateImage(data); err != nil {
				noteError(err)
				continue
			}
			return data, nil
		}
		return nil, nil
	}
	embeddedTried := false
	for item, err := range listFolderArtworkCandidates(root, candidate) {
		if item.Tier != artworkTierExact && !embeddedTried {
			embeddedTried = true
			data, err := tryEmbedded()
			if err != nil || len(data) > 0 {
				return data, "embedded", err
			}
		}
		if err == nil {
			var data []byte
			data, _, err = readFolderArtworkFile(filepath.Join(root.Path, filepath.FromSlash(item.RelativePath)), filepath.Base(item.RelativePath), os.ReadFile)
			if err == nil {
				if item.Tier == artworkTierNumbered {
					return data, "folder_fallback", nil
				}
				return data, "folder", nil
			}
		}
		noteError(err)
	}
	if !embeddedTried {
		data, err := tryEmbedded()
		if err != nil || len(data) > 0 {
			return data, "embedded", err
		}
	}
	if firstErr != nil {
		return nil, "", fmt.Errorf("%w: %w", errArtworkSource, firstErr)
	}
	return nil, "", nil
}

// readDeferredArtwork 重新核对根内相对路径与普通文件；封面迁移后仍读取原音频，而不是幸存曲目。
func readDeferredArtwork(root registeredRoot, relativePath string, modified time.Time) ([]byte, string, error) {
	identity, err := createTrackSourceIdentity(root.ID, relativePath)
	if err != nil {
		return nil, "", err
	}
	path := filepath.Join(root.Path, filepath.FromSlash(identity.RelativePath))
	if !isWithin(root.Path, path) {
		return nil, "", errors.New("artwork source is outside the registered root")
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, "", err
	}
	if !info.Mode().IsRegular() {
		return nil, "", errors.New("artwork source is not a regular file")
	}
	if !info.ModTime().Truncate(time.Microsecond).Equal(modified) {
		return nil, "", ingest.ErrSourceChanged
	}
	observation, err := parser.ParseAudioFile(path)
	if checkErr := checkReadTime(path, info); checkErr != nil {
		return nil, "", checkErr
	}
	if err != nil {
		return nil, "", err
	}
	return observation.Artwork, observation.ArtworkMIME, nil
}

// folderArtworkNames 是文件夹封面的文件名及优先顺序（小写）；实际文件名按小写后匹配。
var folderArtworkNames = []string{"cover.jpg", "cover.jpeg", "cover.png", "cover.webp", "folder.jpg", "folder.jpeg", "folder.png", "front.jpg", "front.jpeg", "front.png"}

var artworkNumberSuffix = regexp.MustCompile(`\s*[\(\[]?(\d+)[\)\]]?$`)

func discoverFolderArtwork(rootPath string, directories []string, filter scanFilter) ([]byte, string, error) {
	return discoverFolderArtworkWithReader(rootPath, directories, os.ReadFile, filter)
}

// discoverFolderArtworkWithReader 按候选顺序读取封面，全部失败时报告第一个错误。
func discoverFolderArtworkWithReader(rootPath string, directories []string, readFile func(string) ([]byte, error), filter scanFilter) ([]byte, string, error) {
	var firstErr error
	for candidate, err := range listDirectoryArtworkCandidates(rootPath, directories, filter, nil) {
		if err == nil {
			var data []byte
			var mimeType string
			data, mimeType, err = readFolderArtworkFile(filepath.Join(rootPath, filepath.FromSlash(candidate.RelativePath)), filepath.Base(candidate.RelativePath), readFile)
			if err == nil {
				return data, mimeType, nil
			}
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return nil, "", fmt.Errorf("%w: %w", errArtworkSource, firstErr)
	}
	return nil, "", nil
}

type artworkTier int

const (
	artworkTierExact         artworkTier = 1
	artworkTierSupplementary artworkTier = 3
	artworkTierNumbered      artworkTier = 4
)

type folderArtworkCandidate struct {
	RelativePath string
	Tier         artworkTier
}

// listFolderArtworkCandidates 按档位惰性列举候选；选择与签名共用目录归属和顺序规则。
func listFolderArtworkCandidates(root registeredRoot, candidate ingest.OrganizedCandidate) iter.Seq2[folderArtworkCandidate, error] {
	return func(yield func(folderArtworkCandidate, error) bool) {
		if candidate.SharedArtworkDirectory {
			return
		}
		switch candidate.Anchor.Kind {
		case ingest.CandidateSameDirSplit, ingest.CandidateLooseAlbum, ingest.CandidateLooseUnknown:
			return
		}
		var titleKeys []string
		if title := normalizeArtworkName(candidate.Title); title != "" {
			titleKeys = append(titleKeys, title)
			if artist := normalizeArtworkName(candidate.Artist); artist != "" {
				titleKeys = append(titleKeys, artist+" - "+title)
			}
		}
		for item, err := range listDirectoryArtworkCandidates(root.Path, candidate.ArtworkDirectories(), root.filter, titleKeys) {
			if !yield(item, err) {
				return
			}
		}
	}
}

// listDirectoryArtworkCandidates 每个目录只读一次，先产出已有命名候选，再按发行标题和唯一图片补充候选。
func listDirectoryArtworkCandidates(rootPath string, directories []string, filter scanFilter, titleKeys []string) iter.Seq2[folderArtworkCandidate, error] {
	return func(yield func(folderArtworkCandidate, error) bool) {
		tier := artworkTierExact
		type artworkDirectory struct {
			relativePath string
			entries      []os.DirEntry
		}
		readDirectory := func(relativePath string) (artworkDirectory, error) {
			entries, err := os.ReadDir(filepath.Join(rootPath, filepath.FromSlash(relativePath)))
			return artworkDirectory{relativePath: relativePath, entries: entries}, err
		}
		emit := func(directory artworkDirectory, name string) bool {
			return yield(folderArtworkCandidate{RelativePath: pathpkg.Join(directory.relativePath, name), Tier: tier}, nil)
		}
		list := func(directory artworkDirectory, exact bool) bool {
			var names []string
			if exact {
				for _, name := range folderArtworkNames {
					names = append(names, folderArtworkCandidates(directory.entries, name)...)
				}
			} else {
				for _, entry := range directory.entries {
					if strings.Contains(strings.ToLower(folderArtworkStem(entry.Name())), "front") {
						names = append(names, entry.Name())
					}
				}
			}
			for _, name := range names {
				if !filter.skipFile(name) && !emit(directory, name) {
					return false
				}
			}
			return true
		}
		var originals []artworkDirectory
		for _, directory := range directories {
			loaded, err := readDirectory(directory)
			if err != nil {
				if !errors.Is(err, fs.ErrNotExist) && !yield(folderArtworkCandidate{Tier: tier}, err) {
					return
				}
				continue
			}
			originals = append(originals, loaded)
			if !list(loaded, true) {
				return
			}
		}
		tier = artworkTierSupplementary
		for _, directory := range originals {
			if !list(directory, false) {
				return
			}
		}
		var subsidiaries []artworkDirectory
		for _, directory := range originals {
			for _, entry := range directory.entries {
				if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !artworkSubdirectories[strings.ToLower(entry.Name())] {
					continue
				}
				relativePath := pathpkg.Join(directory.relativePath, entry.Name())
				if filter.skipDir(relativePath, entry.Name()) {
					continue
				}
				loaded, err := readDirectory(relativePath)
				if err != nil {
					if !errors.Is(err, fs.ErrNotExist) && !yield(folderArtworkCandidate{Tier: tier}, err) {
						return
					}
					continue
				}
				subsidiaries = append(subsidiaries, loaded)
				if !list(loaded, true) {
					return
				}
			}
		}
		for _, directory := range subsidiaries {
			if !list(directory, false) {
				return
			}
		}
		var albumDirectory artworkDirectory
		var albumImage string
		albumImageCount := 0
		for _, directory := range originals {
			isAlbumDirectory := directory.relativePath == directories[0]
			if isAlbumDirectory {
				albumDirectory = directory
			}
			for _, entry := range directory.entries {
				name := entry.Name()
				stem := folderArtworkStem(name)
				if stem == "" || !entry.Type().IsRegular() || filter.skipFile(name) {
					continue
				}
				matchedTitle := false
				stemKey := normalizeArtworkName(stem)
				for _, titleKey := range titleKeys {
					if strings.EqualFold(stemKey, titleKey) {
						matchedTitle = true
						break
					}
				}
				if matchedTitle && !emit(directory, name) {
					return
				}
				if isAlbumDirectory {
					albumImageCount++
					if !matchedTitle {
						albumImage = name
					}
				}
			}
		}
		if albumImageCount == 1 && albumImage != "" && !emit(albumDirectory, albumImage) {
			return
		}
		tier = artworkTierNumbered
		for _, directory := range subsidiaries {
			if name := firstNumberedArtwork(directory.entries, filter); name != "" && !emit(directory, name) {
				return
			}
		}
	}
}

// ReadDir 按名字节序排列，同号保留首次出现的图片。
func firstNumberedArtwork(entries []os.DirEntry, filter scanFilter) string {
	var first, prefix string
	var lowest int
	for _, entry := range entries {
		name := entry.Name()
		stem := folderArtworkStem(name)
		if stem == "" || !entry.Type().IsRegular() || filter.skipFile(name) {
			continue
		}
		match := artworkNumberSuffix.FindStringSubmatchIndex(stem)
		if match == nil || match[3]-match[2] > 3 {
			return ""
		}
		if first != "" && stem[:match[0]] != prefix {
			return ""
		}
		number, _ := strconv.Atoi(stem[match[2]:match[3]])
		if first == "" || number < lowest {
			first, prefix, lowest = name, stem[:match[0]], number
		}
	}
	return first
}

func normalizeArtworkName(name string) string {
	return metadata.NormalizeValue(norm.NFKC.String(name))
}

func folderArtworkStem(name string) string {
	ext := filepath.Ext(name)
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return strings.TrimSuffix(name, ext)
	default:
		return ""
	}
}

// folderArtworkCandidates 返回目录中小写后等于 name 的文件名：全小写的在前，其余按字节序（ReadDir 已按名字排序）。
func folderArtworkCandidates(entries []os.DirEntry, name string) []string {
	var exact, variants []string
	for _, entry := range entries {
		switch entryName := entry.Name(); {
		case entryName == name:
			exact = append(exact, entryName)
		case strings.ToLower(entryName) == name:
			variants = append(variants, entryName)
		}
	}
	return append(exact, variants...)
}

func readFolderArtworkFile(path, name string, readFile func(string) ([]byte, error)) ([]byte, string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 16<<20 {
		return nil, "", fmt.Errorf("folder artwork %s is not a safe bounded regular file", name)
	}
	data, err := readFile(path)
	if err != nil {
		return nil, "", err
	}
	mimeType, err := artwork.ValidateImage(data)
	if err != nil {
		return nil, "", err
	}
	return data, mimeType, nil
}

func (service *Service) recordDiagnosticWith(context context.Context, executor scanExecutor, scanID, relativePath, kind, message string) error {
	result, err := executor.ExecContext(context, "INSERT INTO scan_diagnostics(scan_run_id,relative_path,kind,message) SELECT $1::uuid,$2,$3,$4 WHERE (SELECT COUNT(*) FROM scan_diagnostics WHERE scan_run_id=$1::uuid)<100", scanID, relativePath, kind, message)
	if err != nil {
		return err
	}
	switch kind {
	case "unsupported_format", "parse_failure", "permission_error", "incomplete_file":
	default:
		return nil
	}
	inserted, err := result.RowsAffected()
	if err != nil || inserted > 0 {
		return err
	}
	// 满额后只为尚未出现的保底类别腾位，保留各类首例及其余最早的记录。
	_, err = executor.ExecContext(context, `WITH ranked AS (
		SELECT id, kind, row_number() OVER (PARTITION BY kind ORDER BY id) AS occurrence
		FROM scan_diagnostics WHERE scan_run_id=$1::uuid
	), displaced AS (
		DELETE FROM scan_diagnostics WHERE id=(
			SELECT id FROM ranked
			WHERE (kind NOT IN ('unsupported_format','parse_failure','permission_error','incomplete_file') OR occurrence>1)
			AND NOT EXISTS (SELECT 1 FROM ranked WHERE kind=$3)
			ORDER BY id DESC LIMIT 1
		) RETURNING id
	)
	INSERT INTO scan_diagnostics(scan_run_id,relative_path,kind,message)
	SELECT $1::uuid,$2,$3,$4 FROM displaced`, scanID, relativePath, kind, message)
	return err
}

// cloneBoolMap 复制推断字段表，且总返回非 nil 的映射（CUE 虚拟轨随后会删除其中的键）。
func cloneBoolMap(input map[string]bool) map[string]bool {
	result := make(map[string]bool, len(input))
	for key, value := range input {
		result[key] = value
	}
	return result
}
