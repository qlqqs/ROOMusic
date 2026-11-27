package curation

import (
	"context"
	"database/sql"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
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
			Origin:      &operations.Origin{Source: "curation", ProviderKind: "source", Provider: "musicbrainz", Basis: "匹配规则升级后原对应未通过核对"}}
		_, _, err := operations.RunInTx(ctx, tx, spec, operations.RevertExecutor(kind, original))
		return err
	}
	if conversation != "" {
		rows, err := tx.QueryContext(ctx, `SELECT o.id FROM operations o WHERE o.target_id=$1 AND o.operation_type='release_auto_correction'
  AND o.origin->>'conversation_id'=$2 AND o.origin->>'provider_kind'='model' AND o.origin->>'source'='curation'
  AND o.origin->>'basis'=(SELECT origin->>'basis' FROM operations WHERE id=$3)
  AND NOT EXISTS (SELECT FROM jsonb_object_keys(o.after_state->'fields') f WHERE NOT EXISTS
    (SELECT FROM release_auto_values a WHERE a.release_id=o.target_id AND a.field=f AND a.operation_id=o.id))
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
