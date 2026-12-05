package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type ArtistAutoMerge struct {
	A, B, ExternalID string
	Source           Source
	BatchID, Key     string
}

func (w *Writer) WithArtists(g *governance.ArtistGovernance) *Writer {
	w.artists = g
	return w
}

func MusicBrainzSpecialArtist(id string) bool { return governance.MusicBrainzSpecialArtist(id) }

type ArtistMergeApplied struct {
	OperationID string `json:"operation_id"`
	ArtistID    string `json:"artist_id"`
}

func (w *Writer) MergeArtists(ctx context.Context, r ArtistAutoMerge) (ArtistMergeApplied, error) {
	a, b := strings.ToLower(r.A), strings.ToLower(r.B)
	if a > b {
		a, b = b, a
	}
	if !uuid.Valid(a) || !uuid.Valid(b) || !validExternalID(r.ExternalID) || r.Source.Kind != "source" || r.Source.Provider != "musicbrainz" {
		return ArtistMergeApplied{}, operations.Invalid("invalid_input", i18n.T("艺人、外部编号或来源无效。", "The artist, external ID, or source is invalid."))
	}
	if MusicBrainzSpecialArtist(r.ExternalID) {
		return ArtistMergeApplied{}, operations.Conflict("no_strong_evidence", i18n.T("特殊用途艺人不能作为合并依据。", "Special-purpose artists cannot be used as evidence for a merge."))
	}
	fp := operations.Fingerprint(map[string]any{"type": operations.TypeArtistMerge, "pair": []string{a, b}, "external_id": r.ExternalID, "provider": r.Source.Provider, "rule": "same_mb_artist/1"})
	spec, err := w.sourceSpec(ctx, operations.TypeArtistMerge, a, fp, r.Source, r.BatchID, r.Key, "", "", "")
	if err != nil {
		return ArtistMergeApplied{}, err
	}
	check := func(ctx context.Context, tx *sql.Tx) error {
		if err := governance.CheckLockedArtistEvidence(ctx, tx, a, b, r.ExternalID); err != nil {
			return err
		}
		if err := checkExternalWriter(ctx, tx, spec); err != nil {
			return err
		}
		return governance.CheckArtistSeparation(ctx, tx, a, b)
	}
	result, err := operations.Run(ctx, w.db, spec, w.artists.CurationMergeExecutor(a, b, check))
	if err != nil {
		return ArtistMergeApplied{}, err
	}
	var out ArtistMergeApplied
	err = json.Unmarshal(result.Response, &out)
	return out, err
}

// SupersedeMergedArtistSuggestions 在合并事务中按旧身份收尾建议，包含待定项已结清的建议。
func SupersedeMergedArtistSuggestions(ctx context.Context, tx *sql.Tx, mapping map[string]string) error {
	artistIDs := make([]string, 0, len(mapping))
	for original, resolved := range mapping {
		if original != resolved {
			artistIDs = append(artistIDs, original)
		}
	}
	if len(artistIDs) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE curation_model_exceptions x
 SET status='superseded',decided_at=now(),decided_by=NULL
 FROM curation_pending_items p
 WHERE x.status='open' AND x.pending_item_id=p.id AND p.target_type='artist' AND p.artist_id=ANY($1::uuid[])`, artistIDs)
	return err
}

func (w *Writer) SuppressArtistMerge(ctx context.Context, tx *sql.Tx, targetID, sourceID, revertID, actorID string) error {
	first, second := min(targetID, sourceID), max(targetID, sourceID)
	var name string
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(p.effective_display_name,a.initial_name)
 FROM artists a LEFT JOIN artist_profiles p ON p.artist_id=a.id WHERE a.id=$1`, second).Scan(&name)
	if err != nil {
		return err
	}
	return insertSuppression(ctx, tx, "artist", first, "artist_merge", hashExternalValue(second), map[string]string{"artist_id": second, "name": name}, revertID, actorID)
}
