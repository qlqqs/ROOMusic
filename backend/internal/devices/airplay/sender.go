package airplay

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/airplay/rtp"
)

type flight struct {
	at          time.Time
	first, last uint64
}

type Sender struct {
	mu, writeMu       sync.Mutex
	device            Device
	cfg               SenderConfig
	media             *mediaSession
	protocol, timing  string
	fallback          error
	fallbacks         chan error
	groupClockLoss    chan error
	rebuilding        bool
	rebuilt           chan struct{}
	lostClock         *mediaSession
	soloPackets       []SourcePacket
	heartbeatFailures int
	clockFailures     int
	err               error
	done              chan struct{}
	wake              chan struct{}
	paused, next      time.Time
	pending, silence  []byte
	sent, played      uint64
	groupLatency      uint32
	flights           []flight
	vol               *float64
	muted             bool
	metadata          *Metadata
}

func OpenSender(ctx context.Context, d Device, cfg SenderConfig) (*Sender, error) {
	if cfg.SampleRate == 0 {
		cfg.SampleRate = 44100
	}
	if cfg.BitDepth == 0 {
		cfg.BitDepth = 16
	}
	if !(cfg.SampleRate == 44100 && cfg.BitDepth == 16 || cfg.SampleRate == 48000 && cfg.BitDepth == 24) {
		return nil, errors.New("AirPlay PCM 格式不受支持")
	}
	cfg.RequiredPTP = cfg.RequiredPTP || RequiresPTP(d.Model)
	m, err := openMedia(ctx, d, cfg)
	if err != nil {
		return nil, err
	}
	n := rtp.FramesPerPacket * cfg.BitDepth / 4
	s := &Sender{
		device: d, cfg: cfg, media: m, protocol: m.protocol, timing: m.timingProtocol(), fallback: m.fallback,
		fallbacks: make(chan error, 1), done: make(chan struct{}), wake: make(chan struct{}, 1),
		pending: make([]byte, 0, n), silence: make([]byte, n),
	}
	go s.maintain()
	return s, nil
}

func (s *Sender) Done() <-chan struct{} { return s.done }
func (s *Sender) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}
func (s *Sender) Protocol() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.protocol
}
func (s *Sender) Fallbacks() <-chan error { return s.fallbacks }

func (s *Sender) FallbackReason() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fallback
}
func (s *Sender) FramesSent() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sent
}

// PlayedFrames 按已发送内容对应的 NTP 播放锚点和协商延迟估算接收端播放进度。
func (s *Sender) PlayedFrames() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updatePlayed(time.Now())
	return s.played
}

func (s *Sender) updatePlayed(now time.Time) {
	for len(s.flights) > 0 {
		f := s.flights[0]
		if now.Before(f.at) {
			break
		}
		elapsed := uint64(now.Sub(f.at)) * uint64(s.cfg.SampleRate) / uint64(time.Second)
		s.played = max(s.played, min(f.first+elapsed, f.last))
		if s.played < f.last {
			break
		}
		s.flights = s.flights[1:]
	}
	for len(s.soloPackets) > 0 && s.soloPackets[0].First+uint64(s.soloPackets[0].Content) <= s.played {
		s.soloPackets[0] = SourcePacket{}
		s.soloPackets = s.soloPackets[1:]
	}
}

func (s *Sender) check() error {
	select {
	case <-s.done:
		if s.err != nil {
			return s.err
		}
		return errors.New("AirPlay 会话已关闭")
	default:
		return nil
	}
}

func (s *Sender) finish(err error, teardown bool) error {
	if e := s.check(); e != nil {
		return s.err
	}
	s.err = err
	close(s.done)
	if s.media == nil {
		return nil
	}
	e := s.media.shutdown(teardown)
	s.media = nil
	return e
}

func (s *Sender) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.finish(nil, true)
}

func (s *Sender) frameDuration(n int) time.Duration {
	return time.Second * time.Duration(n) / time.Duration(s.cfg.SampleRate)
}

