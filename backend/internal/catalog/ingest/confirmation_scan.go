package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
)

// ConfirmationFile 补充曲目表未记录的 CUE 文件、未读来源和变化中的成员。
// Unread 的来源算作成员，进入签名；只有 Waiting（还会自己变的未读来源）和 Moving 挡住确认。
type ConfirmationFile struct {
	Root      string `json:"root"`
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Directory string `json:"directory"`
	Unread    bool   `json:"unread"`
	Waiting   bool   `json:"waiting"`
	Moving    bool   `json:"moving"`
	Tree      bool   `json:"tree"`
	Scope     string `json:"scope"`
}

// ConfirmationSource 按根和文件精确排除保存失败的候选，不影响同目录的其他发行。
type ConfirmationSource struct {
	Root string `json:"root"`
	Path string `json:"path"`
}

// ScanPartialMessage 记在未完整扫描的 error_message 上，表示只有个别候选或文件失败；全库重做据此继续。
const ScanPartialMessage = "scan_partial"

// ConfirmationScan 是扫描终态事务内核对成员签名所需的观察。Coverage 为 nil 表示完整根目录。
type ConfirmationScan struct {
	ID               string
	RootIDs          []string
	Succeeded        bool
	LocalFailure     bool
	FailedFiles      []ConfirmationSource
	Coverage         []byte
	AffectedReleases []string
	Files            []ConfirmationFile
}

// 局部失败时没有缺失对账，要求展示发行的所有现存曲目本轮都被看到。
const localConfirmationEvidence = `WITH failed AS MATERIALIZED (
 SELECT * FROM jsonb_to_recordset($6::jsonb) AS x(root uuid,path text)
), observed AS (
 SELECT m.release_id,bool_and(t.observed_at>=(SELECT started_at FROM scan_runs WHERE id=$3::uuid)
   AND audio.root IS NULL AND sheet.root IS NULL) AS usable
 FROM media m JOIN tracks t ON t.medium_id=m.id
 LEFT JOIN failed audio ON audio.root=t.source_root_id AND audio.path=coalesce(t.cue_parent_relative_path,t.relative_path)
 LEFT JOIN failed sheet ON sheet.root=t.source_root_id AND sheet.path=t.cue_sheet_path
 WHERE t.source_status='present' AND m.release_id=ANY(ARRAY(SELECT id FROM selected_releases))
 GROUP BY m.release_id
)
SELECT s.*,o.usable FROM signatures s JOIN observed o USING(release_id)`

