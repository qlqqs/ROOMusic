package model

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type ExceptionResolver struct {
	accepting sync.Map
	db        *sql.DB
	writer    *curation.Writer
	matcher   *program.ModelMatcher
}

func NewExceptionResolver(db *sql.DB, writer *curation.Writer, matcher *program.ModelMatcher) *ExceptionResolver {
	return &ExceptionResolver{db: db, writer: writer, matcher: matcher}
}

type proposal struct {
	Source     string `json:"source"`
	ItemID     string `json:"item_id"`
	ExternalID string `json:"external_id"`
	Basis      struct {
		Note string `json:"note"`
	} `json:"basis"`
}

func staleException() error {
	return operations.Conflict("exception_stale", i18n.T("例外预览已更新。", "The exception preview has been updated."))
}

// nothingToApply 用于只剩艺人身份可采纳之后，其他工具留下的建议。
func nothingToApply() error {
	return operations.Conflict("nothing_to_apply", i18n.T("此建议没有可执行的修改。", "This suggestion has no changes to apply."))
}
func decidedException() error {
	return operations.Conflict("exception_decided", i18n.T("例外已处理。", "The exception has already been processed."))
}

func (r *ExceptionResolver) load(ctx context.Context, id string) (curation.ModelException, proposal, error) {
	var in proposal
	if !uuid.Valid(id) {
		return curation.ModelException{}, in, operations.Invalid("invalid_id", i18n.T("例外标识无效。", "The exception ID is invalid."))
	}
	e, err := r.writer.Exception(ctx, id)
	if err == nil {
		err = json.Unmarshal(e.Input, &in)
	}
	return e, in, err
}

func (r *ExceptionResolver) Accept(ctx context.Context, id, actor, requestID string) (curation.ModelException, error) {
	e, in, err := r.load(ctx, id)
	if err != nil {
		return e, err
	}
	if e.Tool != "resolve_artist_identity" {
		return e, nothingToApply()
	}
	// 同一管理员可以续接中断的采纳；同一例外同时只允许一个执行者采纳。
	if _, busy := r.accepting.LoadOrStore(e.ID, struct{}{}); busy {
		return e, decidedException()
	}
	defer r.accepting.Delete(e.ID)
	if !e.CanAccept {
		if e.Status == "open" {
			return e, operations.Conflict("nothing_to_apply", i18n.T("此建议没有可采纳的修改。", "This suggestion has no changes to adopt."))
		}
		return e, decidedException()
	}
	ctx = curation.WithSuggestionDecision(ctx, id, actor, false)
	if err = r.writer.ClaimException(ctx, id, actor); err != nil {
		return e, err
	}
	key := curation.DerivedKey(e.ID, "accept")
	if e.Review.ID != "" {
		ctx = operations.WithReviewOrigin(ctx, e.Review.ID, "human")
	}
	if err = r.acceptArtistIdentity(ctx, e, in, actor, key); err != nil {
		var failure *operations.Failure
		if errors.As(err, &failure) || curation.IsSourceUnavailable(err) {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			err = errors.Join(err, r.writer.ReopenException(cleanup, e.ID, actor))
		}
		return e, err
	}
	return r.writer.Exception(ctx, id)
}

func compareChanges(e curation.ModelException, changes []program.MatchChange) error {
	var saved struct {
		Changes []program.MatchChange `json:"changes"`
	}
	if err := json.Unmarshal(e.Preview, &saved); err != nil {
		return err
	}
	raw, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	var current []program.MatchChange
	if err = json.Unmarshal(raw, &current); err != nil {
		return err
	}
	if !reflect.DeepEqual(saved.Changes, current) {
		return staleException()
	}
	return nil
}

