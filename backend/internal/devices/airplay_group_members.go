package devices

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/airplay"
	"github.com/qlqq/roomusic/backend/internal/devices/airplay/rtp"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

func (g *airplayGroup) detach(m *airplayPeer) {
	if m.cancel != nil {
		m.cancel()
	}
	m.jobs, m.cancel, m.opening = nil, nil, false
}

func (g *airplayGroup) enqueue(m *airplayPeer, job airplayJob) bool {
	if m.jobs == nil {
		return false
	}
	select {
	case m.jobs <- job:
		return true
	default:
		g.detach(m)
		g.report(m, "dropped")
		return false
	}
}

func (g *airplayGroup) broadcast(job airplayJob) {
	for _, m := range g.members {
		g.enqueue(m, job)
	}
}

// memberVolume 与主输出用同一判断：成员拒绝调音量只记日志，不让它掉出组。
func (g *airplayGroup) memberVolume(m zones.GroupMember) airplayJob {
	return func(ctx context.Context, s airplayGroupSender) error {
		if err := s.SetVolume(ctx, m.Volume, m.Muted); err != nil && !airplay.VolumeRejected(g.logger, m.UDN, err) {
			return err
		}
		return nil
	}
}

func (g *airplayGroup) reconcile(roster []zones.GroupMember, newStream bool) {
	present := make(map[string]bool, len(roster))
	oldLeaderDelay, oldLead := g.leaderDelay, g.lead
	// 先确定本次完整名单的共同提前量，再按每台设备的净变化更新一次映射。
	for _, row := range roster {
		m := g.members[row.DeviceID]
		if row.DeviceID == g.leaderID || row.State != "offline" && row.State != "busy" &&
			row.MaxSampleRate >= g.config.SampleRate && (m == nil || m.cancel != nil || !m.tried || newStream) {
			g.lead = max(g.lead, -time.Duration(row.SyncDelayMS)*time.Millisecond)
		}
	}
	commonShift := g.lead - oldLead
	g.shiftHistory(commonShift)
	for _, row := range roster {
		if row.DeviceID == g.leaderID {
			g.leaderDelay = time.Duration(row.SyncDelayMS) * time.Millisecond
			continue
		}
		present[row.DeviceID] = true
		m := g.members[row.DeviceID]
		if m != nil && m.opening && m.Epoch != row.Epoch {
			g.detach(m)
			m = nil
		}
		if m == nil {
			m = &airplayPeer{GroupMember: row}
			g.members[row.DeviceID] = m
		}
		previous := m.GroupMember
		m.GroupMember = row
		m.controlEpoch.Store(row.Epoch)
		if row.State == "offline" || row.State == "busy" {
			g.detach(m)
			m.tried = true
			continue
		}
		shift := commonShift + time.Duration(row.SyncDelayMS-previous.SyncDelayMS)*time.Millisecond
		if shift != 0 && m.jobs != nil {
			g.enqueue(m, reanchorAirPlay(shift))
		}
		if newStream && m.cancel == nil {
			m.tried = false
		}
		if !m.tried {
			m.tried = true
			if row.MaxSampleRate < g.config.SampleRate {
				g.report(m, "waiting")
				continue
			}
			// 启动与中途加入共用占用检查。握手和 PTP 等待只占用此成员的协程。
			ctx, cancel := context.WithCancel(g.ctx)
			// 重试使用新对象，丢弃上次握手已经投递的事件。
			m = &airplayPeer{GroupMember: row, opening: true, tried: true, cancel: cancel}
			g.members[row.DeviceID] = m
			m.controlEpoch.Store(row.Epoch)
			cfg := g.config
			g.workers.Go(func() { g.runMember(ctx, m, row, cfg) })
		} else if !row.Fixed && !row.VolumeDisplayOnly && (previous.VolumeDisplayOnly || previous.Volume != row.Volume || previous.Muted != row.Muted) {
			job := g.memberVolume(row)
			if m.jobs != nil && m.opening {
				g.prepare(m, job)
			} else {
				g.enqueue(m, job)
			}
		}
	}
	if shift := commonShift + g.leaderDelay - oldLeaderDelay; g.leader != nil && shift != 0 {
		g.leader.Reanchor(shift)
	}
	for id, m := range g.members {
		if !present[id] {
			g.detach(m)
			delete(g.members, id)
		}
	}
}

func reanchorAirPlay(shift time.Duration) airplayJob {
	return func(_ context.Context, s airplayGroupSender) error { s.Reanchor(shift); return nil }
}

