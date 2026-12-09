package playback

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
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
	sourceAnalyzer[analysis.Result]
}

// AnalysisWorker 在配置的并发数内优先分析播放队列中的曲目。
type AnalysisWorker struct {
	// 候选页只由调度循环读写，优先曲目仍在每个空位重新选择。
	page          []catalog.TrackAnalysisCandidate
	pageVersion   int16
	scanMarker    sql.NullTime
	nextRetry     sql.NullTime
	exhausted     bool
	store         *catalog.Store
	database      catalog.Queryer
	reservedPaths []string
	analyzer      analysisRunner
	sonic         sourceAnalyzer[analysis.SonicResult]
	priority      []string
	priorityWake  chan struct{}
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
		activeScan: activeScan, workers: max(1, workers), upcoming: upcoming, logger: logger, waitingState: "idle", priorityWake: make(chan struct{}, 1)}
}

// WithSonic 在工作者启动前装配已通过自检的向量分析器。
func (w *AnalysisWorker) WithSonic(analyzer sourceAnalyzer[analysis.SonicResult]) *AnalysisWorker {
	w.sonic = analyzer
	return w
}

// Prioritize 请求在播放队列之后优先处理指定曲目；最多保留五十首。
func (w *AnalysisWorker) Prioritize(trackIDs ...string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	changed := false
	for _, id := range trackIDs {
		if id == "" || slices.Contains(w.priority, id) {
			continue
		}
		if len(w.priority) == 50 {
			w.priority = slices.Delete(w.priority, 0, 1)
		}
		w.priority = append(w.priority, id)
		changed = true
	}
	if !changed {
		return
	}
	select {
	case w.priorityWake <- struct{}{}:
	default:
	}
}

func (w *AnalysisWorker) removePriority(trackID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if i := slices.Index(w.priority, trackID); i >= 0 {
		w.priority = slices.Delete(w.priority, i, i+1)
	}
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
		case <-w.priorityWake:
		case dispatch <- candidate:
			inflight = append(inflight, candidate.TrackID)
			if i := slices.IndexFunc(w.page, func(c catalog.TrackAnalysisCandidate) bool { return c.TrackID == candidate.TrackID }); i >= 0 {
				w.page = slices.Delete(w.page, i, i+1)
			}
		case result := <-done:
			w.removePriority(result.trackID)
			at := slices.Index(inflight, result.trackID)
			inflight = slices.Delete(inflight, at, at+1)
			if w.exhausted && len(inflight) == 0 {
				// 最后一个执行位可能刚保存了新的重试期限。
				w.exhausted = false
			}
			if !result.saved {
				w.page = nil
				w.exhausted = false
				w.setWaitingState("idle")
				retryAt = time.Now().Add(analysisDBDelay)
				continue
			}
			processed++
			if processed%100 == 0 {
				progress, err := w.store.AnalysisProgress(ctx, w.analyzer.Version(), sonic.Model, sonic.TagsVersion)
				if err == nil {
					w.logger.InfoContext(ctx, "音频分析进度", "event", "playback.analysis.progress", "analyzed", progress.Analyzed, "total", progress.Total, "sonic_analyzed", progress.SonicAnalyzed, "sonic_failed", progress.SonicFailed, "sonic_total", progress.Total)
				}
			}
		}
	}
}

