package devices

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/airplay"
	"github.com/qlqq/roomusic/backend/internal/devices/airplay/rtp"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

// 按接收端自己的呈现时刻消费每帧。FLUSH 丢弃尚未呈现的内容，已出声的源编号永久保留。
type timedSourceFrame struct {
	id  uint32
	due time.Time
}
type frameReceiver struct {
	*groupProbe
	rate, stride                      int
	negotiated                        uint32
	pending                           []timedSourceFrame
	heard                             []uint32
	base                              uint64
	flushCuts                         []uint64
	anchors                           []int
	controlWait, flushAck, volumeWait time.Duration
	flushReply                        time.Time
	volumeCalls                       int
	lastPCM                           []byte
	volume                            float64
}

func (p *frameReceiver) advance() {
	now := time.Now()
	for len(p.pending) > 0 && !p.pending[0].due.After(now) {
		p.heard = append(p.heard, p.pending[0].id)
		p.pending = p.pending[1:]
	}
}
func (p *frameReceiver) PlayedFrames() uint64 {
	p.advance()
	return uint64(len(p.heard)) + p.base
}
func (p *frameReceiver) FramesSent() uint64   { return p.PlayedFrames() + uint64(len(p.pending)) }
func (p *frameReceiver) GroupLatency() uint32 { return p.negotiated }
func (p *frameReceiver) SendAt(ctx context.Context, data []byte, at time.Time, content int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := p.groupProbe.SendAt(ctx, data, at, content); err != nil {
		return err
	}
	for i := 0; i < content; i++ {
		src := binary.LittleEndian.Uint32(data[i*p.stride:])
		due := at.Add(time.Second * time.Duration(int(p.latency)+i+1) / time.Duration(p.rate))
		p.pending = append(p.pending, timedSourceFrame{src, due})
	}
	p.lastPCM = append(p.lastPCM[:0], data...)
	return nil
}
func (p *frameReceiver) discardPending(frame uint64) error {
	p.advance()
	p.flushCuts = append(p.flushCuts, uint64(len(p.heard)))
	p.base = frame - uint64(len(p.heard))
	p.pending = nil
	return nil
}
func (p *frameReceiver) FlushPlayed(ctx context.Context) error {
	if len(p.pending) > 0 {
		if err := waitReceiver(ctx, time.Until(p.pending[len(p.pending)-1].due)); err != nil {
			return err
		}
	}
	if err := waitReceiver(ctx, p.flushAck); err != nil {
		return err
	}
	p.flushReply = time.Now()
	return p.discardPending(p.FramesSent())
}
func (p *frameReceiver) Reanchor(delta time.Duration) {
	p.anchors = append(p.anchors, len(p.packets))
	p.advance()
	for i := range p.pending {
		p.pending[i].due = p.pending[i].due.Add(delta)
	}
}
func (p *frameReceiver) SetVolume(ctx context.Context, volume float64, _ bool) error {
	p.volumeCalls++
	if err := waitReceiver(ctx, p.volumeWait); err != nil {
		return err
	}
	p.volume = volume
	return nil
}
func waitReceiver(ctx context.Context, delay time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(delay):
		return nil
	}
}
func (p *frameReceiver) Flush(ctx context.Context) error {
	if err := waitReceiver(ctx, p.controlWait); err != nil {
		return err
	}
	return p.discardPending(p.FramesSent())
}
func (p *frameReceiver) Resume(ctx context.Context) error {
	if err := waitReceiver(ctx, p.controlWait); err != nil {
		return err
	}
	return p.groupProbe.Resume(ctx)
}

type frameGroup struct {
	*pacerFixture
	main *frameReceiver
}

