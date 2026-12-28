package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// scan_observations 是一次扫描中某个 root 的暂存表：library 遍历时写入，catalog 按 organization scope
// 分页读取并整理，再逐候选写入 Release 图。表为 UNLOGGED，暂存行随扫描清理，只对 scan_runs 和 library_roots
// 设外键，不引用曲目或发行。除 JSON 载荷外，行上还有
// 身份规划用的专用列：暂存时写入来源身份与指纹依据，其余由 PlanStagedRoot 填写。

const (
	maxStagedObservationBytes     = 24 << 20
	stagedScopePageSize           = 256
	maxStagedObservationsPerScope = 10000
)

// StagingDB 是读写扫描暂存表所需的最小数据库能力。
type StagingDB interface {
	Execer
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// queryer 是读取扫描暂存表所需的最小数据库能力。
type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// StageObservation 把 observation 写入 scanID 中 rootID 的暂存表；同一相对路径再次暂存会覆盖，并清除该行
// 已有的规划结果。调用方必须先校验 observation 里的相对路径与 CUE 引用是安全的（路径校验属于 library）。
func StageObservation(ctx context.Context, database StagingDB, scanID, rootID string, observation SourceObservation) error {
	scope := OrganizationScope(observation)
	observation.ArtworkScope = artworkScope(observation)
	// 同一个 artworkScope 只保留第一份内嵌封面（含延迟读取）。
	if len(observation.Artwork) > 0 || observation.ArtworkDeferred {
		var alreadyStaged bool
		// 封面范围包含标签文本。索引用固定长度摘要，查重时再比较完整范围。
		if err := database.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM scan_observations WHERE scan_run_id=$1::uuid AND root_id=$2::uuid
			AND organization_scope=$3 AND md5(observation->>'artwork_scope')=md5($4)
			AND observation->>'artwork_scope'=$4
			AND (observation ? 'artwork' OR observation ? 'artwork_deferred'))`, scanID, rootID, scope, observation.ArtworkScope).Scan(&alreadyStaged); err != nil {
			return err
		}
		if alreadyStaged {
			observation.Artwork = nil
			observation.ArtworkMIME = ""
			observation.ArtworkDeferred = false
			observation.ArtworkRelativePath = ""
		}
	}
	payload, err := json.Marshal(observation)
	if err != nil {
		return fmt.Errorf("marshal staged observation: %w", err)
	}
	if len(payload) > maxStagedObservationBytes {
		return errors.New("staged observation exceeds bound")
	}
	// 指纹依据：物理轨取自身文件，CUE 虚拟轨取父文件。没有文件状态时大小与修改时间都记为空。
	fingerprintPath := NormalizedPath(observation.RelativePath)
	if isCueObservation(observation) {
		fingerprintPath = cueParentPath(observation)
	}
	var size, modifiedAt, createdAt any
	if !observation.SourceModifiedAt.IsZero() {
		size = observation.SourceSize
		// PostgreSQL 的时间精度是微秒；先截断，之后与曲目表里的已存值才能按相等比较。
		modifiedAt = observation.SourceModifiedAt.UTC().Truncate(time.Microsecond)
	}
	if !observation.SourceCreatedAt.IsZero() {
		createdAt = observation.SourceCreatedAt.UTC().Truncate(time.Microsecond)
	}
	_, err = database.ExecContext(ctx, `INSERT INTO scan_observations(scan_run_id,root_id,organization_scope,relative_path,observation,
			source_identity,fingerprint_path,source_size,source_modified_at,source_created_at,content_fingerprint,cue_index_frames,cue_end_frames)
		VALUES($1::uuid,$2::uuid,$3,$4,$5::jsonb,$6,$7,$8,$9,$10,$11,$12,$13)
		ON CONFLICT(scan_run_id,root_id,relative_path) DO UPDATE SET organization_scope=EXCLUDED.organization_scope,observation=EXCLUDED.observation,
			source_identity=EXCLUDED.source_identity,fingerprint_path=EXCLUDED.fingerprint_path,source_size=EXCLUDED.source_size,
			source_modified_at=EXCLUDED.source_modified_at,source_created_at=EXCLUDED.source_created_at,content_fingerprint=EXCLUDED.content_fingerprint,
			cue_index_frames=EXCLUDED.cue_index_frames,cue_end_frames=EXCLUDED.cue_end_frames,
			candidate_key=NULL,matched_track_id=NULL,planned_track_id=NULL,planned_release_id=NULL,previous_release_id=NULL,content_changed=FALSE,withheld=FALSE,planned=FALSE,observed_at=NOW()`,
		scanID, rootID, scope, observation.RelativePath, payload,
		SourceIdentityForObservation(rootID, observation), nullableString(fingerprintPath), size, modifiedAt, createdAt,
		nullableString(observation.ContentFingerprint), nullableCueFrame(observation.CueIndexFrames, observation.CueIndexPresent), nullableCueFrame(observation.CueEndFrames, observation.CueEndPresent))
	return err
}

// StagedScopes 返回 rootID 在本次扫描中 organization_scope 大于 after 的下一页待写入 scope（升序，页大小有界）。
// 被规划暂缓的 scope 不在其中。没有更多 scope 时返回空切片；逐页传入上一页最后一个 scope 即可遍历全部。
func StagedScopes(ctx context.Context, database queryer, scanID, rootID, after string) ([]string, error) {
	return stagedScopePage(ctx, database, scanID, rootID, after, false)
}

// CountPlannedScopes 返回本根已规划且未暂缓的不同 scope 数，与保存分页使用同一谓词。
func CountPlannedScopes(ctx context.Context, database queryer, scanID, rootID string) (int64, error) {
	var count int64
	err := database.QueryRowContext(ctx, `SELECT COUNT(DISTINCT organization_scope) FROM scan_observations
  WHERE scan_run_id=$1::uuid AND root_id=$2::uuid AND planned AND NOT withheld`, scanID, rootID).Scan(&count)
	return count, err
}

// PlannedStagedScopes 用于带反馈的保存阶段，只返回固定分母包含的已规划 scope。
func PlannedStagedScopes(ctx context.Context, database queryer, scanID, rootID, after string) ([]string, error) {
	return scopePage(ctx, database, scanID, rootID, after, false, true)
}

func stagedScopePage(ctx context.Context, database queryer, scanID, rootID, after string, includeWithheld bool) ([]string, error) {
	return scopePage(ctx, database, scanID, rootID, after, includeWithheld, false)
}

func scopePage(ctx context.Context, database queryer, scanID, rootID, after string, includeWithheld, plannedOnly bool) ([]string, error) {
	rows, err := database.QueryContext(ctx, `SELECT DISTINCT organization_scope FROM scan_observations
		WHERE scan_run_id=$1::uuid AND root_id=$2::uuid AND organization_scope>$3 AND ($4 OR NOT withheld) AND (NOT $6 OR planned)
		ORDER BY organization_scope LIMIT $5`, scanID, rootID, after, includeWithheld, stagedScopePageSize, plannedOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	scopes := make([]string, 0, stagedScopePageSize)
	for rows.Next() {
		var scope string
		if err := rows.Scan(&scope); err != nil {
			return nil, err
		}
		scopes = append(scopes, scope)
	}
	return scopes, rows.Err()
}

// ErrInvalidStagedScope 只表示单个范围的数据无法整理，数据库错误原样返回。
var ErrInvalidStagedScope = errors.New("invalid staged organization scope")

// LoadStagedScope 按相对路径顺序读取一个 organization scope 的全部暂存观察；超过上限时返回错误而不是无界读取。
func LoadStagedScope(ctx context.Context, database queryer, scanID, rootID, scope string) ([]SourceObservation, error) {
	return loadStagedScope(ctx, database, scanID, rootID, scope, true)
}

// loadStagedScope 的 withArtwork 为假时不读取封面字节：规划只需要整理结果，不需要封面。
func loadStagedScope(ctx context.Context, database queryer, scanID, rootID, scope string, withArtwork bool) ([]SourceObservation, error) {
	column := "observation"
	if !withArtwork {
		column = "observation - 'artwork'"
	}
	rows, err := database.QueryContext(ctx, `SELECT `+column+`,source_size,source_modified_at,source_created_at FROM scan_observations
		WHERE scan_run_id=$1::uuid AND root_id=$2::uuid AND organization_scope=$3
		ORDER BY relative_path LIMIT $4`, scanID, rootID, scope, maxStagedObservationsPerScope+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	observations := make([]SourceObservation, 0, 64)
	for rows.Next() {
		var raw []byte
		var sourceSize sql.NullInt64
		var sourceModifiedAt, sourceCreatedAt sql.NullTime
		if err := rows.Scan(&raw, &sourceSize, &sourceModifiedAt, &sourceCreatedAt); err != nil {
			return nil, err
		}
		var observation SourceObservation
		if err := json.Unmarshal(raw, &observation); err != nil {
			return nil, fmt.Errorf("%w: decode staged observation: %w", ErrInvalidStagedScope, err)
		}
		if sourceSize.Valid {
			observation.SourceSize = sourceSize.Int64
		}
		if sourceModifiedAt.Valid {
			observation.SourceModifiedAt = sourceModifiedAt.Time
		}
		if sourceCreatedAt.Valid {
			observation.SourceCreatedAt = sourceCreatedAt.Time
		}
		observations = append(observations, observation)
		if len(observations) > maxStagedObservationsPerScope {
			return nil, fmt.Errorf("%w: staged organization scope exceeds bound", ErrInvalidStagedScope)
		}
	}
	return observations, rows.Err()
}

// StagedScanIDs 列出任一暂存表中还有记录的扫描，供持锁方核实终态后清理。
func StagedScanIDs(ctx context.Context, database queryer) ([]string, error) {
	rows, err := database.QueryContext(ctx, `SELECT scan_run_id::text FROM (
		SELECT scan_run_id FROM scan_observations UNION SELECT scan_run_id FROM scan_held_sources
	) staged`)
	if err != nil {
		return nil, err
	}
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

// ClearScansStaging 清理调用方已经确认终态的扫描暂存；终态判断与协调锁由 library 负责。
// 分块传参避免把恢复清理变成无界的 SQL 参数集合，不读取其他能力的私有表。
func ClearScansStaging(ctx context.Context, database Execer, scanIDs []string) error {
	for start := 0; start < len(scanIDs); start += 256 {
		if _, err := database.ExecContext(ctx, `DELETE FROM scan_observations WHERE scan_run_id=ANY($1::uuid[])`, scanIDs[start:min(start+256, len(scanIDs))]); err != nil {
			return err
		}
		if _, err := database.ExecContext(ctx, `DELETE FROM scan_held_sources WHERE scan_run_id=ANY($1::uuid[])`, scanIDs[start:min(start+256, len(scanIDs))]); err != nil {
			return err
		}
	}
	return nil
}

// ClearStagedObservations 删除 rootID 在本次扫描中的全部暂存行。
func ClearStagedObservations(ctx context.Context, database Execer, scanID, rootID string) error {
	_, err := database.ExecContext(ctx, "DELETE FROM scan_observations WHERE scan_run_id=$1::uuid AND root_id=$2::uuid", scanID, rootID)
	if err != nil {
		return err
	}
	_, err = database.ExecContext(ctx, "DELETE FROM scan_held_sources WHERE scan_run_id=$1::uuid AND root_id=$2::uuid", scanID, rootID)
	return err
}

// ScanObservationsEmpty 按主键顺序获取第一行，避免在膨胀的空堆上顺序扫描。
func ScanObservationsEmpty(ctx context.Context, tx *sql.Tx) (bool, error) {
	var empty bool
	err := tx.QueryRowContext(ctx, `SELECT (SELECT id FROM scan_observations ORDER BY id LIMIT 1) IS NULL`).Scan(&empty)
	return empty, err
}

// ReclaimEmptyScanObservations 在扫描收尾事务中尝试回收空表。调用方须持有扫描协调锁并设置短语句超时。
func ReclaimEmptyScanObservations(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `LOCK TABLE scan_observations IN ACCESS EXCLUSIVE MODE NOWAIT`); err != nil {
		return err
	}
	if empty, err := ScanObservationsEmpty(ctx, tx); err != nil || !empty {
		return err
	}
	_, err := tx.ExecContext(ctx, `TRUNCATE TABLE scan_observations`)
	return err
}

// AlignCueStagingScopes 把 CUE 虚拟轨的显式父来源对齐到虚拟轨所在的 scope，使 organizer 能在同一 scope 内
// 按明确的父子关系消除虚拟/物理重复。
func AlignCueStagingScopes(ctx context.Context, database Execer, scanID, rootID string) error {
	_, err := database.ExecContext(ctx, `UPDATE scan_observations parent
		SET organization_scope=cue.organization_scope
		FROM (
			SELECT observation->>'cue_parent_relative_path' AS parent_path, MIN(organization_scope) AS organization_scope
			FROM scan_observations
			WHERE scan_run_id=$1::uuid AND root_id=$2::uuid AND observation->>'source_kind'='cue_virtual'
			GROUP BY observation->>'cue_parent_relative_path'
		) cue
		WHERE parent.scan_run_id=$1::uuid AND parent.root_id=$2::uuid
		  AND parent.relative_path=cue.parent_path`, scanID, rootID)
	return err
}

// AlignDiscStagingScopes 将正碟直放在父目录的观察与碟子目录放到同一规划范围。
func AlignDiscStagingScopes(ctx context.Context, database Execer, scanID, rootID string) error {
	_, err := database.ExecContext(ctx, `WITH parents AS (
        SELECT DISTINCT organization_scope, substring(organization_scope FROM 13) AS parent
        FROM scan_observations WHERE scan_run_id=$1::uuid AND root_id=$2::uuid AND organization_scope LIKE 'disc-parent:_%'
    ) UPDATE scan_observations o SET organization_scope=p.organization_scope FROM parents p
    WHERE o.scan_run_id=$1::uuid AND o.root_id=$2::uuid AND o.organization_scope='directory:'||p.parent`, scanID, rootID)
	return err
}

// AlignModelStagingScopes 固定本轮两次归组共同使用的分配。文件变化或人工结构决定使整份分配失效。
// 库根可独立存放散曲，新增方案外文件只在子目录中使分配失效。
// 文件被更新的方案（按操作的创建时间和编号）覆盖时旧方案失效，不看新方案是否仍有效：否则重新归组后改动一个文件，被替换的方案就会复活。
// 撤销新方案会删掉它的行，旧方案随之恢复生效。
// 失效方案按集合一次求出，暂存行和曲目各只读一遍；逐方案核对会随“方案数 × 曲目数”变慢。
// path 与 file 拆成两个等值连接以便走哈希连接，仍以 path 命中优先、再按 path 排序。
func AlignModelStagingScopes(ctx context.Context, database Execer, scanID, rootID string) error {
	_, err := database.ExecContext(ctx, `WITH plans AS MATERIALIZED (
 SELECT g.directory_key,g.directories,g.assignments,g.other_paths,o.created_at,o.id AS operation_id
 FROM local_model_groupings g JOIN operations o ON o.id=g.operation_id WHERE g.root_id=$2),
 entries AS MATERIALIZED (
 SELECT p.directory_key,f,f->>'path' AS path,f->>'file' AS file,(f->>'size')::bigint AS size,(f->>'modified')::bigint AS modified,
 (f->>'cue_start')::integer AS cue_start,(f->>'cue_end')::integer AS cue_end
 FROM plans p CROSS JOIN LATERAL jsonb_array_elements(p.assignments) f),
 staged AS MATERIALIZED (
 SELECT id,relative_path,withheld,source_size,source_modified_at,cue_index_frames,cue_end_frames,
 regexp_replace(fingerprint_path,'(^|/)[^/]*$','') AS directory
 FROM scan_observations WHERE scan_run_id=$1 AND root_id=$2),
 names AS MATERIALIZED (
 SELECT directory_key,path AS name FROM entries WHERE path IS NOT NULL
 UNION SELECT directory_key,file FROM entries WHERE file IS NOT NULL),
 invalid AS MATERIALIZED (
 SELECT e.directory_key FROM entries e LEFT JOIN staged s ON s.relative_path=e.path
 LEFT JOIN tag_writeback_baselines b ON b.root_id=$2 AND b.relative_path=s.relative_path
 AND (b.physical_size,b.physical_modified_at)=(s.source_size,s.source_modified_at)
 WHERE s.relative_path IS NULL OR s.withheld OR coalesce(b.original_size,s.source_size) IS DISTINCT FROM e.size OR (extract(epoch FROM coalesce(b.original_modified_at,s.source_modified_at))*1000000)::bigint IS DISTINCT FROM e.modified OR s.cue_index_frames IS DISTINCT FROM e.cue_start OR s.cue_end_frames IS DISTINCT FROM e.cue_end
 UNION SELECT d.directory_key FROM (
 SELECT directory_key,other_paths,unnest(array_remove(`+GroupingScanDirectoriesSQL("directories")+`,'')) AS directory FROM plans) d
 JOIN staged s ON s.directory=d.directory
 LEFT JOIN names n ON n.directory_key=d.directory_key AND n.name=s.relative_path
 WHERE n.directory_key IS NULL AND NOT (s.relative_path=ANY(d.other_paths))
 UNION SELECT e.directory_key FROM entries e JOIN tracks t ON t.source_root_id=$2 AND t.relative_path=e.path
 JOIN media m ON m.id=t.medium_id WHERE EXISTS(SELECT FROM release_merges x WHERE x.source_release_id=m.release_id OR x.target_release_id=m.release_id)
 OR EXISTS(SELECT FROM operations o WHERE o.target_id=m.release_id AND o.operation_type IN ('release_merge','release_group_change') AND
 `+manualGroupingDecisionSQL+` AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=o.id))
 UNION SELECT older.directory_key FROM names older JOIN names newer ON newer.name=older.name AND newer.directory_key<>older.directory_key
 JOIN plans po ON po.directory_key=older.directory_key JOIN plans pn ON pn.directory_key=newer.directory_key
 WHERE (pn.created_at,pn.operation_id)>(po.created_at,po.operation_id))
 , positions AS (
 SELECT DISTINCT ON (id) id,directory_key,f FROM (
 SELECT s.id,e.directory_key,e.f,true AS own,e.path FROM entries e JOIN staged s ON s.relative_path=e.path
 UNION ALL SELECT s.id,e.directory_key,e.f,false,e.path FROM entries e JOIN staged s ON s.relative_path=e.file AND e.file<>e.path) matched
 WHERE NOT EXISTS(SELECT FROM invalid i WHERE i.directory_key=matched.directory_key)
 ORDER BY id,own DESC,path)
 UPDATE scan_observations o SET organization_scope='model:'||p.directory_key,
 observation=o.observation||jsonb_build_object('model_group',p.f->>'album','model_disc',(p.f->>'disc')::int,'model_track',(p.f->>'track')::int)
 FROM positions p WHERE o.id=p.id`, scanID, rootID)
	return err
}
