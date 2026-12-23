package curation

import (
	"context"
	"errors"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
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
