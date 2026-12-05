package updatecheck

import (
	"context"
	"time"
)

func (s *Service) Run(ctx context.Context) {
	if s.options.ForcedOff || s.options.Version == "" {
		return
	}
	defer s.client.CloseIdleConnections()
	delay := time.Minute
	for ctx.Err() == nil {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.wake:
			timer.Stop()
		case <-timer.C:
		}
		attempt, cancel := context.WithCancel(ctx)
		s.mu.Lock()
		s.cancel = cancel
		s.mu.Unlock()
		delay = s.cycle(attempt, ctx)
		cancel()
		s.mu.Lock()
		s.cancel = nil
		s.mu.Unlock()
	}
}

func (s *Service) cycle(ctx, lifecycle context.Context) time.Duration {
	const poll = 5 * time.Minute
	const interval = 24 * time.Hour
	state, err := s.Status(ctx)
	if err != nil || !state.Enabled {
		return poll
	}
	if state.LastAttemptAt != nil {
		if delay := time.Until(state.LastAttemptAt.Add(interval)); delay > 0 {
			return delay
		}
	}

	// 同一尝试时刻只有一个调度器能登记成功，重启后仍以数据库中的时间为准。
	var attempt time.Time
	err = s.db.QueryRowContext(ctx, `UPDATE update_check SET last_attempt_at=clock_timestamp()
		WHERE id AND enabled AND last_attempt_at IS NOT DISTINCT FROM $1 RETURNING last_attempt_at`, state.LastAttemptAt).Scan(&attempt)
	if err != nil {
		return poll
	}
	version, url, code := s.fetch(ctx)
	if code == "" {
		_, err = s.db.ExecContext(lifecycle, `UPDATE update_check SET latest_version=$1, release_url=$2,
			last_success_at=clock_timestamp(), last_error=NULL WHERE id AND last_attempt_at=$3`, version, url, attempt)
	} else {
		_, err = s.db.ExecContext(lifecycle, `UPDATE update_check SET last_error=$1 WHERE id AND last_attempt_at=$2`, code, attempt)
	}
	if err != nil {
		return poll
	}
	return time.Until(attempt.Add(interval))
}
