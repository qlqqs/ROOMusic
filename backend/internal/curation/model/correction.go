package model

import (
	"context"
	"errors"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type CorrectionReply struct {
	Rows                              []CorrectionRow
	Calls                             int
	Input, Output, Cached, CacheWrite int64
	Code                              string
	Failure                           *curation.ModelFailure
}
type CorrectionRow struct {
	Reconcile CorrectionReconcile
	Slots     map[curation.FillSlot]string
	Checks    []curation.FillCheck
	Error     string
}

type CorrectionReconcile struct{ Same, Changed, Kept, Reverted, Defaulted, MissingCells int }

func (s *Scheduler) processCorrections(ctx context.Context, w *modelWork) (err error) {
	run := uuid.New()
	items, err := s.writer.ClaimCorrections(ctx, run, w.corrections)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.writer.ReleaseCorrections(context.WithoutCancel(ctx), run)) }()
	if len(items) == 0 {
		return nil
	}
	b, err := s.writer.OpenBatch(ctx, "model")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.writer.CloseBatch(context.WithoutCancel(ctx), b.ID)) }()
	s.mu.Lock()
	s.running++
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.running--; s.mu.Unlock() }()
	return s.correctionBatch(ctx, w, run, b.ID, items)
}
func (s *Scheduler) correctionBatch(ctx context.Context, w *modelWork, run, batch string, items []curation.FillItem) error {
	live, actor, err := s.modelConditions(ctx, true, true)
	if err != nil || live.State != "idle" || live.config.Key != w.config || actor != w.actor {
		return err
	}
	var paused bool
	if err := s.db.QueryRowContext(ctx, `SELECT correction_pause IS NOT NULL FROM curation_model_state WHERE id`).Scan(&paused); err != nil || paused {
		return err
	}
	remaining := int64(-1)
	if live.DailyTokenLimit != nil {
		remaining = *live.DailyTokenLimit - live.Today.InputTokens - live.Today.OutputTokens
	}
	reply, callErr := s.launcher.CorrectionText(ctx, actor, w.model, live.RequestBudget, remaining, live.settings.RequestOutputLimit(), items)
	if reply.Calls > 0 {
		code := reply.Code
		if reply.Failure != nil {
			code = reply.Failure.Class
		} else if callErr != nil {
			code = "model_request_failed"
		} else if code == "" {
			code = "ok"
			for _, row := range reply.Rows {
				if row.Error != "" {
					code = row.Error
					break
				}
			}
		}
		s.logger.InfoContext(ctx, "模型修正批次用量", "event", "curation.correction.usage", "code", code, "calls", reply.Calls, "items", len(items),
			"input_tokens", reply.Input, "output_tokens", reply.Output, "cached_input_tokens", reply.Cached, "cache_write_tokens", reply.CacheWrite)
	}
	if reply.Input+reply.Output > 0 {
		if err := s.writer.AddModelUsage(context.WithoutCancel(ctx), s.options.Now(), reply.Input, reply.Output, reply.Cached, reply.CacheWrite); err != nil {
			return err
		}
	}
	if callErr != nil {
		return callErr
	}
	if f := reply.Failure; f != nil {
		if f.Class == "request_rejected" {
			f.Class = "configuration"
		}
		return s.writer.SetModelFailure(ctx, w.config, *f, s.options.Now())
	}
	switch reply.Code {
	case "invalid_batch", "output_limit", "request_budget", "daily_limit":
		if len(items) > 1 {
			for part := range slices.Chunk(items, (len(items)+1)/2) {
				if err := s.correctionBatch(ctx, w, run, batch, part); err != nil {
					return err
				}
			}
			return nil
		}
	}
	for i, item := range items {
		code := reply.Code
		if code == "daily_limit" {
			_, err = s.db.ExecContext(ctx, `UPDATE curation_correction_scopes SET next_attempt_at=$3 WHERE run_id=$1 AND directory_key=$2`, run, item.ID, curation.NextBudgetDay(s.options.Now()))
			return err
		}
		if code == "" {
			code = reply.Rows[i].Error
		}
		if code != "" {
			err = s.writer.FailCorrection(ctx, run, item.ID, code, s.options.Now())
		} else {
			err = s.writer.CompleteCorrection(ctx, run, batch, actor, w.model, item, reply.Rows[i].Checks, reply.Rows[i].Slots)
			if err == nil {
				r := reply.Rows[i].Reconcile
				s.logger.InfoContext(ctx, "模型修正逐格核对完成", "event", "curation.correction.reconcile", "directory_key", item.ID, "same", r.Same, "changed", r.Changed, "kept", r.Kept, "reverted", r.Reverted, "defaulted", r.Defaulted, "missing_cells", r.MissingCells)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}
