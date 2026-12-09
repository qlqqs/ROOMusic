package curation

import (
	"context"
	"database/sql"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

// 截止时间在进入 reset 时固定。游标与本批撤销在同一事务提交，单条失败也能越过。
const freshResetCandidates = ` FROM operations o JOIN curation_redo_runs run ON run.id=$1
 WHERE o.operation_type<>'revert' AND o.created_at<=run.stage_stamp
 AND (run.reset->>'cursor_id' IS NULL OR (o.created_at,o.id) <
 ((run.reset->>'cursor_time')::timestamptz,(run.reset->>'cursor_id')::uuid))
 AND NOT EXISTS(SELECT FROM operations undone WHERE undone.reverts_operation_id=o.id)`

func (r *RedoRunner) advanceReset(ctx context.Context, tx *sql.Tx, row *redoRow) (bool, error) {
	ctx = operations.WithFreshRedo(ctx, row.ID)
	rows, err := tx.QueryContext(ctx, `SELECT o.id,o.operation_type,o.created_at`+freshResetCandidates+
		` ORDER BY o.created_at DESC,o.id DESC LIMIT 50`, row.ID)
	if err != nil {
		return false, err
	}
	var batch []operations.RevertCandidate
	for rows.Next() {
		var op operations.RevertCandidate
		if err := rows.Scan(&op.ID, &op.Type, &op.CreatedAt); err != nil {
			rows.Close()
			return false, err
		}
		batch = append(batch, op)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, err
	}
	if len(batch) == 0 {
		*row.Stages[row.StageIndex].Remaining = 0
		if err := snapshotRedoPersonal(ctx, tx); err != nil {
			return false, err
		}
		if err := r.sweepFreshRedo(ctx, tx, row); err != nil {
			return false, err
		}
		if err := restoreRedoPersonal(ctx, tx); err != nil {
			return false, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE curation_redo_runs SET reset=(reset-'cursor_id'-'cursor_time')||jsonb_build_object('swept_through',stage_stamp) WHERE id=$1`, row.ID); err != nil {
			return false, err
		}
		_, err := tx.ExecContext(ctx, `UPDATE curation_batches SET closed_at=clock_timestamp() WHERE id=$1`, row.ID)
		return err == nil, err
	}
	structural := false
	for _, op := range batch {
		switch op.Type {
		case "release_claim", "release_merge", "release_auto_merge", "release_group_change", "artist_merge", "artist_rename", "release_correction", "track_correction", "model_correction", "external_link", "release_auto_correction", "track_auto_correction":
			structural = true
		}
	}
	if structural {
		if err := snapshotRedoPersonal(ctx, tx); err != nil {
			return false, err
		}
	}
	corrections := new(correctionRevertBatch)
	for _, op := range batch {
		// 其他种类的撤销可能读取当前投影；先发布前面连续的模型修正。
		if op.Type != correctionMode && len(corrections.fields.Releases) > 0 {
			if err := corrections.publish(ctx, tx); err != nil {
				return false, err
			}
			corrections = new(correctionRevertBatch)
		}
		if op.Type == "artist_split" || op.Type == "model_correction_withdrawal" {
			row.recordResetFailure(op.Type, "not_revertible")
			continue
		}
		if err := r.revertResetItem(ctx, tx, row, op, corrections); err != nil {
			return false, err
		}
	}
	if err := corrections.publish(ctx, tx); err != nil {
		return false, err
	}
	if structural {
		if err := restoreRedoPersonal(ctx, tx); err != nil {
			return false, err
		}
	}
	last := batch[len(batch)-1]
	if _, err := tx.ExecContext(ctx, `UPDATE curation_redo_runs SET reset=reset||jsonb_build_object(
 'cursor_time',$2::timestamptz,'cursor_id',$3::uuid) WHERE id=$1`, row.ID, last.CreatedAt, last.ID); err != nil {
		return false, err
	}
	remaining := row.Stages[row.StageIndex].Remaining
	*remaining = max(0, *remaining-len(batch))
	return false, nil
}

func (r *RedoRunner) revertResetItem(ctx context.Context, tx *sql.Tx, row *redoRow, op operations.RevertCandidate, corrections *correctionRevertBatch) error {
	if _, err := tx.ExecContext(ctx, "SAVEPOINT redo_item"); err != nil {
		return err
	}
	spec, execute, err := r.reverter.revertOperation(row.actor, row.ID, "", op)
	previousFields := corrections.fields
	if err == nil {
		if kind, ok := r.reverter.kinds[op.Type].(CorrectionOperations); ok {
			execute = operations.RevertExecutor(batchCorrectionOperations{kind, corrections}, op.ID)
		}
		spec.BatchID = row.ID
		var result operations.Result
		var after func()
		result, after, err = operations.RunInTx(ctx, tx, spec, execute)
		if err == nil && !result.Replayed {
			row.Reset.Reverted++
			if after != nil {
				row.afterCommit = append(row.afterCommit, after)
			}
		}
	}
	if err != nil {
		corrections.fields = previousFields
		if ctx.Err() != nil || errors.Is(err, operations.ErrUnavailable) {
			return err
		}
		if _, rollbackErr := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT redo_item"); rollbackErr != nil {
			return rollbackErr
		}
		_, code, _ := operations.Problem(err)
		if code == "operation_failed" {
			r.writer.logger.WarnContext(ctx, "全库重做无法撤销操作", "run_id", row.ID, "operation_id", op.ID, "operation_type", op.Type, "error", err)
		}
		row.recordResetFailure(op.Type, code)
	}
	_, err = tx.ExecContext(ctx, "RELEASE SAVEPOINT redo_item")
	return err
}

func (row *redoRow) recordResetFailure(kind, code string) {
	for i := range row.Reset.Failed {
		failure := &row.Reset.Failed[i]
		if failure.Type == kind && failure.Code == code {
			failure.Count++
			return
		}
	}
	row.Reset.Failed = append(row.Reset.Failed, apicontract.RedoResetFailure{Type: kind, Code: code, Count: 1})
}
