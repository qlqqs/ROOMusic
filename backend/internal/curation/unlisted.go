package curation

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// recheckEligibleSQL 是 MusicBrainz 没定下来的发行。停用 MusicBrainz 时重查不会有结果，不算在内。
const recheckEligibleSQL = requeryMBEnabledSQL + ` AND s.subject='release' AND EXISTS(SELECT FROM visible JOIN curation_eligible_releases USING(id) WHERE id=s.target_id)
 AND (EXISTS(SELECT FROM curation_active_match_dismissals d WHERE d.release_id=s.target_id)
 OR EXISTS(SELECT FROM curation_edition_matches m WHERE m.release_id=s.target_id AND (m.level='release_group' OR m.version_uncertain))
 OR s.status<>'matched' AND (s.status IN ('unmatched','conflict','query_error')
 OR s.status='done' AND s.result->'conflicts' ? 'insufficient_evidence' OR EXISTS(SELECT FROM curation_pending_items p
 WHERE p.target_id=s.target_id AND p.status='shelved' AND p.artist_web_generation IS NULL AND ` + PendingTargetVisibleSQL + `)))`

const enabledIdentificationPlugins = `SELECT p.source FROM curation_plugin_order_sources p JOIN curation_source_settings cfg USING(source)
 JOIN source_plugins plugin ON p.source='plugin:'||plugin.id
 WHERE p.capability='identification' AND cfg.enabled AND plugin.disabled_reason=''`

const requeryMBEnabledSQL = `coalesce((SELECT enabled FROM curation_source_settings WHERE source='musicbrainz'),true)`

const singleRecheckEligibleSQL = "(" + recheckEligibleSQL + ` OR s.subject='release' AND EXISTS (
 SELECT FROM (` + unsettledPluginSourcesSQL + `) p JOIN curation_eligible_releases e ON e.id=p.release_id WHERE p.release_id=s.target_id))`

// recheckableCTE 接在 visible 之后。recheckable 是批量“重新查询”登记的发行，进度和全库重做的预览按它计数。
var recheckableCTE = `, recheckable_plugins AS (` + pluginRequerySQL(unsettledPluginSourcesSQL) + `), recheckable AS (
 SELECT s.target_id AS id FROM curation_work_states s WHERE ` + recheckEligibleSQL + ` UNION SELECT id FROM recheckable_plugins)`

const recheckUpdateSQL = `UPDATE curation_work_states s SET needs_work=true,
 manual_requested_at=COALESCE(s.manual_requested_at,clock_timestamp()),next_attempt_at=LEAST(COALESCE(s.next_attempt_at,now()),now()),updated_at=now()
 WHERE `

// queueRecheckCTE 把选中的 release 工作行登记为最优先的重查，同一语句里重排其中 plugins 选出的发行共用的插件工作行。
func queueRecheckCTE(releases, plugins string) string {
	return `, queued AS (
 ` + recheckUpdateSQL + releases + `
 RETURNING target_id,queue_added_at,manual_requested_at), plugins AS (
 INSERT INTO curation_work_states AS p(subject,target_id,queue_release_id,queue_added_at,rule_version,input_digest,status,needs_work,manual_requested_at)
 SELECT 'plugin_release',target_id,target_id,queue_added_at,0,'','pending',true,manual_requested_at FROM queued WHERE ` + plugins + `
 ON CONFLICT(subject,target_id) DO UPDATE SET status='pending',needs_work=true,result='{}',generation=p.generation+1,
 manual_requested_at=excluded.manual_requested_at,next_attempt_at=NULL,retry_count=0,updated_at=now()
 WHERE p.status<>'matched' AND p.manual_requested_at IS DISTINCT FROM excluded.manual_requested_at)`
}

// queueRecheckables 批量登记没定下来的发行，返回发行数。插件只重问没定下来的，已忽略的不算。
func queueRecheckables(ctx context.Context, tx *sql.Tx) (sql.Result, error) {
	return tx.ExecContext(ctx, visibleReleasesCTE+recheckableCTE+
		queueRecheckCTE(`s.subject='release' AND s.target_id IN (SELECT id FROM recheckable)`, `target_id IN (SELECT id FROM recheckable_plugins)`)+
		` SELECT FROM queued`)
}

// 预览和入队共用人工、管家和模型匹配的排除条件。散曲的对应挂在曲目上。
const requeryReleasesCTE = visibleReleasesCTE + `, protected_links AS (
 SELECT l.object_type,l.object_id FROM external_links l LEFT JOIN operations o ON o.id=l.operation_id
 WHERE l.source='musicbrainz' AND l.object_type IN ('release','release_group_match','track')
 AND (o.origin->>'source' IS DISTINCT FROM 'curation' OR o.origin ? 'confirmed_by' OR o.origin->>'provider'='steward')
), exclusions AS (
 SELECT object_id AS id FROM protected_links WHERE object_type IN ('release','release_group_match')
 UNION ALL SELECT m.release_id FROM protected_links l JOIN tracks t ON t.id=l.object_id JOIN media m ON m.id=t.medium_id
 JOIN releases r ON r.id=m.release_id WHERE l.object_type='track' AND r.candidate_kind='loose_unknown'
 UNION ALL SELECT release_id FROM curation_active_match_dismissals
 UNION ALL SELECT release_id FROM curation_release_match_results WHERE source='musicbrainz' AND selection IS NOT NULL
), scope AS (
 SELECT v.id,NOT EXISTS (SELECT FROM exclusions x WHERE x.id=v.id) AND NOT coalesce(m.found_via_hint,false)
 AND NOT coalesce(s.result->>'method'='model' AND (s.status='matched' OR m.status='matched' OR m.match_operation_id IS NOT NULL),false) eligible
 FROM visible v JOIN curation_eligible_releases e ON e.id=v.id
 LEFT JOIN curation_work_states s ON s.subject='release' AND s.target_id=v.id
 LEFT JOIN curation_release_match_results m ON m.release_id=v.id AND m.source='musicbrainz'
 WHERE ` + requeryMBEnabledSQL + `)`

