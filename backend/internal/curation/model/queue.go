package model

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

type TaskKind string

const (
	localQueue       TaskKind = "local"
	LocalCleanup     TaskKind = localQueue
	SelectCandidate  TaskKind = "select"
	VerifyEvidence   TaskKind = "verify"
	Correction       TaskKind = "correction"
	Rejudge          TaskKind = "rejudge"
	ArtistWeb        TaskKind = "artist_web"
	DescriptionModel TaskKind = "description_model"
)

// QueueOrder 让各任务提供自己的就绪判据。按优先级取第一个就绪的任务。
type QueueOrder struct {
	Ready func(context.Context, TaskKind, time.Time) (bool, error)
}

func modelKindOrder() []TaskKind {
	return []TaskKind{localQueue, SelectCandidate, VerifyEvidence, Correction, DescriptionModel, Rejudge}
}

func (q QueueOrder) NextModelKind(ctx context.Context, now time.Time) (TaskKind, error) {
	for _, kind := range modelKindOrder() {
		ready, err := q.Ready(ctx, kind, now)
		if err != nil {
			return "", err
		}
		if ready {
			return kind, nil
		}
	}
	return "", nil
}

type LookupQueue interface {
	PreparationContext(context.Context) context.Context
}

func (s *Scheduler) nextKind(ctx context.Context, now time.Time, conditions schedulingConditions, excluded []string) (TaskKind, error) {
	kinds, err := s.writer.ReadyModelKinds(ctx, now, []string{"release", "artist"}, excluded)
	if err != nil {
		return "", err
	}
	order := QueueOrder{Ready: func(_ context.Context, kind TaskKind, _ time.Time) (bool, error) {
		return kinds[string(kind)] && conditions.allows(kind), nil
	}}
	return order.NextModelKind(ctx, now)
}

func (s *Scheduler) nextWork(ctx context.Context, actor string, progress schedulingConditions, now time.Time, occupied []string) (*modelWork, error) {
	w := &modelWork{actor: actor, model: progress.Model, config: progress.config.Key, budget: progress.RequestBudget, verified: progress.verified,
		snapshot: curation.RequestBudgetSnapshot{Setting: progress.settings.MaxRequestTokens, Window: progress.config.Window,
			ReplyLimit: progress.settings.RequestOutputLimit(), Model: progress.settings.Model}}
	if curation.ArtistWebActor(ctx) != "" {
		if progress.State != "idle" || !progress.allows(ArtistWeb) {
			return nil, nil
		}
		excluded, err := s.writer.ConflictingModelItems(ctx, occupied, now)
		if err != nil {
			return nil, err
		}
		ready, err := s.peekItems(ctx, now, ArtistWeb, excluded)
		if err != nil || len(ready) == 0 {
			return nil, err
		}
		point, err := s.writer.BeforeModelKind(ctx, actor, now, string(ArtistWeb))
		if err != nil || point.Reason != "" {
			return nil, err
		}
		if w.budget == 0 {
			return nil, s.stopLongInputs(ctx, w, ready)
		}
		w.conversation, err = s.createConversation(ctx, actor, i18n.T("整理艺人", "Curate artists"), progress.Model)
		if err != nil {
			return nil, err
		}
		w.items, err = s.writer.ClaimPreparedKind(ctx, w.conversation, now, string(ArtistWeb), ready)
		if err != nil || len(w.items) == 0 {
			return nil, errors.Join(err, s.launcher.DeleteConversation(ctx, actor, w.conversation))
		}
		return w, nil
	}
	if progress.State == "limit_reached" {
		return nil, nil
	}
	var kind TaskKind
	var err error
	excluded := []string{}
	if !progress.correctionsOnly {
		kind, err = s.nextKind(ctx, now, progress, excluded)
		if err != nil {
			return nil, err
		}
	}
	// 先按就绪科目确定优先级。只有准备选普通待定项时才展开主署名。
	order := modelKindOrder()
	beforeCorrection := order[:slices.Index(order, Correction)]
	if slices.Contains(beforeCorrection, kind) && len(occupied) > 0 {
		excluded, err = s.writer.ConflictingModelItems(ctx, occupied, now)
		if err != nil {
			return nil, err
		}
		if len(excluded) > 0 {
			kind, err = s.nextKind(ctx, now, progress, excluded)
			if err != nil {
				return nil, err
			}
		}
	}
	if !slices.Contains(beforeCorrection, kind) {
		claims, err := s.writer.ReadyCorrectionClaims(ctx, now, occupied, progress.allows(Correction))
		if err != nil {
			return nil, err
		}
		if len(claims) > 0 {
			w.queueKind, w.corrections = string(Correction), claims
			return w, nil
		}
		if kind == "" {
			return nil, nil
		}
		if len(excluded) == 0 && len(occupied) > 0 {
			excluded, err = s.writer.ConflictingModelItems(ctx, occupied, now)
			if err != nil {
				return nil, err
			}
			if len(excluded) > 0 {
				kind, err = s.nextKind(ctx, now, progress, excluded)
				if err != nil || kind == "" {
					return nil, err
				}
			}
		}
	}
	w.queueKind = string(kind)
	w.items, err = s.peekItems(ctx, now, kind, excluded)
	if err != nil || len(w.items) == 0 {
		return nil, err
	}
	return w, nil
}

// 联网查找前先复核证据，只结清仍与读取时一致的待定项。
func (s *Scheduler) peekItems(ctx context.Context, now time.Time, kind TaskKind, excluded []string) ([]curation.PendingItem, error) {
	size := s.options.BatchSize
	if kind.UsesWebTools() {
		size = 1
	}
	items, err := s.writer.PeekModelKind(ctx, now, size, string(kind), excluded)
	if err != nil || len(items) == 0 || !kind.UsesWebTools() {
		return items, err
	}
	p := items[0]
	if kind == ArtistWeb {
		err = curation.CheckArtistWebInput(ctx, s.db, p)
	} else {
		err = curation.CheckDescriptionInput(ctx, s.db, p)
	}
	var failure *operations.Failure
	if !errors.As(err, &failure) || failure.Code != "item_stale" {
		return items, err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE curation_pending_items SET status='resolved',resolution='input_changed',resolved_at=now(),next_attempt_at=NULL,updated_at=now()
 WHERE id=$1 AND updated_at=$2 AND status IN ('waiting_model','waiting_route')`, p.ID, p.UpdatedAt)
	if err == nil {
		s.Wake()
	}
	return nil, err
}
