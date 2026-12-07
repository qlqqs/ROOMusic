package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
)

const (
	scanSaveBatchSize     = 50
	scanSaveBatchDuration = time.Second
)

type versionGroup struct {
	keys []string
	id   string
}

type preparedCandidate struct {
	source          ingest.CandidateWrite
	key, signature  string
	group           *versionGroup
	artwork         []byte
	stored          artwork.Stored
	artworkSource   string
	keepArtwork     bool
	completedScopes int
}

type candidateSaver struct {
	service  *Service
	executor scanExecutor
	scanID   string
	root     registeredRoot
	stats    *incrementalStats
	feedback *scanFeedback
	changes  *ingest.ScanFeedback
	store    *artwork.Store
	pending  []preparedCandidate
	firstErr error
}

func (service *Service) persistStagedCandidatesWithOptions(ctx context.Context, executor scanExecutor, scanID string, root registeredRoot, options StartOptions, stats *incrementalStats, feedbacks ...*scanFeedback) error {
	saver := candidateSaver{service: service, executor: executor, scanID: scanID, root: root, stats: stats, feedback: feedbackArg(feedbacks), store: artwork.NewStore(service.dataDirectory)}
	scopePage := ingest.StagedScopes
	if saver.feedback != nil {
		saver.changes = saver.feedback.changes
		scopePage = ingest.PlannedStagedScopes
	}
	for lastScope := ""; ; {
		scopes, err := scopePage(ctx, executor, scanID, root.ID, lastScope)
		if err != nil {
			return saver.diagnose(ctx, executor, "", err)
		}
		if len(scopes) == 0 {
			break
		}
		for _, scope := range scopes {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := saver.prepareScope(ctx, scope, options.Mode == ScanModeIncremental); err != nil {
				return err
			}
			if len(saver.pending) > 0 {
				saver.pending[len(saver.pending)-1].completedScopes++
			} else {
				saver.feedback.scopeDone(ctx)
			}
		}
		lastScope = scopes[len(scopes)-1]
	}
	if err := saver.flush(ctx); err != nil {
		return err
	}
	return saver.firstErr
}

func (s *candidateSaver) remember(err error) {
	if s.firstErr == nil {
		s.firstErr = err
	}
}

func (s *candidateSaver) diagnose(ctx context.Context, db ingest.Execer, scope string, err error) error {
	kind, message := candidatePersistenceDiagnostic(err)
	return errors.Join(err, s.service.recordDiagnosticWith(ctx, db, s.scanID, scope, kind, message))
}

func (s *candidateSaver) prepareScope(ctx context.Context, scope string, incremental bool) error {
	observations, err := ingest.LoadStagedScope(ctx, s.executor, s.scanID, s.root.ID, scope)
	if err != nil {
		s.remember(s.diagnose(ctx, s.executor, "", err))
		return nil
	}
	candidates := ingest.OrganizeObservations(observations)
	groups := map[string]*versionGroup{}
	for _, c := range candidates {
		if c.VersionGroup == "" {
			continue
		}
		group := groups[c.VersionGroup]
		if group == nil {
			group = &versionGroup{}
			groups[c.VersionGroup] = group
		}
		group.keys = append(group.keys, ingest.CandidateIdentity(s.root.ID, c.Anchor))
	}
	directories := map[string]attachmentDirectory{}
	for _, c := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(s.pending) == scanSaveBatchSize {
			if err := s.flush(ctx); err != nil {
				return err
			}
		}
		prepared, err := s.prepare(ctx, c, directories, incremental)
		if err != nil {
			s.remember(s.diagnose(ctx, s.executor, c.Anchor.Scope, err))
			continue
		}
		if prepared != nil {
			prepared.group = groups[c.VersionGroup]
			s.pending = append(s.pending, *prepared)
		}
	}
	return nil
}

func (s *candidateSaver) prepare(ctx context.Context, c ingest.OrganizedCandidate, cache map[string]attachmentDirectory, incremental bool) (*preparedCandidate, error) {
	s.feedback.checkCandidate(s.root, c)
	directory := candidateAttachments(s.root, c, cache)
	signature, signErr := signatureWithAttachments(s.root, c, directory)
	p := preparedCandidate{key: ingest.CandidateIdentity(s.root.ID, c.Anchor)}
	if signErr == nil {
		p.signature = signature
		if incremental {
			tracks, unchanged, err := ingest.CandidateUnchanged(ctx, s.executor, s.scanID, s.root.ID, p.key, signature)
			if err != nil {
				s.service.warnCandidateState(s.scanID, s.root.ID, "read")
			} else if unchanged {
				if err := ingest.TouchTracks(ctx, s.executor, tracks); err != nil {
					return nil, err
				}
				s.stats.candidatesSkipped++
				return nil, nil
			}
		}
	}
	refs, diagnostics := discoverCandidateRipLogEvidence(s.root, c)
	ingest.ApplyRipLogEvidence(&c, refs)
	for _, d := range diagnostics {
		s.remember(s.service.recordDiagnosticWith(ctx, s.executor, s.scanID, d.RelativePath, d.Kind, d.Message))
	}
	attachments, err := directory.read(s.root)
	if err != nil {
		p.signature = ""
		s.remember(s.service.recordDiagnosticWith(ctx, s.executor, s.scanID, c.Anchor.Scope, "attachment_unreadable", "无法读取专辑附属文件"))
	}
	p.artwork, p.artworkSource, err = s.service.selectArtwork(ctx, s.executor, s.scanID, s.root, c, s.stats)
	switch {
	case errors.Is(err, ingest.ErrSourceChanged):
		// 来源在解析后又发生变化，下轮重新读取封面和签名。
		p.keepArtwork = true
		p.signature = ""
	case errors.Is(err, errArtworkSource):
		p.keepArtwork = true
		err = s.service.recordDiagnosticWith(ctx, s.executor, s.scanID, c.Anchor.Scope, "artwork_unreadable", "封面文件读不了")
		if err != nil {
			return nil, err
		}
	case err != nil:
		return nil, fmt.Errorf("%w: %w", errArtworkBinding, err)
	case len(p.artwork) > 0:
		p.stored, err = s.store.Describe(p.artwork)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errArtworkBinding, err)
		}
	}
	p.source = ingest.PrepareCandidate(c, attachments)
	return &p, nil
}

