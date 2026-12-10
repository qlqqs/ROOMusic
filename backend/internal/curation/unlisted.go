package curation

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const recheckEligibleSQL = `s.subject='release' AND EXISTS(SELECT FROM visible JOIN curation_eligible_releases USING(id) WHERE id=s.target_id)
 AND (EXISTS(SELECT FROM curation_active_match_dismissals d WHERE d.release_id=s.target_id)
 OR EXISTS(SELECT FROM curation_edition_matches m WHERE m.release_id=s.target_id AND (m.level='release_group' OR m.version_uncertain))
 OR s.status<>'matched' AND (s.status IN ('unmatched','conflict')
 OR s.status='done' AND s.result->'conflicts' ? 'insufficient_evidence' OR EXISTS(SELECT FROM curation_pending_items p
 WHERE p.target_id=s.target_id AND p.status='shelved' AND p.artist_web_generation IS NULL AND ` + PendingTargetVisibleSQL + `)))`

const enabledIdentificationPlugins = `SELECT p.source FROM curation_plugin_order_sources p JOIN curation_source_settings cfg USING(source)
 JOIN source_plugins plugin ON p.source='plugin:'||plugin.id
 WHERE p.capability='identification' AND cfg.enabled AND plugin.disabled_reason=''`

const requeryMBEnabledSQL = `coalesce((SELECT enabled FROM curation_source_settings WHERE source='musicbrainz'),true)`

const singleRecheckEligibleSQL = "(" + recheckEligibleSQL + ` OR s.subject='release' AND EXISTS (
 SELECT FROM curation_release_match_results m JOIN curation_eligible_releases e ON e.id=m.release_id
 WHERE m.release_id=s.target_id AND m.source IN (` + enabledIdentificationPlugins + `) AND m.status IN ('unmatched','conflict')
 AND ` + noMatchedSourceSQL + `))`

const recheckUpdateSQL = `UPDATE curation_work_states s SET needs_work=true,
 manual_requested_at=COALESCE(s.manual_requested_at,clock_timestamp()),next_attempt_at=LEAST(COALESCE(s.next_attempt_at,now()),now()),updated_at=now()
 WHERE `
const queueRecheckSQL = recheckUpdateSQL + recheckEligibleSQL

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
 SELECT v.id, (` + recheckEligibleSQL + `) unsettled,
 NOT EXISTS (SELECT FROM exclusions x WHERE x.id=v.id) AND NOT coalesce(m.found_via_hint,false)
 AND NOT coalesce(s.result->>'method'='model' AND (s.status='matched' OR m.status='matched' OR m.match_operation_id IS NOT NULL),false) eligible
 FROM visible v JOIN curation_eligible_releases e ON e.id=v.id
 LEFT JOIN curation_work_states s ON s.subject='release' AND s.target_id=v.id
 LEFT JOIN curation_release_match_results m ON m.release_id=v.id AND m.source='musicbrainz'
 WHERE ` + requeryMBEnabledSQL + `)`

type RequeryCounts = apicontract.RequeryCounts

func (w *Writer) RequeryCounts(ctx context.Context) (RequeryCounts, error) {
	var counts RequeryCounts
	err := w.db.QueryRowContext(ctx, requeryReleasesCTE+pluginRequeryScopeSQL+`, release_work AS (
 SELECT id,bool_or(unsettled) unsettled,bool_or(eligible) eligible FROM (
 SELECT id,unsettled,eligible FROM scope UNION ALL
 SELECT id,eligible AND unsettled,eligible FROM plugin_scope) sources GROUP BY id)
 SELECT count(*) FILTER (WHERE w.unsettled),count(*) FILTER (WHERE w.eligible),
 count(*) FILTER (WHERE w.eligible IS NOT TRUE)
 FROM visible v JOIN curation_eligible_releases e ON e.id=v.id LEFT JOIN release_work w ON w.id=v.id`).Scan(&counts.Unsettled, &counts.All, &counts.Excluded)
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
   manual_requested_at=$1,redo_requested_at=$1,result=result-'full_requery',next_attempt_at=NULL,updated_at=now() WHERE `+requeryMBEnabledSQL+` AND `+recheckEligibleSQL, stamp)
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