func newFrameGroup(t *testing.T, rate, bits int) *frameGroup {
	f := &frameGroup{pacerFixture: newPacerFixture(t)}
	f.g.config.SampleRate, f.g.config.BitDepth = rate, bits
	f.g.silence = make([]byte, rtp.FramesPerPacket*bits/4)
	f.main = f.receiver(f.g.latency)
	f.g.leader = f.main
	return f
}
func (f *frameGroup) receiver(latency uint32) *frameReceiver {
	return &frameReceiver{groupProbe: &groupProbe{t: f.t, latency: latency}, negotiated: latency, rate: f.g.config.SampleRate, stride: f.g.config.BitDepth / 4}
}
func (f *frameGroup) member(id string, latency uint32, delay int, handshake time.Duration, paused bool) *frameReceiver {
	f.t.Helper()
	p := f.receiver(latency)
	ctx, cancel := context.WithCancel(f.g.ctx)
	f.t.Cleanup(cancel)
	m := &airplayPeer{GroupMember: zones.GroupMember{DeviceID: id, SyncDelayMS: delay, Volume: 0.35, MaxSampleRate: f.g.config.SampleRate}, opening: true, tried: true, cancel: cancel}
	f.g.members[id] = m
	p.volume = m.Volume
	q := make(chan airplayJob, 128)
	ready := airplayMemberEvent{peer: m, jobs: q, state: "active", latency: latency, volume: m.GroupMember}
	go func() {
		if handshake > 0 {
			time.Sleep(handshake)
			ready.completed = time.Now()
			select {
			case f.g.events <- ready:
			case <-ctx.Done():
				return
			}
		}
		for {
			select {
			case <-ctx.Done():
				return
			case job := <-q:
				if err := job(ctx, p); err != nil && ctx.Err() == nil {
					f.t.Errorf("成员任务失败：%v", err)
					return
				}
			}
		}
	}()
	if handshake == 0 {
		f.check(f.g.onMember(ready, paused))
	}
	synctest.Wait()
	return p
}
func (f *frameGroup) resume() error {
	return f.g.resume(func(ctx context.Context) error { return f.main.SetVolume(ctx, 1, false) })
}
func (f *frameGroup) check(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}
func framePCM(first uint32, count, stride int) []byte {
	p := make([]byte, count*stride)
	for i := range count {
		binary.LittleEndian.PutUint32(p[i*stride:], first+uint32(i))
	}
	return p
}
func (f *frameGroup) frames(first uint32, n int) {
	f.t.Helper()
	f.check(f.g.write(framePCM(first, n, f.main.stride)))
	synctest.Wait()
}
func assertHeard(t *testing.T, p *frameReceiver, first uint32, n int) {
	t.Helper()
	p.advance()
	if len(p.heard) != n {
		t.Fatalf("已呈现 %d 帧，期望 %d，FLUSH 切点 %v", len(p.heard), n, p.flushCuts)
	}
	for i, src := range p.heard {
		if src != first+uint32(i) {
			t.Fatalf("第 %d 帧源编号 %d，期望 %d，FLUSH 切点 %v", i, src, first+uint32(i), p.flushCuts)
		}
	}
}

func TestAirPlayGroupPerDeviceReplayBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFrameGroup(t, 44100, 16)
		slow := f.member("plus", 11025, 200, 0, false)
		fast := f.member("minus", 11025, -200, 0, false)
		f.g.reconcile([]zones.GroupMember{f.g.members["plus"].GroupMember, f.g.members["minus"].GroupMember}, false)
		const n = rtp.FramesPerPacket
		for i := range 120 {
			f.frames(uint32(1+i*n), n)
		}
		// 各台旧会话已经排队相同的帧，此时播放头仍在三个不同的位置。
		if !(slow.PlayedFrames() < f.main.PlayedFrames() && f.main.PlayedFrames() < fast.PlayedFrames()) {
			t.Fatal("三台旧会话的呈现边界相同")
		}
		f.main.flushAck = 80 * time.Millisecond
		slow.flushAck = 1800 * time.Millisecond
		classic := f.member("classic", 88200, 0, 0, false)
		f.frames(1+120*n, n)
		for _, p := range []*frameReceiver{fast, f.main, slow} {
			if len(p.flushCuts) != 1 || p.flushCuts[0] != 120*n || p.packets[120].at.Before(p.flushReply) {
				t.Fatalf("FLUSH 切点 %v，应答 %v，首包 %v", p.flushCuts, p.flushReply, p.packets[120])
			}
		}
		time.Sleep(3 * time.Second)
		for _, p := range []*frameReceiver{fast, f.main, slow} {
			assertHeard(t, p, 1, 121*n)
		}
		assertHeard(t, classic, 1+120*n, n)
	})
}

