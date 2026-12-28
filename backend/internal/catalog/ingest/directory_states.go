package ingest

import "context"

// DirectoryStateScope 指定发行、人工改组操作、整个根，或单根中的直属目录。
// 扫描指定目录时，尚未登记的新目录可能在下轮前消失，此时根目录也需要重新核对。
type DirectoryStateScope struct {
	ReleaseIDs             []string
	GroupChangeOperationID string
	WholeRoots             []string
	RootID                 string
	Directories            []string
	CheckUntracked         bool
}

// GroupingScanDirectoriesSQL 将模型归组目录数组转换成扫描使用的数组，登记根统一为空串。
// 参数为调用方的固定 SQL 表达式。
func GroupingScanDirectoriesSQL(array string) string {
	return "array_replace(" + array + ",'.','')"
}

const manualGroupingDecisionSQL = `((o.origin->>'source') IS DISTINCT FROM 'curation' OR o.origin->>'review_decision'='human')`

// 清掉签名并让出占位：正在进行的扫描按自己的编号发布签名，匹配不到让出的行，下次扫描重新读取这些目录。
// 行本身保留，目录的观察时间不随归组变化丢失。
const (
	releaseDirectoryStateSQL    = `UPDATE library_directory_states s SET signature=NULL,scan_run_id='00000000-0000-0000-0000-000000000000'`
	unreleasedDirectoryStateSQL = `(s.signature IS NOT NULL OR s.scan_run_id<>'00000000-0000-0000-0000-000000000000')`
)

// InvalidateDirectoryStates 与原写入共用事务，撤下正式签名及正在扫描的占位。
func InvalidateDirectoryStates(ctx context.Context, db Execer, scope DirectoryStateScope) error {
	var err error
	switch {
	case scope.GroupChangeOperationID != "" || len(scope.ReleaseIDs) > 0:
		_, err = db.ExecContext(ctx, `WITH affected_releases(id) AS (
			SELECT unnest($1::uuid[]) UNION
			SELECT o.target_id FROM operations o WHERE o.id=nullif($2,'')::uuid AND `+manualGroupingDecisionSQL+`
		), members AS MATERIALIZED (
			SELECT t.source_root_id AS root_id,t.relative_path,t.cue_parent_relative_path,`+TrackDirectorySQL+` AS directory
			FROM tracks t JOIN media m ON m.id=t.medium_id
			WHERE m.release_id IN (SELECT id FROM affected_releases) OR m.origin_release_id IN (SELECT id FROM affected_releases)
		), affected AS (
			SELECT root_id,directory FROM members UNION
			SELECT root_id,regexp_replace(cue_parent_relative_path,'(^|/)[^/]*$','') FROM members WHERE cue_parent_relative_path IS NOT NULL UNION
			SELECT g.root_id,unnest(`+GroupingScanDirectoriesSQL("g.directories")+`) FROM local_model_groupings g
			WHERE EXISTS (SELECT FROM jsonb_to_recordset(g.assignments) a(path text,file text)
				JOIN members m ON m.relative_path IN (a.path,a.file) WHERE m.root_id=g.root_id)
		)
		`+releaseDirectoryStateSQL+` FROM affected a WHERE s.root_id=a.root_id AND s.directory=a.directory AND `+unreleasedDirectoryStateSQL, scope.ReleaseIDs, scope.GroupChangeOperationID)
	case scope.RootID != "":
		_, err = db.ExecContext(ctx, `WITH dirs AS (SELECT unnest(`+GroupingScanDirectoriesSQL("$2::text[]")+`) AS dir)
			`+releaseDirectoryStateSQL+` WHERE s.root_id=$1 AND `+unreleasedDirectoryStateSQL+` AND (
				s.directory IN (SELECT dir FROM dirs) OR ($3 AND s.directory='' AND EXISTS (
					SELECT FROM dirs d WHERE NOT EXISTS (
						SELECT FROM library_directory_states old WHERE old.root_id=$1 AND old.directory=d.dir))))`, scope.RootID, scope.Directories, scope.CheckUntracked)
	case len(scope.WholeRoots) > 0:
		_, err = db.ExecContext(ctx, releaseDirectoryStateSQL+` WHERE s.root_id=ANY($1::uuid[]) AND `+unreleasedDirectoryStateSQL, scope.WholeRoots)
	}
	return err
}
