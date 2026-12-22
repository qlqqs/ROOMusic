package devices

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/airplay"
	"github.com/qlqq/roomusic/backend/internal/devices/airplay/rtp"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

// 所有成员状态和时间线只由输出事件循环修改。每次握手有自己的发送队列，重连不重放旧包。
type airplayGroup struct {
	sonosReceiver     func(context.Context, Device) (airplay.Device, error)
	logger            *slog.Logger
	leader            airplayGroupSender
	leaderID          string
	config            airplay.SenderConfig
	borrow            func(context.Context, zones.GroupMember) (*deviceOutput, error)
	report            func(*airplayPeer, string)
	ctx               context.Context
	stop              context.CancelFunc
	workers           sync.WaitGroup
	members           map[string]*airplayPeer
	events            chan airplayMemberEvent
	publish           chan airplayState
	states            []airplayState
	latency           uint32
	leaderDelay, lead time.Duration
	next, endAt       time.Time
	tail, silence     []byte
	started           bool

	deadline     time.Time
	leaderTrack  airplayTrack
	firstPending bool
	recovered    <-chan error
	replay       []airplay.SourcePacket
	history      []airplay.SourcePacket
	sent         uint64
}

type airplayGroupSender interface {
	SendAt(context.Context, []byte, time.Time, int) error
	GroupLatency() uint32
	SetLatency(uint32)
	Reanchor(time.Duration)
	SetVolume(context.Context, float64, bool) error
	Pause(context.Context) error
	Resume(context.Context) error
	Flush(context.Context) error
	FlushPlayed(context.Context) error
	PlayedFrames() uint64
	FramesSent() uint64
}

type airplayJob func(context.Context, airplayGroupSender) error

type airplayPeer struct {
	zones.GroupMember
	controlEpoch atomic.Uint64
	cancel       context.CancelFunc
	jobs         chan airplayJob
	latency      uint32
	opening      bool
	hasAudio     bool
	tried        bool
	track        *airplayTrack
	waiting      bool
	afterStart   *airplayMemberEvent
	generation   int
}

type airplayState struct {
	id, state string
	epoch     uint64
}

type airplayMemberEvent struct {
	epoch      uint64
	err        error
	volume     zones.GroupMember
	peer       *airplayPeer
	jobs       chan airplayJob
	latency    uint32
	state      string
	generation int
	completed  time.Time
}

const airplayStartWindow = 3 * time.Second

func newAirPlayGroup(p *airplayOutput, rate, bits int) *airplayGroup {
	ctx, cancel := context.WithCancel(p.runContext())
	g := &airplayGroup{
		ctx: ctx, stop: cancel, leaderID: p.deviceID, config: p.senderConfig(rate, bits), logger: p.manager.logger,
		borrow: p.borrow, sonosReceiver: p.sonosReceiver, publish: make(chan airplayState),
		members: make(map[string]*airplayPeer), events: make(chan airplayMemberEvent, 8),
		silence: make([]byte, rtp.FramesPerPacket*bits/4),
	}
	g.report = func(m *airplayPeer, state string) {
		g.states = append(g.states, airplayState{m.DeviceID, state, m.Epoch})
	}
	g.workers.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case change := <-g.publish:
				err := p.manager.zones.ReportGroupMemberAt(ctx, p.actor.ID, p.sessionID, change.id, change.state, change.epoch)
				if err != nil && !errors.Is(err, zones.ErrNotFound) && !errors.Is(err, zones.ErrGroupChanged) {
					select {
					case g.events <- airplayMemberEvent{err: err}:
					case <-ctx.Done():
					}
					return
				}
			}
		}
	})
	return g
}

func (g *airplayGroup) attachLeader(s *airplay.Sender) {
	g.leader = s
	g.tail, g.next, g.history, g.latency = s.BeginGroup()
	g.started = !g.next.IsZero()
	g.sent = s.FramesSent()
	g.leaderTrack.last = g.sent
	g.leaderTrack.played.Store(s.PlayedFrames())
}

func (g *airplayGroup) close() {
	g.stop()
	g.workers.Wait()
	if g.recovered != nil {
		<-g.recovered
		g.recovered = nil
	}
}

func (g *airplayGroup) startWindow() {
	if g.deadline.IsZero() {
		g.deadline = time.Now().Add(airplayStartWindow)
		g.firstPending = true
		for _, m := range g.members {
			m.waiting = false
		}
	}
}