func TestAirPlayGroupFallbackKeepsHealthyMemberPlaying(t *testing.T) {
	for _, tc := range []struct {
		name    string
		latency uint32
	}{{"原延迟", 11025}, {"更高延迟", 88200}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFrameGroup(t, 44100, 16)
				member := f.member("member", 11025, 0, 0, false)
				const n = rtp.FramesPerPacket
				for i := range 60 {
					f.frames(uint32(i*n+1), n)
				}
				// 包中段摘下主会话，保留在途内容，新的 NTP SETUP 在一秒后返回。
				frozen := f.main.PlayedFrames()
				if frozen%n == 0 {
					t.Fatal("失锁未落在包中段")
				}
				// 旧会话在后台播到已发内容终点，同时等待新连接。
				ready := make(chan error, 1)
				f.g.recovered = ready
				f.g.leaderTrack.played.Store(frozen)
				go func() { time.Sleep(time.Second); ready <- nil }()
				for i := 60; i < 186; i++ {
					f.frames(uint32(i*n+1), n)
				}
				if f.main.PlayedFrames() != 60*n || len(f.main.packets) != 60 || len(member.packets) != 186 || member.PlayedFrames() <= frozen {
					t.Fatalf("握手中主设备或健康成员的进度不符：%d/%d", f.main.PlayedFrames(), member.PlayedFrames())
				}
				f.frames(186*n+1, 17)
				f.main.negotiated = tc.latency
				f.check(f.g.finishRecovery(<-ready))
				if len(f.g.replay) == 0 {
					t.Fatal("回退未产生待补发的内容")
				}
				f.check(f.g.pause())
				synctest.Wait()
				if len(f.g.tail) != 17*f.main.stride {
					t.Fatal("暂停丢失或抢先发送了 17 帧尾音")
				}
				f.check(f.resume())
				for len(f.g.replay) > 0 {
					f.check(f.g.replayPacket())
					synctest.Wait()
				}
				f.check(f.g.sendTail())
				synctest.Wait()
				time.Sleep(3 * time.Second)
				assertHeard(t, f.main, 1, 186*n+17)
				assertHeard(t, member, 1, 186*n+17)
				if member.latency != tc.latency || f.main.latency != tc.latency {
					t.Fatal("回退后未同步采用协商延迟")
				}
			})
		})
	}
}

func TestAirPlayGroupResumeLatencyFloor(t *testing.T) {
	for _, scenario := range []string{"暂停中加入并移出", "暂停中加入并保留", "生效后移出"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFrameGroup(t, 44100, 16)
				member := f.member("healthy", 11025, 0, 0, false)
				f.frames(1, rtp.FramesPerPacket)
				if scenario == "生效后移出" {
					f.member("classic", 88200, 0, 0, false)
				}
				f.check(f.g.pause())
				synctest.Wait()
				if scenario != "生效后移出" {
					f.member("classic", 88200, 0, 0, true)
				}
				if scenario == "暂停中加入并保留" {
					f.check(f.g.onMember(<-f.g.events, true))
				}
				if scenario != "暂停中加入并保留" {
					f.g.reconcile([]zones.GroupMember{f.g.members["healthy"].GroupMember}, false)
				}
				f.check(f.resume())
				synctest.Wait()
				want := uint32(88200)
				flushes := 1
				if scenario == "暂停中加入并移出" {
					want = 11025
					flushes = 0
				}
				for _, p := range []*frameReceiver{f.main, member} {
					if p.latency != want || len(p.flushCuts) != flushes {
						t.Fatalf("恢复延迟 %d、FLUSH %v，期望 %d/%d", p.latency, p.flushCuts, want, flushes)
					}
				}
			})
		})
	}
}

func TestAirPlayGroupRejectsStaleMemberEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFrameGroup(t, 44100, 16)
		old := f.member("member", 11025, 0, 0, false)
		stale := f.g.members["member"]
		oldJobs := stale.jobs
		f.g.reconcile(nil, false)
		current := f.member("member", 11025, 0, 0, false)
		peer := f.g.members["member"]
		f.check(f.g.reset())
		f.check(f.g.waitReady())
		for _, e := range []airplayMemberEvent{
			{peer: stale, state: "active", jobs: oldJobs, latency: 88200},
			{peer: peer, state: "ready", jobs: peer.jobs, generation: peer.generation - 1, latency: 88200},
			{peer: peer, state: "ready", jobs: oldJobs, generation: peer.generation, latency: 88200},
		} {
			f.check(f.g.onMember(e, false))
		}
		f.frames(1, rtp.FramesPerPacket)
		if len(current.packets) != 1 || len(old.packets) != 0 || f.g.latency != 11025 {
			t.Fatalf("陈旧事件影响当前队列：新/旧包数 %d/%d，延迟 %d", len(current.packets), len(old.packets), f.g.latency)
		}
	})
}

