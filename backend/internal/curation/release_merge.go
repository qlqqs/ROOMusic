package curation

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type ReleaseAutoMerge struct {
	ItemID, Token, BatchID, Key, RequestID string
	Source                                 Source
}

func (w *Writer) PreviewReleaseMerge(ctx context.Context, item PendingItem) (governance.ReleaseMergePreview, error) {
	c, err := ReleaseMergeCandidate(item)
	if err != nil {
		return governance.ReleaseMergePreview{}, err
	}
	return governance.NewStore(w.db).PreviewReleaseMerge(ctx, item.TargetID, c.ReleaseID)
}

type ReleaseMergeApplied struct {
	OperationID string `json:"operation_id"`
	ReleaseID   string `json:"release_id"`
}

func (w *Writer) MergeReleases(ctx context.Context, r ReleaseAutoMerge) (ReleaseMergeApplied, error) {
	var applied ReleaseMergeApplied
	if !uuid.Valid(r.ItemID) || r.Source.Kind != "model" {
		return applied, operations.Invalid("invalid_input", i18n.T("此并入操作需要模型来源和待定项。", "This merge requires a model source and a pending item."))
	}
	run, ok := ModelRunFrom(ctx)
	if !ok || run.PendingItemID != r.ItemID || !uuid.Valid(run.ActorID) || !uuid.Valid(run.ConversationID) || !uuid.Valid(r.BatchID) || NormalizeProvider(run.Model) != r.Source.Provider {
		return applied, operations.Conflict("out_of_batch", i18n.T("待定项不属于本次模型运行。", "This pending item is outside the current model run."))
	}
	conversation := run.ConversationID
	item, err := w.PendingItem(ctx, r.ItemID)
	if err != nil {
		return applied, err
	}
	candidate, err := ReleaseMergeCandidate(item)
	if err != nil {
		return applied, err
	}
	request := governance.ReleaseMergeRequest{TargetID: item.TargetID, SourceID: candidate.ReleaseID, Token: r.Token}
	fp := operations.Fingerprint(map[string]string{"type": operations.TypeReleaseAutoMerge, "item": item.ID, "digest": item.InputDigest, "source": candidate.ReleaseID, "target": item.TargetID, "provider": r.Source.Provider})
	spec, err := w.sourceSpec(ctx, operations.TypeReleaseAutoMerge, item.TargetID, fp, r.Source, r.BatchID, r.Key, r.RequestID, "", conversation)
	if err != nil {
		return applied, err
	}
	check := func(ctx context.Context, tx *sql.Tx, preview governance.ReleaseMergePreview) error {
		if err := checkWrite(ctx, tx, spec, "", item.TargetID, 0, 0); err != nil {
			return err
		}
		var valid bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM curation_batches WHERE id=$1 AND tier='model' AND actor_id=$2 AND closed_at IS NULL FOR SHARE)`, r.BatchID, spec.ActorID).Scan(&valid)
		if err != nil {
			return err
		}
		if !valid {
			return operations.Conflict("out_of_batch", i18n.T("批次不属于本次模型运行。", "This batch is outside the current model run."))
		}
		if err := CheckMatchItem(ctx, tx, item, conversation, false); err != nil {
			return err
		}
		p, err := ReadReleaseMergeEvidence(ctx, tx, item.TargetID, candidate.ReleaseID, w.ArtworkExists, false)
		if err != nil {
			return err
		}
		if err = p.check(ctx, tx); err != nil {
			return err
		}
		if p.inputDigest() != item.InputDigest {
			return operations.Conflict("item_stale", i18n.T("发行并入待定项的摘要已更新。", "The summary for the pending release merge has been updated."))
		}
		return nil
	}
	result, err := operations.Run(ctx, w.db, spec, func(ctx context.Context, tx *sql.Tx, id string) (operations.Outcome, error) {
		out, err := governance.CurationReleaseMergeExecutor(request, check)(ctx, tx, id)
		if err != nil {
			return out, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET resolution='model_merged',decision_operation_id=$2 WHERE id=$1`, item.ID, id); err != nil {
			return out, err
		}
		out.Response = ReleaseMergeApplied{id, item.TargetID}
		return out, nil
	})
	if err != nil {
		return applied, err
	}
	err = json.Unmarshal(result.Response, &applied)
	return applied, err
}

// MergeProgramEdition 只接受能逐碟逐轨证实的同版互补发行。
func (w *Writer) MergeProgramEdition(ctx context.Context, edition sources.Release, preview governance.ReleaseMergePreview, source Source, batch, key string) error {
	if source.Kind != "source" || source.Provider != "musicbrainz" || !uuid.Valid(batch) {
		return operations.Invalid("invalid_input", i18n.T("自动并入需要 MusicBrainz 来源和自动整理批次。", "An automatic merge requires MusicBrainz as the source and an automatic curation batch."))
	}
	request := governance.ReleaseMergeRequest{TargetID: preview.Target.ID, SourceID: preview.Source.ID, Token: preview.Token}
	spec, err := w.sourceSpec(ctx, operations.TypeReleaseAutoMerge, request.TargetID, operations.Fingerprint(request), source, batch, key, "", "", "")
	if err != nil {
		return err
	}
	_, err = operations.Run(ctx, w.db, spec, governance.CurationReleaseMergeExecutor(request, func(ctx context.Context, tx *sql.Tx, current governance.ReleaseMergePreview) error {
		if err := checkWrite(ctx, tx, spec, "", request.TargetID, 0, 0); err != nil {
			return err
		}
		ids := []string{request.TargetID, request.SourceID}
		entries, err := catalog.LoadCurationEvidence(ctx, tx, ids, w.ArtworkExists)
		if err != nil {
			return err
		}
		members, err := releaseMergeMembers(ctx, tx, ids, entries)
		if err != nil {
			return err
		}
		pair := mergePair(members[ids[0]], members[ids[1]])
		if err := pair.check(ctx, tx); err != nil {
			return err
		}
		if pair.Target.ExternalID != edition.ID || !coversEdition(edition, current, entries) {
			return operations.Conflict("item_stale", i18n.T("发行的曲目对应或碟序已变化。", "The track matches or disc order for the release have changed."))
		}
		return nil
	}))
	return err
}