// FinishScanConfirmation 在扫描收尾事务内比较成员签名并更新发行的确认状态。
func FinishScanConfirmation(ctx context.Context, tx *sql.Tx, scan ConfirmationScan) error {
	if len(scan.RootIDs) == 0 {
		return nil
	}
	if scan.Files == nil {
		scan.Files = []ConfirmationFile{}
	}
	data, err := json.Marshal(scan.Files)
	if err != nil {
		return err
	}
	// 整次扫描的证据是否可用由扫描结果决定；局部失败时逐个发行判断。
	args := []any{string(data), scan.RootIDs, scan.ID, scan.Coverage, scan.AffectedReleases}
	evidence := `SELECT s.*,` + strconv.FormatBool(scan.Succeeded) + ` AS usable FROM signatures s`
	if !scan.Succeeded && scan.LocalFailure {
		if scan.FailedFiles == nil {
			scan.FailedFiles = []ConfirmationSource{}
		}
		failed, err := json.Marshal(scan.FailedFiles)
		if err != nil {
			return err
		}
		args = append(args, string(failed))
		evidence = localConfirmationEvidence
	}
	_, err = tx.ExecContext(ctx, `WITH extras AS MATERIALIZED (
 SELECT * FROM jsonb_to_recordset($1::jsonb) AS x(root uuid,path text,size bigint,directory text,unread bool,waiting bool,moving bool,tree bool,scope text)
), selected_releases(id) AS (
 SELECT unnest($5::uuid[])
 UNION
 SELECT release_id FROM media WHERE id=ANY(ARRAY(
   SELECT DISTINCT t.medium_id FROM tracks t WHERE t.source_root_id=ANY($2::uuid[]) AND t.source_status='present'
     AND t.observed_at>=(SELECT started_at FROM scan_runs WHERE id=$3::uuid)))
), files AS MATERIALIZED (
 SELECT f.*,regexp_replace(f.path,'[^/]*$','') AS directory_prefix FROM curation_scan_files f
 WHERE f.release_id=ANY(ARRAY(SELECT id FROM selected_releases))
), held AS (
 -- 路径和目录分别按等值键连接，树前缀只检查暂缓目录。
 SELECT f.release_id,x.root AS root_id,x.path,x.size,x.waiting,x.moving
 FROM extras x JOIN files f ON f.root_id=x.root AND f.path=x.path
 WHERE x.unread
 UNION
 SELECT f.release_id,x.root,x.path,x.size,x.waiting,x.moving
 FROM extras x JOIN files f ON f.root_id=x.root AND f.directory_prefix=x.directory||'/'
 JOIN releases r ON r.id=f.release_id
 WHERE x.unread AND NOT x.tree AND x.directory<>'' AND r.candidate_kind IS DISTINCT FROM 'loose_unknown'
 UNION
 SELECT f.release_id,x.root,x.path,x.size,x.waiting,x.moving
 FROM extras x JOIN files f ON f.root_id=x.root AND starts_with(f.path,x.path||'/')
 WHERE x.unread AND x.tree
 UNION
 SELECT DISTINCT m.release_id,x.root,x.path,x.size,x.waiting,x.moving
 FROM extras x JOIN releases origin ON origin.source_root_id=x.root
  AND origin.candidate_kind='strict_multidisc' AND x.scope='disc-parent:'||origin.relative_directory
 JOIN media m ON COALESCE(m.origin_release_id,m.release_id)=origin.id
 WHERE x.unread AND EXISTS (SELECT FROM files f WHERE f.release_id=m.release_id)
), observations AS (
 SELECT f.release_id,f.root_id,f.path,coalesce(b.original_size,x.size,f.size) AS size,
   coalesce(x.waiting OR x.moving,false) AS blocked,coalesce(x.moving,false) AS moved
 FROM files f LEFT JOIN extras x ON x.root=f.root_id AND x.path=f.path
 LEFT JOIN tag_writeback_baselines b ON b.root_id=f.root_id AND b.relative_path=f.path AND b.physical_size=coalesce(x.size,f.size)
 UNION ALL SELECT release_id,root_id,path,size,waiting OR moving,moving FROM held
), members AS (
 SELECT release_id, root_id,path,max(size) AS size,bool_or(blocked) AS blocked,bool_or(moved) AS moved
 FROM observations GROUP BY release_id,root_id,path
), signatures AS (
 SELECT release_id,sha256(convert_to(jsonb_agg(jsonb_build_array(root_id,path,size)
 ORDER BY root_id,path COLLATE "C",size)::text,'UTF8')) AS signature,bool_or(blocked) AS blocked,bool_or(moved) AS moved
  ,bool_and(root_id=ANY($2::uuid[]) AND `+directoryCoveredSQL("$4", "root_id", "regexp_replace(path,'(^|/)[^/]*$','')")+`) AS covered
 FROM members GROUP BY release_id
),
-- 迁移时只能取得父音频大小。按同一份成员和现存音频大小还原旧摘要，
-- 仅当缺失的是 sheet 大小、其它证据完整相同时，才沿用已稳定的基线。
legacy_cue AS (
 SELECT f.release_id
 FROM files f JOIN signatures s ON s.release_id=f.release_id JOIN releases r ON r.id=f.release_id
 WHERE r.curation_confirmed AND r.curation_changed_at IS NULL AND NOT s.blocked
   AND r.curation_member_signature<>s.signature
 GROUP BY f.release_id,r.curation_member_signature
 HAVING bool_or(f.size IS NULL AND right(lower(f.path),4)='.cue')
    AND r.curation_member_signature=sha256(convert_to(jsonb_agg(jsonb_build_array(f.root_id,f.path,f.size)
        ORDER BY f.root_id,f.path COLLATE "C",f.size)::text,'UTF8'))
), evidence AS (
 `+evidence+`
), decisions AS (
 SELECT *, usable AND covered AS decided FROM evidence
), updates AS (
 SELECT r.id,
  CASE WHEN s.decided THEN s.signature ELSE r.curation_member_signature END AS signature,
  CASE WHEN s.moved OR (l.release_id IS NULL AND r.curation_member_signature IS DISTINCT FROM s.signature AND (s.usable OR r.curation_confirmed))
       OR (s.blocked AND r.curation_confirmed) THEN now() ELSE r.curation_changed_at END AS changed_at,
  ((s.covered OR r.curation_confirmed) AND NOT s.blocked AND (l.release_id IS NOT NULL OR r.curation_member_signature=s.signature) AND (s.usable OR r.curation_confirmed)) IS TRUE AS confirmed,
  CASE WHEN s.decided THEN NULL ELSE r.curation_retry_at END AS retry_at,
  CASE WHEN s.decided THEN 0 ELSE r.curation_confirm_failures END AS failures
 FROM decisions s JOIN releases r ON r.id=s.release_id LEFT JOIN legacy_cue l ON l.release_id=s.release_id
)
UPDATE releases r SET curation_member_signature=u.signature,curation_changed_at=u.changed_at,curation_confirmed=u.confirmed,
 curation_retry_at=u.retry_at,curation_confirm_failures=u.failures
 FROM updates u WHERE r.id=u.id AND (r.curation_member_signature,r.curation_changed_at,r.curation_confirmed,r.curation_retry_at,r.curation_confirm_failures)
 IS DISTINCT FROM (u.signature,u.changed_at,u.confirmed,u.retry_at,u.failures)`, args...)
	if err != nil || !scan.Succeeded || len(scan.AffectedReleases) == 0 {
		return err
	}
	// 失去最后一个成员的发行在本轮没有新签名，撤销旧确认。
	_, err = tx.ExecContext(ctx, `UPDATE releases r SET curation_confirmed=false,curation_member_signature=NULL,curation_changed_at=now(),
		curation_retry_at=NULL,curation_confirm_failures=0
		WHERE id=ANY($1::uuid[]) AND (curation_confirmed OR curation_member_signature IS NOT NULL OR curation_retry_at IS NOT NULL OR curation_confirm_failures<>0)
		AND NOT EXISTS(SELECT FROM curation_scan_files f WHERE f.release_id=r.id)`, scan.AffectedReleases)
	return err
}
