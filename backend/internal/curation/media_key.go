package curation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/operations"
)

// 图片和歌词只按对象定位，介绍和简介还需要语言。
type mediaKey struct{ id, lang string }

func (key mediaKey) where(column string) (string, []any) {
	if key.lang != "" {
		return column + "=$1 AND lang=$2", []any{key.id, key.lang}
	}
	return column + "=$1", []any{key.id}
}

func (key mediaKey) removeExternal(ctx context.Context, tx *sql.Tx, table, column, operation string) (sql.Result, error) {
	where, args := key.where(column)
	if operations.FreshRedoID(ctx) == "" {
		where += fmt.Sprintf(" AND operation_id=$%d", len(args)+1)
		args = append(args, operation)
	}
	return tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE "+where, args...)
}

func mediaOwners(ctx context.Context, q operations.Queryer, table, column string, localized bool, ids []string) (map[mediaKey]string, error) {
	lang := "''"
	if localized {
		lang = "lang"
	}
	rows, err := q.QueryContext(ctx, "SELECT "+column+"::text,"+lang+",operation_id::text FROM "+table+" WHERE "+column+"=ANY($1::uuid[])", ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	owners := make(map[mediaKey]string, len(ids))
	for rows.Next() {
		var key mediaKey
		var op string
		if err := rows.Scan(&key.id, &key.lang, &op); err != nil {
			return nil, err
		}
		owners[key] = op
	}
	return owners, rows.Err()
}

type manualMediaChange[T any] struct {
	before, after *T
	owner         mediaKey
	operationID   string
}

// 撤销只能恢复同一对象、同一语言的旧值。删除操作用删除前的快照定位。
func manualSnapshots[T any](before, after *T, identify func(*T) (mediaKey, string)) (manualMediaChange[T], error) {
	change := manualMediaChange[T]{before: before, after: after}
	if after == nil {
		if before == nil {
			return change, errors.New("人工资料操作缺少快照")
		}
		change.owner, _ = identify(before)
		return change, nil
	}
	change.owner, change.operationID = identify(after)
	if before != nil {
		if old, _ := identify(before); old != change.owner {
			change.before = nil
		}
	}
	return change, nil
}
