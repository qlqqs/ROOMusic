package model

import (
	"context"
	"errors"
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

// QueueOrder 让各任务提供自己的就绪判据。按本地辅助、识别、核对、修正依次取项。
type QueueOrder struct {
	Ready func(context.Context, TaskKind, time.Time) (bool, error)
}

func (q QueueOrder) NextModelKind(ctx context.Context, now time.Time) (TaskKind, error) {
	for _, kind := range []TaskKind{localQueue, SelectCandidate, VerifyEvidence, Correction, Rejudge} {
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
		kind := ArtistWeb
		title := i18n.T("整理艺人", "Curate artists")
		check := curation.CheckArtistWebInput
		ready, err := s.writer.PeekModelKind(ctx, now, 1, string(kind), excluded)
		if err == nil && len(ready) == 0 {
			kind = DescriptionModel
			title = i18n.T("模型补全介绍", "Generate descriptions")
			check = curation.CheckDescriptionInput
			ready, err = s.writer.PeekModelKind(ctx, now, 1, string(kind), excluded)
		}
		if err != nil || len(ready) == 0 {
			return nil, err
		}
		if err = check(ctx, s.db, ready[0]); err != nil {
			var f *operations.Failure
			if !errors.As(err, &f) || f.Code != "item_stale" {
				return nil, err
			}
			_, err = s.db.ExecContext(ctx, `UPDATE curation_pending_items SET status='resolved',resolution='input_changed',resolved_at=now(),next_attempt_at=NULL,updated_at=now()
        WHERE id=$1 AND updated_at=$2 AND status IN ('waiting_model','waiting_route')`, ready[0].ID, ready[0].UpdatedAt)
			if err == nil && kind == DescriptionModel {
				err = s.writer.FinishDescriptionModel(ctx, *ready[0].ArtistWebGeneration)
			}
			if err == nil {
				s.Wake()
			}
			return nil, err
		}
		point, err := s.writer.BeforeModelKind(ctx, actor, now, string(kind))
		if err != nil || point.Reason != "" {
			return nil, err
		}
		if w.budget == 0 {
			return nil, s.stopLongInputs(ctx, w, ready)
		}
		w.conversation, err = s.createConversation(ctx, actor, title, progress.Model)
		if err != nil {
			return nil, err
		}
		w.items, err = s.writer.ClaimPreparedKind(ctx, w.conversation, now, string(kind), ready)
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
	if kind != "" && kind != Rejudge && len(occupied) > 0 {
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
	if kind == "" || kind == Rejudge {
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
	w.items, err = s.writer.PeekModelKind(ctx, now, s.options.BatchSize, string(kind), excluded)
	if err != nil || len(w.items) == 0 {
		return nil, err
	}
	return w, nil
}
