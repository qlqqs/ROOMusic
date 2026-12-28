// Package program 按目标优先级调度版本化的匹配与补全。
package program

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

const (
	LocalRuleVersion int16 = curation.LocalRuleVersion
	MatchRuleVersion int16 = 122

	// 资料主题与并入继续使用原来的版本和幂等键。
	resourceRuleVersion int16 = 101
	StoredRuleVersion         = resourceRuleVersion
)

type Options struct {
	RefreshMatchNames                            func(context.Context, string) error
	CachedReleaseCredits                         func(string) (*sources.Release, error)
	Fingerprints                                 Fingerprints
	ConfirmScan                                  func(context.Context) error
	Now                                          func() time.Time
	After                                        func(time.Duration) <-chan time.Time
	PollInterval, ScanInterval, FullPassInterval time.Duration
}

type Worker struct {
	db          *sql.DB
	writer      *curation.Writer
	sources     *curation.Sources
	scanRunning func(context.Context) (bool, error)
	logger      *slog.Logger
	opts        Options

	mu                       sync.RWMutex
	state                    string
	lastPass, lastCompletion time.Time
	batchMu                  sync.Mutex
	policy                   *sources.QueuePolicy
	metrics                  map[string]*queueMetrics
	created                  time.Time
	// candidates 里值为空表示该科目已查过、没有可领取的项。
	candidates map[string]*candidateQueue
	// pendingArtists 是发行投影牵涉、还没刷新的署名艺人。
	pendingArtists map[string]bool
	// projectedOperations、projectedSuppressions 是上次投影时已计入、下次读取还会看到的写入和忽略记录。
	projectedOperations   map[string]bool
	projectedSuppressions map[string]bool
	stalledNames          string
	backfillMu            sync.Mutex
	backfills             map[string]deferredBackfill
	backfillClears        int // backfills 整个清空过几次
	projectionMu          sync.Mutex
	unstableReleases      map[string]bool
	nextStabilityCheck    time.Time
	marker                *curation.ProgramChanges
	projected             time.Time
	lastFullProjection    time.Time
	printMu               sync.Mutex
	prints                map[string]computedPrint
	batch                 curation.Batch
	batchStarted          time.Time
}

func NewWorker(db *sql.DB, writer *curation.Writer, sourceGate *curation.Sources, scanRunning func(context.Context) (bool, error), logger *slog.Logger, opts Options) *Worker {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.After == nil {
		opts.After = time.After
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = time.Minute
	}
	if opts.ScanInterval <= 0 {
		opts.ScanInterval = 2 * time.Second
	}
	if opts.FullPassInterval <= 0 {
		opts.FullPassInterval = 6 * time.Hour
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Worker{unstableReleases: make(map[string]bool), candidates: make(map[string]*candidateQueue), pendingArtists: make(map[string]bool), backfills: make(map[string]deferredBackfill), db: db, writer: writer, sources: sourceGate, scanRunning: scanRunning, logger: logger, opts: opts, state: "idle", policy: sources.NewQueuePolicy(opts.Now), metrics: make(map[string]*queueMetrics), created: opts.Now(), prints: make(map[string]computedPrint)}
}

var _ curation.ProgramStatus = (*Worker)(nil)

func (w *Worker) State() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.state
}

func (w *Worker) CurrentBatch() (string, time.Time, int, bool) {
	w.batchMu.Lock()
	defer w.batchMu.Unlock()
	return w.batch.ID, w.batch.OpenedAt, int(w.batch.Operations), w.batch.ID != ""
}

func (w *Worker) LastPassFinishedAt() *time.Time {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.lastPass.IsZero() {
		return nil
	}
	t := w.lastPass
	return &t
}

func (w *Worker) setState(s string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.state = s
}

func (w *Worker) wait(ctx context.Context, delay time.Duration) {
	select {
	case <-ctx.Done():
	case <-w.opts.After(delay):
	case <-w.policy.Changes():
	}
}

func failureCode(err error) string {
	var f *operations.Failure
	if errors.As(err, &f) {
		return f.Code
	}
	return ""
}

// 投影和同一轮派工复用已读取的识别插件。执行中的写入仍逐次检查暂停和发行稳定性。
type projectionRoundKey struct{}

func (w *Worker) ready(ctx context.Context) error {
	if _, ok := ctx.Value(projectionRoundKey{}).(pluginSources); ok && currentAttempt(ctx) == nil {
		return ctx.Err()
	}
	settings, err := w.writer.Settings(ctx)
	if err != nil {
		return err
	}
	if !settings.Active {
		return operations.Conflict("curation_disabled", i18n.T("自动整理未启用", "Automatic curation is disabled"))
	}
	if settings.Paused {
		return operations.Conflict("curation_paused", i18n.T("自动整理已暂停", "Automatic curation is paused"))
	}
	running, err := w.scanRunning(ctx)
	if err != nil {
		return err
	}
	if running {
		return operations.Conflict("scan_running", i18n.T("曲库扫描进行中", "A library scan is in progress"))
	}
	if a := currentAttempt(ctx); a != nil && a.item.ReleaseID != "" {
		var stable bool
		if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_stable_releases WHERE id=$1)`, a.item.ReleaseID).Scan(&stable); err != nil {
			return err
		}
		if !stable {
			return errReleaseChanged
		}
	}
	return nil
}

func (w *Worker) rest(ctx context.Context, err error) {
	state, delay := "idle", w.opts.PollInterval
	switch failureCode(err) {
	case "curation_disabled":
		state = "disabled"
	case "curation_paused":
		state = "paused"
	case "scan_running":
		state, delay = "waiting_for_scan", w.opts.ScanInterval
	default:
		w.logger.ErrorContext(ctx, "自动整理处理失败", "event", "curation.program.failed", "error", err)
	}
	w.setState(state)
	w.wait(ctx, delay)
}

var errReleaseChanged = errors.New("发行轮的输入已变化")
