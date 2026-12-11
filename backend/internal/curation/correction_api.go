package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const correctionScopeJoin = ` LEFT JOIN curation_correction_scopes s ON s.directory_key=v.directory_key
 AND s.source_digest=v.source_digest AND v.release_id=ANY(s.release_ids)`

const correctionVerbatimSQL = `(v.before_value IS NOT DISTINCT FROM v.value AND v.album_types IS NULL
 AND NOT EXISTS (SELECT FROM local_credit_parts p WHERE p.operation_id=v.operation_id
   AND p.target_id=coalesce(v.track_id,v.release_id)
   AND p.role=CASE v.field WHEN 'artist' THEN 'track_artist' ELSE v.field END
   AND jsonb_array_length(p.parts)>1))`

const correctionInactiveReason = `CASE
 WHEN v.withdrawn_by IS NOT NULL THEN '` + apicontract.CorrectionInactiveReasonReverted + `'
 WHEN EXISTS(SELECT FROM release_corrections m WHERE v.track_id IS NULL AND m.release_id=v.release_id
             AND m.field=coalesce(v.display_field,CASE v.field WHEN 'alias' THEN 'album_artist' END))
   OR EXISTS(SELECT FROM track_corrections m WHERE m.track_id=v.track_id
             AND m.field=coalesce(v.display_field,CASE v.field WHEN 'alias' THEN 'artist' END))
 THEN '` + apicontract.CorrectionInactiveReasonManual + `'
 WHEN s.directory_key IS NULL THEN '` + apicontract.CorrectionInactiveReasonLocalChanged + `'
 WHEN s.operation_id IS DISTINCT FROM v.operation_id THEN '` + apicontract.CorrectionInactiveReasonSuperseded + `'
 WHEN v.field='group' OR (v.display_field IS NOT NULL
   AND (CASE WHEN v.track_id IS NULL THEN
     (SELECT true FROM catalog_field_layers f WHERE f.release_id=v.release_id AND f.track_id IS NULL
       AND f.field=v.display_field AND f.operation_id=v.operation_id AND f.layer='model' AND f.valid LIMIT 1)
   ELSE
     (SELECT true FROM catalog_field_layers f WHERE f.release_id=v.release_id AND f.track_id=v.track_id
       AND f.field=v.display_field AND f.operation_id=v.operation_id AND f.layer='model' AND f.valid LIMIT 1)
   END) IS NOT TRUE)
 THEN '` + apicontract.CorrectionInactiveReasonBasisInvalid + `'
 END`

type CorrectionSummary struct {
	CorrectedReleases int `json:"corrected_releases"`
	WrittenFields     int `json:"written_fields"`
}

type CorrectionProgress struct {
	Waiting       int      `json:"waiting"`
	RedoWaiting   int      `json:"redo_waiting"`
	InProgress    int      `json:"in_progress"`
	Shelved       int      `json:"shelved"`
	RejectionRate *float64 `json:"rejection_rate"`
	ReasonDetail  *string  `json:"reason_detail"`
	PauseReason   *string  `json:"pause_reason"`
}

func (w *Writer) CorrectionSummary(ctx context.Context) (CorrectionSummary, error) {
	var summary CorrectionSummary
	// 先按发行汇总有效字段，再核对可整理性，使范围与修正值只需连接一次。
	err := w.db.QueryRowContext(ctx, `WITH corrected AS MATERIALIZED (
 SELECT v.release_id,count(*) AS fields FROM curation_correction_values v
 JOIN curation_correction_scopes s USING(directory_key,source_digest,operation_id)
 WHERE v.release_id=ANY(s.release_ids) AND NOT `+correctionVerbatimSQL+` AND (`+correctionInactiveReason+`) IS NULL
 GROUP BY v.release_id)
 SELECT count(*),coalesce(sum(c.fields),0) FROM corrected c JOIN curation_eligible_releases e ON e.id=c.release_id`).Scan(&summary.CorrectedReleases, &summary.WrittenFields)
	return summary, err
}

