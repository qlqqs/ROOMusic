package curation

import (
	"context"
	"database/sql"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
)

const pluginRequeryAllowedSQL = `m.selection IS NULL AND (m.status IS DISTINCT FROM 'matched' OR l.external_id IS NOT NULL)
 AND (l.external_id IS NULL OR o.origin->>'source'='curation')
 AND NOT coalesce(o.origin ? 'confirmed_by',false) AND o.origin->>'provider' IS DISTINCT FROM 'steward'
 AND NOT EXISTS(SELECT FROM ` + activeDismissals + ` d WHERE d.release_id=p.release_id AND d.source=p.source)`

const pluginRequeryOwnershipSQL = ` LEFT JOIN curation_release_match_results m ON m.release_id=p.release_id AND m.source=p.source
 LEFT JOIN LATERAL (
 SELECT l.external_id,l.operation_id FROM external_links l WHERE l.source=p.source AND
 (l.object_type='release' AND l.object_id=p.release_id OR l.object_type='track' AND EXISTS (
 SELECT FROM releases r JOIN media md ON md.release_id=r.id JOIN tracks t ON t.medium_id=md.id
 WHERE r.id=p.release_id AND r.candidate_kind='loose_unknown' AND t.id=l.object_id))
 ORDER BY l.object_type,l.object_id LIMIT 1) l ON true
 LEFT JOIN operations o ON o.id=coalesce(l.operation_id,m.match_operation_id)`

// PluginRequerySourceCurrent 在发行写锁内复查对应归属以及管理员本轮新作的决定。
func PluginRequerySourceCurrent(ctx context.Context, tx *sql.Tx, releaseID, source, expected string) (bool, error) {
	var current bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM (VALUES($1::uuid,$2::text)) p(release_id,source)`+
		pluginRequeryOwnershipSQL+` WHERE `+pluginRequeryAllowedSQL+` AND coalesce(l.external_id,'')=$3)`,
		releaseID, source, expected).Scan(&current)
	return current, err
}

// 插件按发行共用一行工作。查询错误只在各插件的游标里，匹配与冲突则在来源结论表里。
const pluginSourcesSQL = `SELECT release_id,source FROM curation_release_match_results WHERE source IN (` + enabledIdentificationPlugins + `)
 UNION SELECT release_id,source FROM (` + pluginErrorCursorsSQL + `) failed`

// pluginRequerySQL 从给出的发行与插件来源里去掉不可见、不可整理以及人工、管家选定和已忽略的，供预览和入队共用。
func pluginRequerySQL(sources string) string {
	return `SELECT p.release_id AS id,p.source,coalesce(l.external_id,'') AS external_id
 FROM (` + sources + `) p JOIN visible v ON v.id=p.release_id JOIN curation_eligible_releases e ON e.id=v.id` +
		pluginRequeryOwnershipSQL + ` WHERE ` + pluginRequeryAllowedSQL
}

func queuePluginRequery(ctx context.Context, tx *sql.Tx, scope string, stamp time.Time, fresh bool) (sql.Result, error) {
	sources := unsettledPluginSourcesSQL
	switch {
	case fresh:
		// 清扫后尚无来源结论的发行也要登记；插件领取时再检查 MB 本轮的工作状态。
		sources = `SELECT v.id AS release_id,enabled.source FROM visible v CROSS JOIN (` + enabledIdentificationPlugins + `) enabled`
	case scope == apicontract.RequeryAll:
		sources = pluginSourcesSQL
	}
	return tx.ExecContext(ctx, visibleReleasesCTE+`
 INSERT INTO curation_work_states AS s
 (subject,target_id,queue_release_id,rule_version,input_digest,status,needs_work,manual_requested_at,redo_requested_at,result)
 SELECT 'plugin_release',id,id,0,'','pending',true,$1,$1,
 jsonb_build_object('requery_sources',jsonb_object_agg(source,external_id)) ||
 CASE WHEN bool_or(external_id<>'') THEN jsonb_build_object('full_requery',$1::timestamptz) ELSE '{}'::jsonb END
 FROM (`+pluginRequerySQL(sources)+`) plugins GROUP BY id
 ON CONFLICT(subject,target_id) DO UPDATE SET status='pending',needs_work=true,queue_release_id=excluded.queue_release_id,
 manual_requested_at=$1,redo_requested_at=$1,result=excluded.result,next_attempt_at=NULL,retry_count=0,
 generation=s.generation+1,updated_at=now()`, stamp)
}
