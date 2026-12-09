package playback

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
)

const (
	analysisIdleDelay = time.Minute
	analysisScanDelay = 30 * time.Second
	analysisDBDelay   = time.Minute
)

var (
	errAnalysisSourceUnavailable = errors.New("analysis source unavailable")
	errAnalysisSourceChanged     = errors.New("analysis source changed")
	errAnalysisDatabase          = errors.New("analysis catalog unavailable")
)

type analysisRunner interface {
	Version() int16
	Analyze(context.Context, *os.File, *int32, *int32) (analysis.Result, error)
	AnalyzePCM(context.Context, io.Reader, analysis.PCMInput) (analysis.Result, error)
}

// AnalysisWorker 在配置的并发数内优先分析播放队列中的曲目。
type AnalysisWorker struct {
	store         *catalog.Store
	database      catalog.Queryer
	reservedPaths []string
	analyzer      analysisRunner
	activeScan    func(context.Context) (bool, error)
	workers       int
	upcoming      func() []string
	logger        *slog.Logger
	mu            sync.RWMutex
	waitingState  string
	running       int
}

// AnalysisPriorityQueue 将播放区的只读查询绑定到工作者使用的每区十首窗口。
func AnalysisPriorityQueue(upcoming func(int) []string) func() []string {
	return func() []string { return upcoming(10) }
}

// NewAnalysisWorker 装配分析调度器及并行执行分析的工作者。
func NewAnalysisWorker(database catalog.Queryer, reservedPaths []string, analyzer analysisRunner,
	activeScan func(context.Context) (bool, error), workers int, upcoming func() []string, logger *slog.Logger) *AnalysisWorker {
	return &AnalysisWorker{store: catalog.NewStore(database), database: database, reservedPaths: reservedPaths, analyzer: analyzer,
		activeScan: activeScan, workers: max(1, workers), upcoming: upcoming, logger: logger, waitingState: "idle"}
}

// State 在任一分析进行中时返回 running，否则返回最近一次等待原因。
func (w *AnalysisWorker) State() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.running > 0 {
		return "running"
	}
	return w.waitingState
}

func (w *AnalysisWorker) setWaitingState(state string) {
	w.mu.Lock()
	w.waitingState = state
	w.mu.Unlock()
}

type analysisCompletion struct {
	trackID string
	saved   bool
}

// Run 在每个空闲执行位重新检查优先曲目，统一处理完成通知及数据库退避。
func (w *AnalysisWorker) Run(ctx context.Context) {
	work := make(chan catalog.TrackAnalysisCandidate)
	done := make(chan analysisCompletion, w.workers)
	var runners sync.WaitGroup
	for range w.workers {
		runners.Go(func() {
			for candidate := range work {
				if ctx.Err() != nil {
					return
				}
				saved := w.processCandidate(ctx, candidate)
				done <- analysisCompletion{candidate.TrackID, saved}
			}
		})
	}
	defer func() {
		close(work)
		runners.Wait()
	}()

	inflight := make([]string, 0, w.workers)
	var retryAt time.Time
	processed := 0
	for ctx.Err() == nil {
		var dispatch chan<- catalog.TrackAnalysisCandidate
		var candidate catalog.TrackAnalysisCandidate
		var wake <-chan time.Time
		if delay := time.Until(retryAt); delay > 0 {
			wake = time.After(delay)
		} else if len(inflight) < w.workers && len(done) == 0 {
			next, state, err := w.nextCandidate(ctx, inflight)
			if next == nil {
				w.setWaitingState(state)
				if err != nil {
					retryAt = time.Now().Add(analysisDBDelay)
					continue
				}
				if state == "waiting_for_scan" {
					wake = time.After(analysisScanDelay)
				} else {
					wake = time.After(analysisIdleDelay)
				}
			} else if len(done) == 0 {
				// 查询期间若有结果返回，先处理结果（其中可能包含数据库错误）。
				candidate, dispatch = *next, work
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-wake:
		case dispatch <- candidate:
			inflight = append(inflight, candidate.TrackID)
		case result := <-done:
			at := slices.Index(inflight, result.trackID)
			inflight = slices.Delete(inflight, at, at+1)
			if !result.saved {
				w.setWaitingState("idle")
				retryAt = time.Now().Add(analysisDBDelay)
				continue
			}
			processed++
			if processed%100 == 0 {
				progress, err := w.store.AnalysisProgress(ctx, w.analyzer.Version())
				if err == nil {
					w.logger.InfoContext(ctx, "音频分析进度", "event", "playback.analysis.progress", "analyzed", progress.Analyzed, "total", progress.Total)
				}
			}
		}
	}
}

func (w *AnalysisWorker) nextCandidate(ctx context.Context, inflight []string) (*catalog.TrackAnalysisCandidate, string, error) {
	filter := catalog.AnalysisCandidateFilter{Exclude: inflight}
	if w.upcoming != nil {
		filter.Only = w.upcoming()
	}
	scanning, err := w.activeScan(ctx)
	if err != nil {
		w.logger.ErrorContext(ctx, "读取扫描状态失败", "event", "playback.analysis.scan_state_failed", "error", err)
		return nil, "waiting_for_scan", err
	}

	var candidates []catalog.TrackAnalysisCandidate
	if len(filter.Only) > 0 {
		candidates, err = w.store.ListAnalysisCandidates(ctx, w.analyzer.Version(), 1, filter)
	}
	if err == nil && len(candidates) == 0 {
		if scanning {
			return nil, "waiting_for_scan", nil
		}
		filter.Only = nil
		candidates, err = w.store.ListAnalysisCandidates(ctx, w.analyzer.Version(), 1, filter)
	}
	if err != nil {
		w.logger.ErrorContext(ctx, "读取待分析曲目失败", "event", "playback.analysis.catalog_failed", "error", err)
		return nil, "idle", err
	}
	if len(candidates) == 0 {
		return nil, "idle", nil
	}
	return &candidates[0], "", nil
}

func (w *AnalysisWorker) processCandidate(ctx context.Context, candidate catalog.TrackAnalysisCandidate) bool {
	w.mu.Lock()
	w.running++
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.running--
		w.mu.Unlock()
	}()

	result, err := w.analyze(ctx, candidate)
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		w.logger.ErrorContext(ctx, "准备音频分析来源失败", "event", "playback.analysis.catalog_failed", "track_id", candidate.TrackID, "error", err)
		return false
	}
	if err := w.store.SaveTrackAnalysis(ctx, candidate, w.analyzer.Version(), result); err != nil {
		w.logger.ErrorContext(ctx, "保存音频分析失败", "event", "playback.analysis.save_failed", "track_id", candidate.TrackID, "error", err)
		return false
	}
	if result.Status == "failed" {
		w.logger.WarnContext(ctx, "曲目音频分析失败", "event", "playback.analysis.failed", "track_id", candidate.TrackID, "category", result.FailureCategory)
	}
	return true
}