func classifyChange(err error) error {
	var f *operations.Failure
	if errors.As(err, &f) {
		switch f.Code {
		case "item_stale", "not_found", "revision_conflict", "release_not_found", "track_count", "position_conflict", "media_count_mismatch", "existing_link", "external_id_mismatch", "suppressed", "identity_mismatch", "not_an_artist":
			return staleException()
		case "curation_paused", "scan_running":
			return operations.Conflict("curation_disabled", f.Message)
		case "no_changes":
			return operations.Conflict("nothing_to_apply", i18n.T("没有可执行的修改。", "There are no changes to apply."))
		}
	}
	if curation.IsMissingSourceMatch(err) {
		return staleException()
	}
	return err
}

func truncateBasis(note string) string {
	end := min(500, len(note))
	for end < len(note) && !utf8.RuneStart(note[end]) {
		end--
	}
	return note[:end]
}

func (r *ExceptionResolver) acceptArtistIdentity(ctx context.Context, e curation.ModelException, in proposal, actor, key string) error {
	item, err := r.writer.PendingItem(ctx, e.PendingItemID)
	if err != nil {
		return err
	}
	if item.Kind != "artist_identity" || !curation.SuggestionRecorded(item) || !strings.EqualFold(in.ItemID, item.ID) {
		return staleException()
	}
	if item.ArtistWebGeneration != nil {
		ctx = curation.WithArtistWebActor(ctx, actor)
	}
	plan, err := r.matcher.PlanArtistIdentity(ctx, item, in.Source, in.ExternalID)
	if err != nil {
		return classifyChange(err)
	}
	if err = compareChanges(e, plan.Changes); err != nil {
		return err
	}
	opt := program.ApplyOptions{
		Key: key, ConfirmedBy: actor, PendingItemID: item.ID,
		Source: curation.Source{Kind: "model", Provider: e.Provider, Basis: truncateBasis(in.Basis.Note)},
		Finish: func(ctx context.Context, tx *sql.Tx, ids []string) error {
			return curation.FinishException(ctx, tx, e.ID, actor, "accepted", ids)
		},
	}
	if e.ConversationID != nil {
		opt.ConversationID = *e.ConversationID
	}
	_, err = r.matcher.ApplyArtistIdentity(ctx, plan, opt)
	return classifyChange(err)
}

func (r *ExceptionResolver) Decline(ctx context.Context, id, actor string) (curation.ModelException, error) {
	e, in, err := r.load(ctx, id)
	if err != nil {
		return e, err
	}
	if e.Tool != "resolve_artist_identity" {
		return e, nothingToApply()
	}
	if e.Status != "open" {
		return e, decidedException()
	}
	item, err := r.writer.PendingItem(ctx, e.PendingItemID)
	if err != nil {
		return e, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return e, err
	}
	defer tx.Rollback()
	ctx = curation.WithSuggestionDecision(ctx, id, actor, true)
	if err = catalog.AcquireArtistWriteGate(ctx, tx); err != nil {
		return e, err
	}
	ids, err := catalog.NewStore(tx).ResolveArtists(ctx, []string{item.ArtistID})
	if err != nil {
		return e, err
	}
	if err = curation.CheckArtistWebInput(ctx, tx, item); err != nil {
		return e, classifyChange(err)
	}
	if ids[item.ArtistID] != item.ArtistID || !curation.SuggestionRecorded(item) {
		return e, staleException()
	}
	if err = curation.CheckMatchItem(ctx, tx, item, "", true); err != nil {
		return e, classifyChange(err)
	}
	if err = curation.FinishException(ctx, tx, id, actor, "declined", nil); err != nil {
		return e, err
	}
	externalID := in.ExternalID
	if in.Source == "musicbrainz" {
		externalID = strings.ToLower(externalID)
	}
	if err = curation.SuppressExternalLink(ctx, tx, "artist", item.ArtistID, in.Source, externalID, "", actor); err != nil {
		return e, err
	}
	if item.ArtistWebGeneration != nil {
		_, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET resolution='no_result' WHERE id=$1 AND NOT EXISTS(SELECT FROM curation_model_exceptions WHERE pending_item_id=$1 AND status IN ('open','accepting','accepted'))`, item.ID)
		if err != nil {
			return e, err
		}
	}
	if err = tx.Commit(); err != nil {
		return e, err
	}
	return r.writer.Exception(ctx, id)
}
