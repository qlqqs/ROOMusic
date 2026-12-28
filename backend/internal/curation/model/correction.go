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
	hold := &dayHold{}
	defer s.releaseDay(hold)
	var dayErr error
	day := func(n int64) int64 {
		output, err := s.reserveDay(ctx, hold, live.DailyTokenLimit, live.Concurrency, n)
		if err != nil {
			dayErr = err
		}
		return output
	}
	reply, callErr := s.launcher.CorrectionText(ctx, actor, w.model, live.RequestBudget, live.settings.RequestOutputLimit(), day, items)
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
	err = s.settleDay(hold, func() error {
		if reply.Input+reply.Output == 0 {
			return nil
		}
		return s.writer.AddModelUsage(context.WithoutCancel(ctx), s.options.Now(), reply.Input, reply.Output, reply.Cached, reply.CacheWrite)
	})
	if err = errors.Join(err, dayErr, callErr); err != nil {
		return err
	}
	if f := reply.Failure; f != nil {
		if f.Class == "request_rejected" {
			return s.rejectCorrections(ctx, w, run, batch, items, *f)
		}
		return s.writer.SetModelFailure(ctx, w.config, *f, s.options.Now())
	}
	if reply.Calls > 0 {
		// 只开修正层时没有别的成功能清零，零星临时错误的等待会一路涨到上限。
		if err := s.writer.ResetModelBackoff(ctx, w.config); err != nil {
			return err
		}
	}
	if reply.Code == "daily_limit" && hold.waiting {
		// 日余量被其他在途请求占着，释放后等它们结算再领取。
		return nil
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
	if reply.Code == "daily_limit" {
		// 额度不足或额度压低的上限截断了回复：延到次日，调高日上限时立即放回。
		_, err = s.db.ExecContext(ctx, `UPDATE curation_correction_scopes SET next_attempt_at=$3 WHERE run_id=$1 AND directory_key=ANY($2::text[])`,
			run, correctionKeys(items), curation.NextBudgetDay(s.options.Now()))
		return err
	}
	for i, item := range items {
		code := reply.Code
		if code == "" {
			code = reply.Rows[i].Error
		}
		if code != "" {
			err = s.writer.FailCorrection(ctx, run, item.ID, code, s.options.Now())
		} else {
			err = s.writer.CompleteCorrection(ctx, run, batch, actor, w.model, item, reply.Rows[i].Checks, reply.Rows[i].Slots)
			if err == nil {
				s.mu.Lock()
				s.rejectionSeries, s.rejected = "", nil
				s.mu.Unlock()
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

// rejectCorrections 把被拒的整批拆成单项重发；单项仍被拒只搁置该范围，连续十个不同范围同样被拒才暂停模型。
func (s *Scheduler) rejectCorrections(ctx context.Context, w *modelWork, run, batch string, items []curation.FillItem, f curation.ModelFailure) error {
	if len(items) > 1 {
		for _, item := range items {
			if err := s.correctionBatch(ctx, w, run, batch, []curation.FillItem{item}); err != nil {
				return err
			}
		}
		return nil
	}
	now := s.options.Now()
	if err := s.writer.FailCorrection(ctx, run, items[0].ID, "request_rejected", now); err != nil {
		return err
	}
	series := curation.RejectionKey(f)
	s.mu.Lock()
	if series != s.rejectionSeries {
		s.rejectionSeries, s.rejected = series, nil
	}
	if !slices.Contains(s.rejected, items[0].ID) {
		s.rejected = append(s.rejected, items[0].ID)
	}
	streak := len(s.rejected) >= curation.FailureStreakLimit
	if streak {
		s.rejectionSeries, s.rejected = "", nil
	}
	s.mu.Unlock()
	if !streak {
		return nil
	}
	return s.writer.SetModelFailure(ctx, w.config, curation.RejectionStreakFailure(f), now)
}

func correctionKeys(items []curation.FillItem) []string {
	keys := make([]string, len(items))
	for i, item := range items {
		keys[i] = item.ID
	}
	return keys
}