func (s *Sender) transmit(ctx context.Context, pcm []byte, content int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	now := time.Now()
	if s.next.IsZero() || now.Sub(s.next) > s.frameDuration(rtp.FramesPerPacket)*2 {
		s.next = now
	}
	if delay := s.next.Sub(now); delay > 0 {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	s.updatePlayed(s.next)
	return s.sendAt(ctx, pcm, s.next, content)
}

// SendAt 按组提供的本机时刻定锚，不等待发包时刻。content 不计尾包补入的静音帧。
func (s *Sender) SendAt(ctx context.Context, pcm []byte, at time.Time, content int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return err
	}
	if err := s.awaitMedia(ctx); err != nil {
		return err
	}
	if !s.paused.IsZero() {
		return errors.New("AirPlay 发送端已暂停")
	}
	if content < 0 || content > len(pcm)/(s.cfg.BitDepth/4) {
		return errors.New("AirPlay 内容帧数无效")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.updatePlayed(time.Now())
	return s.sendAt(ctx, pcm, at, content)
}

func (s *Sender) sendAt(ctx context.Context, pcm []byte, at time.Time, content int) error {
	if err := s.media.rateAnchor(ctx, at); err != nil {
		s.finish(err, false)
		return err
	}
	if err := s.media.transport.Send(pcm, at); err != nil {
		s.finish(err, false)
		return err
	}
	if content > 0 {
		s.flights = append(s.flights, flight{at: at.Add(s.media.transport.Latency()), first: s.sent, last: s.sent + uint64(content)})
		if s.groupClockLoss == nil && !s.cfg.GroupMember {
			s.soloPackets = append(s.soloPackets, SourcePacket{PCM: bytes.Clone(pcm), At: at, First: s.sent, Content: content})
		}
		s.sent += uint64(content)
	}
	s.next = at.Add(s.frameDuration(len(pcm) / (s.cfg.BitDepth / 4)))
	return nil
}

// GroupLatency 返回当前会话支持的编组延迟（PCM 帧）。
func (s *Sender) GroupLatency() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.media == nil {
		return 0
	}
	return s.media.groupLatency
}

func (s *Sender) SetLatency(frames uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.groupLatency = frames
	if s.media != nil {
		s.media.setGroupLatency(frames)
	}
}

// Reanchor 让下一个外部定时包立即发送新的时钟映射。
func (s *Sender) Reanchor(shift time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.media == nil {
		return
	}
	if shift != 0 {
		s.updatePlayed(time.Now())
		for i := range s.flights {
			s.flights[i].at = s.flights[i].at.Add(shift)
		}
	}
	s.media.transport.Reanchor()
}

// SourcePacket 保存转为编组时单台已经发出但仍可能重发的源帧。
type SourcePacket struct {
	PCM     []byte
	At      time.Time
	First   uint64
	Content int
}

// BeginGroup 把尾帧和发包时刻交给组。已有音频在途时保留原延迟。
func (s *Sender) BeginGroup() (tail []byte, next time.Time, history []SourcePacket, latency uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.awaitMedia(context.Background())
	tail = append([]byte(nil), s.pending...)
	s.pending = s.pending[:0]
	if s.media != nil {
		s.groupLatency = s.media.groupLatency
		if !s.next.IsZero() {
			s.groupLatency = s.media.transport.LatencyFrames()
		}
		s.media.setGroupLatency(s.groupLatency)
	}
	s.updatePlayed(time.Now())
	history, s.soloPackets = s.soloPackets, nil
	s.groupClockLoss = make(chan error, 1)
	return tail, s.next, history, s.groupLatency
}

// EndGroup 把同一会话交回单台定速器，未满一包的 PCM 继续拼接。
func (s *Sender) EndGroup(tail []byte, history []SourcePacket, leaderDelay time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = append(s.pending[:0], tail...)
	s.groupLatency = 0
	s.groupClockLoss, s.lostClock = nil, nil
	for i := range history {
		history[i].At = history[i].At.Add(leaderDelay)
	}
	s.soloPackets = history
	s.updatePlayed(time.Now())
}

