// Package writegate 提供目录事实与投影共用的短事务写锁。
package writegate

import (
	"context"
	"database/sql"
)

// Execer 只要求调用方已持有事务的执行能力，不在本包开启事务。
type Execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

type heldTransaction struct{}

// LockTransaction 将已取得的目录锁限定在该事务中，供同一调用链的投影步骤复用。
func LockTransaction(ctx context.Context, tx *sql.Tx) (context.Context, error) {
	if err := Lock(ctx, tx); err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, heldTransaction{}, tx), nil
}

// Lock 必须在发行、曲目等业务行锁之前取得；操作记录锁仍按既有顺序先取。
// CATP 与扫描、迁移、operations 和维护选主分别使用不同键空间；同一 schema 的写者互斥。
func Lock(ctx context.Context, tx Execer) error {
	if held, ok := ctx.Value(heldTransaction{}).(*sql.Tx); ok && tx == held {
		return nil
	}
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1::integer, hashtext(current_schema()))`, 0x43415450)
	return err
}
