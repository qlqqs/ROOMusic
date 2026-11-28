// 在一致的只读快照中导出显示值。通过 libpq 环境变量选择数据库，标准输出为按对象编号排序的 JSON Lines。
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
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
	rows, err := tx.QueryContext(ctx, `SELECT to_jsonb(r),r.title,nullif(btrim(r.edition),''),to_jsonb(r.album_types),
 EXISTS(SELECT FROM release_corrections m WHERE m.release_id=r.id AND m.field='title'),
 catalog_correction_group_title(r.group_id),EXISTS(SELECT FROM curation_correction_scopes s
 WHERE s.release_ids @> ARRAY[r.id] AND s.status='done'
 AND NOT EXISTS(SELECT FROM operations u WHERE u.reverts_operation_id=s.operation_id)
 AND NOT EXISTS(SELECT FROM curation_correction_values v WHERE v.operation_id=s.operation_id AND v.release_id=r.id AND v.withdrawn_by IS NOT NULL))
 FROM release_effective r ORDER BY r.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var row, types json.RawMessage
		var title string
		var edition, group *string
		var manual, done bool
		if err = rows.Scan(&row, &title, &edition, &types, &manual, &group, &done); err != nil {
			return err
		}
		var albums []string
		if err = json.Unmarshal(types, &albums); err != nil {
			return err
		}
		album, _, _ := metadata.AlbumDisplay(title, edition, albums, !done)
		if manual {
			album = title
		} else if group != nil {
			album = *group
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
