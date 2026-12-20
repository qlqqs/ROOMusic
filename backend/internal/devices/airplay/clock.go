package airplay

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/bits"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/airplay/bplist"
	"github.com/qlqq/roomusic/backend/internal/ptp"
)

// ErrGroupClockLost 表示可用 NTP 重建此成员，重新加入组的当前时间线。
var ErrGroupClockLost = errors.New("AirPlay 编组成员需要重新协商 NTP")

var errPTPUnavailable = errors.New(PrecisionUnavailable)

func usableClock(s ptp.Status) bool {
	return s.Available && s.ClockID != 0 && s.GrandmasterID != 0
}

func (m *mediaSession) refreshClock() error {
	state, err := m.clock.PeerStatus(m.peer)
	if err != nil {
		return fmt.Errorf("%w: %w", errPTPUnavailable, err)
	}
	if !usableClock(state) {
		if state.Reason != "" {
			return fmt.Errorf("%w: %s", errPTPUnavailable, state.Reason)
		}
		return errPTPUnavailable
	}
	m.transport.SetPTPClock(state.GrandmasterID, state.OffsetNS)
	return nil
}

// 接收端可能在流级 SETUP 后才开始发送 Sync，等到所选对端时钟可用再交付 PCM。
func (m *mediaSession) waitClock(ctx context.Context) error {
	wait, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := m.refreshClock()
		if err == nil {
			return nil
		}
		select {
		case <-wait.Done():
			return err
		case <-ticker.C:
		}
	}
}

func (s *Sender) TimingProtocol() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.timing
}

func (m *mediaSession) timingProtocol() string {
	if m.clock != nil {
		return "PTP"
	}
	return "NTP"
}

// 失锁后以新连接重新协商。只在时钟探测失败时进入这里，认证和会话被抢占沿用原错误路径。
func (s *Sender) clockLost(old *mediaSession, cause error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.media != old {
		return
	}
	if s.cfg.RequiredPTP {
		s.finish(cause, true)
		return
	}
	if s.cfg.GroupMember {
		s.finish(errors.Join(ErrGroupClockLost, cause), true)
		return
	}
	if s.groupClockLoss != nil {
		select {
		case s.groupClockLoss <- cause:
			s.lostClock = old
		default:
		}
		return
	}
	s.rebuildWithNTP(old, cause)
}

func (s *Sender) GroupClockLoss() <-chan error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.groupClockLoss
}

// 编组在包边界摘下旧会话，已发内容按原映射播至末帧。重建只操作已摘下或尚未发布的连接。
func (s *Sender) RebuildGroupClock(ctx context.Context, cause error) <-chan error {
	s.mu.Lock()
	old := s.media
	if old == nil || old != s.lostClock {
		s.mu.Unlock()
		return nil
	}
	s.lostClock = nil
	select {
	case <-s.groupClockLoss:
	default:
	}
	end := s.contentEnd()
	s.media, s.rebuilding = nil, true
	s.cfg.PTP = nil
	cfg := s.cfg
	s.mu.Unlock()

	done := make(chan error, 1)
	go func() {
		err := waitContentEnd(ctx, end)
		old.shutdown(true)
		if err != nil {
			done <- err
			return
		}
		run, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		m, err := openMedia(run, s.device, cfg)
		if err == nil {
			err = s.installNTP(run, m, cause)
			if err != nil {
				m.shutdown(true)
			}
		}
		done <- err
	}()
	return done
}