func (s *candidateSaver) flush(ctx context.Context) error {
	for len(s.pending) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		count, err := s.writeBatch(context.WithoutCancel(ctx), s.pending)
		if err != nil {
			return s.diagnose(ctx, s.executor, "", err)
		}
		scopes := 0
		for _, p := range s.pending[:count] {
			scopes += p.completedScopes
		}
		clear(s.pending[:count])
		s.pending = s.pending[count:]
		s.feedback.savedScopes(ctx, scopes, true)
	}
	return nil
}

type savedBinding struct {
	binding   artwork.Binding
	succeeded bool
}

func (s *candidateSaver) writeBatch(ctx context.Context, candidates []preparedCandidate) (count int, err error) {
	tx, err := s.executor.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SET LOCAL synchronous_commit = off"); err != nil {
		return 0, err
	}
	if err = ingest.LockProjectionWrites(ctx, tx); err != nil {
		return 0, err
	}
	locked := time.Now()
	committed := false
	var bindings []savedBinding
	defer func() {
		if !committed {
			tx.Rollback()
		}
		if s.service.logger != nil {
			s.service.logger.Info("扫描保存批次", "event", "library.scan.save_batch", "scan_run_id", s.scanID, "candidate_count", count, "lock_held_ms", time.Since(locked).Milliseconds())
		}
		for _, b := range bindings {
			if cleanupErr := s.store.CleanupBinding(ctx, s.executor, b.binding, committed && b.succeeded); cleanupErr != nil {
				s.remember(s.diagnose(ctx, s.executor, "", fmt.Errorf("%w: %w", errArtworkBinding, cleanupErr)))
			}
		}
	}()
	if err = s.changes.BeginCandidateBatch(ctx, tx); err != nil {
		return count, err
	}
	var saved []ingest.SavedCandidate
	for _, p := range candidates {
		if _, err = tx.ExecContext(ctx, "SAVEPOINT scan_candidate"); err != nil {
			return count, err
		}
		count++
		result, binding, writeErr := s.writeCandidate(ctx, tx, p)
		bindings = append(bindings, savedBinding{binding, writeErr == nil})
		if writeErr != nil {
			if _, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT scan_candidate"); err != nil {
				return count, errors.Join(writeErr, err)
			}
			kind, message := candidatePersistenceDiagnostic(writeErr)
			if err = s.service.recordDiagnosticWith(ctx, tx, s.scanID, p.source.Anchor.Scope, kind, message); err != nil {
				return count, errors.Join(writeErr, err)
			}
			s.remember(writeErr)
		} else {
			saved = append(saved, result)
		}
		if _, err = tx.ExecContext(ctx, "RELEASE SAVEPOINT scan_candidate"); err != nil {
			return count, err
		}
		if count >= scanSaveBatchSize || time.Since(locked) >= scanSaveBatchDuration {
			break
		}
	}
	if err = ingest.FinishCandidateBatch(ctx, tx, saved, s.changes); err != nil {
		return count, err
	}
	if err = tx.Commit(); err != nil {
		return count, err
	}
	committed = true
	s.stats.candidatesWritten += int64(len(saved))
	return count, nil
}

func (s *candidateSaver) writeCandidate(ctx context.Context, tx *sql.Tx, p preparedCandidate) (ingest.SavedCandidate, artwork.Binding, error) {
	var binding artwork.Binding
	group := p.group
	if group != nil {
		p.source.JoinGroupID = group.id
		if group.id == "" {
			id, err := ingest.PlannedVersionGroup(ctx, tx, s.scanID, s.root.ID, group.keys)
			if err != nil {
				return ingest.SavedCandidate{}, binding, err
			}
			p.source.JoinGroupID = id
		}
	}
	result, err := ingest.PersistCandidate(ctx, tx, s.scanID, s.root.ID, p.source, s.changes)
	if err != nil {
		return result, binding, err
	}
	if !p.keepArtwork {
		binding, err = s.store.Bind(ctx, tx, result.ReleaseID, p.artwork, p.stored, p.artworkSource)
		if err != nil {
			return result, binding, fmt.Errorf("%w: %w", errArtworkBinding, err)
		}
	}
	if p.signature != "" {
		if err = ingest.RecordCandidateState(ctx, tx, s.root.ID, p.key, result.ReleaseID, p.signature); err != nil {
			return result, binding, err
		}
	}
	if group != nil && group.id == "" {
		group.id = p.source.JoinGroupID
		if group.id == "" {
			group.id, err = ingest.ReleaseGroupOf(ctx, tx, result.ReleaseID)
		}
	}
	return result, binding, err
}
