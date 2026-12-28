package recommend

import (
	"context"
	"log/slog"
	"time"
)

type Clock interface {
	Now() time.Time
	NewTimer(time.Duration) Timer
}
type Timer interface {
	C() <-chan time.Time
	Stop() bool
}
type wallClock struct{}
type wallTimer struct{ *time.Timer }

func (wallClock) Now() time.Time                 { return time.Now() }
func (wallClock) NewTimer(d time.Duration) Timer { return wallTimer{time.NewTimer(d)} }
func (t wallTimer) C() <-chan time.Time          { return t.Timer.C }

// ValidUntil 返回下一次更新的实例本地时间，供客户端歌单读取。
func (s *Service) ValidUntil() time.Time { return nextMidnight(s.clock.Now().In(s.location)) }
func nextMidnight(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
}

// Run 在启动、开关唤醒及实例本地午夜补生成，关停时等待当前事务退出。
func (s *Service) Run(ctx context.Context, logger *slog.Logger) {
	for ctx.Err() == nil {
		now := s.clock.Now().In(s.location)
		next := nextMidnight(now)
		if err := s.generateActive(ctx, now, logger); err != nil && ctx.Err() == nil {
			logger.Warn("每日推荐调度失败", "event", "recommend.schedule_failed", "error", err)
		}
		timer := s.clock.NewTimer(next.Sub(s.clock.Now()))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.wake:
			timer.Stop()
		case <-timer.C():
		}
	}
}

const activeMembers = `SELECT id FROM users u WHERE disabled_at IS NULL AND (
 EXISTS(SELECT FROM play_history WHERE user_id=u.id AND played_at >= $1::timestamptz-interval '60 days') OR
 EXISTS(SELECT FROM favorite_tracks WHERE user_id=u.id) OR EXISTS(SELECT FROM favorite_albums WHERE user_id=u.id) OR
 EXISTS(SELECT FROM artist_favorites WHERE user_id=u.id) OR EXISTS(SELECT FROM rating_tracks WHERE user_id=u.id) OR
 EXISTS(SELECT FROM rating_albums WHERE user_id=u.id) OR EXISTS(SELECT FROM rating_artists WHERE user_id=u.id))`

func (s *Service) generateActive(ctx context.Context, now time.Time, logger *slog.Logger) error {
	settings, err := s.Settings(ctx)
	if err != nil || !settings.Enabled {
		return err
	}
	if !settings.Available {
		return s.removeUnavailablePlaylists(ctx)
	}
	date := now.Format(time.DateOnly)
	if _, err := s.db.ExecContext(ctx, `DELETE FROM daily_mixes WHERE mix_date < $1::date-7`, date); err != nil {
		return err
	}
	// 不再活跃的账号如果还有昨日的系统歌单，在读取当天推荐时可重新生成。
	if _, err := s.db.ExecContext(ctx, `DELETE FROM personal_playlists p WHERE system_kind='daily_mix'
 AND NOT EXISTS(SELECT FROM daily_mixes WHERE user_id=p.user_id AND mix_date=$2::date)
 AND user_id NOT IN (`+activeMembers+`)`, now, date); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `WITH active AS (`+activeMembers+`)
 SELECT id FROM active WHERE NOT EXISTS(SELECT FROM daily_mixes m
 JOIN personal_playlists p ON p.user_id=m.user_id AND p.system_kind='daily_mix'
 WHERE m.user_id=active.id AND m.mix_date=$2::date) ORDER BY id`, now, date)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	// 后台生成不赶时间，先换上最新的索引，避免沿用很久没有查询过的旧版。
	if err := s.sonic.Refresh(ctx); err != nil {
		return err
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := s.generateCurrent(ctx, id, false, false); err != nil && ctx.Err() == nil {
			logger.Warn("账号每日推荐生成失败", "event", "recommend.generate_failed", "user_id", id, "error", err)
		}
	}
	return nil
}

// 等待已在生成的每日推荐提交，再清理系统歌单；当天的推荐记录仍可用于恢复。
func (s *Service) removeUnavailablePlaylists(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT id FROM recommendation_settings WHERE id=1 FOR UPDATE`); err != nil {
		return err
	}
	if !s.sonic.Available() {
		if _, err := tx.ExecContext(ctx, `DELETE FROM personal_playlists WHERE system_kind='daily_mix'`); err != nil {
			return err
		}
	}
	return tx.Commit()
}
