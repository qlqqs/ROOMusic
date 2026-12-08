package devices

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/airplay"
	"github.com/qlqq/roomusic/backend/internal/devices/airplay/rtp"
)

func (g *airplayGroup) write(pcm []byte) error {
	n := len(g.silence)
	for len(pcm) > 0 {
		if len(g.tail) == 0 && len(pcm) >= n {
			if err := g.packet(pcm[:n], rtp.FramesPerPacket); err != nil {
				return err
			}
			pcm = pcm[n:]
			continue
		}
		size := min(n-len(g.tail), len(pcm))
		g.tail = append(g.tail, pcm[:size]...)
		pcm = pcm[size:]
		if len(g.tail) == n {
			if err := g.packet(g.tail, rtp.FramesPerPacket); err != nil {
				return err
			}
			g.tail = nil
		}
	}
	return nil
}

func (g *airplayGroup) sendTail() error {
	if len(g.tail) == 0 || len(g.replay) > 0 {
		return nil
	}
	frames := len(g.tail) / (g.config.BitDepth / 4)
	packet := append(g.tail, g.silence[:len(g.silence)-len(g.tail)]...)
	g.tail = nil
	return g.packet(packet, frames)
}

// last 由该设备的发送任务维护。事件循环只读取已确认的播放头以裁剪共享 PCM。
type airplayTrack struct {
	first, last uint64
	played      atomic.Uint64
}

func (t *airplayTrack) reset(first uint64) {
	t.first, t.last = first, first
	t.played.Store(first)
}

func (t *airplayTrack) head(s airplayGroupSender) uint64 {
	pending := s.FramesSent() - s.PlayedFrames()
	return t.last - min(t.last-t.first, pending)
}

func (g *airplayGroup) duration(frames int) time.Duration {
	return time.Second * time.Duration(frames) / time.Duration(g.config.SampleRate)
}

func (g *airplayGroup) clip(p airplay.SourcePacket, first uint64) airplay.SourcePacket {
	if p.First >= first {
		return p
	}
	skip := int(min(first-p.First, uint64(p.Content)))
	p.PCM = p.PCM[skip*(g.config.BitDepth/4):]
	p.At = p.At.Add(g.duration(skip))
	p.First += uint64(skip)
	p.Content -= skip
	return p
}

func (g *airplayGroup) send(ctx context.Context, s airplayGroupSender, t *airplayTrack, p airplay.SourcePacket, delay time.Duration) error {
	if p.Content > 0 {
		p = g.clip(p, t.last)
		if p.Content == 0 {
			return nil
		}
	}
	if err := s.SendAt(ctx, p.PCM, p.At.Add(delay), p.Content); err != nil {
		return err
	}
	if p.Content > 0 {
		t.last = p.First + uint64(p.Content)
	}
	t.played.Store(t.head(s))
	return nil
}

func (g *airplayGroup) trimHistory() {
	played := g.leaderTrack.played.Load()
	for _, m := range g.members {
		if m.jobs != nil {
			played = min(played, m.track.played.Load())
		}
	}
	for len(g.history) > 0 && g.history[0].First+uint64(g.history[0].Content) <= played {
		g.history[0] = airplay.SourcePacket{}
		g.history = g.history[1:]
	}
}

// 旧包在各自队列中播到确定的源帧终点。收到 FLUSH 应答后加入新时间线。
func (g *airplayGroup) rebuffer(ctx context.Context, frames uint32, freshLeader bool) error {
	g.latency = frames
	for _, m := range g.members {
		if m.jobs == nil || m.waiting || m.afterStart != nil {
			continue
		}
		if m.hasAudio && g.started {
			m.hasAudio = false
			track := m.track
			g.prepare(m, func(ctx context.Context, s airplayGroupSender) error {
				if err := s.FlushPlayed(ctx); err != nil {
					return err
				}
				track.played.Store(track.last)
				return nil
			})
		} else {
			g.enqueue(m, func(_ context.Context, s airplayGroupSender) error {
				s.SetLatency(frames)
				return nil
			})
		}
	}
	if g.started && !freshLeader {
		if err := g.leader.FlushPlayed(ctx); err != nil {
			return err
		}
	}
	g.leader.SetLatency(frames)
	g.leaderTrack.played.Store(g.leaderTrack.last)
	g.next, g.endAt = time.Time{}, time.Time{}
	return nil
}

