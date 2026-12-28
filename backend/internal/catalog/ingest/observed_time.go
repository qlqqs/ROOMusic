package ingest

import (
	"context"
	"database/sql"
)

// TrackObservedAtSQL 取 tracks 别名 t 的有效观察时间，即最后一次看到这首曲目的时间。
// 扫描按目录签名跳过的目录只在目录状态上记一次观察，present 曲目取自身与所在目录中较晚的。
// missing 曲目只看自身：转为 missing 时已把当时的有效时间写回，之后目录再被看到与它无关。
const TrackObservedAtSQL = `(CASE WHEN t.source_status='present' THEN GREATEST(t.observed_at,
	(SELECT seen.observed_at FROM library_directory_states seen
	 WHERE seen.root_id=t.source_root_id AND seen.directory=` + TrackDirectorySQL + `)) ELSE t.observed_at END)`

// trackObservedSinceSQL 判断曲目自 since 起是否被看到。先比自身时间，读过的曲目不必再查目录状态。
func trackObservedSinceSQL(since string) string {
	return `(t.observed_at>=` + since + ` OR ` + TrackObservedAtSQL + `>=` + since + `)`
}

// touchObservedAt 在独立的短事务里执行只改 observed_at 的语句。观察时间不属于目录的可见内容，
// 事务内的开关让 tracks 的读取修订号和归组范围触发器跳过这条更新；其他事务里的真正改动照常推进。
func touchObservedAt(ctx context.Context, db TxBeginner, update func(context.Context, *sql.Tx) error) error {
	// 取消扫描不能中断事务，否则会断开持有扫描协调锁的连接。
	ctx = context.WithoutCancel(ctx)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SET LOCAL roomusic.track_observed_only = 'on'`); err != nil {
		return err
	}
	if err := update(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}
