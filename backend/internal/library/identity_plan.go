package library

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/library/parser"
)

// rootFingerprinter 在注册 root 内计算来源文件的内容指纹：先重新校验相对路径、containment 与普通文件，
// 再交给 parser 读取。它实现 catalog 定义的 Fingerprinter 端口。
type rootFingerprinter struct{ root registeredRoot }

func (fingerprinter rootFingerprinter) Fingerprint(ctx context.Context, relativePath string) (string, error) {
	return fingerprinter.FingerprintObserved(ctx, relativePath, 0, time.Time{})
}

func (fingerprinter rootFingerprinter) FingerprintObserved(ctx context.Context, relativePath string, size int64, modified time.Time) (string, error) {
	identity, err := createTrackSourceIdentity(fingerprinter.root.ID, relativePath)
	if err != nil {
		return "", err
	}
	path := filepath.Join(fingerprinter.root.Path, filepath.FromSlash(identity.RelativePath))
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("fingerprint source is not a regular file")
	}
	if !isWithin(fingerprinter.root.Path, path) {
		return "", errors.New("fingerprint source is outside the registered root")
	}
	if !modified.IsZero() && (size != info.Size() || !info.ModTime().Truncate(time.Microsecond).Equal(modified)) {
		return "", ingest.ErrSourceChanged
	}
	value, readErr := parser.ContentFingerprint(ctx, path)
	if err := checkReadTime(path, info); err != nil {
		return "", err
	}
	return value, readErr
}

func (service *Service) fingerprinterFor(root registeredRoot) ingest.Fingerprinter {
	if service.fingerprinter != nil {
		return service.fingerprinter(root)
	}
	return rootFingerprinter{root: root}
}

// planRootIdentities 规划 root 的曲目身份，并把规划诊断写入扫描诊断、把计数写入日志。walkComplete 是该 root
// 遍历证据是否完整。planned 为假表示规划本身失败，暂存行没有完整的规划，调用方不得写入；problem 非空表示
// root 应记为不完整（规划失败、有文件或 scope 无法处理，或诊断写入失败）。规划语句走 organizing，诊断走 executor。
func (service *Service) planRootIdentities(ctx context.Context, executor scanExecutor, organizing ingest.StagingDB, scanID string, root registeredRoot, walkComplete bool, mode string, feedback *scanFeedback) (planned bool, problem error) {
	options := ingest.PlanOptions{
		Directories:   root.directories,
		Concurrency:   service.scanWorkerCount(),
		Mode:          mode,
		WalkComplete:  walkComplete,
		Fingerprinter: service.fingerprinterFor(root),
	}
	if feedback != nil {
		options.Progress = func(done, total int) {
			// 三个对齐步骤合占整理阶段的四分之一，身份规划占其余四分之三。
			feedback.organizingProgress(ctx, organizingAlignmentSteps*total+(organizingSteps-organizingAlignmentSteps)*done, organizingSteps*total)
		}
	}
	plan, planErr := ingest.PlanStagedRoot(ctx, organizing, scanID, root.ID, options)
	for range plan.ChangedSourceHolds {
		feedback.skip(ctx)
	}
	if err := ctx.Err(); err != nil {
		// 取消或停机中断的规划不完整，不能写入，也不是数据库故障，不记诊断。
		return false, err
	}
	var problems []error
	var diagnosticFailed bool
	record := func(kind, relativePath, message string) {
		if err := service.recordDiagnosticWith(ctx, executor, scanID, relativePath, kind, message); err != nil {
			diagnosticFailed = true
			problems = append(problems, fmt.Errorf("record %s diagnostic: %w", kind, err))
		}
	}
	for _, diagnostic := range plan.Diagnostics {
		record(diagnostic.Kind, diagnostic.RelativePath, diagnostic.Message)
	}
	if planErr != nil {
		record("catalog_write_failure", "", "无法规划曲目身份")
		return false, errors.Join(append(problems, fmt.Errorf("plan track identities: %w", planErr))...)
	}
	if plan.ScopeFailures > 0 {
		record("catalog_write_failure", "", "无法整理暂存观察")
		problems = append(problems, errors.New("staged scope could not be organized"))
	}
	if plan.FingerprintFailures > 0 {
		problems = append(problems, errors.New("fingerprint computation failed"))
	}
	service.logIdentityPlan(scanID, root, walkComplete, plan)
	problem = errors.Join(problems...)
	if !diagnosticFailed && (plan.ScopeFailures > 0 || plan.FingerprintFailures > 0) {
		return true, localScanFailure{problem}
	}
	return true, problem
}

// logIdentityPlan 每个 root 规划结束时记一条聚合日志，只含计数，不含路径。
func (service *Service) logIdentityPlan(scanID string, root registeredRoot, walkComplete bool, plan ingest.RootPlan) {
	if service.logger == nil {
		return
	}
	service.logger.Info("scan identity resolved", "event", "library.scan.identity_resolved", "scan_run_id", scanID, "library_root_id", root.ID,
		"walk_complete", walkComplete, "matched", plan.Matched, "rebound", plan.Rebound, "ambiguous_keys", plan.AmbiguousKeys,
		"content_replaced", plan.ContentReplaced, "deferred_scopes", plan.DeferredScopes,
		"fingerprints_borrowed", plan.FingerprintsBorrowed, "fingerprints_computed", plan.FingerprintsComputed, "fingerprints_reused", plan.FingerprintsReused,
		"fingerprint_failures", plan.FingerprintFailures, "scope_failures", plan.ScopeFailures)
}