// 健康成员在主设备重建期间照常收包。新会话就绪后按新时间线定速补发，
// 每台设备跳过自身已经听到的帧，追到公共源位置后再读下一块。
func (g *airplayGroup) finishRecovery(err error) error {
	g.recovered = nil
	if err != nil {
		return err
	}
	inWindow := !g.deadline.IsZero()
	g.startWindow()
	ctx, cancel := context.WithDeadline(g.ctx, g.deadline)
	defer cancel()
	if err := g.rebuffer(ctx, max(g.latency, g.readyLatency()), true); err != nil {
		return err
	}
	g.trimHistory()
	g.replay = append(g.history, g.replay...)
	g.history = nil
	if len(g.replay) > 0 {
		g.sent = g.replay[0].First
	}
	if !inWindow {
		return g.waitReady()
	}
	return nil
}

func (g *airplayGroup) replayPacket() error {
	p := g.replay[0]
	g.replay[0] = airplay.SourcePacket{}
	g.replay = g.replay[1:]
	return g.packetAt(p.First, p.PCM, p.Content)
}

func (g *airplayGroup) shiftHistory(delta time.Duration) {
	if delta == 0 {
		return
	}
	for i := range g.history {
		g.history[i].At = g.history[i].At.Add(delta)
	}
	if !g.endAt.IsZero() {
		g.endAt = g.endAt.Add(delta)
	}
}

func (g *airplayGroup) packet(pcm []byte, content int) error {
	return g.packetAt(g.sent, pcm, content)
}

func (g *airplayGroup) packetAt(first uint64, pcm []byte, content int) error {
	if g.next.IsZero() {
		g.next = time.Now()
	}
	if wait := time.Until(g.next); wait > 0 {
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-g.ctx.Done():
			timer.Stop()
			return g.ctx.Err()
		}
	}
	earliest := g.leaderDelay
	for _, m := range g.members {
		if m.jobs != nil && !m.opening {
			earliest = min(earliest, time.Duration(m.SyncDelayMS)*time.Millisecond)
		}
	}
	if shift := time.Since(g.next); shift > g.duration(int(g.latency))+g.lead+earliest {
		// 耗尽最早出声设备的缓冲后，在同一包边界更新所有映射。
		g.shiftHistory(shift)
		g.broadcast(reanchorAirPlay(shift))
		g.leader.Reanchor(shift)
		g.next = g.next.Add(shift)
	}
	p := airplay.SourcePacket{First: first, At: g.next.Add(g.lead), PCM: pcm, Content: content}
	g.started = true
	g.next = g.next.Add(g.duration(len(pcm) / (g.config.BitDepth / 4)))
	lastDelay := g.leaderDelay
	for _, m := range g.members {
		if m.jobs == nil || m.opening {
			continue
		}
		track, delay := m.track, time.Duration(m.SyncDelayMS)*time.Millisecond
		lastDelay = max(lastDelay, delay)
		if g.enqueue(m, func(ctx context.Context, s airplayGroupSender) error {
			return g.send(ctx, s, track, p, delay)
		}) && content > 0 {
			m.hasAudio = true
		}
	}
	if content > 0 {
		g.trimHistory()
		g.history = append(g.history, p)
		g.sent = first + uint64(content)
		g.endAt = p.At.Add(lastDelay + g.duration(int(g.latency)+content))
	}
	if g.recovered == nil {
		if err := g.send(g.ctx, g.leader, &g.leaderTrack, p, g.leaderDelay); err != nil {
			return err
		}
	}
	if g.firstPending {
		g.firstPending = false
		for _, m := range g.members {
			if e := m.afterStart; e != nil {
				m.afterStart = nil
				if err := g.onMember(*e, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (g *airplayGroup) drainPacket() (bool, error) {
	if len(g.tail) > 0 {
		return false, g.sendTail()
	}
	if g.recovered == nil && !time.Now().Before(g.endAt) && g.leader.PlayedFrames() >= g.sent {
		drained := true
		for _, m := range g.members {
			if m.jobs != nil && !m.opening && m.track.played.Load() < g.sent {
				drained = false
			}
		}
		if drained {
			return true, nil
		}
	}
	return false, g.packet(g.silence, 0)
}