func (w *Writer) correctionProgress(ctx context.Context) (CorrectionProgress, error) {
	var p CorrectionProgress
	err := w.db.QueryRowContext(ctx, correctionWindow+` SELECT count(*) FILTER(WHERE status='waiting'),count(*) FILTER(WHERE `+correctionRedoPending+` AND run_id IS NULL),
 count(*) FILTER(WHERE run_id IS NOT NULL),count(*) FILTER(WHERE status='shelved'),
 (SELECT rejected::float8/nullif(n,0) FROM rates),(SELECT correction_pause FROM curation_model_state WHERE id) FROM curation_correction_scopes`).Scan(&p.Waiting, &p.RedoWaiting, &p.InProgress, &p.Shelved, &p.RejectionRate, &p.PauseReason)
	if p.PauseReason != nil {
		detail := i18n.T("最近完成范围的拒绝率超过 25%，建议更换整理模型或手动重试。", "The rejection rate for recently completed scopes exceeded 25%. Try another curation model or retry manually.").In(i18n.FromContext(ctx))
		p.ReasonDetail = &detail
	}
	return p, err
}
func (w *Writer) Corrections(ctx context.Context, page, size int, states ...string) (json.RawMessage, error) {
	return w.FilteredCorrections(ctx, "", page, size, states...)
}

func (w *Writer) FilteredCorrections(ctx context.Context, release string, page, size int, states ...string) (json.RawMessage, error) {
	if release != "" && !uuid.Valid(release) {
		return nil, operations.Invalid("invalid_input", i18n.T("发行编号无效。", "The release ID is invalid."))
	}
	if len(states) > 1 || (len(states) == 1 && !slices.Contains(apicontract.CorrectionStates(), states[0])) {
		return nil, operations.Invalid("invalid_input", i18n.T("模型修正状态无效。", "The model correction status is invalid."))
	}
	active := len(states) == 0 || states[0] == apicontract.CorrectionActive
	releaseFilter := ""
	args := []any{page, size, active}
	if release != "" {
		releaseFilter = "v.release_id=$4::uuid AND "
		args = append(args, release)
	}
	row := w.db.QueryRowContext(ctx, visibleReleasesCTE+`, correction_status AS (
   SELECT v.id,v.release_id,`+correctionInactiveReason+` AS inactive_reason
   FROM curation_correction_values v JOIN visible e ON e.id=v.release_id`+correctionScopeJoin+`
   WHERE `+releaseFilter+`NOT `+correctionVerbatimSQL+`
 ),
 corrected AS (
   SELECT release_id,bool_or(inactive_reason IS NULL) AS active FROM correction_status GROUP BY release_id
 ),
 filtered AS (SELECT release_id FROM corrected WHERE active=$3::boolean),
 paged AS(SELECT r.id AS release_id,r.title,r.group_id,coalesce(nullif(r.album_artist,''),r.artist,'') artist FROM filtered JOIN release_effective r ON r.id=release_id ORDER BY r.id LIMIT $2 OFFSET ($1::bigint-1)*$2),
 paged_fields AS (
   SELECT c.release_id,jsonb_agg(jsonb_build_object('track_id',v.track_id,'track_title',t.title,'field',v.field,'before',v.before_value,'after',v.value,
     'sources',v.sources,'review_basis',v.review_basis,'model',o.origin->>'provider','directory_key',v.directory_key,'operation_id',v.operation_id,
     'active',c.inactive_reason IS NULL,'inactive_reason',c.inactive_reason) ORDER BY v.id DESC) AS fields
   FROM paged p JOIN correction_status c USING (release_id) JOIN curation_correction_values v ON v.id=c.id JOIN operations o ON o.id=v.operation_id LEFT JOIN track_effective t ON t.id=v.track_id
   WHERE NOT $3::boolean OR c.inactive_reason IS NULL
   GROUP BY c.release_id
 )
 SELECT jsonb_build_object('items',coalesce((SELECT jsonb_agg(to_jsonb(p)||jsonb_build_object('fields',f.fields) ORDER BY p.release_id)
 FROM paged p JOIN paged_fields f USING (release_id)),'[]'),
 'pagination',jsonb_build_object('page',$1::bigint,'page_size',$2::int,'total',(SELECT count(*) FROM filtered)),
 'summary',(SELECT jsonb_build_object('active',count(*) FILTER (WHERE active),'inactive',count(*) FILTER (WHERE NOT active)) FROM corrected))`, args...)
	return w.pageWithArtworks(ctx, row)
}

