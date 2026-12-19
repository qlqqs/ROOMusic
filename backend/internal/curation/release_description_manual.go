package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

type ReleaseEditRequest struct {
	ReleaseID, ActorID, Key, RequestID string
	ExpectedRevision                   int64
}

type manualDescription struct {
	Text        string `json:"text"`
	Lang        string `json:"lang"`
	OperationID string `json:"operation_id"`
}

type descriptionState struct {
	Description *manualDescription `json:"description"`
}

func (r ReleaseEditRequest) spec(kind, action string, value any) operations.Spec {
	return operations.Spec{Type: kind, ActorID: r.ActorID, Key: r.Key, RequestID: r.RequestID, Fingerprint: operations.Fingerprint(map[string]any{"action": action, "release_id": r.ReleaseID, "expected_revision": r.ExpectedRevision, "value": value})}
}

func (w *Writer) PutReleaseDescription(ctx context.Context, r ReleaseEditRequest, text, lang string) (operations.Result, error) {
	text = strings.TrimSpace(text)
	if !validDescription(text, lang) {
		return operations.Result{}, operations.Invalid("invalid_input", i18n.T("专辑介绍文本或语言无效。", "The album description text or language is invalid."))
	}
	next := &manualDescription{Text: text, Lang: lang}
	return operations.Run(ctx, w.db, r.spec(operations.TypeReleaseManualDescription, "put_release_description", next), func(ctx context.Context, tx *sql.Tx, op string) (operations.Outcome, error) {
		release, err := governance.LockAutoRelease(ctx, tx, r.ReleaseID)
		if err != nil {
			return operations.Outcome{}, err
		}
		if err = release.CheckEdit(r.ExpectedRevision); err != nil {
			return operations.Outcome{}, err
		}
		next.OperationID = op
		return changeDescription(ctx, tx, release, op, lang, next)
	})
}