// RequeryRemaining 按重做请求时间统计尚未完成的可整理发行及插件工作。
func RequeryRemaining(ctx context.Context, q operations.Queryer, stamp *time.Time) (int, error) {
	const countSQL = `SELECT count(*) FROM curation_work_states s JOIN curation_eligible_releases e ON e.id=s.target_id
 WHERE s.subject IN ('release','plugin_release') AND `
	var row *sql.Row
	if stamp == nil {
		row = q.QueryRowContext(ctx, countSQL+"s.redo_requested_at IS NOT NULL")
	} else {
		row = q.QueryRowContext(ctx, countSQL+"s.redo_requested_at=$1", stamp)
	}
	var count int
	err := row.Scan(&count)
	return count, err
}

// RecheckUnlisted 安排可见发行重查，包含未匹配、冲突、搁置以及可以精确换版的对应。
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
	err = tx.QueryRowContext(ctx, `WITH visible AS (`+catalog.VisibleReleaseIDsSQL+`), queued AS (
 `+recheckUpdateSQL+singleRecheckEligibleSQL+` AND target_id=$1
 RETURNING target_id,queue_added_at,manual_requested_at), plugins AS (
 INSERT INTO curation_work_states AS p(subject,target_id,queue_release_id,queue_added_at,rule_version,input_digest,status,needs_work,manual_requested_at)
 SELECT 'plugin_release',target_id,target_id,queue_added_at,0,'','pending',true,manual_requested_at FROM queued WHERE EXISTS (`+enabledIdentificationPlugins+`)
 ON CONFLICT(subject,target_id) DO UPDATE SET status='pending',needs_work=true,result='{}',generation=p.generation+1,
 manual_requested_at=excluded.manual_requested_at,next_attempt_at=NULL,retry_count=0,updated_at=now()
 WHERE p.status<>'matched' AND p.manual_requested_at IS DISTINCT FROM excluded.manual_requested_at)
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

// FinishUnlisted 在同一事务校验模型领取的项、关闭它并登记一次程序重查。
func (w *Writer) FinishUnlisted(ctx context.Context, itemID, expectedIdentity, conversation, reason string) error {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var releaseID string
	err = tx.QueryRowContext(ctx, `SELECT target_id::text FROM curation_pending_items
 WHERE id=$1 AND kind IN ('release_match','recording_match') AND identity_digest=$2 AND status='in_progress' AND route IN ('lookup','web')
 AND conversation_id=NULLIF($3,'')::uuid FOR UPDATE`, itemID, expectedIdentity, conversation).Scan(&releaseID)
	if errors.Is(err, sql.ErrNoRows) {
		return operations.Conflict("item_stale", i18n.T("待定项已变更", "The pending item has changed"))
	}
	if err != nil {
		return err
	}
	entries, err := catalog.LoadCurationEvidence(ctx, tx, []string{releaseID}, w.ArtworkExists)
	if err != nil {
		return err
	}
	if e, ok := entries[releaseID]; !ok || ReleaseIdentityDigest(e) != expectedIdentity {
		return operations.Conflict("item_stale", i18n.T("发行识别依据已变化", "The evidence used to identify this release has changed"))
	}
	r, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET result=result-'route',updated_at=now()
 WHERE subject='release' AND target_id=$1 AND identity_digest=$2 AND status IN ('conflict','unmatched')`, releaseID, expectedIdentity)
	if err = requireChanged(r, err, "item_stale", i18n.T("发行识别依据已变化", "The evidence used to identify this release has changed")); err != nil {
		return err
	}
	if err = FinishFactualSuggestions(ctx, tx, itemID, conversation); err != nil {
		return err
	}
	if err = ResolvePendingItem(ctx, tx, itemID, conversation, "unlisted"); err != nil {
		return err
	}
	return tx.Commit()
}