// WritePCM 保留不足一包的尾帧，下一首的输入可以紧接同一个 RTP 包。
func (s *Sender) WritePCM(ctx context.Context, pcm []byte) error {
	if len(pcm)%(s.cfg.BitDepth/4) != 0 {
		return errors.New("AirPlay PCM 未按立体声帧对齐")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	for len(pcm) > 0 {
		n, err := s.writePart(ctx, pcm)
		if err != nil {
			return err
		}
		pcm = pcm[n:]
	}
	return nil
}

func (s *Sender) writePart(ctx context.Context, pcm []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return 0, err
	}
	if err := s.awaitMedia(ctx); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if !s.paused.IsZero() {
		return 0, errors.New("AirPlay 发送端已暂停")
	}
	n := min(cap(s.pending)-len(s.pending), len(pcm))
	s.pending = append(s.pending, pcm[:n]...)
	if len(s.pending) == cap(s.pending) {
		if err := s.transmit(ctx, s.pending, rtp.FramesPerPacket); err != nil {
			s.pending = s.pending[:len(s.pending)-n]
			return 0, err
		}
		s.pending = s.pending[:0]
	}
	return n, nil
}

func (s *Sender) sendTail(ctx context.Context) error {
	if len(s.pending) == 0 {
		return nil
	}
	content := len(s.pending) / (s.cfg.BitDepth / 4)
	s.pending = append(s.pending, s.silence[:cap(s.pending)-len(s.pending)]...)
	if err := s.transmit(ctx, s.pending, content); err != nil {
		s.pending = s.pending[:content*(s.cfg.BitDepth/4)]
		return err
	}
	s.pending = s.pending[:0]
	return nil
}

// Drain 在内容末尾继续计时并发送静音，待所有内容帧越过接收端播放锚点后返回。
func (s *Sender) Drain(ctx context.Context) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	for {
		s.mu.Lock()
		err := s.check()
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			err = s.awaitMedia(ctx)
		}
		if err == nil && !s.paused.IsZero() {
			err = errors.New("已暂停的 AirPlay 会话无法排空")
		}
		if err == nil {
			err = s.sendTail(ctx)
		}
		s.updatePlayed(time.Now())
		done := s.played >= s.sent
		if err == nil && !done {
			err = s.transmit(ctx, s.silence, 0)
		}
		s.mu.Unlock()
		if err != nil || done {
			return err
		}
	}
}

func (s *Sender) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Sender) Pause(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return err
	}
	if !s.paused.IsZero() {
		return nil
	}
	if err := s.awaitMedia(ctx); err != nil {
		return err
	}
	if err := s.sendTail(ctx); err != nil {
		return err
	}
	s.paused = time.Now()
	s.signal()
	return nil
}

func (s *Sender) Resume(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return err
	}
	if s.media == nil && !s.rebuilding {
		m, err := openMedia(ctx, s.device, s.cfg)
		if err != nil {
			return err
		}
		s.media = m
		if s.groupLatency > 0 {
			m.setGroupLatency(max(s.groupLatency, m.groupLatency))
		}
		s.heartbeatFailures, s.clockFailures = 0, 0
		s.protocol, s.timing, s.fallback = m.protocol, m.timingProtocol(), m.fallback
		if err = s.restoreControls(ctx, m, s.vol, s.muted, s.metadata); err != nil {
			m.shutdown(true)
			s.media = nil
			return err
		}
		s.next = time.Time{}
	}
	if s.groupLatency > 0 && s.media != nil {
		s.media.transport.Reanchor()
	}
	s.paused = time.Time{}
	s.signal()
	return nil
}

// restoreControls 在重建的会话上恢复音量与曲目信息；被拒的一项跳过，会话照常继续。
func (s *Sender) restoreControls(ctx context.Context, m *mediaSession, vol *float64, muted bool, metadata *Metadata) error {
	if vol != nil {
		if err := m.volume(ctx, *vol, muted); err != nil && !VolumeRejected(slog.Default(), s.device.Key, err) {
			return err
		}
	}
	if metadata != nil {
		return m.metadata(ctx, *metadata)
	}
	return nil
}

func (s *Sender) Flush(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flush(ctx)
}

// 旧连接停止接收内容后，最后一个内容帧的呈现终点就是确定的切点。
func (s *Sender) contentEnd() time.Time {
	if len(s.flights) == 0 {
		return time.Time{}
	}
	last := s.flights[len(s.flights)-1]
	return last.at.Add(s.frameDuration(int(last.last - last.first)))
}

