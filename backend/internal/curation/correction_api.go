package curation

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const correctionActive = `v.withdrawn_by IS NULL AND CASE
 WHEN v.display_field IS NULL THEN EXISTS(SELECT FROM curation_correction_scopes s WHERE s.directory_key=v.directory_key AND s.operation_id=v.operation_id AND s.source_digest=v.source_digest)
  AND (v.field<>'alias' OR (NOT EXISTS(SELECT FROM release_corrections m WHERE v.track_id IS NULL AND m.release_id=v.release_id AND m.field='album_artist') AND NOT EXISTS(SELECT FROM track_corrections m WHERE m.track_id=v.track_id AND m.field='artist')))
 WHEN v.track_id IS NULL THEN EXISTS(SELECT FROM release_auto_values a JOIN releases r ON r.id=a.release_id WHERE (a.scan_basis IS NULL OR a.scan_basis=to_jsonb(r)->v.display_field) AND a.release_id=v.release_id AND a.operation_id=v.operation_id AND a.field=v.display_field)
 AND NOT EXISTS(SELECT FROM release_corrections m WHERE m.release_id=v.release_id AND m.field=v.display_field)
 ELSE EXISTS(SELECT FROM track_auto_values a JOIN tracks t ON t.id=a.track_id WHERE (a.scan_basis IS NULL OR a.scan_basis=to_jsonb(t)->v.display_field) AND a.track_id=v.track_id AND a.operation_id=v.operation_id AND a.field=v.display_field)
 AND NOT EXISTS(SELECT FROM track_corrections m WHERE m.track_id=v.track_id AND m.field=v.display_field) END`

type CorrectionProgress struct {
	CorrectedReleases int      `json:"corrected_releases"`
	WrittenFields     int      `json:"written_fields"`
	Waiting           int      `json:"waiting"`
	InProgress        int      `json:"in_progress"`
	Shelved           int      `json:"shelved"`
	RejectionRate     *float64 `json:"rejection_rate"`
	ReasonDetail      *string  `json:"reason_detail"`
	PauseReason       *string  `json:"pause_reason"`
}

func (w *Writer) correctionProgress(ctx context.Context) (CorrectionProgress, error) {
	var p CorrectionProgress
	err := w.db.QueryRowContext(ctx, correctionWindow+`, current_values AS(SELECT v.release_id FROM curation_correction_values v JOIN curation_eligible_releases e ON e.id=v.release_id WHERE `+correctionActive+`)
 SELECT (SELECT count(DISTINCT release_id) FROM current_values),(SELECT count(*) FROM current_values),
 count(*) FILTER(WHERE status='waiting'),count(*) FILTER(WHERE status='in_progress'),count(*) FILTER(WHERE status='shelved'),
 (SELECT rejected::float8/nullif(n,0) FROM rates),(SELECT correction_pause FROM curation_model_state WHERE id) FROM curation_correction_scopes`).Scan(&p.CorrectedReleases, &p.WrittenFields, &p.Waiting, &p.InProgress, &p.Shelved, &p.RejectionRate, &p.PauseReason)
	if p.PauseReason != nil {
		detail := "最近完成范围的拒绝率超过 25%，建议更换整理模型或手动重试。"
		p.ReasonDetail = &detail
	}
	return p, err
}
func (w *Writer) Corrections(ctx context.Context, page, size int, states ...string) (json.RawMessage, error) {
	if len(states) > 1 || (len(states) == 1 && states[0] != "active" && states[0] != "inactive") {
		return nil, operations.Invalid("invalid_input", "模型修正状态无效")
	}
	active := len(states) == 0 || states[0] == "active"
	row := w.db.QueryRowContext(ctx, visibleReleasesCTE+`, corrected AS (
   SELECT v.release_id,bool_or(`+correctionActive+`) active
   FROM curation_correction_values v JOIN visible e ON e.id=v.release_id GROUP BY v.release_id
 ),
 filtered AS (SELECT release_id FROM corrected WHERE active=$3::boolean),
 paged AS(SELECT r.id AS release_id,r.title,r.group_id,coalesce(nullif(r.album_artist,''),r.artist,'') artist FROM filtered JOIN release_effective r ON r.id=release_id ORDER BY r.id LIMIT $2 OFFSET ($1::bigint-1)*$2)
 SELECT jsonb_build_object('items',coalesce((SELECT jsonb_agg(to_jsonb(p)||jsonb_build_object('fields',
 (SELECT jsonb_agg(jsonb_build_object('track_id',v.track_id,'field',v.field,'before',v.before_value,'after',v.value,
 'sources',v.sources,'directory_key',v.directory_key,'operation_id',v.operation_id,'active',`+correctionActive+`) ORDER BY v.id DESC) FROM curation_correction_values v WHERE v.release_id=p.release_id)) ORDER BY p.release_id) FROM paged p),'[]'),
 'pagination',jsonb_build_object('page',$1::bigint,'page_size',$2::int,'total',(SELECT count(*) FROM filtered)),
 'summary',(SELECT jsonb_build_object('active',count(*) FILTER (WHERE active),'inactive',count(*) FILTER (WHERE NOT active)) FROM corrected))`, page, size, active)
	return w.pageWithArtworks(ctx, row)
}

func (w *Writer) RetryCorrections(ctx context.Context, actor, key, release string) (int, error) {
	if release != "" && !uuid.Valid(release) {
		return 0, operations.Invalid("invalid_id", "发行编号无效")
	}
	return w.retryWithReceipt(ctx, actor, key, "correction/"+release, func(tx *sql.Tx) (sql.Result, error) {
		if release != "" {
			if err := governance.LockCatalogWrites(ctx, tx); err != nil {
				return nil, err
			}
			if err := ProjectCorrectionScopes(ctx, tx, []string{release}, nil); err != nil {
				return nil, err
			}
		}
		res, err := tx.ExecContext(ctx, `UPDATE curation_correction_scopes SET status='waiting',run_id=NULL,claimed_at=NULL,attempts=0,last_error=NULL,next_attempt_at=NULL
 WHERE ($1='' AND status='shelved') OR nullif($1,'')::uuid=ANY(release_ids)`, release)
		if err != nil {
			return nil, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, err
		}
		if release != "" && n == 0 {
			return nil, operations.NotFound("not_found", "发行没有可修正的目录范围")
		}
		_, err = tx.ExecContext(ctx, `UPDATE curation_model_state SET correction_pause=NULL,correction_since=now() WHERE id AND correction_pause IS NOT NULL`)
		return res, err
	})
}
