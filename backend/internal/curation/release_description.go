package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type ReleaseDescriptionRequest struct {
	ReleaseID, ReleaseGroupMBID, BatchID, Key, RequestID string
	Description                                          sources.ReleaseDescription
	Citations                                            []catalog.Citation
}

func descriptionTargets(id string) []operations.Target {
	return []operations.Target{{Type: operations.TargetRelease, ID: id}}
}

func validDescription(text, lang string) bool {
	return (lang == "zh" || lang == "en") && strings.TrimSpace(text) != "" && !strings.ContainsRune(text, 0) && utf8.ValidString(text) && utf8.RuneCountInString(text) <= 4000
}

func (w *Writer) ApplyReleaseDescription(ctx context.Context, r ReleaseDescriptionRequest) (ExternalApplied, error) {
	d := r.Description
	id := strings.ToLower(r.ReleaseID)
	group := strings.ToLower(r.ReleaseGroupMBID)
	if !validDescription(d.Text, d.Lang) || d.ID == "" || d.SourceURL == "" || utf8.RuneCountInString(d.ID) > 2048 || utf8.RuneCountInString(d.SourceURL) > 2048 || strings.ContainsRune(d.ID+d.SourceURL, 0) {
		return ExternalApplied{}, operations.Invalid("invalid_input", i18n.T("专辑介绍或来源信息无效。", "Invalid album description or attribution."))
	}
	value := mediaAttribution(d.Attribution, d.ID)
	value.Text, value.Lang, value.Citations = d.Text, d.Lang, r.Citations
	source := Source{Kind: "source", Provider: d.Source}
	var conversation string
	run, ok := ModelRunFrom(ctx)
	switch {
	case d.Source == "web_search" && group == "":
		if err := ValidateCitations(r.Citations); err != nil {
			return ExternalApplied{}, err
		}
		if !ok || !uuid.Valid(run.PendingItemID) || !uuid.Valid(run.ConversationID) || !uuid.Valid(r.BatchID) || run.ActorID == "" {
			return ExternalApplied{}, operations.Conflict("out_of_batch", i18n.T("网络搜索需要已领取的专辑介绍待定项。", "Web search requires a claimed album description item."))
		}
		conversation = run.ConversationID
		source.Kind, source.BasisText = "model", i18n.Tf("专辑介绍待定项 %s", "Pending album description item %s", run.PendingItemID)
	case (d.Source == "wikipedia" || d.Source == "theaudiodb" || pluginLinkSource(d.Source)) && uuid.Valid(group):
		value.Link = ArtistMediaLink{Source: "musicbrainz", ExternalID: group}
		source.BasisText = i18n.Tf("MusicBrainz 发行组 %s", "MusicBrainz release group %s", group)
	case pluginLinkSource(d.Source) && group == "":
		value.Link = ArtistMediaLink{Source: "plugin", ExternalID: d.Source}
		source.BasisText = i18n.T("按专辑名和艺人名查询", "Looked up by album title and artist")
	default:
		return ExternalApplied{}, operations.Invalid("invalid_input", i18n.T("专辑介绍缺少有效依据。", "The album description lacks valid evidence."))
	}
	fp := operations.Fingerprint(map[string]any{"type": operations.TypeReleaseExternalDescription, "release_id": id, "value": value})
	spec, err := w.sourceSpec(ctx, operations.TypeReleaseExternalDescription, id, fp, source, r.BatchID, r.Key, r.RequestID, "", conversation)
	if err != nil {
		return ExternalApplied{}, err
	}
	var applied ExternalApplied
	result, err := operations.Run(ctx, w.db, spec, func(ctx context.Context, tx *sql.Tx, op string) (operations.Outcome, error) {
		release, err := governance.LockAutoRelease(ctx, tx, id)
		if err != nil {
			return operations.Outcome{}, err
		}
		if err = checkExternalWriter(ctx, tx, spec); err != nil {
			return operations.Outcome{}, err
		}
		if conversation != "" {
			if err = checkClaimedTarget(ctx, tx, run, id, "target_id", "release_description"); err != nil {
				return operations.Outcome{}, err
			}
			var claimed bool
			if err = tx.QueryRowContext(ctx, "SELECT artist_web_actor IS NOT DISTINCT FROM $2 FROM curation_pending_items WHERE id=$1", run.PendingItemID, run.ActorID).Scan(&claimed); err != nil {
				return operations.Outcome{}, err
			}
			if !claimed {
				return operations.Outcome{}, operations.Conflict("out_of_batch", i18n.T("待定项不属于本次运行。", "This pending item is outside this run."))
			}
		} else {
			current, err := catalog.CurrentReleaseGroupMBID(ctx, tx, id)
			if err != nil {
				return operations.Outcome{}, err
			}
			if current != group {
				return applied.skip("stale")
			}
		}
		var occupied bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM (`+catalog.ReleaseDescriptionRowsSQL+`) m WHERE release_id=$1 AND `+catalog.MediaRankSQL+` >= $2)`, id, catalog.MediaRank(d.Source)).Scan(&occupied); err != nil {
			return operations.Outcome{}, err
		}
		if occupied {
			return applied.skip("occupied")
		}
		suppressed, err := suppressionExists(ctx, tx, "release", id, "album_description", value.identityHash())
		if err != nil {
			return operations.Outcome{}, err
		}
		if suppressed {
			return applied.skip("suppressed")
		}
		var replaced json.RawMessage
		err = tx.QueryRowContext(ctx, `DELETE FROM release_external_descriptions m WHERE release_id=$1 RETURNING to_jsonb(m)`, id).Scan(&replaced)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return operations.Outcome{}, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO release_external_descriptions(release_id,text,lang,source,external_id,source_url,license,license_url,citations,basis_source,basis_id,operation_id)
   VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),NULLIF($8,''),$9,NULLIF($10,''),NULLIF($11,''),$12)`, id, d.Text, d.Lang, d.Source, d.ID, d.SourceURL, d.License, d.LicenseURL, value.citationJSON(), value.Link.Source, value.Link.ExternalID, op)
		if err != nil {
			return operations.Outcome{}, err
		}
		after := map[string]any{"description": value}
		if replaced != nil {
			after["replaced"] = replaced
		}
		if conversation != "" {
			after["model"] = run.Model
		}
		out, err := externalOutcome(ctx, release, map[string]any{"description": nil}, after)
		out.Targets = descriptionTargets(id)
		out.Response = ExternalApplied{OperationID: op}
		return out, err
	})
	if err != nil {
		return applied, err
	}
	return ExternalApplied{OperationID: result.OperationID}, nil
}