func waitContentEnd(ctx context.Context, end time.Time) error {
	if delay := time.Until(end); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	return ctx.Err()
}

// FlushPlayed 保留已排入旧会话的全部内容，收到 FLUSH 应答后才允许重定锚。
func (s *Sender) FlushPlayed(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := waitContentEnd(ctx, s.contentEnd()); err != nil {
		return err
	}
	return s.flush(ctx)
}

func (s *Sender) flush(ctx context.Context) error {
	if err := s.check(); err != nil {
		return err
	}
	var end time.Time
	if s.media != nil {
		// FLUSH 可撤销接收端的队列。已经送到输出设备的样本（包括暂停静音）最迟在旧映射终点播完。
		if (s.groupLatency != 0 || s.cfg.GroupMember) && !s.next.IsZero() {
			end = s.next.Add(s.media.transport.Latency())
		}
		h := s.media.positionHeaders()
		if _, err := s.media.command(ctx, "FLUSH", s.media.uri, h, nil); err != nil {
			return err
		}
		s.media.transport.Flush()
		if s.groupLatency == 0 && s.media.soloLatency != 0 {
			s.media.transport.SetLatency(s.media.soloLatency)
			s.media.soloLatency = 0
		}
	}
	s.pending = s.pending[:0]
	s.flights, s.soloPackets = nil, nil
	s.played = s.sent
	s.next = time.Time{}
	return waitContentEnd(ctx, end)
}

// 编组的首个锚点由共同首包建立，暂停静音只能延续已有时间线。
func (s *Sender) canSendPauseSilence() bool {
	return !s.next.IsZero() || s.groupLatency == 0 && !s.cfg.GroupMember
}

// 暂停时保留时序，发送静音；长暂停释放套接字，Resume 重新握手。
func (s *Sender) maintain() {
	heartbeat := time.NewTicker(time.Second * 2)
	defer heartbeat.Stop()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		s.mu.Lock()
		if s.check() != nil {
			s.mu.Unlock()
			return
		}
		var events <-chan error
		if s.media != nil {
			events = s.media.events
		}
		delay := time.Hour
		if !s.paused.IsZero() && s.media != nil {
			delay = time.Until(s.paused.Add(10 * time.Minute))
			if s.canSendPauseSilence() {
				delay = min(delay, max(time.Duration(0), time.Until(s.next)))
			}
		}
		timer.Reset(delay)
		s.mu.Unlock()
		select {
		case <-s.done:
			return
		case <-s.wake:
			continue
		case err := <-events:
			s.mu.Lock()
			if s.media != nil && s.media.events == events {
				s.finish(err, false)
			}
			s.mu.Unlock()
		case <-timer.C:
			s.mu.Lock()
			if !s.paused.IsZero() && s.media != nil {
				if time.Since(s.paused) >= 10*time.Minute {
					s.media.shutdown(true)
					s.media = nil
				} else if s.canSendPauseSilence() {
					s.transmit(context.Background(), s.silence, 0)
				}
			}
			s.mu.Unlock()
		case <-heartbeat.C:
			s.heartbeat()
		}
	}
}

// 时钟探测与 RTSP 心跳都要连续失败这么多次才判定断开，单次抖动不结束播放。
const heartbeatTolerance = 3

func (s *Sender) heartbeat() {
	s.mu.Lock()
	m := s.media
	s.mu.Unlock()
	if m == nil {
		return
	}
	if m.clock != nil {
		err := m.refreshClock()
		s.mu.Lock()
		if s.media != m {
			s.mu.Unlock()
			return
		}
		if err == nil {
			s.clockFailures = 0
		} else {
			s.clockFailures++
		}
		lost := s.clockFailures >= heartbeatTolerance
		s.mu.Unlock()
		if lost {
			s.clockLost(m, err)
			return
		}
	}
	method, target := "OPTIONS", "*"
	if m.protocol == "airplay2" {
		method, target = "POST", "/feedback"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, err := m.command(ctx, method, target, nil, nil)
	cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.media != m {
		return
	}
	if err == nil {
		s.heartbeatFailures = 0
		return
	}
	s.heartbeatFailures++
	if s.heartbeatFailures >= heartbeatTolerance {
		s.finish(err, false)
	}
}