type RequeryCounts = apicontract.RequeryCounts

func (w *Writer) RequeryCounts(ctx context.Context) (RequeryCounts, error) {
	var counts RequeryCounts
	err := w.db.QueryRowContext(ctx, requeryReleasesCTE+recheckableCTE+`, requery AS (
 SELECT id FROM scope WHERE eligible UNION SELECT id FROM (`+pluginRequerySQL(pluginSourcesSQL)+`) plugins)
 SELECT (SELECT count(*) FROM recheckable),count(r.id),count(*)-count(r.id)
 FROM visible v JOIN curation_eligible_releases e ON e.id=v.id LEFT JOIN requery r ON r.id=v.id`).Scan(&counts.Unsettled, &counts.All, &counts.Excluded)
	return counts, err
}

// QueueRequery 供全库重扫在推进阶段的同一事务中登记工作；阶段用同一时间戳追踪剩余量。
func QueueRequery(ctx context.Context, tx *sql.Tx, scope string, stamp time.Time) (sql.Result, error) {
	return queueRequery(ctx, tx, scope, stamp, false)
}

func queueRequery(ctx context.Context, tx *sql.Tx, scope string, stamp time.Time, fresh bool) (sql.Result, error) {
	mb, err := queueMBRequery(ctx, tx, scope, stamp)
	if err != nil {
		return nil, err
	}
	plugins, err := queuePluginRequery(ctx, tx, scope, stamp, fresh)
	if err != nil {
		return nil, err
	}
	m, err := mb.RowsAffected()
	if err != nil {
		return nil, err
	}
	p, err := plugins.RowsAffected()
	return driver.RowsAffected(m + p), err
}

func queueMBRequery(ctx context.Context, tx *sql.Tx, scope string, stamp time.Time) (sql.Result, error) {
	if scope == apicontract.RequeryUnsettled {
		return tx.ExecContext(ctx, visibleReleasesCTE+` UPDATE curation_work_states s SET needs_work=true,
   manual_requested_at=$1,redo_requested_at=$1,result=result-'full_requery',next_attempt_at=NULL,updated_at=now() WHERE `+recheckEligibleSQL, stamp)
	}
	if scope != apicontract.RequeryAll {
		return nil, operations.Invalid("invalid_input", i18n.T("重查范围无效。", "The lookup scope is invalid."))
	}
	return tx.ExecContext(ctx, requeryReleasesCTE+` INSERT INTO curation_work_states AS s
 (subject,target_id,queue_release_id,rule_version,input_digest,status,needs_work,manual_requested_at,redo_requested_at,result)
 SELECT 'release',id,id,0,'','pending',true,$1,$1,jsonb_build_object('full_requery',$1::timestamptz) FROM scope
 WHERE eligible
 ON CONFLICT(subject,target_id) DO UPDATE SET needs_work=true,queue_release_id=excluded.queue_release_id,manual_requested_at=$1,redo_requested_at=$1,
 next_attempt_at=NULL,retry_count=0,result=(s.result-'retry'-'judge') || excluded.result,updated_at=now()`, stamp)
}

func (w *Writer) RequeryAll(ctx context.Context, actor, key string) (int, error) {
	return w.retryWithReceipt(ctx, actor, key, "releases/all", func(tx *sql.Tx) (sql.Result, error) {
		return QueueRequery(ctx, tx, apicontract.RequeryAll, time.Now().UTC())
	})
}

// RequeryRemaining 按重做请求时间统计尚未完成的可整理发行及插件工作。未确认、也不会自己确认的发行不计入，
// 标记保留，之后由日常队列处理。
func RequeryRemaining(ctx context.Context, q operations.Queryer, stamp *time.Time) (int, error) {
	var count int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM curation_work_states s JOIN curation_eligible_releases e ON e.id=s.target_id
 WHERE s.subject IN ('release','plugin_release') AND s.redo_requested_at=$1 AND NOT `+ingest.ConfirmationStalledSQL("s.target_id", "$1"), stamp).Scan(&count)
	return count, err
}

// RecheckUnlisted 安排可见发行重查，包含未匹配、冲突、查询出错、搁置以及可以精确换版的对应。
func (w *Writer) RecheckUnlisted(ctx context.Context, releaseID string) error {
	if !uuid.Valid(releaseID) {
		return operations.Invalid("invalid_input", i18n.T("发行编号无效。", "The release ID is invalid."))
	}
	var visible, queued bool
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := operations.GuardRedoWrite(ctx, tx, true); err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, visibleReleasesCTE+
		queueRecheckCTE(singleRecheckEligibleSQL+` AND target_id=$1`, `EXISTS (`+enabledIdentificationPlugins+`)`)+`
 SELECT EXISTS(SELECT FROM visible WHERE id=$1), EXISTS(SELECT FROM queued)`, releaseID).Scan(&visible, &queued)
	if err != nil {
		return err
	}
	if !visible {
		return operations.NotFound("not_found", i18n.T("发行不存在。", "Release not found."))
	}
	if !queued {
		return operations.Conflict("not_unlisted", i18n.T("当前发行没有可重新查询的匹配。", "This release has no matches to look up again."))
	}
	return tx.Commit()
}