const correctionRedoEligible = `status='shelved' OR (status='done' AND run_id IS NULL)`

func (w *Writer) CorrectionRedoCount(ctx context.Context) (int, error) {
	var count int
	err := w.db.QueryRowContext(ctx, `SELECT count(*) FROM curation_correction_scopes WHERE `+correctionRedoEligible).Scan(&count)
	return count, err
}

// QueueCorrectionRedo 与全库重扫的阶段推进共用事务，阶段按时间戳追踪待重做的已完成范围。
func QueueCorrectionRedo(ctx context.Context, tx *sql.Tx, stamp time.Time) (sql.Result, error) {
	if err := governance.LockCatalogWrites(ctx, tx); err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE curation_correction_scopes SET
 status=CASE WHEN status='shelved' THEN 'waiting' ELSE status END,
 redo_requested_at=CASE WHEN status='done' THEN $1::timestamptz END,
 attempts=0,last_error=NULL,next_attempt_at=NULL WHERE `+correctionRedoEligible, stamp)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE curation_model_state SET correction_pause=NULL,correction_since=now() WHERE id`)
	return res, err
}

func (w *Writer) RetryCorrections(ctx context.Context, actor, key, release string) (int, error) {
	if release == apicontract.CorrectionRetryAll {
		return w.retryWithReceipt(ctx, actor, key, "correction/"+release, func(tx *sql.Tx) (sql.Result, error) {
			return QueueCorrectionRedo(ctx, tx, time.Now().UTC())
		})
	}
	if release != "" && !uuid.Valid(release) {
		return 0, operations.Invalid("invalid_id", i18n.T("发行编号无效。", "The release ID is invalid."))
	}
	return w.retryWithReceipt(ctx, actor, key, "correction/"+release, func(tx *sql.Tx) (sql.Result, error) {
		ctx := governance.CatalogWriteBatchContext(tx)(ctx)
		if err := governance.LockCatalogWrites(ctx, tx); err != nil {
			return nil, err
		}
		if release != "" {
			if err := ProjectCorrectionScopes(ctx, tx, []string{release}, nil); err != nil {
				return nil, err
			}
		}
		res, err := tx.ExecContext(ctx, `UPDATE curation_correction_scopes SET status='waiting',run_id=NULL,claimed_at=NULL,attempts=0,last_error=NULL,next_attempt_at=NULL,
 redo_requested_at=CASE WHEN $1<>'' THEN clock_timestamp() END
 WHERE ($1='' AND status='shelved') OR nullif($1,'')::uuid=ANY(release_ids)`, release)
		if err != nil {
			return nil, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, err
		}
		if release != "" && n == 0 {
			return nil, operations.NotFound("not_found", i18n.T("此发行没有可修正的目录。", "This release has no folder eligible for correction."))
		}
		if release != "" {
			rows, err := tx.QueryContext(ctx, `SELECT DISTINCT unnest(release_ids)::text FROM curation_correction_scopes WHERE $1=ANY(release_ids)`, release)
			if err != nil {
				return nil, err
			}
			ids, err := correctionIDs(rows)
			if err != nil {
				return nil, err
			}
			if err := governance.RefreshFieldLayers(ctx, tx, ids); err != nil {
				return nil, err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE curation_model_state SET correction_pause=NULL,correction_since=now() WHERE id AND correction_pause IS NOT NULL`)
		return res, err
	})
}
