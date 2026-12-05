package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

const nameTypoNeedsReview = `kind='verify_name' AND status='resolved' AND resolution='model_verified' AND rule_version<$1`

// ReverifyNameTypos 与修正范围复核同轮执行，每项的版本登记和字段改写一起提交。
func (w *Writer) ReverifyNameTypos(ctx context.Context) error {
	var pending bool
	err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_pending_items WHERE `+nameTypoNeedsReview+`)`, nameTypoRuleVersion).Scan(&pending)
	if err != nil || !pending {
		return err
	}
	for range 8 {
		var exhausted bool
		err = w.MatchWrite(ctx, operations.Origin{Source: "curation"}, "", func(tx *sql.Tx, scoped *Writer) error {
			if err := governance.LockCatalogWrites(ctx, tx); err != nil {
				return err
			}
			var id, release string
			var owner sql.NullString
			var raw []byte
			err := tx.QueryRowContext(ctx, `UPDATE curation_pending_items SET rule_version=$1 WHERE id=(
 SELECT id FROM curation_pending_items WHERE `+nameTypoNeedsReview+` ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)
 RETURNING id,target_id,decision_operation_id,evidence`, nameTypoRuleVersion).Scan(&id, &release, &owner, &raw)
			if errors.Is(err, sql.ErrNoRows) {
				exhausted = true
				return nil
			}
			if err != nil || !owner.Valid {
				return err
			}
			var v VerificationCandidate
			if err = json.Unmarshal(raw, &v); err != nil {
				return err
			}
			return scoped.rewriteNameTypo(ctx, tx, id, release, owner.String, v)
		})
		if err != nil || exhausted {
			return err
		}
	}
	return nil
}

func (w *Writer) rewriteNameTypo(ctx context.Context, tx *sql.Tx, itemID, releaseID, owner string, v VerificationCandidate) error {
	patched := writableNameTypo(v.Before, v.After)
	if patched == v.After {
		return nil
	}
	var source Source
	// 显示值、原写入者和模型层须同时相符，避免覆盖同值的后来写入。
	err := tx.QueryRowContext(ctx, `SELECT a.source,a.writer_level,o.origin->>'provider_kind',o.origin->>'basis',coalesce(o.origin#>>'{basis_i18n,en}','')
 FROM catalog_automatic_values a JOIN operations o ON o.id=a.operation_id
 WHERE a.release_id=$1 AND a.track_id IS NOT DISTINCT FROM nullif($2,'')::uuid AND a.field=$3
 AND a.operation_id=$4 AND a.model AND a.shown AND a.text_value=$5
 AND ((a.track_id IS NULL AND a.release_id IN (`+catalog.VisibleReleaseIDsSQL+`))
 OR EXISTS(SELECT FROM tracks t WHERE t.id=a.track_id AND t.source_status='present'))`,
		releaseID, v.TrackID, v.Field, owner, v.After).Scan(&source.Provider, &source.WriterLevel, &source.Kind, &source.Basis, &source.BasisText.En)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if source.BasisText.En != "" {
		source.BasisText.Zh = source.Basis
	}
	out, err := w.applyFields(ctx, Request{ReleaseID: releaseID, Source: source,
		Fields: map[string]catalog.CorrectionIntent{v.Field: {Mode: catalog.CorrectionSet, Value: patched}},
		Key:    DerivedKey(itemID, "name-typo-v3")}, v.TrackID, v.TrackID != "")
	if err != nil {
		if out.Skipped[v.Field] == "suppressed" {
			return nil
		}
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET evidence=evidence||jsonb_build_object('typo_rewrite_operation_id',$2::uuid) WHERE id=$1`, itemID, out.OperationID)
	return err
}
