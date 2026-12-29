// Package fieldlayers 在目录写事务内按发行维护字段取值表。
package fieldlayers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog/fieldresolve"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistnames"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/writegate"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

// Version 变化时维护入口重新登记搜索与艺人投影，并重算字段。
const Version = 12

// catalog_layer_values 的扫描列或证据来源变化时，同步更新 ingest 的 readReleaseInputs、candidateTracks.persist 和 trackChildren.persist。
const candidateQuery = `SELECT release_id::text,track_id::text,field,layer,source,
 value,evidence,scan_basis,operation_id::text,valid_context FROM catalog_layer_values`

// 同一修正序号时，排在它之后写入的无范围操作先送入 Resolve。
const candidateOrder = ` ORDER BY valid_context->>'written_at' DESC NULLS LAST,source,operation_id`

type objectKey struct {
	release, track string
}

type fieldObject struct {
	fieldresolve.Object
	input []fieldresolve.Candidate
}

var fields = fieldresolve.NewRegistry()

type projected struct {
	ReleaseID string  `json:"release_id"`
	TrackID   *string `json:"track_id"`
	fieldresolve.LayerRow
	EqualsShown *bool `json:"equals_shown"`
}

func RefreshTracks(ctx context.Context, tx *sql.Tx, trackIDs []string) error {
	if len(trackIDs) == 0 {
		return nil
	}
	if err := writegate.Lock(ctx, tx); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT m.release_id::text FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=ANY($1::uuid[])`, trackIDs)
	if err != nil {
		return err
	}
	releases, err := readIDs(rows)
	if err != nil {
		return err
	}
	return RefreshReleases(ctx, tx, releases)
}

func RefreshReleases(ctx context.Context, tx *sql.Tx, releaseIDs []string) error {
	return RefreshScan(ctx, tx, releaseIDs, nil, nil)
}

// RefreshScan 对仅依赖其他发行整体艺名的曲目单独核对程序拆分。
func RefreshScan(ctx context.Context, tx *sql.Tx, releaseIDs, checkRoles, mainContext []string) error {
	if len(releaseIDs) == 0 && len(checkRoles) == 0 {
		return nil
	}
	if err := writegate.Lock(ctx, tx); err != nil {
		return err
	}
	// 按发行编号取得行锁，后续读取候选及替换取值共用本事务。
	if _, err := tx.ExecContext(ctx, `SELECT id FROM releases WHERE id=ANY($1::uuid[]) ORDER BY id FOR NO KEY UPDATE`, slices.Concat(releaseIDs, checkRoles)); err != nil {
		return err
	}
	query := candidateQuery + ` WHERE release_id=ANY($1::uuid[])`
	args := []any{releaseIDs}
	if len(checkRoles) > 0 {
		query += ` OR (release_id=ANY($2::uuid[]) AND field='role_credits' AND layer='scan')`
		args = append(args, checkRoles)
	}
	rows, err := tx.QueryContext(ctx, query+candidateOrder, args...)
	if err != nil {
		return err
	}
	objects, err := loadObjectsWithNames(ctx, tx, rows, mainContext)
	if err != nil {
		return err
	}
	batch, roles := resolveObjects(objects, checkRoles)
	if len(roles) > 0 {
		data, err := json.Marshal(roles)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `WITH changed AS (UPDATE catalog_field_layers f SET value=r.value
 FROM jsonb_to_recordset($1::jsonb) r(release_id uuid,track_id uuid,field text,layer text,source text,value jsonb)
 WHERE (f.release_id,f.track_id,f.field,f.layer,f.source)=(r.release_id,r.track_id,r.field,r.layer,r.source)
 AND f.value IS DISTINCT FROM r.value RETURNING f.release_id)
 SELECT DISTINCT release_id::text FROM changed`, data)
		if err != nil {
			return err
		}
		changed, err := readIDs(rows)
		if err != nil {
			return err
		}
		if len(changed) > 0 {
			if _, err = tx.ExecContext(ctx, `SELECT catalog_refresh_attention($1::uuid[])`, changed); err != nil {
				return err
			}
		}
	}
	if len(releaseIDs) == 0 {
		return nil
	}
	// 曲目移入其他发行后，旧发行上的取值也须在本次替换中删除。
	if _, err := tx.ExecContext(ctx, `DELETE FROM catalog_field_layers f USING tracks t,media m
		WHERE f.track_id=t.id AND t.medium_id=m.id AND m.release_id=ANY($1::uuid[]) AND f.release_id<>ALL($1::uuid[])`, releaseIDs); err != nil {
		return err
	}
	if err := replaceRows(ctx, tx, `f.release_id=ANY($1::uuid[])`, releaseIDs, batch); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `SELECT catalog_refresh_attention($1::uuid[])`, releaseIDs)
	return err
}

func resolveObjects(objects map[objectKey]*fieldObject, checkRoles []string) ([]projected, []projected) {
	var roles []projected
	batch := []projected{}
	for key, obj := range objects {
		var track *string
		if key.track != "" {
			track = &key.track
		}
		resolved := fieldresolve.Resolve(obj.Object, obj.input)
		for _, row := range resolved {
			record := projected{ReleaseID: key.release, TrackID: track, LayerRow: row}
			if _, check := slices.BinarySearch(checkRoles, key.release); check {
				if row.Layer == fieldresolve.Program && row.Field == "role_credits" {
					roles = append(roles, record)
				}
				continue
			}
			if row.Layer == fieldresolve.External && row.Valid {
				if shown, ok := resolved.Display(row.Field); ok {
					field, _ := fields.Field(obj.Type, row.Field)
					same := field.Equal(row.Value, shown.Value)
					record.EqualsShown = &same
				}
			}
			batch = append(batch, record)
		}
	}
	return batch, roles
}

// wantedRows 展开 $2 里的新取值行，sameRow 按唯一键对应表中的行 f。
// 唯一键合成一个数组比较：空的曲目编号视为相同，规划器也无法只按发行编号归并，避免同一发行的行两两比较。
const (
	wantedRows = `wanted AS MATERIALIZED (
 SELECT ARRAY[release_id::text,track_id::text,field,layer,source] AS key,release_id,track_id,field,layer,source,rank,coalesce(value,'null'::jsonb) AS value,valid,shown,evidence,operation_id,equals_shown
 FROM jsonb_to_recordset($2::jsonb) r(release_id uuid,track_id uuid,field text,layer text,source text,
 rank integer,value jsonb,valid boolean,shown boolean,evidence jsonb,operation_id uuid,equals_shown boolean))`
	sameRow       = `ARRAY[f.release_id::text,f.track_id::text,f.field,f.layer,f.source]=n.key`
	updateChanged = `UPDATE catalog_field_layers f SET rank=n.rank,value=n.value,valid=n.valid,shown=n.shown,
 evidence=n.evidence,operation_id=n.operation_id,equals_shown=n.equals_shown FROM wanted n
 WHERE ` + sameRow + ` AND (f.rank,f.value,f.valid,f.shown,f.evidence,f.operation_id,f.equals_shown)
 IS DISTINCT FROM (n.rank,n.value,n.valid,n.shown,n.evidence,n.operation_id,n.equals_shown)`
)

// replaceRows 让范围内的取值行与 batch 相同，只写有差异的行。scope 是对表 f 的条件，以 $1 引用 owner。
func replaceRows(ctx context.Context, tx *sql.Tx, scope string, owner any, batch []projected) error {
	data, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	// 显示行的唯一索引逐行检查，先删除和隐藏旧的显示行，下一条语句再写入新的显示行。
	if _, err = tx.ExecContext(ctx, `WITH `+wantedRows+`,removed AS (
 DELETE FROM catalog_field_layers f WHERE `+scope+` AND NOT EXISTS (SELECT FROM wanted n WHERE `+sameRow+`))
 `+updateChanged+` AND NOT n.shown AND `+scope, owner, data); err != nil {
		return err
	}
	// 可重复读事务的快照可能早于取得目录写锁。全部新行都参与插入，由唯一索引核对快照外的改动，
	// 遇到冲突以 40001 返回，由调用方重试；已有的行不会重写。
	var rows int
	if err = tx.QueryRowContext(ctx, `WITH `+wantedRows+`,updated AS (
 `+updateChanged+` AND n.shown AND `+scope+`),added AS (
 INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown,evidence,operation_id,equals_shown)
 SELECT release_id,track_id,field,layer,source,rank,value,valid,shown,evidence,operation_id,equals_shown FROM wanted
 ON CONFLICT DO NOTHING RETURNING 1)
 SELECT (SELECT count(*) FROM catalog_field_layers f WHERE `+scope+`)+(SELECT count(*) FROM added)`, owner, data).Scan(&rows); err != nil {
		return err
	}
	if rows == len(batch) {
		return nil
	}
	// 快照里的旧行已被其他事务删除时，上面会把它当作新行插入。锁定旧行，让数据库报出 40001。
	if _, err = tx.ExecContext(ctx, `SELECT FROM catalog_field_layers f WHERE `+scope+` FOR KEY SHARE`, owner); err != nil {
		return err
	}
	return fmt.Errorf("取值行重复，预期 %d 行，实际 %d 行", len(batch), rows)
}

// RefreshLyrics 调用方已锁住曲目所属发行，只替换该曲目的歌词取值。
func RefreshLyrics(ctx context.Context, tx *sql.Tx, release, track string) error {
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
	if err = replaceRows(ctx, tx, `f.track_id=$1::uuid AND f.field='lyrics'`, track, batch); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `SELECT catalog_refresh_attention(ARRAY[$1::uuid])`, release)
	return err
}

func loadObjects(ctx context.Context, q queryer, rows *sql.Rows) (map[objectKey]*fieldObject, error) {
	return loadObjectsWithNames(ctx, q, rows, nil)
}

func loadObjectsWithNames(ctx context.Context, q queryer, rows *sql.Rows, mainContext []string) (map[objectKey]*fieldObject, error) {
	defer rows.Close()
	objects := map[objectKey]*fieldObject{}
	for rows.Next() {
		var c fieldresolve.Candidate
		var value, evidence, basis, contextJSON []byte
		if err := rows.Scan(&c.ReleaseID, &c.TrackID, &c.Field, &c.Layer, &c.Source, &value, &evidence, &basis, &c.OperationID, &contextJSON); err != nil {
			return nil, err
		}
		var metadata struct {
			fieldresolve.ValidContext
			CompletedScope bool `json:"completed_scope"`
		}
		if contextJSON != nil {
			if err := json.Unmarshal(contextJSON, &metadata); err != nil {
				return nil, err
			}
		}
		c.ValidContext = metadata.ValidContext
		c.Value, c.Evidence, c.ScanBasis = value, evidence, basis
		key := objectKey{release: c.ReleaseID}
		kind := fieldresolve.Release
		if c.TrackID != nil {
			key.track = *c.TrackID
			kind = fieldresolve.Track
		}
		obj := objects[key]
		if obj == nil {
			obj = &fieldObject{Object: fieldresolve.Object{Type: kind, ScanBasis: map[string]json.RawMessage{}}}
			objects[key] = obj
		}
		if c.Layer == fieldresolve.Scan {
			obj.ScanBasis[c.Field] = basis
			if c.Field == "title" && kind == fieldresolve.Release {
				obj.CompletedScope = metadata.CompletedScope
				obj.ScanBasis["album_title"] = basis
			}
			if string(value) == "null" {
				continue
			}
		}
		obj.input = append(obj.input, c)
	}
	// 外部专有字段和模型识别线索没有对应扫描列，在本次扫描中的依据为 JSON null。
	for _, obj := range objects {
		for _, c := range obj.input {
			if _, ok := obj.ScanBasis[c.Field]; !ok {
				obj.ScanBasis[c.Field] = json.RawMessage("null")
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if len(objects) > 0 {
		if err := applyExternalOrder(ctx, q, objects); err != nil {
			return nil, err
		}
	}
	if err := protectRoleNames(ctx, q, objects, mainContext); err != nil {
		return nil, err
	}
	return objects, nil
}

// 角色拆分与艺人投影共用整体姓名依据。本批新扫描的艺人可能尚未进入艺人投影。
func protectRoleNames(ctx context.Context, q queryer, objects map[objectKey]*fieldObject, mainContext []string) error {
	if err := textnorm.LoadEmbedded(); err != nil {
		return err
	}
	var keys []string
	for _, obj := range objects {
		for _, c := range obj.input {
			if c.Field != "role_credits" || c.Layer != fieldresolve.Scan {
				continue
			}
			var credits []fieldresolve.Credit
			if err := json.Unmarshal(c.Value, &credits); err != nil {
				return err
			}
			for _, credit := range credits {
				for _, name := range metadata.CanonicalArtistNames(credit.Name) {
					if len(metadata.RoleCreditJoins(name, false)) > 0 {
						keys = append(keys, textnorm.Text(name))
					}
				}
			}
		}
	}
	if len(keys) == 0 {
		return nil
	}
	known := map[string]bool{}
	for _, obj := range objects {
		var main []fieldresolve.Candidate
		for _, c := range obj.input {
			if c.Field == "artist" || c.Field == "album_artist" {
				main = append(main, c)
			}
		}
		for _, row := range fieldresolve.Resolve(obj.Object, main) {
			if !row.Shown {
				continue
			}
			var raw string
			if err := json.Unmarshal(row.Value, &raw); err != nil {
				return err
			}
			for _, name := range metadata.CanonicalArtistNames(raw) {
				known[textnorm.Text(name)] = true
			}
		}
	}
	if len(mainContext) > 0 {
		rows, err := q.QueryContext(ctx, `SELECT DISTINCT value #>> '{}' FROM catalog_field_layers WHERE release_id=ANY($1::uuid[])
 AND shown AND field IN ('album_artist','artist') AND value<>'null'::jsonb`, mainContext)
		if err != nil {
			return err
		}
		names, err := readIDs(rows)
		if err != nil {
			return err
		}
		for _, raw := range names {
			for _, name := range metadata.CanonicalArtistNames(raw) {
				known[textnorm.Text(name)] = true
			}
		}
	}
	known, err := artistnames.Protect(ctx, q, known, keys, nil)
	if err != nil {
		return err
	}
	for _, obj := range objects {
		obj.ProtectedRoleName = func(name string) bool { return known[textnorm.Text(name)] }
	}
	return nil
}

func readIDs(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// Preview 在同一组候选中撤下操作，并按同一声明表推导撤销后的字段。
func Preview(ctx context.Context, q queryer, kind, id, field, owner string, prior *fieldresolve.Candidate) (json.RawMessage, error) {
	return preview(ctx, q, kind, id, field, "operation_id IS DISTINCT FROM $2::uuid", owner, prior)
}

func PreviewManualClear(ctx context.Context, q queryer, kind, id, field string) (json.RawMessage, error) {
	return preview(ctx, q, kind, id, field, "(layer <> 'manual' OR field <> $2)", field, nil)
}

func preview(ctx context.Context, q queryer, kind, id, field, filter, param string, prior *fieldresolve.Candidate) (json.RawMessage, error) {
	predicate := "release_id=$1 AND track_id IS NULL"
	if kind == "track" {
		predicate = "track_id=$1"
	}
	rows, err := q.QueryContext(ctx, candidateQuery+" WHERE "+predicate+" AND "+filter+candidateOrder, id, param)
	if err != nil {
		return nil, err
	}
	objects, err := loadObjects(ctx, q, rows)
	if err != nil {
		return nil, err
	}
	for _, obj := range objects {
		if prior != nil {
			obj.input = append(obj.input, *prior)
		}
		row, _ := fieldresolve.Resolve(obj.Object, obj.input).Display(field)
		return row.Value, nil
	}
	return nil, sql.ErrNoRows
}