func ReleaseDescriptionOperations(w *Writer) operations.Kind {
	return externalKind{w, operations.TypeReleaseExternalDescription, "release_external_descriptions", "release_id", decodeDescriptionChange}
}

func decodeDescriptionChange(record operations.Record, raw json.RawMessage) (externalChange, error) {
	var state struct{ Description artistMediaValue }
	if err := json.Unmarshal(raw, &state); err != nil {
		return externalChange{}, err
	}
	d := state.Description
	if d.Source == "" || d.ExternalID == "" || d.Text == "" {
		return externalChange{}, errors.New("专辑介绍记录缺少内容或来源")
	}
	return externalChange{
		marker:     externalSuppression{"release", record.TargetID, "album_description", d.identityHash(), d.externalIdentity},
		changes:    map[string]any{"kind": operations.TypeReleaseExternalDescription, "source": d.Source, "external_id": d.ExternalID, "text": d.Text, "lang": d.Lang},
		emptyState: map[string]any{"description": nil}, preview: map[string]string{"source": d.Source, "external_id": d.ExternalID, "text": d.Text, "lang": d.Lang},
	}, nil
}

// WithdrawStaleDescription 在投影发现换组时独立撤下旧介绍。
func WithdrawStaleDescription(ctx context.Context, tx *sql.Tx, id string) error {
	return withdrawStaleDescription(ctx, tx, id, true)
}

// 随对应操作撤下时由该操作统一推进版本。两种撤下都不写屏蔽。
func withdrawStaleDescription(ctx context.Context, tx *sql.Tx, id string, standalone bool) error {
	group, err := catalog.CurrentReleaseGroupMBID(ctx, tx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	query := `DELETE FROM release_external_descriptions WHERE release_id=$1 AND basis_source='musicbrainz' AND basis_id<>$2`
	if standalone {
		query = `WITH removed AS (` + query + ` RETURNING release_id)
 UPDATE releases SET auto_revision=auto_revision+1 FROM removed WHERE releases.id=removed.release_id`
	}
	_, err = tx.ExecContext(ctx, query, id, group)
	return err
}
