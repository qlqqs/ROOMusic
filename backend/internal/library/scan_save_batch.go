package library

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
)

var (
	scanSaveBatchSize     = 50
	scanSaveBatchDuration = time.Second
)

// 一次最多为这么多首未变曲目写入观察时间。
const scanTouchBatchTracks = 2000

// unchangedCandidate 是等待写入观察时间的未变候选。候选留到写入有结果为止，失败时据此排除它的来源。
type unchangedCandidate struct {
	candidate ingest.OrganizedCandidate
	tracks    []string
}

type preparedCandidate struct {
	source          ingest.CandidateWrite
	key, signature  string
	group           *ingest.CandidateVersionGroup
	stored          artwork.Stored
	artworkSource   string
	keepArtwork     bool
	completedScopes int
}

type candidateSaver struct {
	service       *Service
	executor      scanExecutor
	scanID        string
	root          registeredRoot
	stats         *incrementalStats
	feedback      *scanFeedback
	changes       *ingest.ScanFeedback
	store         *artwork.Store
	pending       []preparedCandidate
	unchanged     scanWriteBatch[unchangedCandidate]
	touching      int
	firstErr      error
	globalFailure bool
}

func (service *Service) persistStagedCandidatesWithOptions(ctx context.Context, executor scanExecutor, scanID string, root registeredRoot, options StartOptions, stats *incrementalStats, feedbacks ...*scanFeedback) (err error) {
	saver := candidateSaver{service: service, executor: executor, scanID: scanID, root: root, stats: stats, feedback: feedbackArg(feedbacks), store: artwork.NewStore(service.dataDirectory)}
	defer func() {
		for _, p := range saver.pending {
			err = errors.Join(err, saver.store.CleanupBinding(context.WithoutCancel(ctx), executor, p.stored, artwork.Binding{}, false))
		}
	}()
	saver.unchanged = scanWriteBatch[unchangedCandidate]{write: saver.touchUnchanged, settle: func(c unchangedCandidate, err error) error {
		if err != nil {
			saver.candidateFailed(context.WithoutCancel(ctx), c.candidate, err)
		} else {
			stats.candidatesSkipped++
		}
		return nil
	}}
	err = saver.saveScopes(ctx, options.Mode == ScanModeIncremental)
	// 保存中断时也写入：已经判定未变的候选不因攒批而少记观察时间。
	if flushErr := saver.unchanged.flush(ctx); flushErr != nil {
		err = errors.Join(err, flushErr)
	}
	if err != nil {
		return err
	}
	if saver.firstErr != nil && !saver.globalFailure {
		return localScanFailure{saver.firstErr}
	}
	return saver.firstErr
}

func (s *candidateSaver) saveScopes(ctx context.Context, incremental bool) error {
	scopePage := ingest.StagedScopes
	if s.feedback != nil {
		s.changes = s.feedback.changes
		scopePage = ingest.PlannedStagedScopes
	}
	for lastScope := ""; ; {
		scopes, err := scopePage(ctx, s.executor, s.scanID, s.root.ID, lastScope)
		if err != nil {
			return s.diagnose(ctx, "", err)
		}
		if len(scopes) == 0 {
			break
		}
		for _, scope := range scopes {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := s.prepareScope(ctx, scope, incremental); err != nil {
				return err
			}
			if len(s.pending) > 0 {
				s.pending[len(s.pending)-1].completedScopes++
			} else {
				s.feedback.scopeDone(ctx)
			}
		}
		lastScope = scopes[len(scopes)-1]
	}
	return s.flush(ctx)
}

// skipUnchanged 攒下未变候选，凑够曲目数就写入观察时间。
func (s *candidateSaver) skipUnchanged(ctx context.Context, c ingest.OrganizedCandidate, tracks []string) error {
	dropCandidateArtwork(c)
	s.touching += len(tracks)
	if err := s.unchanged.add(ctx, unchangedCandidate{candidate: c, tracks: tracks}, 0); err != nil {
		return err
	}
	if s.touching >= scanTouchBatchTracks {
		return s.unchanged.flush(ctx)
	}
	return nil
}

