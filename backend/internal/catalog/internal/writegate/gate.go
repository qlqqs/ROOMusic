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

type transactionKey struct{}
type transactionLock struct {
	tx   *sql.Tx
	held bool
}

// BatchContext 供同一事务中串行的操作复用写锁，首次请求锁时仍遵循原操作锁序。
func BatchContext(tx *sql.Tx) func(context.Context) context.Context {
	batch := &transactionLock{tx: tx}
	return func(ctx context.Context) context.Context {
		if existing, _ := ctx.Value(transactionKey{}).(*transactionLock); existing != nil && existing.tx == tx {
			return ctx
		}
		return context.WithValue(ctx, transactionKey{}, batch)
	}
}

// Lock 必须在发行、曲目等业务行锁之前取得；操作记录锁仍按既有顺序先取。
// CATP 与扫描、迁移、operations 和维护选主分别使用不同键空间；同一 schema 的写者互斥。
func Lock(ctx context.Context, tx Execer) error {
	batch, _ := ctx.Value(transactionKey{}).(*transactionLock)
	sameTx := batch != nil && batch.tx == tx
	if sameTx && batch.held {
		return nil
	}
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1::integer, hashtext(current_schema()))`, 0x43415450)
	if err == nil && sameTx {
		batch.held = true
	}
	return err
}
