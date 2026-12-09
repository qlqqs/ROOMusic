package curation

import (
	"context"
	"database/sql"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// ArtistIdentityPreview 将读到的外部条目与准备写入的有效艺人和本地版本绑定。
type ArtistIdentityPreview struct {
	Entry    ArtistLinkPreview
	artistID string
	revision int64
	item     PendingItem
}

func isArtistEntity(entry ArtistLinkPreview) bool {
	if entry.Source == "musicbrainz" {
		switch strings.ToLower(entry.artistType) {
		case "other", "character":
			return false
		default:
			return true
		}
	}
	for _, class := range entry.InstanceOf {
		switch class {
		// 人、音乐团体及常见具体类型（乐队、乐团、合唱团等）。
		case "Q5", "Q215380", "Q2088357", "Q9212979", "Q42998", "Q131186", "Q5741069", "Q18388277":
			return true
		}
	}
	return false
}

func (w *Writer) PreviewArtistIdentity(ctx context.Context, gate *Sources, item PendingItem, source, externalID string) (ArtistIdentityPreview, error) {
	plan := ArtistIdentityPreview{item: item}
	if item.Kind != "artist_identity" || item.TargetType != "artist" {
		return plan, operations.Invalid("invalid_input", i18n.T("请先选择艺人身份待定项。", "Select a pending artist identity item first."))
	}
	switch {
	case source == "musicbrainz" && uuid.Valid(externalID):
		externalID = strings.ToLower(externalID)
	case item.ArtistWebGeneration == nil && source == "wikidata" && sources.ValidWikidataID(externalID):
	default:
		return plan, operations.Invalid("invalid_input", i18n.T("外部艺人编号无效。", "The external artist ID is invalid."))
	}
	id, err := effectiveArtist(ctx, w.db, item.ArtistID)
	if err != nil {
		return plan, err
	}
	plan.artistID = id
	var suppressed, occupied bool
	err = w.db.QueryRowContext(ctx, `WITH `+catalog.ArtistMediaFamilyForIDsCTE("$1::uuid")+`, family AS (
		SELECT artist_id FROM artist_media_family WHERE canonical_id=$1
	) SELECT a.edit_revision,
		EXISTS (SELECT FROM family f JOIN curation_suppressions s ON s.target_id=f.artist_id
			WHERE s.target_type='artist' AND s.subject='external_link' AND s.value_hash=$2),
		EXISTS (SELECT FROM family f JOIN external_links l ON l.object_id=f.artist_id
			WHERE l.object_type='artist' AND l.source IN ('musicbrainz','wikidata') AND ($3 OR l.source='musicbrainz'))
	FROM artists a WHERE a.id=$1`, id, (externalIdentity{source, externalID}).identityHash(), item.ArtistWebGeneration == nil).Scan(&plan.revision, &suppressed, &occupied)
	if err != nil {
		return plan, err
	}
	if suppressed {
		return plan, operations.Conflict("suppressed", i18n.T("此艺人对应已忽略。", "This artist match is ignored."))
	}
	if occupied {
		return plan, operations.Conflict("occupied", i18n.T("艺人已有外部对应。", "The artist already has an external match."))
	}
	plan.Entry, err = w.PreviewArtistLink(ctx, gate, id, externalID)
	if err != nil {
		return plan, err
	}
	if !strings.EqualFold(plan.Entry.entryID, externalID) {
		return plan, operations.Conflict("identity_mismatch", i18n.T("外部来源返回的条目编号与候选不一致。", "The entry returned by the external source has a different ID from the candidate."))
	}
	if !isArtistEntity(plan.Entry) {
		return plan, operations.Invalid("not_an_artist", i18n.T("条目类型不是个人或音乐团体。", "The entry does not represent a person or a music group."))
	}
	if item.ArtistWebGeneration != nil {
		plan.Entry.WikidataID = nil
	}
	if item.ArtistWebGeneration == nil && !plan.Entry.NameMatch {
		return plan, operations.Invalid("identity_mismatch", i18n.T("条目名称与本地艺人的名称或别名不匹配。", "The entry name does not match the local artist's name or aliases."))
	}
	return plan, nil
}

func (w *Writer) ApplyArtistIdentity(ctx context.Context, plan ArtistIdentityPreview, r ArtistLinkRequest, finish func(context.Context, *sql.Tx, []string) error) (ArtistLinkApplied, error) {
	r.ArtistID, r.ExpectedRevision = plan.artistID, plan.revision
	r.ExternalSource, r.ExternalID = plan.Entry.Source, plan.Entry.ExternalID
	spec, err := w.artistLinkSpec(ctx, r)
	if err != nil {
		return ArtistLinkApplied{}, err
	}
	if run, ok := ModelRunFrom(ctx); ok && r.ConfirmedBy == "" && run.ToolInputDigest != "" {
		spec.Fingerprint = run.ArtistToolFingerprint(spec.Type)
	}
	return w.applyArtistLink(ctx, r, spec, plan.Entry, &plan.item, finish)
}