func TestAirPlayGroupCommonStartWindow(t *testing.T) {
	for _, entry := range []string{"首次", "reset", "resume"} {
		t.Run(entry, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFrameGroup(t, 44100, 16)
				const leaderWait = 2500 * time.Millisecond
				const healthyWait = 2900 * time.Millisecond
				const lateWait = 3500 * time.Millisecond
				prefix := 0
				var healthy, late *frameReceiver
				if entry != "首次" {
					healthy = f.member("healthy", 11025, 0, 0, false)
					late = f.member("late", 11025, 0, 0, false)
					if entry == "resume" {
						prefix = 1
						f.frames(1, rtp.FramesPerPacket)
						f.check(f.g.pause())
						synctest.Wait()
						time.Sleep(11 * time.Minute)
					}
					healthy.controlWait, late.controlWait, f.main.controlWait = healthyWait, lateWait, leaderWait
					healthy.volumeWait, late.volumeWait = 600*time.Millisecond, 600*time.Millisecond
				}
				start := time.Now()
				switch entry {
				case "首次":
					f.g.startWindow()
					healthy = f.member("healthy", 11025, 0, healthyWait, false)
					late = f.member("late", 11025, 0, lateWait, false)
					time.Sleep(leaderWait)
					f.check(f.g.waitReady())
				case "resume":
					f.check(f.resume())
				case "reset":
					f.check(f.g.reset())
					f.check(f.g.waitReady())
				}
				if time.Since(start) != 3*time.Second || f.states["late"] != "waiting" || f.states["healthy"] != "active" {
					t.Fatalf("起播窗口 %v，状态 %v", time.Since(start), f.states)
				}
				// 首块 PCM 尚未到达，超时成员的握手已成功。
				time.Sleep(700 * time.Millisecond)
				f.check(f.g.onMember(<-f.g.events, false))
				if f.states["late"] != "waiting" {
					t.Fatal("晚到成员抢先收到首包")
				}
				base := uint32(prefix*rtp.FramesPerPacket + 1)
				f.frames(base, rtp.FramesPerPacket)
				if len(f.main.packets) != prefix+1 || len(healthy.packets) != prefix+1 || f.main.packets[prefix] != healthy.packets[prefix] || len(late.packets) != prefix || f.states["late"] != "active" {
					t.Fatalf("共同首包错误：%d/%d/%d，状态 %v", len(f.main.packets), len(healthy.packets), len(late.packets), f.states)
				}
				f.frames(base+rtp.FramesPerPacket, rtp.FramesPerPacket)
				if healthy.volumeCalls != 0 || late.volumeCalls != 0 {
					t.Fatal("已恢复的音量被重复设置")
				}
				if len(late.packets) != prefix+1 || late.packets[prefix] != f.main.packets[prefix+1] || late.volume != 0.35 || healthy.volume != 0.35 {
					t.Fatal("晚到设备未从后续包按原音量加入")
				}
			})
		})
	}
	for _, entry := range []string{"reset", "resume"} {
		t.Run("主设备超时_"+entry, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFrameGroup(t, 44100, 16)
				f.member("healthy", 11025, 0, 0, false)
				f.main.controlWait = 4 * time.Second
				start := time.Now()
				control := f.g.reset
				if entry == "resume" {
					control = f.resume
				}
				if err := control(); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 3*time.Second {
					t.Fatalf("主设备截止错误 %v，耗时 %v", err, time.Since(start))
				}
			})
		})
	}
}