func (w *AnalysisWorker) analyze(ctx context.Context, candidate catalog.TrackAnalysisCandidate) (catalog.TrackAnalysisResult, error) {
	file, err := openAnalysisSource(ctx, w.database, w.reservedPaths, candidate)
	if err != nil {
		if errors.Is(err, errAnalysisDatabase) {
			return catalog.TrackAnalysisResult{}, err
		}
		category := "source_unavailable"
		if errors.Is(err, errAnalysisSourceChanged) {
			category = "source_changed"
		}
		return catalog.TrackAnalysisResult{Status: "failed", FailureCategory: category}, nil
	}
	defer file.Close()
	result, err := w.analyzeSource(ctx, file, candidate)
	if err != nil {
		if ctx.Err() != nil {
			return catalog.TrackAnalysisResult{}, ctx.Err()
		}
		var failure *analysis.Failure
		category := "ffmpeg_exit"
		if errors.As(err, &failure) {
			category = failure.Category
		}
		return catalog.TrackAnalysisResult{Status: "failed", FailureCategory: category}, nil
	}
	return catalog.TrackAnalysisResult{Status: "done", IntegratedLUFS: result.IntegratedLUFS, TruePeakDBTP: result.TruePeakDBTP,
		LoudnessRangeLU: result.LoudnessRangeLU, SamplePeakDBFS: result.SamplePeakDBFS,
		DurationMS: result.DurationMS, LeadingSilenceMS: result.LeadingSilenceMS, TrailingSilenceMS: result.TrailingSilenceMS, Waveform: result.Waveform}, nil
}

func openAnalysisSource(ctx context.Context, database catalog.Queryer, reservedPaths []string, catalogCandidate catalog.TrackAnalysisCandidate) (*os.File, error) {
	location, err := library.LoadRootLocation(ctx, database, catalogCandidate.RootID)
	if errors.Is(err, library.ErrRootNotFound) || (err == nil && !location.Active) {
		return nil, fmt.Errorf("%w: root unavailable", errAnalysisSourceUnavailable)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: load root: %w", errAnalysisDatabase, err)
	}
	rootPath, err := library.ValidatePath(location.Path, reservedPaths)
	if err != nil || rootPath != location.Path {
		return nil, fmt.Errorf("%w: root is not a permitted directory", errAnalysisSourceUnavailable)
	}
	relative, err := sourceAudioPath(catalogCandidate.SourceKind, catalogCandidate.RelativePath, catalogCandidate.CueParentRelativePath)
	var opened *openedSource
	if err == nil {
		opened, err = openScannedSource(rootPath, relative, expectedSource{
			Size: &catalogCandidate.SourceSize, ModifiedAt: &catalogCandidate.SourceModifiedAt,
		}, catalogCandidate.TrackID)
	}
	if errors.Is(err, ErrSourceChanged) {
		return nil, fmt.Errorf("%w: %w", errAnalysisSourceChanged, err)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errAnalysisSourceUnavailable, err)
	}
	return opened.File, nil
}

// AnalysisProgress 是 progress REST 的 wire DTO。
type AnalysisProgress struct {
	Total    int64  `json:"total"`
	Analyzed int64  `json:"analyzed"`
	Failed   int64  `json:"failed"`
	State    string `json:"state"`
}

type AnalysisProgressProvider interface {
	LoadProgress(context.Context) (AnalysisProgress, error)
}

type analysisProgressProvider struct {
	store   *catalog.Store
	version int16
	worker  *AnalysisWorker
}

// NewAnalysisProgressProvider 提供进度计数；分析未运行时仍返回真实计数与 unavailable 状态。
func NewAnalysisProgressProvider(database catalog.Queryer, version int16, worker *AnalysisWorker) AnalysisProgressProvider {
	return &analysisProgressProvider{store: catalog.NewStore(database), version: version, worker: worker}
}

func (p *analysisProgressProvider) LoadProgress(ctx context.Context) (AnalysisProgress, error) {
	counts, err := p.store.AnalysisProgress(ctx, p.version)
	if err != nil {
		return AnalysisProgress{}, err
	}
	state := "unavailable"
	if p.worker != nil {
		state = p.worker.State()
	}
	return AnalysisProgress{Total: counts.Total, Analyzed: counts.Analyzed, Failed: counts.Failed, State: state}, nil
}
