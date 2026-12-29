package fieldlayers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/writegate"
)

// 对照用的整删整插：先删掉范围内的全部取值行，再写入全部新行。取值计算与正式入口共用，只有写入方式不同。
func rebuildReleases(ctx context.Context, tx *sql.Tx, releaseIDs []string) error {
	if err := writegate.Lock(ctx, tx); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, candidateQuery+` WHERE release_id=ANY($1::uuid[])`+candidateOrder, releaseIDs)
	if err != nil {
		return err
	}
	objects, err := loadObjects(ctx, tx, rows)
	if err != nil {
		return err
	}
	batch, _ := resolveObjects(objects, nil)
	if _, err := tx.ExecContext(ctx, `DELETE FROM catalog_field_layers WHERE release_id=ANY($1::uuid[])`, releaseIDs); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM catalog_field_layers f USING tracks t,media m
		WHERE f.track_id=t.id AND t.medium_id=m.id AND m.release_id=ANY($1::uuid[])`, releaseIDs); err != nil {
		return err
	}
	if err := insertAllRows(ctx, tx, batch); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `SELECT catalog_refresh_attention($1::uuid[])`, releaseIDs)
	return err
}

func rebuildLyrics(ctx context.Context, tx *sql.Tx, release, track string) error {
	rows, err := tx.QueryContext(ctx, candidateQuery+` WHERE release_id=$1 AND track_id=$2 AND field='lyrics'`+candidateOrder, release, track)
	if err != nil {
		return err
	}
	objects, err := loadObjects(ctx, tx, rows)
	if err != nil {
		return err
	}
	batch, _ := resolveObjects(objects, nil)
	batch = slices.DeleteFunc(batch, func(r projected) bool { return r.Field != "lyrics" })
	if _, err = tx.ExecContext(ctx, `DELETE FROM catalog_field_layers WHERE track_id=$1 AND field='lyrics'`, track); err != nil {
		return err
	}
	if err = insertAllRows(ctx, tx, batch); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `SELECT catalog_refresh_attention(ARRAY[$1::uuid])`, release)
	return err
}

func insertAllRows(ctx context.Context, tx *sql.Tx, batch []projected) error {
	data, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown,evidence,operation_id,equals_shown)
		SELECT release_id,track_id,field,layer,source,rank,coalesce(value,'null'::jsonb),valid,shown,evidence,operation_id,equals_shown
		FROM jsonb_to_recordset($1::jsonb) r(release_id uuid,track_id uuid,field text,layer text,source text,
		rank integer,value jsonb,valid boolean,shown boolean,evidence jsonb,operation_id uuid,equals_shown boolean)
		ON CONFLICT (release_id,track_id,field,layer,source) DO NOTHING`, data)
	if err != nil {
		return err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if inserted != int64(len(batch)) {
		return fmt.Errorf("取值行重复，预期写入 %d 行，实际写入 %d 行", len(batch), inserted)
	}
	return nil
}
