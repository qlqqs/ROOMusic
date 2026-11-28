// 在一致的只读快照中导出显示值。通过 libpq 环境变量选择数据库，标准输出为按对象编号排序的 JSON Lines。
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func main() {
	if err := export(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func export(ctx context.Context) error {
	db, err := sql.Open("pgx", "")
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	out := json.NewEncoder(os.Stdout)
	rows, err := tx.QueryContext(ctx, `SELECT to_jsonb(r),coalesce((SELECT value #>> '{}' FROM catalog_field_layers
 WHERE release_id=r.id AND track_id IS NULL AND field='album_title' AND shown),'') FROM release_effective r ORDER BY r.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var row json.RawMessage
		var album string
		if err = rows.Scan(&row, &album); err != nil {
			return err
		}
		if err = out.Encode(struct {
			Release json.RawMessage `json:"release"`
			Album   string          `json:"album_title"`
		}{row, album}); err != nil {
			return err
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows, err = tx.QueryContext(ctx, "SELECT to_jsonb(t) FROM track_effective t ORDER BY t.id")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var row json.RawMessage
		if err = rows.Scan(&row); err != nil {
			return err
		}
		if err = out.Encode(struct {
			Track json.RawMessage `json:"track"`
		}{row}); err != nil {
			return err
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	return tx.Commit()
}
