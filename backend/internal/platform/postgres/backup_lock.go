package postgres

import (
	"context"
	"database/sql"
)

// BackupAdvisoryLockKey 是备份使用的数据库级会话锁键（ASCII 的 ROOMBACK）。
const BackupAdvisoryLockKey int64 = 0x524f4f4d4241434b

// BackupLockHeld 查询当前数据库是否已有会话持有备份锁。
func BackupLockHeld(ctx context.Context, querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (bool, error) {
	var held bool
	err := querier.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM pg_locks
		WHERE locktype='advisory' AND database=(SELECT oid FROM pg_database WHERE datname=current_database())
		  AND classid=($1::bigint >> 32)::oid AND objid=($1::bigint & 4294967295)::oid
		  AND objsubid=1 AND mode='ExclusiveLock' AND granted)`, BackupAdvisoryLockKey).Scan(&held)
	return held, err
}
