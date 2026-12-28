package curation

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

type stewardMatchTransaction struct {
	withWriteLock func(context.Context) context.Context
	tx            *sql.Tx
	origin        operations.Origin
	requestID     string
	afterCommit   []func()
}

// MatchWrite 将一次对应的治理操作和结论一起提交，各步仍有独立的撤销记录。
func (w *Writer) MatchWrite(ctx context.Context, origin operations.Origin, requestID string, apply func(*sql.Tx, *Writer) error) error {
	if w.matchTransaction != nil {
		return apply(w.matchTransaction.tx, w)
	}
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	scoped := *w
	scoped.matchTransaction = &stewardMatchTransaction{tx: tx, origin: origin, requestID: requestID, withWriteLock: governance.CatalogWriteBatchContext(tx)}
	if err := apply(tx, &scoped); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, after := range scoped.matchTransaction.afterCommit {
		after()
	}
	return nil
}

type matchFieldBatch struct {
	*governance.AutoFieldBatch
	credits []func() error
}

// MatchFields 将一个发行的字段写入放到已有的匹配事务，独立的后台回填自行开事务。
func (w *Writer) MatchFields(ctx context.Context, apply func(context.Context, *Writer) error) error {
	run := func(tx *sql.Tx, w *Writer) error {
		scoped := *w
		withLock := governance.CatalogWriteBatchContext(tx)
		if w.matchTransaction != nil {
			withLock = w.matchTransaction.withWriteLock
		}
		locked := withLock(ctx)
		batch := governance.NewAutoFieldBatch(tx)
		scoped.fieldBatch = &matchFieldBatch{AutoFieldBatch: batch}
		if err := apply(locked, &scoped); err != nil {
			return err
		}
		if err := batch.Publish(locked); err != nil {
			return err
		}
		for _, credit := range scoped.fieldBatch.credits {
			if err := credit(); err != nil {
				return err
			}
		}
		if len(batch.ArtistReleases) > 0 {
			return refreshFieldArtistLinks(locked, tx, batch.ArtistReleases, "", nil)
		}
		return nil
	}
	if w.artistReleaseTx != nil {
		return run(w.artistReleaseTx, w)
	}
	if w.matchTransaction != nil {
		return run(w.matchTransaction.tx, w)
	}
	return w.MatchWrite(ctx, operations.Origin{}, "", run)
}

func (b *matchFieldBatch) recordCredit(ctx context.Context, tx *sql.Tx, operation, release, track string, source *ReleaseArtistCredit, level catalog.AutoWriterLevel) {
	if source == nil {
		return
	}
	b.credits = append(b.credits, func() error {
		proof, err := fieldArtistCredit(ctx, tx, source, level, release, track)
		if err != nil || proof == nil {
			return err
		}
		raw, err := json.Marshal(proof)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `WITH saved AS (UPDATE operations SET response=jsonb_set(response,'{artist_credit}',$2::jsonb) WHERE id=$1 RETURNING id)
        INSERT INTO operations_artist_targets(operation_id,artist_id)
        SELECT id,(link->>'object_id')::uuid FROM saved CROSS JOIN jsonb_array_elements($2::jsonb->'links') link ON CONFLICT DO NOTHING`, operation, raw)
		return err
	})
}

// 匹配允许跳过个别已抑制或已有的步骤；先保住目录锁，再回滚该步骤的局部写入。
func isolatedMatchStep(apply operations.Executor) operations.Executor {
	return func(ctx context.Context, tx *sql.Tx, id string) (operations.Outcome, error) {
		if err := governance.LockCatalogWrites(ctx, tx); err != nil {
			return operations.Outcome{}, err
		}
		if _, err := tx.ExecContext(ctx, "SAVEPOINT match_step"); err != nil {
			return operations.Outcome{}, err
		}
		out, err := apply(ctx, tx, id)
		if err != nil {
			if _, rollbackErr := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT match_step"); rollbackErr != nil {
				return out, rollbackErr
			}
		}
		if _, releaseErr := tx.ExecContext(ctx, "RELEASE SAVEPOINT match_step"); releaseErr != nil {
			return out, releaseErr
		}
		return out, err
	}
}

func (w *Writer) runMatchOperation(ctx context.Context, spec operations.Spec, execute operations.Executor, artists ...string) (operations.Result, error) {
	if w.artistReleaseTx != nil {
		result, _, err := operations.RunInTx(ctx, w.artistReleaseTx, spec, execute)
		return result, err
	}
	scope := w.matchTransaction
	if scope == nil {
		return w.runBatchOperation(ctx, spec, execute, artists...)
	}
	entry := scope.origin
	if spec.Origin != nil {
		entry.BasisText = spec.Origin.BasisText
		entry.ProviderKind, entry.Provider, entry.Basis = spec.Origin.ProviderKind, spec.Origin.Provider, spec.Origin.Basis
	}
	if scope.origin.Source != "" {
		spec.Origin, spec.RequestID = &entry, scope.requestID
	}
	result, after, err := operations.RunInTx(scope.withWriteLock(ctx), scope.tx, spec, isolatedMatchStep(execute))
	if err == nil && after != nil {
		scope.afterCommit = append(scope.afterCommit, after)
	}
	return result, err
}
