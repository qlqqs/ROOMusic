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
	// 取一页要整体读一遍曲目与两张分析表，页越大读得越少。
	backgroundPageSize = 2000
	// 手里有页时，隔这么久核对一次扫描标记。
	scanMarkerInterval = time.Minute
	progressLogEvery   = 1000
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
	page            []catalog.TrackAnalysisCandidate
	pageSize        int
	pageVersion     int16
	pageMode        uint64
	scanMarker      sql.NullTime
	markerCheckedAt time.Time
	nextRetry       sql.NullTime
	exhausted       bool
	// 进度聚合与进度接口共用一份缓存。
	counts        catalog.AnalysisProgressCache
	store         *catalog.Store
	database      catalog.Queryer
	reservedPaths []string
	analyzer      analysisRunner
	sonic         sourceAnalyzer[analysis.SonicResult]
	priority      []string
	priorityWake  chan struct{}
	activeScan    func(context.Context) (bool, error)
	settings      *AnalysisSettings
	embeddings    map[string]embeddingJob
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
	activeScan func(context.Context) (bool, error), settings *AnalysisSettings, upcoming func() []string, logger *slog.Logger) *AnalysisWorker {
	w := &AnalysisWorker{pageSize: backgroundPageSize, store: catalog.NewStore(database), database: database, reservedPaths: reservedPaths, analyzer: analyzer,
		activeScan: activeScan, settings: settings, embeddings: make(map[string]embeddingJob), upcoming: upcoming, logger: logger, waitingState: "idle", priorityWake: make(chan struct{}, 1)}
	settings.onModeChange = w.cancelEmbeddings
	return w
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

type analysisCandidate struct {
	catalog.TrackAnalysisCandidate
	priority bool
}

type embeddingJob struct {
	priority bool
	cancel   context.CancelFunc
}

type analysisOutcome int

const (
	analysisSaved analysisOutcome = iota
	analysisCanceled
	analysisDBError
)

type analysisCompletion struct {
	trackID  string
	outcome  analysisOutcome
	priority bool
}

// Run 在每个空闲执行位重新检查优先曲目，统一处理完成通知及数据库退避。
func (w *AnalysisWorker) Run(ctx context.Context) {
	work := make(chan analysisCandidate, MaxAnalysisWorkers)
	done := make(chan analysisCompletion, MaxAnalysisWorkers)
	var runners sync.WaitGroup
	for range MaxAnalysisWorkers {
		runners.Go(func() {
			for candidate := range work {
				if ctx.Err() != nil {
					return
				}
				outcome := w.processCandidate(ctx, candidate)
				done <- analysisCompletion{candidate.TrackID, outcome, candidate.priority}
			}
		})
	}
	defer func() {
		close(work)
		runners.Wait()
	}()

	inflight := make([]string, 0, MaxAnalysisWorkers)
	var retryAt time.Time
	var retryMode uint64
	processed := 0
	for ctx.Err() == nil {
		settings, mode, changed := w.settings.snapshot()
		if mode != retryMode {
			retryAt = time.Time{}
			retryMode = mode
		}
		var wake <-chan time.Time
		if delay := time.Until(retryAt); delay > 0 {
			wake = time.After(delay)
		} else if len(inflight) < settings.Workers && len(done) == 0 {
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
				// 查询期间设置也可能变化，派发前核对同一版设置。
				w.settings.mu.RLock()
				if w.settings.changed == changed {
					work <- *next
					inflight = append(inflight, next.TrackID)
					if i := slices.IndexFunc(w.page, func(c catalog.TrackAnalysisCandidate) bool { return c.TrackID == next.TrackID }); i >= 0 {
						w.page = slices.Delete(w.page, i, i+1)
					}
				}
				w.settings.mu.RUnlock()
				continue
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-w.priorityWake:
		case <-changed:
		case result := <-done:
			if result.priority && result.outcome == analysisSaved {
				w.removePriority(result.trackID)
			}
			at := slices.Index(inflight, result.trackID)
			inflight = slices.Delete(inflight, at, at+1)
			if w.exhausted && len(inflight) == 0 {
				// 最后一个执行位可能刚保存了新的重试期限。
				w.exhausted = false
			}
			if result.outcome == analysisCanceled {
				w.exhausted = false
				continue
			}
			if result.outcome == analysisDBError {
				w.page = nil
				w.exhausted = false
				w.setWaitingState("idle")
				retryAt = time.Now().Add(analysisDBDelay)
				continue
			}
			processed++
			if processed%progressLogEvery == 0 {
				w.logProgress(ctx, settings)
			}
		}
	}
}

func (w *AnalysisWorker) logProgress(ctx context.Context, settings AudioAnalysisSettings) {
	// 声音分析进行时进度接口要估算剩余时间；按同样的参数读取，两边才命中同一份缓存。
	estimateSonic := settings.SonicStatus == "enabled" && !settings.SonicPaused
	progress, err := w.counts.Load(ctx, w.store, w.analyzer.Version(), sonic.Model, sonic.TagsVersion, estimateSonic)
	if err != nil {
		return
	}
	w.logger.InfoContext(ctx, "音频分析进度", "event", "playback.analysis.progress", "analyzed", progress.Analyzed, "total", progress.Total, "sonic_analyzed", progress.SonicAnalyzed, "sonic_failed", progress.SonicFailed, "sonic_total", progress.Total)
}

func (w *AnalysisWorker) nextCandidate(ctx context.Context, inflight []string) (*analysisCandidate, string, error) {
	settings, mode, _ := w.settings.snapshot()
	if w.pageMode != mode {
		w.page, w.exhausted, w.nextRetry = nil, false, sql.NullTime{}
		w.pageMode = mode
	}
	filter := catalog.AnalysisCandidateFilter{Exclude: inflight, Loudness: settings.LoudnessMode != loudnessOff}
	if settings.SonicStatus == "enabled" {
		filter.Model = sonic.Model
		filter.TagsVersion = sonic.TagsVersion
	}
	if !filter.Loudness && filter.Model == "" {
		return nil, "idle", nil
	}
	background := filter
	background.Loudness = settings.LoudnessMode == loudnessLibrary
	if settings.SonicPaused {
		background.Model, background.TagsVersion = "", 0
	}
	if w.upcoming != nil {
		filter.Only = w.upcoming()
	}
	hasBackground := background.Loudness || background.Model != ""
	var scanning bool
	var err error
	if hasBackground {
		scanning, err = w.activeScan(ctx)
		if err != nil {
			w.logger.ErrorContext(ctx, "读取扫描状态失败", "event", "playback.analysis.scan_state_failed", "error", err)
			return nil, "waiting_for_scan", err
		}
	}

	var candidates []catalog.TrackAnalysisCandidate
	if len(filter.Only) > 0 {
		candidates, err = w.store.ListAnalysisCandidates(ctx, w.analyzer.Version(), 1, filter)
	}
	if err == nil && len(candidates) == 0 {
		candidates, err = w.explicitCandidates(ctx, filter)
	}
	priority := len(candidates) > 0
	if err == nil && !priority {
		if !hasBackground {
			return nil, "idle", nil
		}
		if scanning {
			w.page = nil
			return nil, "waiting_for_scan", nil
		}
		candidates, err = w.backgroundCandidates(ctx, background, settings.Workers)
	}
	if err != nil {
		w.logger.ErrorContext(ctx, "读取待分析曲目失败", "event", "playback.analysis.catalog_failed", "error", err)
		return nil, "idle", err
	}
	if len(candidates) == 0 {
		return nil, "idle", nil
	}
	return &analysisCandidate{candidates[0], priority}, "", nil
}

// backgroundCandidates 返回当前页余下的候选，页首不超过 workers 首已按主键复核。
// 分析器版本或扫描标记变化时丢页重查；分析设置变化和扫描进行中由 nextCandidate 丢页。
func (w *AnalysisWorker) backgroundCandidates(ctx context.Context, filter catalog.AnalysisCandidateFilter, workers int) ([]catalog.TrackAnalysisCandidate, error) {
	version := w.analyzer.Version()
	for {
		if version != w.pageVersion {
			w.page, w.exhausted = nil, false
		}
		if len(w.page) == 0 || time.Since(w.markerCheckedAt) >= scanMarkerInterval {
			var marker sql.NullTime
			if err := w.database.QueryRowContext(ctx, "SELECT ("+catalog.ChangedScanTimeSQL+")").Scan(&marker); err != nil {
				return nil, err
			}
			w.markerCheckedAt = time.Now()
			if marker != w.scanMarker {
				w.page, w.exhausted = nil, false
			}
			if len(w.page) == 0 {
				if w.exhausted && (!w.nextRetry.Valid || time.Now().Before(w.nextRetry.Time)) {
					return nil, nil
				}
				if err := w.loadPage(ctx, version, marker, filter); err != nil || len(w.page) == 0 {
					return nil, err
				}
			}
		}
		if err := w.confirmPageHead(ctx, version, filter, workers); err != nil {
			return nil, err
		}
		if len(w.page) > 0 {
			return w.page, nil
		}
	}
}

func (w *AnalysisWorker) loadPage(ctx context.Context, version int16, marker sql.NullTime, filter catalog.AnalysisCandidateFilter) error {
	page, err := w.store.ListAnalysisCandidates(ctx, version, w.pageSize, filter)
	if err != nil {
		return err
	}
	if len(page) == 0 && len(filter.Exclude) == 0 {
		w.nextRetry, err = w.store.NextAnalysisRetry(ctx, version, filter)
		if err != nil {
			return err
		}
	}
	w.page, w.pageVersion, w.scanMarker, w.exhausted = page, version, marker, len(page) == 0
	return nil
}

// confirmPageHead 从页首去掉取页之后已分析或已缺失的曲目，直到复核出仍需分析的一批或整页用完。
// 一页要用几个小时，不复核的话，已删除的曲目会在保存结果时违反外键，让全部派发停一分钟。
func (w *AnalysisWorker) confirmPageHead(ctx context.Context, version int16, filter catalog.AnalysisCandidateFilter, workers int) error {
	for len(w.page) > 0 {
		n := min(workers, len(w.page))
		filter.Only = make([]string, n)
		for i := range n {
			filter.Only[i] = w.page[i].TrackID
		}
		confirmed, err := w.store.ListAnalysisCandidates(ctx, version, n, filter)
		if err != nil {
			return err
		}
		w.page = slices.Replace(w.page, 0, n, confirmed...)
		if len(confirmed) > 0 {
			return nil
		}
	}
	return nil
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

func (w *AnalysisWorker) processCandidate(ctx context.Context, candidate analysisCandidate) analysisOutcome {
	w.mu.Lock()
	w.running++
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.running--
		w.mu.Unlock()
	}()

	outcome := analysisSaved
	if candidate.NeedsLoudness && !w.processLoudness(ctx, candidate.TrackAnalysisCandidate) {
		outcome = analysisDBError
	}
	if candidate.NeedsEmbedding && ctx.Err() == nil {
		embedding := w.processEmbedding(ctx, candidate)
		if outcome == analysisSaved {
			outcome = embedding
		}
	}
	return outcome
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

func (w *AnalysisWorker) cancelEmbeddings(settings AudioAnalysisSettings) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, job := range w.embeddings {
		if settings.SonicStatus != "enabled" || (settings.SonicPaused && !job.priority) {
			job.cancel()
			delete(w.embeddings, id)
		}
	}
}

// 在同一次设置读取中检查模式并登记任务，避免刚暂停时漏掉新开始的一首。
func (w *AnalysisWorker) beginEmbedding(parent context.Context, candidate analysisCandidate) (context.Context, context.CancelFunc) {
	w.settings.mu.RLock()
	defer w.settings.mu.RUnlock()
	settings := w.settings.current
	if settings.SonicStatus != "enabled" || (settings.SonicPaused && !candidate.priority) {
		return nil, nil
	}
	ctx, cancel := context.WithCancel(parent)
	w.mu.Lock()
	w.embeddings[candidate.TrackID] = embeddingJob{candidate.priority, cancel}
	w.mu.Unlock()
	return ctx, cancel
}

func (w *AnalysisWorker) processEmbedding(parent context.Context, candidate analysisCandidate) analysisOutcome {
	ctx, cancel := w.beginEmbedding(parent, candidate)
	if ctx == nil {
		return analysisCanceled
	}
	defer func() {
		w.mu.Lock()
		delete(w.embeddings, candidate.TrackID)
		w.mu.Unlock()
		cancel()
	}()
	result, category, err := runTrackAnalysis(ctx, w, candidate.TrackAnalysisCandidate, w.sonic)
	if ctx.Err() != nil {
		return analysisCanceled
	}
	if err == nil {
		err = w.store.SaveTrackEmbedding(ctx, candidate.TrackAnalysisCandidate, sonic.Model, sonic.TagsVersion, result.Embedding, result.Tags, category)
	}
	if !w.recordResult(ctx, candidate.TrackID, "playback.sonic.failed", category, err) {
		if ctx.Err() != nil {
			return analysisCanceled
		}
		return analysisDBError
	}
	return analysisSaved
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
	Sonic SonicAnalysisCounts `json:"sonic"`
}

type SonicAnalysisCounts struct {
	AnalysisCounts
	RemainingSeconds *int64 `json:"remaining_seconds"`
}

type AnalysisCounts struct {
	Total        int64  `json:"total"`
	Analyzed     int64  `json:"analyzed"`
	Failed       int64  `json:"failed"`
	State        string `json:"state"`
	LoudnessMode string `json:"-"` // 仅响度队列使用，与进度取自同一份设置。
}

type AnalysisProgressProvider interface {
	LoadProgress(context.Context) (AnalysisProgress, error)
	LoadQueueProgress(context.Context) (AnalysisProgress, AnalysisCounts, error)
}

type analysisProgressProvider struct {
	store   *catalog.Store
	version int16
	worker  *AnalysisWorker
	// counts 让所有用户的进度读取（含“相似曲目”入口的判定）与工作者的进度日志共用一次全库聚合。
	counts *catalog.AnalysisProgressCache
}

// NewAnalysisProgressProvider 提供进度计数；分析未运行时仍返回真实计数与 unavailable 状态。
func NewAnalysisProgressProvider(database catalog.Queryer, version int16, worker *AnalysisWorker) AnalysisProgressProvider {
	counts := &catalog.AnalysisProgressCache{}
	if worker != nil {
		counts = &worker.counts
	}
	return &analysisProgressProvider{store: catalog.NewStore(database), version: version, worker: worker, counts: counts}
}

func (p *analysisProgressProvider) LoadProgress(ctx context.Context) (AnalysisProgress, error) {
	progress, _, err := p.LoadQueueProgress(ctx)
	return progress, err
}

// LoadQueueProgress 同时返回独立的响度计数，沿用同一次查询的快照。
func (p *analysisProgressProvider) LoadQueueProgress(ctx context.Context) (AnalysisProgress, AnalysisCounts, error) {
	loudness := AnalysisCounts{State: "unavailable"}
	sonicState := "unavailable"
	if w := p.worker; w != nil {
		settings := w.settings.Settings()
		state := w.State()
		if settings.LoudnessAvailable {
			loudness.State = state
			loudness.LoudnessMode = settings.LoudnessMode
			if settings.LoudnessMode != loudnessLibrary {
				loudness.State = "off"
			}
		}
		if settings.SonicStatus == "enabled" {
			sonicState = state
			if settings.SonicPaused && !w.priorityEmbeddingRunning() {
				sonicState = "paused"
			}
		}
	}
	counts, err := p.counts.Load(ctx, p.store, p.version, sonic.Model, sonic.TagsVersion, sonicState == "running")
	if err != nil {
		return AnalysisProgress{}, AnalysisCounts{}, err
	}
	loudness.Total, loudness.Analyzed, loudness.Failed = counts.Total, counts.Analyzed, counts.Failed
	sonicCounts := AnalysisCounts{Total: counts.Total, Analyzed: counts.SonicAnalyzed, Failed: counts.SonicFailed, State: sonicState}
	total := AnalysisCounts{Total: counts.Total, Analyzed: counts.Analyzed, Failed: counts.Failed, State: loudness.State}
	switch {
	case sonicState != "unavailable" && loudness.State == "off":
		total = sonicCounts
	case sonicState != "unavailable":
		total.Analyzed, total.Failed = counts.CombinedAnalyzed, counts.CombinedFailed
		if sonicState == "paused" && total.State != "running" && counts.Analyzed+counts.Failed == counts.Total && counts.SonicAnalyzed+counts.SonicFailed < counts.Total {
			total.State = "paused"
		}
	}
	return AnalysisProgress{
		AnalysisCounts: total,
		Sonic: SonicAnalysisCounts{
			AnalysisCounts:   sonicCounts,
			RemainingSeconds: counts.SonicRemainingSeconds,
		},
	}, loudness, nil
}

func (w *AnalysisWorker) priorityEmbeddingRunning() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, job := range w.embeddings {
		if job.priority {
			return true
		}
	}
	return false
}
