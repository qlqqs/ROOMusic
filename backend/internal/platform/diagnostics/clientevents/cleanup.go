package clientevents

import (
	"context"
	"time"
)

// RunCleanup 随应用生命周期每小时清理一次，每批单独提交以便中途退出。
func (s *Service) RunCleanup(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if err := s.Cleanup(ctx, now); err != nil && ctx.Err() == nil {
				s.logger.WarnContext(ctx, "页面诊断清理失败", "event", "client.events.cleanup_failed", "module", "diagnostics", "error", err)
			}
		}
	}
}

func (s *Service) Cleanup(ctx context.Context, now time.Time) error {
	const batchSize = 1000
	cutoff := now.Add(-retention)
	for _, statement := range []string{
		`DELETE FROM client_diagnostic_events WHERE id IN (
			SELECT id FROM client_diagnostic_events WHERE occurred_at<$1 LIMIT $2 FOR UPDATE SKIP LOCKED)`,
		`DELETE FROM client_diagnostic_probes WHERE id IN (
			SELECT id FROM client_diagnostic_probes WHERE requested_at<$1 LIMIT $2 FOR UPDATE SKIP LOCKED)`,
		`DELETE FROM client_diagnostic_pages WHERE page_id IN (
			SELECT p.page_id FROM client_diagnostic_pages p WHERE p.last_seen_at<$1 AND NOT EXISTS (
				SELECT FROM client_diagnostic_events e WHERE e.page_id=p.page_id)
			LIMIT $2 FOR UPDATE SKIP LOCKED)`,
	} {
		for {
			result, err := s.db.ExecContext(ctx, statement, cutoff, batchSize)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if n < batchSize {
				break
			}
		}
	}
	return nil
}
