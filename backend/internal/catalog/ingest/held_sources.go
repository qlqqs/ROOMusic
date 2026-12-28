package ingest

import (
	"context"
	"database/sql"
	"slices"
)

// 本轮读取失败、已有曲目需要原样保留的来源范围。
const (
	HeldFile      = "file"
	HeldDirectory = "directory"
	HeldCueSheet  = "cue_sheet"
)

// heldSourceMatches 同时用于身份配对排除与观察时间更新，t 为 tracks 别名。
const heldSourceMatches = `EXISTS (SELECT 1 FROM scan_held_sources h
 WHERE h.scan_run_id=$1::uuid AND h.root_id=$2::uuid AND (
 (h.kind='file' AND t.relative_path=h.relative_path) OR
 (h.kind='directory' AND left(t.relative_path,length(h.relative_path)+1)=h.relative_path||'/') OR
 (h.kind='cue_sheet' AND t.cue_sheet_path=h.relative_path)))`

// HoldSource 登记本轮保住的来源；重复登记不新增行。
func HoldSource(ctx context.Context, db Execer, scanID, rootID, kind, relativePath string) error {
	_, err := HoldSourceOnce(ctx, db, scanID, rootID, kind, relativePath)
	return err
}

func HoldSourceOnce(ctx context.Context, db Execer, scanID, rootID, kind, relativePath string) (bool, error) {
	result, err := db.ExecContext(ctx, `INSERT INTO scan_held_sources(scan_run_id,root_id,kind,relative_path)
 VALUES($1::uuid,$2::uuid,$3,$4) ON CONFLICT DO NOTHING`, scanID, rootID, kind, relativePath)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

// HeldSourceDB 读取保住的来源，并为更新观察时间单独开启事务。
type HeldSourceDB interface {
	StagingDB
	TxBeginner
}

// TouchHeldSources 只更新 present 曲目的观察时间，不改变元数据或恢复 missing 曲目。
// 返回这些曲目所在的碟：读不了的子目录会保住整棵子树，它们可能在本轮读过的目录之外。
func TouchHeldSources(ctx context.Context, db HeldSourceDB, scanID, rootID string) ([]string, error) {
	var held bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM scan_held_sources WHERE scan_run_id=$1 AND root_id=$2)`, scanID, rootID).Scan(&held)
	if err != nil || !held {
		return nil, err
	}
	var media []string
	err = touchObservedAt(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `WITH touched AS (
 UPDATE tracks t SET observed_at=NOW()
 WHERE t.source_root_id=$2::uuid AND t.source_status='present' AND `+heldSourceMatches+` RETURNING t.medium_id
 ) SELECT DISTINCT medium_id::text FROM touched`, scanID, rootID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var medium string
			if err := rows.Scan(&medium); err != nil {
				return err
			}
			media = append(media, medium)
		}
		return rows.Err()
	})
	return media, err
}

// HoldIncompleteDirectories 在范围对齐后撤回整个受影响的归组范围，保住已有物理及虚拟曲目。
// 目录按直属文件匹配，根目录也只保住根下的文件。
func HoldIncompleteDirectories(ctx context.Context, db Execer, scanID, rootID string, directories []string) error {
	_, err := db.ExecContext(ctx, `WITH affected AS (
 SELECT DISTINCT organization_scope FROM scan_observations
 WHERE scan_run_id=$1 AND root_id=$2 AND (
   observation->>'directory'=ANY($3::text[]) OR regexp_replace(fingerprint_path,'(^|/)[^/]*$','')=ANY($3))
 ), discarded AS (
 DELETE FROM scan_observations WHERE scan_run_id=$1 AND root_id=$2
 AND organization_scope IN (SELECT organization_scope FROM affected) RETURNING relative_path
 )
 INSERT INTO scan_held_sources(scan_run_id,root_id,kind,relative_path)
 SELECT $1::uuid,$2::uuid,'file',t.relative_path FROM tracks t WHERE t.source_root_id=$2 AND t.source_status='present'
 AND `+trackInDirectoriesSQL("$3")+`
 UNION
 SELECT $1::uuid,$2::uuid,'file',t.relative_path FROM discarded d JOIN tracks t ON t.source_root_id=$2 AND t.source_status='present'
 AND md5(t.relative_path)=md5(d.relative_path) AND t.relative_path=d.relative_path
 ON CONFLICT DO NOTHING`, scanID, rootID, directories)
	return err
}

// DiscardStagedSheet 撤回这张 sheet 本轮已暂存的虚拟轨，返回删掉的相对路径；sheet 由调用方另行保住。
func DiscardStagedSheet(ctx context.Context, db StagingDB, scanID, rootID, sheet string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `DELETE FROM scan_observations WHERE scan_run_id=$1 AND root_id=$2
 AND observation->>'cue_sheet_path'=$3 RETURNING relative_path`, scanID, rootID, sheet)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, rows.Err()
}

// RootHasPresentTracks 为扫描空根保护查询既有来源。
func RootHasPresentTracks(ctx context.Context, db queryer, rootID string) (bool, error) {
	var present bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tracks WHERE source_root_id=$1::uuid AND source_status='present')`, rootID).Scan(&present)
	return present, err
}

// DiscardedFile 是撤回一个变化文件的结果：删掉的暂存行所在范围与相对路径，以及新登记保住的来源数。
type DiscardedFile struct {
	Scopes, Paths []string
	Held          int64
}

// DiscardChangedFile 同时保住物理来源和受影响的 CUE sheet，撤回本轮已暂存的观察和缓存。
func DiscardChangedFile(ctx context.Context, db StagingDB, scanID, rootID, path string) (DiscardedFile, error) {
	rows, err := db.QueryContext(ctx, `WITH sheets AS MATERIALIZED (
 SELECT observation->>'cue_sheet_path' AS path FROM scan_observations
 WHERE scan_run_id=$1 AND root_id=$2 AND fingerprint_path=$3 AND observation ? 'cue_sheet_path'
 UNION SELECT cue_sheet_path FROM tracks WHERE source_root_id=$2 AND source_status='present'
 AND cue_parent_relative_path=$3 AND cue_sheet_path IS NOT NULL
 ),held AS (
 INSERT INTO scan_held_sources(scan_run_id,root_id,kind,relative_path)
 SELECT $1::uuid,$2::uuid,'file',$3::text UNION ALL SELECT $1::uuid,$2::uuid,'cue_sheet',path FROM sheets
 ON CONFLICT DO NOTHING RETURNING 1
 ), discarded AS (
 DELETE FROM scan_observations WHERE scan_run_id=$1 AND root_id=$2 AND
 (fingerprint_path=$3 OR observation->>'cue_sheet_path' IN (SELECT path FROM sheets))
 RETURNING organization_scope,relative_path
 ),cache AS (DELETE FROM library_parse_cache WHERE root_id=$2 AND relative_path=$3)
 SELECT organization_scope,relative_path,(SELECT count(*) FROM held) FROM discarded
 UNION ALL SELECT NULL,NULL,(SELECT count(*) FROM held) WHERE NOT EXISTS (SELECT FROM discarded)`, scanID, rootID, path)
	if err != nil {
		return DiscardedFile{}, err
	}
	defer rows.Close()
	var result DiscardedFile
	for rows.Next() {
		var scope, discarded *string
		if err := rows.Scan(&scope, &discarded, &result.Held); err != nil {
			return DiscardedFile{}, err
		}
		if scope != nil {
			result.Paths = append(result.Paths, *discarded)
			if !slices.Contains(result.Scopes, *scope) {
				result.Scopes = append(result.Scopes, *scope)
			}
		}
	}
	return result, rows.Err()
}
