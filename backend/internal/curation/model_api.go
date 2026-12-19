package curation

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type ModelItemCounts struct {
	WaitingModel int64 `json:"waiting_model"`
	InProgress   int64 `json:"in_progress"`
	WaitingHuman int64 `json:"waiting_human"`
	Shelved      int64 `json:"shelved"`
}

type ModelProgress struct {
	Rejudge           apicontract.RejudgeProgress `json:"rejudge"`
	Running           int                         `json:"running"`
	Concurrency       int                         `json:"concurrency"`
	Configured        bool                        `json:"configured"`
	PauseKind         *string                     `json:"pause_kind"`
	ReasonText        i18n.Text                   `json:"-"`
	ReasonDetail      *string                     `json:"reason_detail"`
	RetryAt           *time.Time                  `json:"retry_at"`
	CanRetry          bool                        `json:"can_retry"`
	ContextHint       string                      `json:"context_hint"`
	ContextWindow     *int64                      `json:"context_window"`
	RequestBudget     int64                       `json:"request_budget"`
	State             string                      `json:"state"`
	UnavailableReason *string                     `json:"unavailable_reason"`
	Model             string                      `json:"model"`
	Today             ModelUsage                  `json:"today"`
	DailyTokenLimit   *int64                      `json:"daily_token_limit"`
	Items             ModelItemCounts             `json:"items"`
}

type ModelScheduler interface {
	DescriptionModelQueue(context.Context, bool) (DescriptionModelQueueStatus, error)
	ArtistWebQueue(context.Context, bool) (ArtistWebQueueStatus, error)
	Wake()
	ModelStatus(context.Context) (ModelProgress, error)
	RetryModel(context.Context) (ModelProgress, error)
}

type ExceptionResolver interface {
	Accept(ctx context.Context, id, actor, requestID string) (ModelException, error)
	Decline(ctx context.Context, id, actor string) (ModelException, error)
}

func IsSourceUnavailable(err error) bool {
	return errors.Is(err, sources.ErrUnavailable) || errors.Is(err, sources.ErrTryLater) || errors.Is(err, sources.ErrRateLimited)
}

// MatchSourceRecoveryTime 把共享查询来源的冷却传给单项额度判断。
func MatchSourceRecoveryTime(ctx context.Context) time.Time {
	return sources.QueueRecoveryTime(ctx, "musicbrainz")
}

// NextSourceRetry 同时满足项级退避和上游给出的恢复时间。
func NextSourceRetry(now, recovery time.Time, previous int) time.Time {
	next := now.Add(sources.SourceRetryDelay(previous))
	if recovery.After(next) {
		return recovery
	}
	return next
}

func SourceRecoveryTime(err error) time.Time {
	var pause *sources.QueuePause
	if errors.As(err, &pause) {
		return pause.RetryAt
	}
	return time.Time{}
}

func IsMissingSourceMatch(err error) bool {
	return errors.Is(err, sources.ErrNotFound) || errors.Is(err, sources.ErrInvalidQuery)
}

// CheckModelCorrection 在形成待审提案前使用与写入相同的版本和不再提出规则。
func (w *Writer) CheckModelCorrection(ctx context.Context, id string, revision int64, changes map[string]catalog.CorrectionIntent, level catalog.AutoWriterLevel) error {
	return w.checkModelFields(ctx, id, "", false, revision, changes, level)
}

func (w *Writer) CheckModelTrackCorrection(ctx context.Context, releaseID, trackID string, revision int64, changes map[string]catalog.CorrectionIntent, level catalog.AutoWriterLevel) error {
	if !uuid.Valid(trackID) {
		return operations.Invalid("invalid_input", i18n.T("曲目标识无效", "The track ID is invalid"))
	}
	return w.checkModelFields(ctx, releaseID, trackID, true, revision, changes, level)
}

func (w *Writer) checkModelFields(ctx context.Context, releaseID, trackID string, track bool, revision int64, changes map[string]catalog.CorrectionIntent, level catalog.AutoWriterLevel) error {
	normalize := governance.NormalizeAutoFields
	target, id := "release", releaseID
	if track {
		normalize = governance.NormalizeTrackAutoFields
		target, id = "track", trackID
	}
	fields, err := normalize(changes)
	if err != nil {
		return err
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var locked autoFieldTarget
	if track {
		t, err := governance.LockAutoTrack(ctx, tx, id)
		if err != nil {
			return err
		}
		if !strings.EqualFold(t.ReleaseID(), releaseID) {
			return operations.Conflict("item_stale", i18n.T("曲目所属发行已变更", "The track now belongs to a different release"))
		}
		locked = t
	} else {
		locked, err = governance.LockAutoRelease(ctx, tx, id)
	}
	if err != nil {
		return err
	}
	if revision != locked.EditRevision() {
		return operations.Conflict("revision_conflict", i18n.T("版本已变更", "The record version has changed"))
	}
	written, result, err := filterAutoFields(ctx, tx, target, id, locked, fields, level, nil, "")
	if err != nil {
		return err
	}
	for _, reason := range result.Skipped {
		if reason == "suppressed" {
			return operations.Conflict("nothing_to_apply", i18n.T("提案含已标记不再提出的字段值", "The proposal includes field values that are already ignored"))
		}
	}
	if len(written) == 0 {
		return operations.Conflict("nothing_to_apply", i18n.T("没有需要写入的自动值", "There are no automatic values to save"))
	}
	return tx.Commit()
}