func (s *candidateSaver) touchUnchanged(ctx context.Context, candidates []unchangedCandidate) error {
	s.touching = 0
	var tracks []string
	for _, c := range candidates {
		tracks = append(tracks, c.tracks...)
	}
	return ingest.TouchTracks(ctx, s.executor, tracks)
}

func dropCandidateArtwork(c ingest.OrganizedCandidate) {
	for _, tracks := range c.Mediums {
		for i := range tracks {
			tracks[i].Observation.Artwork = nil
		}
	}
}

func (s *candidateSaver) remember(err error, local bool) {
	if err == nil {
		return
	}
	if !local {
		s.globalFailure = true
	}
	if s.firstErr == nil {
		s.firstErr = err
	}
}

func (s *candidateSaver) diagnose(ctx context.Context, scope string, err error) error {
	kind, message := candidatePersistenceDiagnostic(err)
	if diagnosticErr := s.service.recordDiagnosticWith(ctx, s.executor, s.scanID, scope, kind, message); diagnosticErr != nil {
		s.globalFailure = true
		return errors.Join(err, diagnosticErr)
	}
	return err
}

func localCandidateFailure(err error) bool {
	if scanBatchInterrupted(err) {
		return false
	}
	var pg interface{ SQLState() string }
	if !errors.As(err, &pg) {
		return true
	}
	code := pg.SQLState()
	return strings.HasPrefix(code, "21") || strings.HasPrefix(code, "22") || strings.HasPrefix(code, "23") || strings.HasPrefix(code, "P0")
}

func (s *candidateSaver) candidateFailed(ctx context.Context, c ingest.OrganizedCandidate, failures ...error) {
	local := true
	for _, err := range failures {
		if err != nil && !localCandidateFailure(err) {
			local = false
		}
	}
	if local {
		s.feedback.excludeCandidate(s.root, c)
	}
	s.remember(s.diagnose(ctx, c.Anchor.Scope, errors.Join(failures...)), local)
}

func (s *candidateSaver) prepareScope(ctx context.Context, scope string, incremental bool) error {
	observations, err := ingest.LoadStagedScope(ctx, s.executor, s.scanID, s.root.ID, scope)
	if err != nil {
		s.remember(s.diagnose(ctx, "", err), errors.Is(err, ingest.ErrInvalidStagedScope))
		return nil
	}
	if s.root.writebacks != nil {
		s.root.candidateWritebacks = make(map[string]writebackBaseline)
		for _, observation := range observations {
			path := observation.RelativePath
			loaded, err := s.root.writebacks.load(ctx, s.executor, ingest.DirectoryOf(path))
			if err != nil {
				return err
			}
			if baseline, ok := loaded.files[path]; ok {
				s.root.candidateWritebacks[path] = baseline
			}
		}
	}
	candidates := ingest.OrganizeObservations(observations)
	groups := map[string]*ingest.CandidateVersionGroup{}
	for _, c := range candidates {
		if c.VersionGroup == "" {
			continue
		}
		group := groups[c.VersionGroup]
		if group == nil {
			group = &ingest.CandidateVersionGroup{}
			groups[c.VersionGroup] = group
		}
		group.Keys = append(group.Keys, ingest.CandidateIdentity(s.root.ID, c.Anchor))
	}
	s.root.files = newScopeFiles()
	defer func() { s.root.files = nil }()
	for _, c := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if batchFull(len(s.pending)) {
			if err := s.flush(ctx); err != nil {
				return err
			}
		}
		prepared, err := s.prepare(ctx, c, incremental)
		if err != nil {
			s.candidateFailed(ctx, c, err)
			continue
		}
		if prepared != nil {
			prepared.group = groups[c.VersionGroup]
			s.pending = append(s.pending, *prepared)
		}
	}
	return nil
}

