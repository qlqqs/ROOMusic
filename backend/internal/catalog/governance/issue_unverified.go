package governance

import (
	"context"
	"database/sql"
	"strings"
)

// 保留与撤销核实都按当时依据中的值编号操作，过期依据不能改变后续修正的资格。
func updateCorrectionReview(ctx context.Context, tx *sql.Tx, releaseID, issue string, previous, next *issueReviewSnapshot) error {
	changed := false
	for _, change := range []struct {
		review     *issueReviewSnapshot
		unverified bool
	}{{previous, true}, {next, false}} {
		if change.review == nil {
			continue
		}
		res, err := tx.ExecContext(ctx, `UPDATE curation_correction_values v SET unverified=$3
 FROM curation_review_values owned WHERE v.id=owned.id AND owned.release_id=$1 AND v.unverified<>$3
 AND v.id IN (SELECT value::bigint FROM jsonb_array_elements_text($2::jsonb->'value_ids'))`, releaseID, change.review.Basis, change.unverified)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		changed = changed || n > 0
	}
	if !changed {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `SELECT catalog_refresh_attention(ARRAY[$1::uuid])`, releaseID); err != nil {
		return err
	}
	parts := strings.Split(issue, ":")
	field := parts[len(parts)-1]
	return RequeueCorrectionEvidence(ctx, tx, releaseID, field == "media_type" || field == "country" || field == "edition")
}

// RequeueCorrectionEvidence 在修正值进入或退出识别证据后安排原有识别队列复查。
func RequeueCorrectionEvidence(ctx context.Context, tx *sql.Tx, id string, versionCluesChanged bool) error {
	_, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET needs_work=true,patrol_revision=patrol_revision+1,updated_at=now(),
 status=CASE WHEN status='matched' THEN status ELSE 'pending' END,
 next_attempt_at=CASE WHEN status='matched' THEN now() END,result=(result-'judge'-'retry') || CASE WHEN status='matched' AND $2 THEN '{"version_clues_changed":true}'::jsonb ELSE '{}' END,retry_count=0
 WHERE subject='release' AND target_id=$1
 AND NOT EXISTS(SELECT FROM curation_active_match_dismissals WHERE release_id=$1)
 AND (status<>'matched' OR EXISTS(SELECT FROM curation_edition_matches WHERE release_id=$1 AND (level='release_group' OR version_uncertain)))`, id, versionCluesChanged)
	return err
}
