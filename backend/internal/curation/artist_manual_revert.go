package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func manualChange(r operations.Record) (manualMediaChange[manualMedia], error) {
	var before, after *manualMedia
	if err := json.Unmarshal(r.Before, &before); err != nil {
		return manualMediaChange[manualMedia]{}, err
	}
	if err := json.Unmarshal(r.After, &after); err != nil {
		return manualMediaChange[manualMedia]{}, err
	}
	return manualSnapshots(before, after, func(m *manualMedia) (mediaKey, string) {
		return mediaKey{m.ArtistID, m.Lang}, m.OperationID
	})
}

func (k manualMediaKind) Revert(ctx context.Context, tx *sql.Tx, operationID string, r operations.Record) (operations.Outcome, error) {
	canonical, _, err := lockEffectiveArtist(ctx, tx, r.TargetID)
	if err != nil {
		return operations.Outcome{}, err
	}
	c, err := manualChange(r)
	if err != nil {
		return operations.Outcome{}, err
	}
	owner := c.owner
	if owner.id != r.TargetID && operations.FreshRedoID(ctx) == "" {
		family, err := effectiveArtist(ctx, tx, owner.id)
		if err != nil {
			return operations.Outcome{}, err
		}
		if family != canonical {
			return operations.Outcome{}, operations.Conflict("revert_conflict", i18n.T("艺人资料的归属已变化。", "The artist details are now linked to a different artist."))
		}
	}
	current, err := k.read(ctx, tx, owner)
	if err != nil {
		return operations.Outcome{}, err
	}
	var currentID string
	if current != nil {
		currentID = current.OperationID
	}
	if c.operationID != currentID && operations.FreshRedoID(ctx) == "" {
		return operations.Outcome{}, operations.Conflict("revert_conflict", i18n.T("人工资料已变化。", "The manually edited artist details have changed."))
	}
	if err := k.replace(ctx, tx, owner, c.before); err != nil {
		return operations.Outcome{}, err
	}
	out, err := artistEditOutcome(ctx, tx, canonical, r.After, c.before)
	if c.after != nil && c.after.Resource != "" {
		out.AfterCommit = func() { k.writer.discardArtistImage(ctx, c.after.Resource, owner.id) }
	}
	return out, err
}

func (m *manualMedia) summary() any {
	if m == nil {
		return nil
	}
	if m.Resource != "" {
		return map[string]any{"resource_id": m.Resource, "mime": m.MIME, "width": m.Width, "height": m.Height}
	}
	return map[string]any{"lang": m.Lang, "length": utf8.RuneCountInString(m.Text)}
}

func (k manualMediaKind) Describe(ctx context.Context, q operations.Queryer, records []operations.Record) (map[string]operations.Description, error) {
	ids := make([]string, 0, len(records))
	owners := make([]string, 0, len(records))
	changes := make(map[string]manualMediaChange[manualMedia], len(records))
	for _, r := range records {
		ids = append(ids, r.TargetID)
		c, err := manualChange(r)
		if err != nil {
			continue
		}
		changes[r.ID] = c
		owners = append(owners, c.owner.id)
	}
	artists, err := governance.LoadOperationArtists(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	current, err := mediaOwners(ctx, q, k.table, "artist_id", k.field == "bio", owners)
	if err != nil {
		return nil, err
	}
	result := make(map[string]operations.Description, len(records))
	for _, r := range records {
		var d operations.Description
		if a, ok := artists[r.TargetID]; ok {
			d.Artist = a.Summary("")
		}
		if c, ok := changes[r.ID]; ok {
			d.Changes = map[string]any{"kind": k.kind, "from": c.before.summary(), "to": c.after.summary()}
			d.Revertible = d.Artist != nil && r.Type != operations.TypeRevert && r.RevertedByID == "" && c.operationID == current[c.owner]
		}
		result[r.ID] = d
	}
	return result, nil
}

func (k manualMediaKind) PreviewRevert(_ context.Context, _ operations.Queryer, r operations.Record) ([]operations.PreviewChange, error) {
	c, err := manualChange(r)
	if err != nil {
		return nil, err
	}
	return []operations.PreviewChange{{Field: k.field, Before: c.after.summary(), After: c.before.summary()}}, nil
}