func (s *candidateSaver) prepare(ctx context.Context, c ingest.OrganizedCandidate, incremental bool) (*preparedCandidate, error) {
	s.feedback.checkCandidate(s.root, c)
	directory := candidateAttachments(s.root, c)
	signature, signErr := signatureWithAttachments(s.root, c, directory)
	p := preparedCandidate{key: ingest.CandidateIdentity(s.root.ID, c.Anchor)}
	if signErr == nil {
		p.signature = signature
		if incremental {
			tracks, unchanged, err := ingest.CandidateUnchanged(ctx, s.executor, s.scanID, s.root.ID, p.key, signature)
			if err != nil {
				s.service.warnCandidateState(s.scanID, s.root.ID, "read")
			} else if unchanged {
				return nil, s.skipUnchanged(ctx, c, tracks)
			}
		}
	}
	refs, diagnostics := discoverCandidateRipLogEvidence(s.root, c)
	ingest.ApplyRipLogEvidence(&c, refs)
	for _, d := range diagnostics {
		s.remember(s.service.recordDiagnosticWith(ctx, s.executor, s.scanID, d.RelativePath, d.Kind, d.Message), false)
	}
	attachments, err := s.root.readAttachments(directory)
	if err != nil {
		p.signature = ""
		s.remember(s.service.recordDiagnosticWith(ctx, s.executor, s.scanID, c.Anchor.Scope, "attachment_unreadable", "无法读取专辑附属文件"), false)
	}
	data, source, err := s.service.selectArtwork(ctx, s.executor, s.scanID, s.root, c, s.stats)
	p.artworkSource = source
	switch {
	case errors.Is(err, ingest.ErrSourceChanged):
		// 来源在解析后又发生变化，下轮重新读取封面和签名。
		p.keepArtwork = true
		p.signature = ""
	case errors.Is(err, errArtworkSource):
		p.signature = ""
		p.keepArtwork = true
		err = s.service.recordDiagnosticWith(ctx, s.executor, s.scanID, c.Anchor.Scope, "artwork_unreadable", "封面文件读不了")
		if err != nil {
			s.remember(err, false)
			return nil, nil
		}
	case err != nil:
		p.keepArtwork = true
		p.signature = ""
		// 选图的来源错误已单独处理，剩下的错误来自暂存查询或诊断写入。
		s.remember(s.diagnose(ctx, c.Anchor.Scope, fmt.Errorf("%w: %w", errArtworkBinding, err)), false)
	case len(data) > 0:
		p.stored, err = s.store.Prepare(data)
		if err != nil {
			p.keepArtwork = true
			p.signature = ""
			s.candidateFailed(ctx, c, fmt.Errorf("%w: %w", errArtworkBinding, err))
		}
	}
	if p.signature == "" {
		s.root.markUnstableCandidate(c)
	}
	dropCandidateArtwork(c)
	p.source = ingest.PrepareCandidate(c, attachments)
	return &p, nil
}

// 保存时发现的不稳定目录复用遍历的排除入口，不加入监听器的待写队列。
func (root registeredRoot) markUnstableCandidate(c ingest.OrganizedCandidate) {
	if root.state == nil {
		return
	}
	dirs := map[string]bool{c.Anchor.Scope: true}
	for _, dir := range c.ArtworkDirectories() {
		dirs[dir] = true
	}
	for _, dir := range candidateSourceDirectories(c) {
		dirs[dir] = true
	}
	root.excludeUnstableDirectories(&scanPipeline{waitingDirs: dirs}, nil)
}

func batchFull(n int) bool { return n >= scanSaveBatchSize }

type candidateResult struct {
	binding         artwork.Binding
	err, artworkErr error
}

// 只重试已明确回滚的业务失败。会话、网络或取消错误必须结束当前扫描。
func scanBatchInterrupted(err error) bool {
	var network net.Error
	var pg interface{ SQLState() string }
	if errors.As(err, &pg) {
		code := pg.SQLState()
		return strings.HasPrefix(code, "08") || code == "57014" || code == "57P01" || code == "57P02" || code == "57P03" || code == "57P04" || code == "57P05"
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, driver.ErrBadConn) || errors.Is(err, sql.ErrConnDone) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &network)
}