func TestAirPlayGroupWaitForPreviousBorrow(t *testing.T) {
	for _, action := range []string{"归还", "取消新借用", "撤销租约"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				manager := &outputManager{owners: map[string]*deviceOutput{}}
				service := &Service{output: manager}
				leader := &deviceOutput{ctx: t.Context(), deviceID: "leader"}
				member := zones.GroupMember{DeviceID: "member", UDN: "airplay:02:00:00:00:00:42"}
				if err := manager.claimMember(leader, member.DeviceID, Device{UDN: member.UDN, Kind: "airplay"}); err != nil {
					t.Fatal(err)
				}
				lease, err := service.borrowMember(t.Context(), leader, member, false)
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				old := lease.borrowed
				result := make(chan error, 1)
				go func() {
					next, err := service.borrowMember(ctx, leader, member, false)
					if err == nil {
						if next != lease || next.borrowed == old {
							err = errors.New("新借用复用了旧媒体")
						}
						next.endMediaBorrow()
					}
					result <- err
				}()
				synctest.Wait()
				select {
				case err := <-result:
					t.Fatalf("旧媒体关闭前借用已返回 %v", err)
				default:
				}
				var want error
				switch action {
				case "取消新借用":
					cancel()
					want = context.Canceled
				case "撤销租约":
					lease.cancel()
					want = zones.ErrNotFound
				case "归还":
					lease.endMediaBorrow()
				}
				if err := <-result; !errors.Is(err, want) {
					t.Fatalf("等待结果 %v，期望 %v", err, want)
				}
				if action != "归还" {
					lease.endMediaBorrow()
				}
				if action != "撤销租约" && (manager.owners[member.UDN] != lease || lease.ctx.Err() != nil) {
					t.Fatal("媒体归还导致物理租约丢失")
				}
				manager.finishMembers(leader)
				synctest.Wait()
				if len(manager.owners) != 0 {
					t.Fatal("输出退出后仍占用成员")
				}
			})
		})
	}
}

func TestAirPlayGroupDrainBeforeFormatChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFrameGroup(t, 48000, 24)
		member := f.member("late", 12000, 200, 0, false)
		const n = rtp.FramesPerPacket
		f.frames(1, n+17)
		done, err := f.g.drainPacket()
		f.check(err)
		synctest.Wait()
		if done {
			t.Fatal("发送尾包前已结束排空")
		}
		for _, p := range []*frameReceiver{f.main, member} {
			if len(p.packets) != 2 || p.packets[1].content != 17 || len(p.lastPCM) != n*6 || !bytes.Equal(p.lastPCM[:17*6], framePCM(n+1, 17, 6)) || !bytes.Equal(p.lastPCM[17*6:], make([]byte, (n-17)*6)) {
				t.Fatal("实际尾包的末标记、内容长度或补零错误")
			}
		}
		// 已过最晚计划时刻，但成员发送队列尚未确认呈现。
		release := make(chan struct{})
		if !f.g.enqueue(f.g.members["late"], func(context.Context, airplayGroupSender) error {
			<-release
			return nil
		}) {
			t.Fatal("未能阻塞成员队列")
		}
		for time.Now().Before(f.g.endAt) {
			done, err = f.g.drainPacket()
			f.check(err)
			if done {
				t.Fatal("成员确认前提前排空")
			}
		}
		if f.main.PlayedFrames() != n+17 {
			t.Fatal("主设备应已播完")
		}
		done, err = f.g.drainPacket()
		f.check(err)
		if done {
			t.Fatal("未收到成员确认便允许切换格式")
		}
		close(release)
		synctest.Wait()
		done, err = f.g.drainPacket()
		f.check(err)
		if !done {
			t.Fatal("成员确认末帧后仍未完成排空")
		}
		assertHeard(t, f.main, 1, n+17)
		assertHeard(t, member, 1, n+17)
	})
}

func TestAirPlayGroupNegativeAdjustmentBeforeRebuffer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFrameGroup(t, 44100, 16)
		m := f.member("adjusted", 11025, 0, 0, false)
		const n = rtp.FramesPerPacket
		for i := range 40 {
			f.frames(uint32(i*n+1), n)
		}
		head := m.PlayedFrames()
		old := slices.Clone(m.pending)
		if head == 0 || len(old) == 0 {
			t.Fatal("调整时播放头未在内容中间")
		}
		row := f.g.members["adjusted"].GroupMember
		row.SyncDelayMS = -200
		f.g.reconcile([]zones.GroupMember{row}, false)
		synctest.Wait()
		if m.PlayedFrames() != head || !slices.Equal(old, m.pending) || len(m.anchors) != 0 || len(f.main.anchors) != 1 {
			t.Fatal("净微调为零的成员播放头或在途帧映射被改变")
		}
		f.member("classic", 88200, 0, 0, false)
		f.frames(40*n+1, n)
		time.Sleep(3 * time.Second)
		assertHeard(t, m, 1, 41*n)
		assertHeard(t, f.main, 1, 41*n)
		if got := f.main.packets[40].at.Sub(m.packets[40].at); got != 200*time.Millisecond {
			t.Fatalf("重锚后的有效微调 %v", got)
		}
	})
}