// rebuildWithNTP 在锁内摘下单台的旧会话，锁外关闭旧连接并用 NTP 重新握手，
// 期间写入方在 awaitMedia 放开锁等待。调用时持有 s.mu。
func (s *Sender) rebuildWithNTP(old *mediaSession, cause error) {
	s.media, s.rebuilding = nil, true
	rebuilt := make(chan struct{})
	s.rebuilt = rebuilt
	groupLatency := s.groupLatency
	cfg := s.cfg
	cfg.PTP = nil
	go func() {
		defer close(rebuilt)
		old.shutdown(true)
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		go func() {
			select {
			case <-s.done:
				cancel()
			case <-ctx.Done():
			}
		}()
		m, err := openMedia(ctx, s.device, cfg)
		if err != nil {
			err = errors.Join(cause, err)
		} else {
			if groupLatency > 0 {
				m.setGroupLatency(max(groupLatency, m.groupLatency))
			}
			if err = s.installNTP(ctx, m, cause); err != nil {
				m.shutdown(true)
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil {
			s.rebuilding, s.rebuilt = false, nil
			s.finish(err, false)
			return
		}
		slog.Warn("AirPlay 播放中失去 PTP 时钟，已用 NTP 重建会话", "event", "airplay.sender.fallback", "module", "airplay", "udn", s.device.Key, "error", s.fallback)
		select {
		case s.fallbacks <- s.fallback:
		default:
		}
	}()
}

// installNTP 在锁外恢复最新的音量和元数据，锁内换入新会话。发送端已关闭时返回错误，由调用方关闭 m。
func (s *Sender) installNTP(ctx context.Context, m *mediaSession, cause error) error {
	for {
		s.mu.Lock()
		vol, muted, metadata := s.vol, s.muted, s.metadata
		s.mu.Unlock()
		if vol != nil {
			if err := m.volume(ctx, *vol, muted); err != nil {
				return err
			}
		}
		if metadata != nil {
			if err := m.metadata(ctx, *metadata); err != nil {
				return err
			}
		}
		s.mu.Lock()
		if err := s.check(); err != nil {
			s.mu.Unlock()
			return err
		}
		if s.vol != vol || s.metadata != metadata {
			s.mu.Unlock()
			continue
		}
		s.flights, s.soloPackets, s.played = nil, nil, s.sent
		s.media, s.rebuilding, s.rebuilt = m, false, nil
		s.heartbeatFailures, s.clockFailures = 0, 0
		s.protocol, s.timing, s.fallback = m.protocol, m.timingProtocol(), errors.Join(cause, m.fallback)
		s.next = time.Time{}
		s.signal()
		s.mu.Unlock()
		return nil
	}
}

// awaitMedia 在单台锁外重建期间放开 s.mu 等待新会话，返回时重新持锁。调用时持有 s.mu。
func (s *Sender) awaitMedia(ctx context.Context) error {
	for s.media == nil && s.rebuilt != nil {
		rebuilt := s.rebuilt
		s.mu.Unlock()
		select {
		case <-rebuilt:
		case <-s.done:
		case <-ctx.Done():
		}
		s.mu.Lock()
		if err := s.check(); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}

// rateAnchor 在首包与 FLUSH 后显式绑定首个 RTP 帧和主时钟呈现时刻。
// 行为参考 shairport-sync 5.6.3 与 saundo 的 HomePod 实测。
func (m *mediaSession) rateAnchor(ctx context.Context, at time.Time) error {
	if m.clock == nil || m.anchorUnsupported {
		return nil
	}
	stamp, gm, ns, first := m.transport.PresentationAnchor(at)
	if !first {
		return nil
	}
	fraction, _ := bits.Div64(uint64(ns%int64(time.Second)), 0, uint64(time.Second))
	body, err := bplist.Marshal(map[string]any{
		"rate": 1, "rtpTime": stamp, "networkTimeTimelineID": int64(gm),
		"networkTimeSecs": uint64(ns / int64(time.Second)), "networkTimeFrac": int64(fraction),
	})
	if err != nil {
		return err
	}
	h := m.headers()
	h.Set("Content-Type", "application/x-apple-binary-plist")
	resp, err := m.command(ctx, "SETRATEANCHORTIME", m.uri, h, body)
	if statusIs(err, 405, 451, 501) {
		m.anchorUnsupported = true
		return nil
	}
	if err != nil {
		return err
	}
	if len(resp.Body) == 0 {
		return nil
	}
	var result map[string]any
	if err = bplist.Unmarshal(resp.Body, &result); err != nil {
		return err
	}
	switch status := result["status"]; status {
	case nil, uint64(0):
		return nil
	case int64(-12782):
		m.anchorUnsupported = true
		return nil
	default:
		return fmt.Errorf("AirPlay 接收端拒绝播放锚点：%v", status)
	}
}
