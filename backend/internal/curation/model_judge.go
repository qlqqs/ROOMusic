package curation

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type JudgeName struct {
	Release  string `json:"release,omitempty"`
	Artist   string `json:"artist,omitempty"`
	Track    string `json:"track,omitempty"`
	Composer string `json:"composer,omitempty"`
	Work     string `json:"work,omitempty"`
}

type JudgeGroup struct {
	Name       JudgeName `json:"name,omitempty"`
	ArtistID   string    `json:"artist_id,omitempty"`
	Identifier struct {
		Kind  string `json:"kind"`
		Value string `json:"value"`
	} `json:"identifier,omitempty"`
	Version   JudgeVersion `json:"version,omitempty"`
	AlbumType string       `json:"album_type,omitempty"`
}

type JudgeVersion struct {
	Year    string `json:"year,omitempty"`
	Country string `json:"country,omitempty"`
	Edition string `json:"edition,omitempty"`
	Medium  string `json:"medium,omitempty"`
}

func (v *JudgeVersion) UnmarshalJSON(raw []byte) error {
	type fields JudgeVersion
	in := struct {
		*fields
		Year json.RawMessage `json:"year"`
	}{fields: (*fields)(v)}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil || len(in.Year) == 0 {
		return err
	}
	if len(in.Year) == 4 && len(bytes.Trim(in.Year, "0123456789")) == 0 {
		v.Year = string(in.Year)
		return nil
	}
	return json.Unmarshal(in.Year, &v.Year)
}

type JudgeAnswer struct {
	ItemID     string       `json:"item_id"`
	Decision   string       `json:"decision"`
	SelectedID string       `json:"selected_id,omitempty"`
	Groups     []JudgeGroup `json:"groups,omitempty"`
	Reason     string       `json:"reason,omitempty"`
}

// ValidHints 同时校验初次提交和已保存的答案，非法编号不进入出站队列。
func (a JudgeAnswer) ValidHints() bool {
	if len(a.Groups) > 5 || a.SelectedID != "" && !uuid.Valid(a.SelectedID) {
		return false
	}
	ids := 0
	if a.SelectedID != "" {
		ids++
	}
	for _, g := range a.Groups {
		if g.ArtistID != "" {
			if !uuid.Valid(g.ArtistID) {
				return false
			}
			ids++
		}
		if g.Identifier.Kind != "" || g.Identifier.Value != "" {
			if !g.ValidIdentifier() {
				return false
			}
			ids++
		}
	}
	return ids <= 3
}

func (g JudgeGroup) ValidIdentifier() bool {
	v := g.Identifier.Value
	switch g.Identifier.Kind {
	case "release", "release_group":
		return uuid.Valid(v) && v != "00000000-0000-0000-0000-000000000000"
	case "barcode":
		return (len(v) == 8 || len(v) == 12 || len(v) == 13 || len(v) == 14) && strings.Trim(v, "0123456789") == ""
	case "catalog_number":
		return strings.TrimSpace(v) != "" && len(v) <= 200 && strings.IndexFunc(v, unicode.IsControl) < 0
	}
	return false
}

type JudgeCursor struct {
	ItemID       string `json:"item_id"`
	Files        string `json:"files"`
	Generation   int    `json:"generation"`
	Model        string `json:"model"`
	Conversation string `json:"conversation"`
	Version      int16  `json:"version"`
	Next         int    `json:"next"`
	Used         int    `json:"used"`
	Status       string `json:"status"`
}

// 持久化模型答案和程序断点，在同一事务释放模型领取。
func (w *Writer) SubmitJudge(ctx context.Context, p PendingItem, answer JudgeAnswer) error {
	if !answer.ValidHints() {
		return operations.Invalid("invalid_input", i18n.T("识别线索超过上限或编号无效", "There are too many matching clues, or one of their IDs is invalid"))
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = CheckMatchItem(ctx, tx, p, p.ConversationID, false); err != nil {
		return err
	}
	entries, err := catalog.LoadCurationEvidence(ctx, tx, []string{p.TargetID}, w.ArtworkExists)
	if err != nil {
		return err
	}
	if e, ok := entries[p.TargetID]; !ok || ReleaseDigest(e) != p.InputDigest || ReleaseIdentityDigest(e) != p.IdentityDigest {
		return operations.Conflict("item_stale", i18n.T("本地证据已变化", "The local evidence has changed"))
	}
	raw, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET evidence=evidence || jsonb_build_object('judge',$2::jsonb) WHERE id=$1`, p.ID, raw); err != nil {
		return err
	}
	run, _ := ModelRunFrom(ctx)
	model := ""
	if run != nil {
		model = run.Model
	}
	r, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET result=result || jsonb_build_object('judge',jsonb_build_object(
 'item_id',$2::text,'files',file_digest,'model',$5::text,'conversation',$6::text,'generation',generation,'version',match_rule_version,'next',-1,'used',0,'status',status)),
 needs_work=true,updated_at=now() WHERE subject='release' AND target_id=$1 AND status IN ('unmatched','conflict')
 AND input_digest=$3 AND identity_digest=$4 AND file_digest=curation_release_file_digest(target_id)
 AND NOT EXISTS(SELECT FROM curation_active_match_dismissals WHERE release_id=$1)
 AND target_id IN (SELECT id FROM curation_eligible_releases)`, p.TargetID, p.ID, p.InputDigest, p.IdentityDigest, model, p.ConversationID)
	if err = requireChanged(r, err, "item_stale", i18n.T("本地证据已变化", "The local evidence has changed")); err != nil {
		return err
	}
	if err = ResolvePendingItem(ctx, tx, p.ID, p.ConversationID, "judge_submitted"); err != nil {
		return err
	}
	return tx.Commit()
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
	_, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET status='resolved',resolution='different',resolved_at=now(),next_attempt_at=NULL WHERE id<>$1 AND kind IN ('verify_artist_credit','verify_artist_merge') AND status<>'resolved' AND evidence->>'pair_low'=$2 AND evidence->>'pair_high'=$3`, p.ID, a, b)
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
