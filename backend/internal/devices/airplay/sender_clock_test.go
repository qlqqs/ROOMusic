package airplay

import (
	"errors"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/airplay/rtp"
	"github.com/qlqq/roomusic/backend/internal/ptp"
)

// switchClock 是可切换对端对时结果的 PTPSource 替身。
type switchClock struct{ ok atomic.Bool }

func (c *switchClock) Status() ptp.Status {
	return ptp.Status{Available: true, ClockID: 1, GrandmasterID: 2}
}

func (c *switchClock) PeerStatus(netip.Addr) (ptp.Status, error) {
	if c.ok.Load() {
		return c.Status(), nil
	}
	return ptp.Status{ClockID: 1, Reason: "peer_unknown"}, nil
}

// 必须用 PTP 的设备：时钟检查连续失败 3 次才结束播放，中间成功一次就重新计数。
func TestAirPlayClockCheckToleratesTwoConsecutiveFailures(t *testing.T) {
	s, f := newHeartbeatTestSender(t)
	s.cfg.RequiredPTP = true
	clock := &switchClock{}
	s.media.clock = clock
	checks := []bool{false, false, true, false, false, false}
	for i, ok := range checks {
		clock.ok.Store(ok)
		s.heartbeat()
		last := i == len(checks)-1
		if !last {
			f.expect(t, "OPTIONS")
		}
		select {
		case <-s.Done():
			if !last {
				t.Fatalf("第 %d 次时钟检查后提前结束播放：%v", i+1, s.Err())
			}
			if !errors.Is(s.Err(), errPTPUnavailable) {
				t.Fatalf("结束原因 = %v，期望失去 PTP", s.Err())
			}
		default:
			if last {
				t.Fatal("连续第三次时钟检查失败后播放仍在继续")
			}
		}
	}
}

// soloRebuild 让单台发送端失去 PTP，并把回退握手卡在 SETUP，直到调用 release。
func soloRebuild(t *testing.T) (s *Sender, f *classicFixture, release func(), pcm []byte) {
	t.Helper()
	s, f = newHeartbeatTestSender(t)
	pcm = make([]byte, rtp.FramesPerPacket*4)
	if err := s.SendAt(t.Context(), pcm, time.Now(), rtp.FramesPerPacket); err != nil {
		t.Fatal(err)
	}
	f.packet(t)
	setup := make(chan struct{})
	unblock := make(chan struct{})
	release = sync.OnceFunc(func() { close(unblock) })
	t.Cleanup(release)
	f.onRequest(func(method string, _ []byte) {
		if method == "SETUP" {
			close(setup)
			<-unblock
		}
	})
	old := s.media
	lost := make(chan struct{})
	go func() {
		defer close(lost)
		s.clockLost(old, errPTPUnavailable)
	}()
	select {
	case <-setup:
	case <-time.After(2 * time.Second):
		t.Fatal("未发起 NTP 回退握手")
	}
	select {
	case <-lost:
	case <-time.After(time.Second):
		t.Fatal("clockLost 持锁等待 NTP 重建")
	}
	return s, f, release, pcm
}

func within[T any](t *testing.T, what string, run func() T) T {
	t.Helper()
	result := make(chan T, 1)
	go func() { result <- run() }()
	select {
	case v := <-result:
		return v
	case <-time.After(time.Second):
		t.Fatalf("%s 被重建阻塞", what)
		panic("unreachable")
	}
}

func TestAirPlaySoloClockLossRebuildsOutsideSenderLock(t *testing.T) {
	s, f, release, pcm := soloRebuild(t)
	within(t, "读取计时协议", s.TimingProtocol)
	within(t, "读取已发送帧数", s.FramesSent)
	sent := make(chan error, 1)
	go func() { sent <- s.SendAt(t.Context(), pcm, time.Now(), rtp.FramesPerPacket) }()
	select {
	case err := <-sent:
		t.Fatalf("重建期间的写入没有等新会话：%v", err)
	case <-time.After(100 * time.Millisecond):
	}
	release()
	select {
	case err := <-sent:
		if err != nil {
			t.Fatalf("重建完成后写入失败：%v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("重建完成后写入仍未返回")
	}
	f.packet(t)
	if s.TimingProtocol() != "NTP" || !errors.Is(s.FallbackReason(), errPTPUnavailable) {
		t.Fatalf("重建后计时协议 %q，原因 %v", s.TimingProtocol(), s.FallbackReason())
	}
	if got := s.FramesSent(); got != 2*rtp.FramesPerPacket {
		t.Fatalf("重建后内容位置 %d", got)
	}
}

func TestAirPlaySoloClockLossCloseDoesNotWaitForRebuild(t *testing.T) {
	s, _, release, pcm := soloRebuild(t)
	if err := within(t, "关闭发送端", s.Close); err != nil {
		t.Fatalf("关闭发送端：%v", err)
	}
	select {
	case <-s.Done():
	default:
		t.Fatal("关闭后 Done 未关闭")
	}
	release()
	if err := s.SendAt(t.Context(), pcm, time.Now(), rtp.FramesPerPacket); err == nil {
		t.Fatal("关闭后的写入应返回错误")
	}
}

func TestAirPlaySoloClockLossRebuildFailureEndsPlayback(t *testing.T) {
	s, f := newHeartbeatTestSender(t)
	pcm := make([]byte, rtp.FramesPerPacket*4)
	// 关闭监听后回退握手无法建立连接，按原路径结束播放。
	f.listener.Close()
	s.clockLost(s.media, errPTPUnavailable)
	if err := s.SendAt(t.Context(), pcm, time.Now(), rtp.FramesPerPacket); err == nil {
		t.Fatal("重建失败后写入应返回错误")
	}
	select {
	case <-s.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("重建失败后没有结束播放")
	}
	if !errors.Is(s.Err(), errPTPUnavailable) {
		t.Fatalf("结束原因 = %v，期望包含失去 PTP", s.Err())
	}
}

// 播放中失去 PTP、改用 NTP 重建会话时接收端拒绝调音量：重建成功，照常播放。
func TestAirPlaySoloClockLossRebuildVolumeRejected(t *testing.T) {
	s, f := newHeartbeatTestSender(t)
	if err := s.SetVolume(t.Context(), 0.3, false); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "SET_PARAMETER")
	pcm := make([]byte, rtp.FramesPerPacket*4)
	if err := s.SendAt(t.Context(), pcm, time.Now(), rtp.FramesPerPacket); err != nil {
		t.Fatal(err)
	}
	f.packet(t)
	f.rejectVolume()
	s.clockLost(s.media, errPTPUnavailable)
	if err := s.SendAt(t.Context(), pcm, time.Now(), rtp.FramesPerPacket); err != nil {
		t.Fatalf("重建时音量被拒，写入失败：%v", err)
	}
	f.packet(t)
	select {
	case <-s.Done():
		t.Fatalf("重建时音量被拒，播放结束：%v", s.Err())
	default:
	}
	if s.TimingProtocol() != "NTP" || !errors.Is(s.FallbackReason(), errPTPUnavailable) {
		t.Fatalf("重建后计时协议 %q，原因 %v", s.TimingProtocol(), s.FallbackReason())
	}
	if got := s.FramesSent(); got != 2*rtp.FramesPerPacket {
		t.Fatalf("重建后内容位置 %d", got)
	}
}