func replaceDescription(ctx context.Context, tx *sql.Tx, id, lang string, next *manualDescription) error {
	if next == nil {
		_, err := tx.ExecContext(ctx, "DELETE FROM release_manual_descriptions WHERE release_id=$1 AND lang=$2", id, lang)
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO release_manual_descriptions(release_id,text,lang,operation_id) VALUES($1,$2,$3,$4)
 ON CONFLICT(release_id,lang) DO UPDATE SET text=excluded.text,operation_id=excluded.operation_id,updated_at=now()`, id, next.Text, next.Lang, next.OperationID)
	return err
}

func changeDescription(ctx context.Context, tx *sql.Tx, release *governance.LockedAutoRelease, op, lang string, next *manualDescription) (operations.Outcome, error) {
	var before descriptionState
	var old manualDescription
	err := tx.QueryRowContext(ctx, "SELECT text,lang,operation_id FROM release_manual_descriptions WHERE release_id=$1 AND lang=$2", release.ID(), lang).Scan(&old.Text, &old.Lang, &old.OperationID)
	if err == nil {
		before.Description = &old
	} else if !errors.Is(err, sql.ErrNoRows) {
		return operations.Outcome{}, err
	}
	if err = replaceDescription(ctx, tx, release.ID(), lang, next); err != nil {
		return operations.Outcome{}, err
	}
	return descriptionEditOutcome(ctx, release, op, before, descriptionState{next}, "manual")
}

func descriptionEditOutcome(ctx context.Context, release *governance.LockedAutoRelease, op string, before, after any, layer string) (operations.Outcome, error) {
	expected, result, err := release.BumpEdit(ctx)
	return operations.Outcome{TargetType: operations.TargetRelease, TargetID: release.ID(), Targets: descriptionTargets(release.ID()), ExpectedRevision: expected, ResultRevision: result, Before: before, After: after,
		Response: map[string]any{"operation_id": op, "release_id": release.ID(), "revision": result, "layer": layer}}, err
}

func displayedDescription(ctx context.Context, q operations.Queryer, id, lang string) (displayedMedia, error) {
	var d displayedMedia
	err := q.QueryRowContext(ctx, `SELECT operation_id,source='manual' FROM (`+catalog.ReleaseDescriptionRowsSQL+`) m WHERE release_id=$1 AND lang=$2 ORDER BY `+catalog.MediaRankSQL+` DESC LIMIT 1`, id, lang).Scan(&d.operationID, &d.manual)
	if errors.Is(err, sql.ErrNoRows) {
		return d, nil
	}
	return d, err
}

func descriptionConflict() error {
	return operations.Conflict("revert_conflict", i18n.T("专辑介绍已变化或发行已移除。", "The album description has changed or the release was removed."))
}

func (w *Writer) RejectReleaseDescription(ctx context.Context, r ReleaseEditRequest, lang string) (operations.Result, error) {
	if err := governance.ValidateDescriptionLanguage(lang); err != nil {
		return operations.Result{}, err
	}
	observed, readErr := displayedDescription(ctx, w.db, r.ReleaseID, lang)
	kind := operations.TypeReleaseManualDescription
	if !observed.manual && observed.operationID != "" {
		kind = operations.TypeRevert
	}
	return operations.Run(ctx, w.db, r.spec(kind, "reject_release_description", lang), func(ctx context.Context, tx *sql.Tx, op string) (operations.Outcome, error) {
		if readErr != nil {
			return operations.Outcome{}, readErr
		}
		var original operations.Record
		if kind == operations.TypeRevert {
			var err error
			original, err = operations.LoadForUpdate(ctx, tx, observed.operationID)
			if errors.Is(err, operations.ErrNotFound) || err == nil && (original.Type != operations.TypeReleaseExternalDescription || original.TargetID != r.ReleaseID || original.RevertedByID != "") {
				return operations.Outcome{}, descriptionConflict()
			}
			if err != nil {
				return operations.Outcome{}, err
			}
		}
		release, err := governance.LockAutoRelease(ctx, tx, r.ReleaseID)
		if err != nil {
			return operations.Outcome{}, err
		}
		if err = release.CheckEdit(r.ExpectedRevision); err != nil {
			return operations.Outcome{}, err
		}
		current, err := displayedDescription(ctx, tx, r.ReleaseID, lang)
		if err != nil {
			return operations.Outcome{}, err
		}
		if current != observed {
			return operations.Outcome{}, descriptionConflict()
		}
		if current.operationID == "" {
			return operations.Outcome{}, operations.Conflict("nothing_to_apply", i18n.T("此版本没有专辑介绍。", "This release has no album description."))
		}
		if current.manual {
			return changeDescription(ctx, tx, release, op, lang, nil)
		}
		out, err := ReleaseDescriptionOperations(w).Revert(ctx, tx, op, original)
		if err != nil {
			return operations.Outcome{}, err
		}
		edit, err := descriptionEditOutcome(ctx, release, op, out.Before, out.After, "auto")
		edit.RevertsID = original.ID
		return edit, err
	})
}

type manualDescriptionKind struct{}

func ReleaseManualDescriptionOperations() operations.Kind { return manualDescriptionKind{} }
func (manualDescriptionKind) Type() string                { return operations.TypeReleaseManualDescription }

func (manualDescriptionKind) Revert(ctx context.Context, tx *sql.Tx, op string, r operations.Record) (operations.Outcome, error) {
	change, err := descriptionSnapshots(r)
	if err != nil {
		return operations.Outcome{}, err
	}
	release, err := governance.LockAutoRelease(ctx, tx, r.TargetID)
	var failure *operations.Failure
	if errors.As(err, &failure) && failure.Class == operations.ClassNotFound {
		return operations.Outcome{}, descriptionConflict()
	}
	if err != nil {
		return operations.Outcome{}, err
	}
	key := change.owner
	owners, err := mediaOwners(ctx, tx, "release_manual_descriptions", "release_id", true, []string{r.TargetID})
	if err != nil {
		return operations.Outcome{}, err
	}
	if change.operationID != owners[key] && operations.FreshRedoID(ctx) == "" {
		return operations.Outcome{}, descriptionConflict()
	}
	if err = replaceDescription(ctx, tx, r.TargetID, key.lang, change.before); err != nil {
		return operations.Outcome{}, err
	}
	return descriptionEditOutcome(ctx, release, op, r.After, descriptionState{change.before}, "manual")
}

func descriptionSnapshots(r operations.Record) (manualMediaChange[manualDescription], error) {
	var before, after descriptionState
	if err := json.Unmarshal(r.Before, &before); err != nil {
		return manualMediaChange[manualDescription]{}, err
	}
	if err := json.Unmarshal(r.After, &after); err != nil {
		return manualMediaChange[manualDescription]{}, err
	}
	return manualSnapshots(before.Description, after.Description, func(d *manualDescription) (mediaKey, string) {
		return mediaKey{r.TargetID, d.Lang}, d.OperationID
	})
}

func (k manualDescriptionKind) Describe(ctx context.Context, q operations.Queryer, records []operations.Record) (map[string]operations.Description, error) {
	ids := make([]string, 0, len(records))
	for _, r := range records {
		ids = append(ids, r.TargetID)
	}
	owners, err := mediaOwners(ctx, q, "release_manual_descriptions", "release_id", true, ids)
	if err != nil {
		return nil, err
	}
	releases, err := governance.LoadOperationReleases(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	results := make(map[string]operations.Description, len(records))
	for _, r := range records {
		var d operations.Description
		if info, ok := releases[r.TargetID]; ok {
			d.Release = &info
		}
		if change, err := descriptionSnapshots(r); err == nil {
			d.Changes = map[string]any{"kind": k.Type(), "before": change.before, "after": change.after}
			d.Revertible = d.Release != nil && d.Release.Visible && r.Type != operations.TypeRevert && r.RevertedByID == "" && change.operationID == owners[change.owner]
		}
		results[r.ID] = d
	}
	return results, nil
}

func (manualDescriptionKind) PreviewRevert(_ context.Context, _ operations.Queryer, r operations.Record) ([]operations.PreviewChange, error) {
	change, err := descriptionSnapshots(r)
	if err != nil {
		return nil, err
	}
	return []operations.PreviewChange{{Field: "album_description", Before: change.after, After: change.before}}, nil
}
