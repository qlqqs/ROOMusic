package ingest

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
)

// CandidateVersionGroup 的发行组编号只在事务成功提交后发布给下一批。
type CandidateVersionGroup struct {
	Keys []string
	id   string
}

// CandidateBatch 在一次提交内保存多个候选并发布它们的投影。
type CandidateBatch struct {
	tx             *sql.Tx
	scanID, rootID string
	feedback       *ScanFeedback
	changes        []projections.Changes
	before         map[string]releaseInputs
	reused         []string
	groups         map[*CandidateVersionGroup]string
	LockedAt       time.Time
}

// BeginCandidateBatch 获得目录写锁并在同一事务中初始化扫描反馈。
func BeginCandidateBatch(ctx context.Context, db TxBeginner, scanID, rootID string, feedback *ScanFeedback) (*CandidateBatch, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	b := &CandidateBatch{tx: tx, scanID: scanID, rootID: rootID, feedback: feedback, groups: make(map[*CandidateVersionGroup]string)}
	if _, err = tx.ExecContext(ctx, "SET LOCAL synchronous_commit = off"); err == nil {
		err = LockProjectionWrites(ctx, tx)
	}
	if err == nil {
		b.LockedAt = time.Now()
		err = feedback.attempt(ctx, tx, func() error {
			feedback.step = 0
			return createFeedbackTables(ctx, tx)
		})
	}
	if err != nil {
		b.Rollback()
		return nil, err
	}
	return b, nil
}

// CandidateRejected 表示当前候选已回滚，事务仍能继续保存其他候选。
type CandidateRejected struct{ cause error }

func (e *CandidateRejected) Error() string { return e.cause.Error() }
func (e *CandidateRejected) Unwrap() error { return e.cause }

// Persist 在候选保存点内写入源数据并执行封面和状态回调。
func (b *CandidateBatch) Persist(ctx context.Context, input CandidateWrite, group *CandidateVersionGroup, finish func(*sql.Tx, string) error) (string, error) {
	if _, err := b.tx.ExecContext(ctx, "SAVEPOINT scan_candidate"); err != nil {
		return "", err
	}
	result, groupID, err := b.write(ctx, input, group, finish)
	if err != nil {
		if _, rollbackErr := b.tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT scan_candidate"); rollbackErr != nil {
			return "", errors.Join(err, rollbackErr)
		}
	}
	if _, releaseErr := b.tx.ExecContext(ctx, "RELEASE SAVEPOINT scan_candidate"); releaseErr != nil {
		return "", errors.Join(err, releaseErr)
	}
	if err != nil {
		return "", &CandidateRejected{err}
	}
	b.collectReleaseInputs(result)
	b.reused = append(b.reused, result.reused...)
	b.changes = append(b.changes, result.Changes)
	if group != nil {
		b.groups[group] = groupID
	}
	return result.ReleaseID, nil
}

func (b *CandidateBatch) write(ctx context.Context, input CandidateWrite, group *CandidateVersionGroup, finish func(*sql.Tx, string) error) (savedCandidate, string, error) {
	if group != nil {
		input.JoinGroupID = b.groups[group]
		if input.JoinGroupID == "" {
			input.JoinGroupID = group.id
		}
		if input.JoinGroupID == "" {
			id, err := plannedVersionGroup(ctx, b.tx, b.scanID, b.rootID, group.Keys)
			if err != nil {
				return savedCandidate{}, "", err
			}
			input.JoinGroupID = id
		}
	}
	saved, err := persistCandidate(ctx, b.tx, b.scanID, b.rootID, input, b.feedback)
	if err != nil {
		return saved, "", err
	}
	if finish != nil {
		if err := finish(b.tx, saved.ReleaseID); err != nil {
			return saved, "", err
		}
	}
	if group != nil && input.JoinGroupID == "" {
		input.JoinGroupID, err = releaseGroupOf(ctx, b.tx, saved.ReleaseID)
	}
	return saved, input.JoinGroupID, err
}

// Finish 在合并后的投影和反馈发布成功后提交，并向后续批次公开版本组。
func (b *CandidateBatch) Finish(ctx context.Context) error {
	if len(b.changes) > 0 {
		releases, err := releaseChanges(ctx, b.tx, b.before)
		if err != nil {
			return err
		}
		if err := projections.RefreshScan(ctx, b.tx, projections.Union(append(b.changes, releases)), slices.Collect(maps.Keys(b.before)), b.reused); err != nil {
			return err
		}
		if err := b.feedback.finishBatch(ctx, b.tx); err != nil {
			return err
		}
	}
	err := b.tx.Commit()
	b.tx = nil
	if err == nil {
		for group, id := range b.groups {
			group.id = id
		}
	}
	return err
}

func (b *CandidateBatch) Rollback() {
	if b.tx != nil {
		b.tx.Rollback()
		b.tx = nil
	}
}
