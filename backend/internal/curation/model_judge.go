package curation

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// JudgeGroup 限定发行组内的候选须署名到指定艺人。
type JudgeGroup struct {
	ArtistID string
}

func (w *Writer) FinishIdentityNegative(ctx context.Context, p PendingItem, reason, model string) error {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = CheckMatchItem(ctx, tx, p, p.ConversationID, false); err != nil {
		return err
	}
	if p.RejudgingDifferent() {
		if err = ResolvePendingItem(ctx, tx, p.ID, p.ConversationID, "different"); err != nil {
			return err
		}
		return tx.Commit()
	}
	a, b, err := negativeVerificationPair(ctx, tx, p, false)
	if err != nil {
		return err
	}
	err = recordNegativePair(ctx, tx, a, b, reason, model)
	if err != nil {
		return err
	}
	if err = ResolvePendingItem(ctx, tx, p.ID, p.ConversationID, "different"); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET status='resolved',resolution='different',resolved_at=now(),next_attempt_at=NULL WHERE id<>$1 AND kind IN ('verify_artist_credit','verify_artist_merge') AND status<>'resolved' AND pair_low=$2 AND pair_high=$3`, p.ID, a, b)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func recordNegativePair(ctx context.Context, tx *sql.Tx, low, high, reason, model string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO curation_artist_negative_pairs(name_low,name_high,reason,model) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, low, high, reason, model)
	return err
}

func negativeVerificationPair(ctx context.Context, tx *sql.Tx, p PendingItem, manual bool) (string, string, error) {
	var pair VerificationCandidate
	var err error
	if p.Kind == "verify_artist_credit" {
		pair, err = creditCandidate(ctx, tx, p, manual)
	} else if p.Kind == "verify_artist_merge" {
		err = json.Unmarshal(p.Evidence, &pair)
		if err == nil {
			err = artistPairNames(ctx, tx, pair)
		}
	} else {
		return "", "", operations.Invalid("invalid_input", i18n.T("艺人核对项无效。", "The artist verification item is invalid."))
	}
	if err != nil {
		return "", "", err
	}
	a, b := normalizedName(pair.Before), normalizedName(pair.After)
	if a == "" || b == "" {
		return "", "", staleVerification()
	}
	return min(a, b), max(a, b), nil
}