func (g *airplayGroup) runMember(ctx context.Context, m *airplayPeer, row zones.GroupMember, cfg airplay.SenderConfig) {
	epoch := row.Epoch
	notify := func(event airplayMemberEvent) bool {
		event.epoch = epoch
		event.peer = m
		select {
		case g.events <- event:
			return true
		case <-ctx.Done():
			return false
		}
	}
	lease, err := g.borrow(ctx, row)
	if err != nil {
		state := "dropped"
		var busy *zones.DeviceBusyError
		switch {
		case errors.As(err, &busy):
			state = "busy"
		case errors.Is(err, zones.ErrNotFound):
			state = "offline"
		}
		notify(airplayMemberEvent{state: state})
		return
	}

	run, cancel := context.WithCancel(ctx)
	defer cancel()
	unwatch := context.AfterFunc(lease.ctx, cancel)
	defer unwatch()
	var receiver airplay.Device
	if lease.device.Kind == "sonos" {
		receiver, err = g.sonosReceiver(run, lease.device)
		if err != nil {
			lease.endMediaBorrow()
			state := "dropped"
			if errors.Is(err, zones.ErrNotFound) {
				state = "offline"
			}
			notify(airplayMemberEvent{state: state})
			return
		}
	} else {
		receiver = airplayReceiver(lease.device)
	}
	cfg.RequiredPTP = receiver.PTPRequired
	cfg.GroupMember = true
	for run.Err() == nil {
		epoch = m.controlEpoch.Load()
		var sender *airplay.Sender
		sender, err = airplay.OpenSender(run, receiver, cfg)
		if err != nil {
			break
		}
		if !row.Fixed && !row.VolumeDisplayOnly {
			if err = g.memberVolume(row)(run, sender); err != nil {
				sender.Close()
				break
			}
		}
		latency := sender.GroupLatency()
		jobs := make(chan airplayJob, (cfg.SampleRate+rtp.FramesPerPacket-1)/rtp.FramesPerPacket)
		select {
		case g.events <- airplayMemberEvent{peer: m, epoch: epoch, state: "active", volume: row, jobs: jobs, latency: latency, completed: time.Now()}:
			err = serveAirPlayPeer(run, sender, jobs)
			epoch = m.controlEpoch.Load()
		case <-run.Done():
			err = run.Err()
		}
		sender.Close()
		if !errors.Is(err, airplay.ErrGroupClockLost) {
			break
		}
		if !notify(airplayMemberEvent{state: "joining"}) {
			break
		}
		cfg.PTP = nil
	}
	// 结束媒体借用后租约仍归主输出；连接掉线、接管和移出会取消租约。
	cancel()
	if ctx.Err() == nil && connectionLost(err) {
		lease.cancel()
	}
	lease.endMediaBorrow()
	notify(airplayMemberEvent{state: "dropped"})
}

func serveAirPlayPeer(ctx context.Context, s *airplay.Sender, jobs <-chan airplayJob) error {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.Done():
			if err := s.Err(); err != nil {
				return err
			}
			return io.EOF
		case job := <-jobs:
			if err := job(ctx, s); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

func (g *airplayGroup) waitMember(m *airplayPeer) {
	if !m.waiting {
		m.waiting = true
		g.report(m, "waiting")
	}
}

func (g *airplayGroup) onMember(e airplayMemberEvent, paused bool) error {
	if e.err != nil {
		return e.err
	}
	m := e.peer
	if g.members[m.DeviceID] != m || m.cancel == nil {
		return nil
	}
	if e.epoch != m.Epoch {
		g.detach(m)
		m.tried = false
		return nil
	}
	switch e.state {
	case "active", "ready":
		if e.state == "ready" && (e.jobs != m.jobs || e.generation != m.generation) {
			return nil
		}
		if g.firstPending && (g.deadline.IsZero() || e.completed.After(g.deadline)) {
			m.afterStart = &e
			if g.deadline.IsZero() {
				g.waitMember(m)
			}
			return nil
		}
		if e.state == "active" || m.waiting {
			m.hasAudio = false
			m.track = &airplayTrack{}
			m.track.reset(g.sent)
		}
		m.jobs, m.latency = e.jobs, e.latency
		m.opening, m.waiting = false, false
		if e.state == "active" {
			volumeChanged := !m.Fixed && !m.VolumeDisplayOnly &&
				(e.volume.Fixed || e.volume.VolumeDisplayOnly || e.volume.Volume != m.Volume || e.volume.Muted != m.Muted)
			if volumeChanged || paused {
				row := m.GroupMember
				g.prepare(m, func(ctx context.Context, s airplayGroupSender) error {
					if volumeChanged {
						if err := g.memberVolume(row)(ctx, s); err != nil {
							return err
						}
					}
					if paused {
						return s.Pause(ctx)
					}
					return nil
				})
				return nil
			}
		}
		if !paused && g.deadline.IsZero() && g.recovered == nil && e.latency > g.latency {
			g.startWindow()
			if err := g.waitReady(); err != nil {
				return err
			}
			if m.waiting || m.cancel == nil {
				return nil
			}
		}
		latency := g.latency
		if !g.enqueue(m, func(_ context.Context, s airplayGroupSender) error {
			s.SetLatency(latency)
			return nil
		}) {
			return nil
		}
		e.state = "active"
	case "joining":
		m.jobs, m.afterStart, m.opening = nil, nil, true
	default:
		g.detach(m)
	}
	g.report(m, e.state)
	return nil
}
