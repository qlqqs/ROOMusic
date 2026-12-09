package curation

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// 规则升级作废的是程序验证的旧依据，只有人工撤销才产生抑制记录。
type ruleWithdrawal struct{}

// WithdrawModelLink 在调用方的重排事务中撤回原对应及同次模型查证补入的发行字段。
func (w *Writer) WithdrawModelLink(ctx context.Context, tx *sql.Tx, releaseID, kind, object, id string) error {
	actor, err := activeEnabler(ctx, tx)
	if err != nil {
		return err
	}
	var owner, conversation string
	err = tx.QueryRowContext(ctx, `SELECT coalesce(l.operation_id::text,''),coalesce(o.origin->>'conversation_id','')
 FROM external_links l LEFT JOIN operations o ON o.id=l.operation_id
 WHERE l.source='musicbrainz' AND l.object_type=$1 AND l.object_id=$2 AND l.external_id=$3 AND (l.method='model' OR o.origin->>'provider_kind'='model' AND o.origin->>'source'='curation') FOR UPDATE OF l`, kind, object, id).Scan(&owner, &conversation)
	if err != nil {
		return err
	}
	if owner == "" {
		_, err = RemoveLink(ctx, tx, "musicbrainz", kind, object)
		return err
	}
	ctx = context.WithValue(ctx, ruleWithdrawal{}, true)
	undo := func(kind operations.Kind, original string) error {
		spec := operations.Spec{Type: operations.TypeRevert, ActorID: actor, Key: DerivedKey(original, "match-rule-109"),
			Fingerprint: operations.Fingerprint([]string{original, "match-rule-109"}),
			Origin:      &operations.Origin{Source: "curation", ProviderKind: "source", Provider: "musicbrainz", BasisText: i18n.T("匹配规则升级后原对应未通过核对", "The previous match failed verification under the updated matching rules.")}}
		_, _, err := operations.RunInTx(ctx, tx, spec, operations.RevertExecutor(kind, original))
		return err
	}
	if conversation != "" {
		rows, err := tx.QueryContext(ctx, `SELECT o.id FROM operations o WHERE o.target_id=$1 AND o.operation_type='release_auto_correction'
  AND o.origin->>'conversation_id'=$2 AND o.origin->>'provider_kind'='model' AND o.origin->>'source'='curation'
  AND o.origin->>'basis'=(SELECT origin->>'basis' FROM operations WHERE id=$3)
  AND NOT EXISTS (SELECT FROM jsonb_object_keys(o.after_state->'fields') f WHERE NOT EXISTS
    (SELECT FROM catalog_owned_field_values a WHERE a.track_id IS NULL AND a.release_id=o.target_id AND a.field=CASE f WHEN 'album_type' THEN 'album_types' ELSE f END AND a.operation_id=o.id))
  ORDER BY o.result_revision DESC`, releaseID, conversation, owner)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var fieldOp string
			if err := rows.Scan(&fieldOp); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, fieldOp)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, fieldOp := range ids {
			if err := undo(WithFieldArtistLinks(governance.AutoCorrectionOperations(w)), fieldOp); err != nil {
				return err
			}
		}
	}
	return undo(ExternalLinkOperations(w), owner)
}

// LockEditionReview 与人工选版使用相同的锁序，在验证取证快照前锁定目录和发行。
func (w *Writer) LockEditionReview(ctx context.Context, tx *sql.Tx, id string) error {
	if w.matchTransaction != nil {
		ctx = w.matchTransaction.withWriteLock(ctx)
	}
	_, err := governance.LockAutoRelease(ctx, tx, id)
	return err
}

type editionFieldWithdrawal struct {
	operations.Kind
	before json.RawMessage
}

func (k editionFieldWithdrawal) Revert(ctx context.Context, tx *sql.Tx, id string, original operations.Record) (operations.Outcome, error) {
	original.Before = k.before
	return k.Kind.Revert(ctx, tx, id, original)
}

// WithdrawEditionMatch 在调用方事务中撤回旧对应及其仍持有的补值，并为每项记录撤回依据。
func (w *Writer) WithdrawEditionMatch(ctx context.Context, tx *sql.Tx, owner, keyScope string, basis i18n.Text) error {
	actor, err := activeEnabler(ctx, tx)
	if err != nil {
		return err
	}
	ctx = context.WithValue(ctx, ruleWithdrawal{}, true)
	rows, err := tx.QueryContext(ctx, `SELECT o.id,o.operation_type,jsonb_set(o.before_state,'{fields}',owned.fields)
 FROM operations_match_writes d JOIN operations o ON o.id=d.operation_id
 CROSS JOIN LATERAL (
  SELECT jsonb_object_agg(f.key,f.value) fields FROM jsonb_each(o.before_state->'fields') f
  WHERE EXISTS(SELECT FROM catalog_owned_field_values a WHERE a.operation_id=o.id
               AND a.field=CASE f.key WHEN 'album_type' THEN 'album_types' ELSE f.key END)
 ) owned WHERE d.match_operation_id=$1 AND owned.fields IS NOT NULL
 AND o.operation_type IN ('release_auto_correction','track_auto_correction') ORDER BY o.created_at DESC,o.result_revision DESC`, owner)
	if err != nil {
		return err
	}
	type withdrawal struct {
		ID, Type string
		before   json.RawMessage
	}
	var items []withdrawal
	for rows.Next() {
		var item withdrawal
		if err := rows.Scan(&item.ID, &item.Type, &item.before); err != nil {
			rows.Close()
			return err
		}
		items = append(items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	items = append(items, withdrawal{ID: owner, Type: operations.TypeExternalLink})
	for _, item := range items {
		var kind operations.Kind
		switch item.Type {
		case operations.TypeExternalLink:
			kind = ExternalLinkOperations(w)
		case operations.TypeReleaseAutoCorrection:
			kind = editionFieldWithdrawal{WithFieldArtistLinks(governance.AutoCorrectionOperations(w)), item.before}
		case governance.TypeTrackAutoCorrection:
			kind = editionFieldWithdrawal{WithFieldArtistLinks(governance.TrackAutoCorrectionOperations(w)), item.before}
		}
		spec := operations.Spec{
			Type: operations.TypeRevert, ActorID: actor, Key: DerivedKey(item.ID, keyScope),
			Fingerprint: operations.Fingerprint([]string{item.ID, keyScope}),
			Origin:      &operations.Origin{Source: "curation", ProviderKind: "source", Provider: "musicbrainz", BasisText: basis},
		}
		if _, _, err = operations.RunInTx(ctx, tx, spec, operations.RevertExecutor(kind, item.ID)); err != nil {
			return err
		}
	}
	return nil
}