func (w *AnalysisWorker) nextCandidate(ctx context.Context, inflight []string) (*catalog.TrackAnalysisCandidate, string, error) {
	filter := catalog.AnalysisCandidateFilter{Exclude: inflight}
	if w.sonic != nil {
		filter.Model = sonic.Model
		filter.TagsVersion = sonic.TagsVersion
	}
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
		candidates, err = w.explicitCandidates(ctx, filter)
	}
	if err == nil && len(candidates) == 0 {
		if scanning {
			w.page = nil
			return nil, "waiting_for_scan", nil
		}
		filter.Only = nil
		candidates, err = w.backgroundCandidates(ctx, filter)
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

func (w *AnalysisWorker) backgroundCandidates(ctx context.Context, filter catalog.AnalysisCandidateFilter) ([]catalog.TrackAnalysisCandidate, error) {
	version := w.analyzer.Version()
	if len(w.page) > 0 && w.pageVersion == version {
		return w.page, nil
	}
	var marker sql.NullTime
	if err := w.database.QueryRowContext(ctx, "SELECT ("+catalog.ChangedScanTimeSQL+")").Scan(&marker); err != nil {
		return nil, err
	}
	if w.exhausted && marker == w.scanMarker && version == w.pageVersion && (!w.nextRetry.Valid || time.Now().Before(w.nextRetry.Time)) {
		return nil, nil
	}
	page, err := w.store.ListAnalysisCandidates(ctx, version, 100, filter)
	if err != nil {
		return nil, err
	}
	if len(page) == 0 && len(filter.Exclude) == 0 {
		w.nextRetry, err = w.store.NextAnalysisRetry(ctx, version, filter.Model)
		if err != nil {
			return nil, err
		}
	}
	w.page, w.pageVersion, w.scanMarker, w.exhausted = page, version, marker, len(page) == 0
	return page, nil
}

func (w *AnalysisWorker) explicitCandidates(ctx context.Context, filter catalog.AnalysisCandidateFilter) ([]catalog.TrackAnalysisCandidate, error) {
	w.mu.RLock()
	ids := slices.Clone(w.priority)
	w.mu.RUnlock()
	filter.Only = slices.DeleteFunc(ids, func(id string) bool { return slices.Contains(filter.Exclude, id) })
	if len(filter.Only) == 0 {
		return nil, nil
	}
	candidates, err := w.store.ListAnalysisCandidates(ctx, w.analyzer.Version(), len(filter.Only), filter)
	if err != nil {
		return nil, err
	}
	for _, id := range filter.Only {
		if !slices.ContainsFunc(candidates, func(c catalog.TrackAnalysisCandidate) bool { return c.TrackID == id }) {
			w.removePriority(id)
		}
	}
	return candidates, nil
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

	saved := true
	if candidate.NeedsLoudness {
		saved = w.processLoudness(ctx, candidate)
	}
	if candidate.NeedsEmbedding && ctx.Err() == nil {
		if !w.processEmbedding(ctx, candidate) {
			saved = false
		}
	}
	return saved
}

func (w *AnalysisWorker) processLoudness(ctx context.Context, candidate catalog.TrackAnalysisCandidate) bool {
	result, category, err := runTrackAnalysis(ctx, w, candidate, w.analyzer)
	if err == nil {
		row := catalog.TrackAnalysisResult{Status: "done", IntegratedLUFS: result.IntegratedLUFS, TruePeakDBTP: result.TruePeakDBTP,
			LoudnessRangeLU: result.LoudnessRangeLU, SamplePeakDBFS: result.SamplePeakDBFS,
			DurationMS: result.DurationMS, LeadingSilenceMS: result.LeadingSilenceMS, TrailingSilenceMS: result.TrailingSilenceMS, Waveform: result.Waveform}
		if category != "" {
			row = catalog.TrackAnalysisResult{Status: "failed", FailureCategory: category}
		}
		err = w.store.SaveTrackAnalysis(ctx, candidate, w.analyzer.Version(), row)
	}
	return w.recordResult(ctx, candidate.TrackID, "playback.analysis.failed", category, err)
}

func (w *AnalysisWorker) processEmbedding(ctx context.Context, candidate catalog.TrackAnalysisCandidate) bool {
	result, category, err := runTrackAnalysis(ctx, w, candidate, w.sonic)
	if err == nil {
		err = w.store.SaveTrackEmbedding(ctx, candidate, sonic.Model, sonic.TagsVersion, result.Embedding, result.Tags, category)
	}
	return w.recordResult(ctx, candidate.TrackID, "playback.sonic.failed", category, err)
}

func (w *AnalysisWorker) recordResult(ctx context.Context, trackID, failureEvent, category string, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		event := "playback.analysis.save_failed"
		if errors.Is(err, errAnalysisDatabase) {
			event = "playback.analysis.catalog_failed"
		}
		w.logger.ErrorContext(ctx, "读写音频分析数据失败", "event", event, "track_id", trackID, "error", err)
		return false
	}
	if category != "" {
		w.logger.WarnContext(ctx, "曲目分析失败", "event", failureEvent, "track_id", trackID, "category", category)
	}
	return true
}

func runTrackAnalysis[T any](ctx context.Context, w *AnalysisWorker, candidate catalog.TrackAnalysisCandidate, runner sourceAnalyzer[T]) (T, string, error) {
	var zero T
	file, err := openAnalysisSource(ctx, w.database, w.reservedPaths, candidate)
	if err != nil {
		if errors.Is(err, errAnalysisDatabase) {
			return zero, "", err
		}
		if errors.Is(err, errAnalysisSourceChanged) {
			return zero, "source_changed", nil
		}
		return zero, "source_unavailable", nil
	}
	defer file.Close()
	result, err := analyzeSource(ctx, file, candidate, runner)
	if ctx.Err() != nil {
		return zero, "", ctx.Err()
	}
	if err != nil {
		var failure *analysis.Failure
		if errors.As(err, &failure) {
			return zero, failure.Category, nil
		}
		return zero, "ffmpeg_exit", nil
	}
	return result, "", nil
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
	AnalysisCounts
	Sonic AnalysisCounts `json:"sonic"`
}

type AnalysisCounts struct {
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
	counts, err := p.store.AnalysisProgress(ctx, p.version, sonic.Model, sonic.TagsVersion)
	if err != nil {
		return AnalysisProgress{}, err
	}
	state := "unavailable"
	if p.worker != nil {
		state = p.worker.State()
	}
	sonicState := "unavailable"
	if p.worker != nil && p.worker.sonic != nil {
		sonicState = state
	}
	analyzed, failed := counts.Analyzed, counts.Failed
	if sonicState != "unavailable" {
		analyzed, failed = counts.CombinedAnalyzed, counts.CombinedFailed
	}
	return AnalysisProgress{
		AnalysisCounts: AnalysisCounts{Total: counts.Total, Analyzed: analyzed, Failed: failed, State: state},
		Sonic:          AnalysisCounts{Total: counts.Total, Analyzed: counts.SonicAnalyzed, Failed: counts.SonicFailed, State: sonicState},
	}, nil
}
