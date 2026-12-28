package maintenance

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/writegate"
)

const staleWorkBatchLimit = 10000

type stalePhase struct{ BuildID, Phase, Kind string }

// purgeStaleBuilds 删除不属于任何当前构建的工作行与阶段行。build_id 每次随机生成，被替换后不会再成为当前构建。
func purgeStaleBuilds(ctx context.Context, conn *sql.Conn, logger *slog.Logger) error {
	for {
		phase, err := nextStalePhase(ctx, conn)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err = purgeStalePhase(ctx, conn, logger, phase); err != nil {
			return err
		}
	}
}

// nextStalePhase 只查阶段表：工作行的外键保证它们都有阶段行，而阶段表每次构建只有几行。
func nextStalePhase(ctx context.Context, conn *sql.Conn) (stalePhase, error) {
	var phase stalePhase
	err := conn.QueryRowContext(ctx, `SELECT p.build_id::text,p.phase,p.subject_kind FROM catalog_projection_phases p
  WHERE NOT EXISTS (SELECT 1 FROM catalog_projection_state s WHERE s.build_id=p.build_id)
  ORDER BY p.build_id,p.phase LIMIT 1`).Scan(&phase.BuildID, &phase.Phase, &phase.Kind)
	return phase, err
}

func purgeStalePhase(ctx context.Context, conn *sql.Conn, logger *slog.Logger, phase stalePhase) error {
	started := time.Now()
	after, total := "00000000-0000-0000-0000-000000000000", 0
	for {
		batchStarted := time.Now()
		last, deleted, err := deleteStaleWork(ctx, conn, phase, after)
		if err != nil {
			return err
		}
		total += deleted
		if deleted < staleWorkBatchLimit {
			break
		}
		after = last
		if err = wait(ctx, batchYield(time.Since(batchStarted))); err != nil {
			return err
		}
	}
	// 外键检查会经过刚删除、尚未清理的索引项，放在 CATP 之外，不让目录写者等它。
	if _, err := conn.ExecContext(ctx, `DELETE FROM catalog_projection_phases WHERE build_id=$1::uuid AND phase=$2`, phase.BuildID, phase.Phase); err != nil {
		return err
	}
	logger.InfoContext(ctx, "已清理目录投影旧构建的阶段", "event", "catalog_projection_stale_phase_purged", "module", "catalog",
		"build_id", phase.BuildID, "phase", phase.Phase, "deleted", total, "elapsed_ms", time.Since(started).Milliseconds())
	return nil
}

// deleteStaleWork 按对象编号次序删一批，返回本批最后一个对象，下一批从它之后开始，不重复经过已删除的索引项。
// 移除音乐目录也在 CATP 内删工作行；同样先取 CATP，两边不会交叉等待行锁。
func deleteStaleWork(ctx context.Context, conn *sql.Conn, phase stalePhase, after string) (last string, deleted int, err error) {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback()
	if err = writegate.Lock(ctx, tx); err != nil {
		return "", 0, err
	}
	err = tx.QueryRowContext(ctx, `WITH deleted AS (
  DELETE FROM catalog_projection_work WHERE ctid=ANY(ARRAY(SELECT ctid FROM catalog_projection_work
   WHERE build_id=$1::uuid AND phase=$2 AND subject_kind=$3 AND subject_id>$4::uuid
   ORDER BY subject_id LIMIT $5)) RETURNING subject_id)
  SELECT subject_id::text,count(*) OVER () FROM deleted ORDER BY subject_id DESC LIMIT 1`,
		phase.BuildID, phase.Phase, phase.Kind, after, staleWorkBatchLimit).Scan(&last, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return after, 0, nil
	}
	if err != nil {
		return "", 0, err
	}
	return last, deleted, tx.Commit()
}