func (g *airplayGroup) waitReady() error {
	if g.deadline.IsZero() {
		return nil
	}
	defer func() { g.deadline = time.Time{} }()
	for _, m := range g.members {
		if e := m.afterStart; e != nil {
			m.afterStart = nil
			if err := g.onMember(*e, false); err != nil {
				return err
			}
		}
	}
	ctx, cancel := context.WithDeadline(g.ctx, g.deadline)
	defer cancel()
window:
	for {
		if frames := g.readyLatency(); g.recovered == nil && frames > g.latency {
			if err := g.rebuffer(ctx, frames, false); err != nil {
				return err
			}
		}
		pending := g.recovered != nil
		for _, m := range g.members {
			pending = pending || m.opening && m.afterStart == nil
		}
		if !pending {
			break
		}
		// 到期后也先取尽已经投递的结果，再冻结首包名单。
		var e airplayMemberEvent
		select {
		case e = <-g.events:
		case <-ctx.Done():
			select {
			case e = <-g.events:
			default:
				if g.recovered != nil || g.ctx.Err() != nil {
					return ctx.Err()
				}
				break window
			}
		case err := <-g.recovered:
			if err := g.finishRecovery(err); err != nil {
				return err
			}
			continue
		}
		if err := g.onMember(e, false); err != nil {
			return err
		}
	}
	for _, m := range g.members {
		if m.opening {
			g.waitMember(m)
		}
	}
	return nil
}

func (g *airplayGroup) readyLatency() uint32 {
	latency := g.leader.GroupLatency()
	for _, m := range g.members {
		if m.jobs != nil && !m.opening {
			latency = max(latency, m.latency)
		}
	}
	return latency
}

// 已连接的设备也要确认本次 FLUSH 或继续操作完成，才可收到新的共同首帧。
func (g *airplayGroup) prepareMembers(job airplayJob) {
	for _, m := range g.members {
		if m.jobs == nil {
			continue
		}
		g.prepare(m, job)
	}
}

func (g *airplayGroup) prepare(m *airplayPeer, job airplayJob) {
	m.opening, m.afterStart = true, nil
	m.generation++
	generation, jobs, epoch := m.generation, m.jobs, m.Epoch
	g.enqueue(m, func(ctx context.Context, s airplayGroupSender) error {
		if err := job(ctx, s); err != nil {
			return err
		}
		select {
		case g.events <- airplayMemberEvent{peer: m, epoch: epoch, jobs: jobs, latency: s.GroupLatency(), state: "ready", generation: generation, completed: time.Now()}:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	})
}

func (g *airplayGroup) reset() error {
	g.startWindow()
	g.tail, g.history, g.replay = nil, nil, nil
	g.next, g.endAt = time.Time{}, time.Time{}
	g.started = false
	g.lead = 0
	// 新曲允许降低延迟，继续播放则保留已经实施的下限。
	if floor := g.leader.GroupLatency(); floor != 0 {
		g.latency = floor
	}
	// 跳曲以主设备已发内容终点作为新流原点。
	g.sent = g.leader.FramesSent()
	g.leaderTrack.reset(g.sent)
	for _, m := range g.members {
		if m.jobs != nil {
			track, first := m.track, g.sent
			g.enqueue(m, func(context.Context, airplayGroupSender) error { track.reset(first); return nil })
		}
	}
	g.prepareMembers(func(ctx context.Context, s airplayGroupSender) error { return s.Flush(ctx) })
	ctx, cancel := context.WithDeadline(g.ctx, g.deadline)
	defer cancel()
	if err := g.leader.Flush(ctx); err != nil {
		return err
	}
	g.leader.SetLatency(g.latency)
	return nil
}

func (g *airplayGroup) pause() error {
	if err := g.sendTail(); err != nil {
		return err
	}
	g.broadcast(func(ctx context.Context, s airplayGroupSender) error { return s.Pause(ctx) })
	return g.leader.Pause(g.ctx)
}

func (g *airplayGroup) resume(applyVolume func(context.Context) error) error {
	g.startWindow()
	g.prepareMembers(func(ctx context.Context, s airplayGroupSender) error { return s.Resume(ctx) })
	ctx, cancel := context.WithDeadline(g.ctx, g.deadline)
	defer cancel()
	if err := g.leader.Resume(ctx); err != nil {
		return err
	}
	g.next = time.Time{}
	if err := applyVolume(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return g.waitReady()
}
