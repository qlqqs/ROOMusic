package curation

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// 备份期间只持有推进器之间的互斥锁，取消请求仍可立即写入运行终态。
func (r *RedoRunner) advanceBackup(ctx context.Context, tx *sql.Tx, id string) error {
	var reserved bool
	err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended('roomusic/redo/backup/' || id::text,0)) FROM curation_redo_runs
 WHERE id=$1 AND state='running' AND stage='backup'`, id).Scan(&reserved)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !reserved {
		return nil
	}
	if err != nil {
		return err
	}
	name, backupErr := r.backup.BackupBeforeRedo(ctx, r.writer.db)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	row, err := readRedo(tx.QueryRowContext(ctx, "SELECT "+redoColumns+" FROM curation_redo_runs WHERE id=$1 AND state='running' AND stage='backup' FOR UPDATE", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if backupErr != nil {
		reason := i18n.T(backupErr.Error(), backupErr.Error())
		var localized *i18n.Error
		if errors.As(backupErr, &localized) {
			reason = localized.Text
		}
		row.State = "failed"
		row.setReason(reason)
	} else {
		row.BackupName = &name
		row.Stages[row.StageIndex].State = "done"
		row.StageIndex++
		row.Stage = "reset"
		stage := &row.Stages[row.StageIndex]
		stage.State = "running"
		var cutoff time.Time
		if err := tx.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&cutoff); err != nil {
			return err
		}
		row.stamp = &cutoff
		var remaining int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM operations o WHERE o.created_at <= $1 AND o.operation_type<>'revert'
 AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=o.id)`, cutoff).Scan(&remaining); err != nil {
			return err
		}
		stage.Remaining = &remaining
		if _, err := tx.ExecContext(ctx, `INSERT INTO curation_batches(id,tier,actor_id) VALUES ($1,'program',$2)`, id, row.actor); err != nil {
			return err
		}
	}
	if err := row.save(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	r.Wake()
	return nil
}

func (r *RedoRunner) startResetScan(ctx context.Context, runID string) error {
	stale := errors.New("全新重做已离开扫描阶段")
	_, err := r.scans.StartFullScan(ctx, func(tx *sql.Tx, scan string) error {
		result, err := tx.ExecContext(ctx, `UPDATE curation_redo_runs SET scan_id=$2 WHERE id=$1 AND state='running' AND stage='scan' AND scan_id IS NULL`, runID, scan)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err == nil && count == 0 {
			return stale
		}
		return err
	})
	if errors.Is(err, stale) {
		return nil
	}
	return err
}
