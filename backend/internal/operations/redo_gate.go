package operations

import (
	"context"
	"database/sql"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// 启动与写入先取得同一把事务锁，再用新快照读取运行状态。备份开始前已放行的修改会先提交。
func LockRedoStart(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('roomusic/curation/redo-admission',0))`)
	return err
}

func GuardRedoWrite(ctx context.Context, tx *sql.Tx, manual bool) error {
	if FreshRedoID(ctx) != "" {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('roomusic/curation/redo-admission',0))`); err != nil {
		return err
	}
	var blocked bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_redo_runs WHERE state='running'
 AND (stage IN ('backup','reset') OR ($1 AND mode='redo_settled')))`, manual).Scan(&blocked); err != nil {
		return err
	}
	if blocked {
		return Conflict("redo_running", i18n.T("全库重扫正在进行。请等待当前任务结束。", "A full library rescan is in progress. Wait for it to finish."))
	}
	return nil
}
