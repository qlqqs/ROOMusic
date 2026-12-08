package devices

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/airplay"
	"github.com/qlqq/roomusic/backend/internal/devices/airplay/rtp"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

type recordedGroupPacket struct {
	at      time.Time
	tag     byte
	content int
}

type groupProbe struct {
	t       *testing.T
	latency uint32
	paused  bool
	flushes int
	played  uint64
	packets []recordedGroupPacket
}

func (p *groupProbe) SendAt(_ context.Context, data []byte, at time.Time, content int) error {
	if p.paused {
		p.t.Error("暂停时收到数据")
	}
	p.packets = append(p.packets, recordedGroupPacket{at, data[0], content})
	return nil
}

func (p *groupProbe) GroupLatency() uint32                           { return p.latency }
func (p *groupProbe) SetLatency(n uint32)                            { p.latency = n }
func (p *groupProbe) Reanchor(time.Duration)                         {}
func (p *groupProbe) SetVolume(context.Context, float64, bool) error { return nil }
func (p *groupProbe) Pause(context.Context) error                    { p.paused = true; return nil }
func (p *groupProbe) Resume(context.Context) error                   { p.paused = false; return nil }
func (p *groupProbe) Flush(context.Context) error {
	p.flushes++
	p.packets = nil
	return nil
}
func (p *groupProbe) FlushPlayed(context.Context) error {
	p.flushes++
	p.played = p.FramesSent()
	return nil
}
func (p *groupProbe) PlayedFrames() uint64 { return p.played }
func (p *groupProbe) FramesSent() uint64   { return uint64(len(p.packets) * rtp.FramesPerPacket) }

type pacerFixture struct {
	t      *testing.T
	g      *airplayGroup
	leader *groupProbe
	states map[string]string
}

func newPacerFixture(t *testing.T) *pacerFixture {
	t.Helper()
	f := &pacerFixture{t: t, leader: &groupProbe{t: t, latency: 11025}, states: map[string]string{}}
	f.g = &airplayGroup{
		ctx: t.Context(), config: airplay.SenderConfig{SampleRate: 44100, BitDepth: 16},
		events: make(chan airplayMemberEvent, 8), leader: f.leader, leaderID: "leader", members: map[string]*airplayPeer{},
		latency: 11025, silence: make([]byte, rtp.FramesPerPacket*4),
		report: func(m *airplayPeer, state string) {
			f.states[m.DeviceID] = state
		},
	}
	return f
}

func (f *pacerFixture) join(id string, latency uint32, delay int, stalled bool) *groupProbe {
	f.t.Helper()
	ctx, cancel := context.WithCancel(f.g.ctx)
	f.t.Cleanup(cancel)
	peer := &airplayPeer{GroupMember: zones.GroupMember{DeviceID: id, SyncDelayMS: delay, Fixed: true}, cancel: cancel, opening: true}
	f.g.members[id] = peer
	probe := &groupProbe{t: f.t, latency: latency}
	queue := make(chan airplayJob, 4)
	if !stalled {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case job := <-queue:
					if err := job(ctx, probe); err != nil {
						f.t.Errorf("成员任务：%v", err)
						return
					}
				}
			}
		}()
	}
	if err := f.g.onMember(airplayMemberEvent{peer: peer, state: "active", latency: latency, jobs: queue}, false); err != nil {
		f.t.Fatal(err)
	}
	synctest.Wait()
	return probe
}

func (f *pacerFixture) write(tag byte) {
	f.t.Helper()
	packet := make([]byte, len(f.g.silence))
	packet[0] = tag
	if err := f.g.write(packet); err != nil {
		f.t.Fatal(err)
	}
	synctest.Wait()
}

func TestAirPlayGroupReanchorAndMidstreamJoin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newPacerFixture(t)
		member := f.join("airplay2", 11025, 0, false)
		f.write(1)
		f.write(2)
		before := slices.Clone(member.packets)
		if len(before) != 2 || member.latency != 11025 || !slices.Equal(before, f.leader.packets) {
			t.Fatalf("低延迟组起播：%v / %v", before, f.leader.packets)
		}
		classic := f.join("classic", 88200, 12, false)
		if classic.latency != 88200 || member.latency != 88200 || f.leader.latency != 88200 || member.flushes != 1 || f.leader.flushes != 1 {
			t.Fatal("加入 classic 后既有成员未按统一延迟重新定锚")
		}
		if !slices.Equal(f.leader.packets, before) || !slices.Equal(member.packets, before) || len(classic.packets) != 0 {
			t.Fatal("重新定锚未保留在途音频，或新成员收到了历史音频")
		}
		f.write(3)
		if len(f.leader.packets) != 3 || len(classic.packets) != 1 {
			t.Fatalf("第三包：主设备共 %d 包，中途加入者共 %d 包", len(f.leader.packets), len(classic.packets))
		}
		third := f.leader.packets[2]
		if !slices.Equal(member.packets, f.leader.packets) || third.tag != 3 || classic.packets[0] != (recordedGroupPacket{third.at.Add(12 * time.Millisecond), 3, rtp.FramesPerPacket}) {
			t.Fatalf("中途加入/微调：%v 对 %v", classic.packets, third)
		}
	})
}

func TestAirPlayGroupPauseResumeAndSlowMember(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newPacerFixture(t)
		member := f.join("normal", 11025, 0, false)
		f.join("slow", 11025, 0, true)
		start := time.Now()
		for tag := byte(1); tag <= 8; tag++ {
			f.write(tag)
		}
		period := time.Second * rtp.FramesPerPacket / 44100
		if time.Since(start) != 7*period || f.states["slow"] != "dropped" || f.states["normal"] != "active" || len(f.leader.packets) != 8 || !slices.Equal(f.leader.packets, member.packets) {
			t.Fatalf("慢成员阻塞或丢失主时间线，状态 %v，包数 %d", f.states, len(f.leader.packets))
		}
		if err := f.g.pause(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if !f.leader.paused || !member.paused {
			t.Fatal("部分成员仍在播放")
		}
		time.Sleep(time.Second)
		now := time.Now()
		if err := f.g.resume(func(context.Context) error { return nil }); err != nil {
			t.Fatal(err)
		}
		f.write(9)
		if len(f.leader.packets) != 9 || len(member.packets) != 9 {
			t.Fatalf("继续后包数：主设备 %d，成员 %d", len(f.leader.packets), len(member.packets))
		}
		if last := f.leader.packets[8]; last.at != now || member.packets[8] != last || last.tag != 9 {
			t.Fatalf("继续起点：主设备 %+v，成员 %+v", last, member.packets[8])
		}
	})
}