func (s *candidateSaver) flush(ctx context.Context) error {
	individual := 0
	for len(s.pending) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		candidates := s.pending
		if individual > 0 {
			candidates = candidates[:1]
		}
		workCtx := context.WithoutCancel(ctx)
		results, finishFailed, err := s.writeBatch(workCtx, candidates)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !finishFailed || scanBatchInterrupted(err) {
				return s.diagnose(workCtx, "", err)
			}
			if individual == 0 {
				individual = len(results)
				continue
			}
			results[0].err = err
		}
		scopes := 0
		for i, result := range results {
			p := s.pending[i]
			if result.err == nil {
				s.stats.candidatesWritten++
			}
			saved := result.err == nil && result.artworkErr == nil
			if !saved {
				s.candidateFailed(workCtx, p.source.OrganizedCandidate, result.err, result.artworkErr)
			}
			if result.artworkErr != nil {
				s.root.markUnstableCandidate(p.source.OrganizedCandidate)
			}
			if cleanupErr := s.store.CleanupBinding(workCtx, s.executor, p.stored, result.binding, saved); cleanupErr != nil {
				s.candidateFailed(workCtx, p.source.OrganizedCandidate, fmt.Errorf("%w: %w", errArtworkBinding, cleanupErr))
			}
			scopes += p.completedScopes
		}
		clear(s.pending[:len(results)])
		s.pending = s.pending[len(results):]
		if individual > 0 {
			individual--
		}
		s.feedback.savedScopes(ctx, scopes, err == nil)
	}
	return nil
}

func (s *candidateSaver) writeBatch(ctx context.Context, candidates []preparedCandidate) (results []candidateResult, finishFailed bool, err error) {
	inputs := make([]ingest.BatchCandidate, len(candidates))
	for i, p := range candidates {
		inputs[i] = ingest.BatchCandidate{CandidateWrite: p.source, Group: p.group}
	}
	b, err := ingest.BeginCandidateBatch(ctx, s.executor, s.scanID, s.root.ID, s.changes, inputs)
	if err != nil {
		return nil, false, err
	}
	defer func() {
		b.Rollback()
		if s.service.logger != nil {
			s.service.logger.Info("扫描保存批次", "event", "library.scan.save_batch", "scan_run_id", s.scanID, "candidate_count", len(results), "lock_held_ms", time.Since(b.LockedAt).Milliseconds())
		}
	}()
	for i, p := range candidates {
		var result candidateResult
		_, result.err = b.Persist(ctx, i, func(tx *sql.Tx, id string) error {
			return s.bindAndRecord(ctx, tx, p, id, &result)
		})
		results = append(results, result)
		var rejected *ingest.CandidateRejected
		if result.err != nil && (!errors.As(result.err, &rejected) || scanBatchInterrupted(result.err)) {
			return results, false, result.err
		}
		if batchFull(len(results)) || time.Since(b.LockedAt) >= scanSaveBatchDuration {
			break
		}
	}
	err = b.Finish(ctx)
	return results, err != nil, err
}

func (s *candidateSaver) bindAndRecord(ctx context.Context, tx *sql.Tx, p preparedCandidate, id string, result *candidateResult) error {
	if !p.keepArtwork {
		if _, err := tx.ExecContext(ctx, "SAVEPOINT scan_artwork"); err != nil {
			return err
		}
		binding, err := s.store.Bind(ctx, tx, id, p.stored, p.artworkSource)
		result.binding = binding
		if err != nil {
			if _, recoverErr := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT scan_artwork"); recoverErr != nil {
				return errors.Join(err, recoverErr)
			}
			result.artworkErr = fmt.Errorf("%w: %w", errArtworkBinding, err)
			p.signature = ""
		}
		if _, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT scan_artwork"); err != nil {
			return err
		}
	}
	return ingest.RecordCandidateState(ctx, tx, s.root.ID, p.key, id, p.signature)
}