func TestAirPlayGroupDeadlineAndReadyBothReadable(t *testing.T) {
	for _, order := range []bool{false, true} {
		t.Run(fmt.Sprint(order), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFrameGroup(t, 44100, 16)
				f.g.startWindow()
				a := f.member("eligible", 11025, 0, time.Second, false)
				b := f.member("late", 11025, 0, 4*time.Second, false)
				time.Sleep(4 * time.Second)
				synctest.Wait()
				first, second := <-f.g.events, <-f.g.events
				if order {
					first, second = second, first
				}
				f.g.events <- first
				f.g.events <- second
				f.check(f.g.waitReady())
				if f.states["eligible"] != "active" || f.states["late"] != "waiting" {
					t.Fatalf("截止裁决 %v", f.states)
				}
				f.frames(1, rtp.FramesPerPacket)
				f.frames(1+rtp.FramesPerPacket, rtp.FramesPerPacket)
				if !slices.Equal(a.packets, f.main.packets) || !slices.Equal(b.packets, f.main.packets[1:]) {
					t.Fatal("截止后的握手改变了首包名单")
				}
			})
		})
	}
}

func TestAirPlayGroupCorrectsVolumeBeforeFirstPacket(t *testing.T) {
	for _, delay := range []time.Duration{400 * time.Millisecond, 1500 * time.Millisecond} {
		t.Run(delay.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFrameGroup(t, 44100, 16)
				f.g.startWindow()
				start := time.Now()
				m := f.member("member", 11025, 0, 2*time.Second, false)
				m.volumeWait = delay
				changed := f.g.members["member"].GroupMember
				changed.Volume = 0.75
				f.g.reconcile([]zones.GroupMember{changed}, false)
				f.check(f.g.waitReady())
				if since := time.Since(start); since != min(3*time.Second, 2*time.Second+delay) {
					t.Fatalf("音量设置尚未确定时返回，耗时 %v", since)
				}
				f.frames(1, rtp.FramesPerPacket)
				if delay > time.Second {
					if len(m.packets) != 0 || f.states["member"] != "waiting" {
						t.Fatal("音量设置未完成便收到了首包")
					}
					f.check(f.g.onMember(<-f.g.events, false))
				} else if !slices.Equal(m.packets, f.main.packets) {
					t.Fatal("及时就绪的成员未共用首包")
				}
				f.frames(1+rtp.FramesPerPacket, rtp.FramesPerPacket)
				if m.volume != 0.75 || m.volumeCalls != 1 || m.packets[len(m.packets)-1] != f.main.packets[1] {
					t.Fatalf("最终音量 %v、设置次数 %d", m.volume, m.volumeCalls)
				}
			})
		})
	}
}

func TestAirPlayGroupResumeFlushWithinOriginalWindow(t *testing.T) {
	for _, ack := range []time.Duration{200 * time.Millisecond, 600 * time.Millisecond} {
		t.Run(ack.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFrameGroup(t, 44100, 16)
				f.member("healthy", 11025, 0, 0, false)
				f.frames(1, rtp.FramesPerPacket)
				f.check(f.g.pause())
				synctest.Wait()
				f.member("classic", 88200, 0, 0, true)
				f.check(f.g.onMember(<-f.g.events, true))
				f.main.controlWait = 2500 * time.Millisecond
				f.main.flushAck = ack
				start := time.Now()
				err := f.resume()
				if ack > 500*time.Millisecond {
					if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 3*time.Second {
						t.Fatalf("升延迟耗尽原窗口：%v，耗时 %v", err, time.Since(start))
					}
				} else {
					f.check(err)
					if time.Since(start) != f.main.controlWait+ack || f.main.latency != 88200 {
						t.Fatal("截止前 FLUSH 应答未完成升延迟")
					}
				}
			})
		})
	}
}

func TestAirPlayGroupPacerOnRTP(t *testing.T) {
	for _, late := range []time.Duration{40 * time.Millisecond, 400 * time.Millisecond} {
		t.Run(late.String(), func(t *testing.T) {
			var senders []*airplay.Sender
			var streams []nativeAudioStream
			for range 3 {
				receiver := newFallbackReceiver(t, nil)
				s, err := airplay.OpenSender(t.Context(), airplay.Device{Info: airplay.Info{AirPlayAddress: receiver.address}}, airplay.SenderConfig{SampleRate: 44100, BitDepth: 16, GroupMember: true})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { s.Close() })
				senders = append(senders, s)
				streams = append(streams, <-receiver.streams)
			}
			const n = rtp.FramesPerPacket
			var first, second time.Time
			synctest.Test(t, func(t *testing.T) {
				f := newPacerFixture(t)
				g := f.g
				g.attachLeader(senders[0])
				join := func(id string, s *airplay.Sender, offset int) {
					ctx, cancel := context.WithCancel(t.Context())
					t.Cleanup(cancel)
					row := zones.GroupMember{DeviceID: id, SyncDelayMS: offset, Fixed: true}
					m := &airplayPeer{GroupMember: row, cancel: cancel, opening: true}
					jobs := make(chan airplayJob, 8)
					g.members[id] = m
					go func() {
						for {
							select {
							case <-ctx.Done():
								return
							case job := <-jobs:
								if err := job(ctx, s); err != nil {
									t.Errorf("成员发送：%v", err)
									return
								}
							}
						}
					}()
					if err := g.onMember(airplayMemberEvent{peer: m, jobs: jobs, volume: row, latency: s.GroupLatency(), state: "active"}, false); err != nil {
						t.Fatal(err)
					}
				}
				join("offset", senders[1], 200)
				first = time.Now()
				f.write(1)
				second = g.next
				time.Sleep(time.Until(second) + late)
				join("new", senders[2], 0)
				f.write(2)
				if late > 250*time.Millisecond {
					second = second.Add(late)
					time.Sleep(70 * time.Millisecond)
					if played := senders[1].PlayedFrames(); played != 0 {
						t.Fatalf("正微调成员的首包未随新锚点后移，已播 %d 帧", played)
					}
				}
			})
			for i, stream := range streams {
				delay := time.Duration(0)
				if i == 1 {
					delay = 200 * time.Millisecond
				}
				var previous uint32
				if i != 2 {
					previous = expectTimedRTP(t, stream, first.Add(delay), true)
				}
				wantAnchor := late > 250*time.Millisecond || i == 2
				stamp := expectTimedRTP(t, stream, second.Add(delay), wantAnchor)
				if i != 2 && stamp != previous+n {
					t.Fatalf("设备 %d 重锚时改变了 RTP 内容位置", i)
				}
			}
		})
	}
}

func expectTimedRTP(t *testing.T, stream nativeAudioStream, at time.Time, wantAnchor bool) uint32 {
	t.Helper()
	stream.socket.SetReadDeadline(time.Now().Add(time.Second))
	var buf [4096]byte
	var syncStamp uint32
	anchored := false
	for {
		n, _, err := stream.socket.ReadFromUDP(buf[:])
		if err != nil {
			t.Fatal(err)
		}
		switch buf[1] & 0x7f {
		case 84:
			if n != 20 {
				t.Fatalf("NTP 控制包长度 %d", n)
			}
			want := uint64(at.Unix()+2208988800)<<32 | uint64(at.Nanosecond())<<32/1_000_000_000
			if got := binary.BigEndian.Uint64(buf[8:16]); got != want {
				t.Fatalf("NTP 锚点 %x，期望 %x", got, want)
			}
			syncStamp = binary.BigEndian.Uint32(buf[16:20])
			anchored = true
		case 96:
			stamp := binary.BigEndian.Uint32(buf[4:8])
			if anchored != wantAnchor || (buf[1]&0x80 != 0) != wantAnchor || anchored && syncStamp != stamp {
				t.Fatalf("RTP 帧 %d 锚点=%t，期望 %t", stamp, anchored, wantAnchor)
			}
			return stamp
		}
	}
}
