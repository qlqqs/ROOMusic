package devices

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/airplay"
	"github.com/qlqq/roomusic/backend/internal/devices/airplay/rtp"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/zones"
	"github.com/qlqq/roomusic/backend/internal/zones/zonestest"
	"golang.org/x/crypto/chacha20poly1305"
)

// 合成一个空播放区和一条目录摘要。输出使用真实的单次读取句柄，存储写入仅确认行数。
type handoffStore struct{ track string }

func (d *handoffStore) Driver() driver.Driver                        { return d }
func (d *handoffStore) Open(string) (driver.Conn, error)             { return d, nil }
func (d *handoffStore) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *handoffStore) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("夹具不使用预编译语句")
}
func (d *handoffStore) Begin() (driver.Tx, error)                                    { return d, nil }
func (d *handoffStore) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) { return d, nil }
func (d *handoffStore) Commit() error                                                { return nil }
func (d *handoffStore) Rollback() error                                              { return nil }
func (d *handoffStore) Close() error                                                 { return nil }
func (d *handoffStore) CheckNamedValue(*driver.NamedValue) error                     { return nil }
func (d *handoffStore) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(1), nil
}

type handoffRows struct {
	values   []driver.Value
	consumed bool
}

func (r *handoffRows) Columns() []string { return make([]string, len(r.values)) }
func (r *handoffRows) Close() error      { return nil }
func (r *handoffRows) Next(dst []driver.Value) error {
	if r.values == nil || r.consumed {
		return io.EOF
	}
	copy(dst, r.values)
	r.consumed = true
	return nil
}
func (d *handoffStore) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.Contains(q, "WITH selected_tracks AS MATERIALIZED"):
		return &handoffRows{values: []driver.Value{
			d.track, "合成录音", "演奏者", true, 2.0, "file", "flac", 24, 48000, 2, nil,
			d.track, "合成发行", "合成发行", nil, nil, "演奏者", nil, nil, nil, nil, "[]", 1, 1, 0, nil, nil, nil, nil, "[]", "[]",
			d.track, "[]", nil,
		}}, nil
	// 播放区按目录读取修订号复用曲目摘要；夹具的目录不变，修订号固定。
	case strings.Contains(q, "FROM catalog_read_versions"):
		return &handoffRows{values: []driver.Value{int64(1)}}, nil
	case strings.Contains(q, "SELECT id FROM playback_zones"):
		return &handoffRows{values: []driver.Value{args[1].Value}}, nil
	case strings.Contains(q, "FROM playback_"):
		return &handoffRows{}, nil
	default:
		return nil, fmt.Errorf("未期望的夹具查询：%s", q)
	}
}

type handoffRenderer struct {
	*zonestest.Renderer
	rate, bits int
	pcm        []byte
	opens      int
}
type handoffSession struct {
	zones.RenderSession
	format zones.StreamFormat
	pcm    []byte
	opens  *int
}

func (s *handoffSession) Format() zones.StreamFormat { return s.format }
func (s *handoffSession) Body() io.Reader {
	(*s.opens)++
	return bytes.NewReader(s.pcm)
}
func (s *handoffSession) Observe(zones.PlayheadSample) {}
func (r *handoffRenderer) Open(ctx context.Context, spec zones.RenderSpec) (zones.RenderSession, error) {
	s, err := r.Renderer.Open(ctx, spec)
	if err != nil {
		return nil, err
	}
	return &handoffSession{s, zones.StreamFormat{Codec: "alac", BitDepth: r.bits, SampleRate: r.rate, Channels: 2}, r.pcm, &r.opens}, nil
}

// 完成一次排空后，每次重新检查主设备播放头都表明排空定时器被再次唤醒。
type drainProbe struct {
	airplayGroupSender
	checks int
}

func (d *drainProbe) PlayedFrames() uint64 {
	d.checks++
	return d.airplayGroupSender.PlayedFrames()
}
func checkAirPlayDrainSleeps(t *testing.T, p *airplayOutput) {
	t.Helper()
	if p.group == nil {
		return
	}
	probe := &drainProbe{airplayGroupSender: p.group.leader}
	p.group.leader = probe
	defer func() { p.group.leader = probe.airplayGroupSender }()
	stop := errors.New("结束排空观测")
	original := p.ctx
	ctx, cancel := context.WithCancel(original)
	p.ctx = ctx
	defer func() { cancel(); p.ctx = original }()
	done := make(chan error, 1)
	go func() { done <- p.serve(zones.NewHub().Subscribe("drain")) }()
	// 约十个包周期内没有新状态；随后以成员事件唤醒同一输出循环。
	timer := time.AfterFunc(80*time.Millisecond, func() {
		select {
		case p.group.events <- airplayMemberEvent{err: stop}:
		case <-ctx.Done():
		}
	})
	defer timer.Stop()
	select {
	case err := <-done:
		if !errors.Is(err, stop) {
			t.Fatalf("输出提前退出 %v", err)
		}
	case <-time.After(time.Second):
		cancel()
		<-done
		t.Fatal("排空后输出未响应事件")
	}
	if probe.checks != 0 {
		t.Fatalf("等待新流期间再度查询播放头 %d 次", probe.checks)
	}
}

func (s nativeAudioStream) expectPCM(t *testing.T, pcm []byte, bits int) {
	t.Helper()
	expected, err := rtp.ALAC(pcm, bits)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := chacha20poly1305.New(s.key)
	if err != nil {
		t.Fatal(err)
	}
	s.socket.SetReadDeadline(time.Now().Add(time.Second))
	var buf [4096]byte
	for {
		n, _, err := s.socket.ReadFromUDP(buf[:])
		if err != nil {
			t.Fatal(err)
		}
		if n < 20 || buf[1]&0x7f != 96 {
			continue
		}
		var nonce [12]byte
		copy(nonce[4:], buf[n-8:n])
		got, err := aead.Open(nil, nonce[:], buf[12:n-8], buf[4:12])
		if err != nil || !bytes.Equal(got, expected) {
			t.Fatalf("接收端的 %d 位 ALAC 内容不匹配：%v", bits, err)
		}
		return
	}
}
func drainAirPlayContent(t *testing.T, p *airplayOutput) {
	t.Helper()
	if p.group == nil {
		if err := <-p.drained; err != nil {
			t.Fatal(err)
		}
		p.stopDrain()
		p.drained, p.stopDrain = nil, nil
		return
	}
	for {
		done, err := p.group.drainPacket()
		if err != nil {
			t.Fatal(err)
		}
		if done {
			return
		}
	}
}

type handoffFixture struct {
	*airplayOutput
	render    *handoffRenderer
	receivers []*fallbackReceiver
	closes    *atomic.Int32
	open      func() zones.Zone
}

// beforeMember 可选，只作用于组成员的接收端。
func newHandoffFixture(t *testing.T, grouped bool, beforeLeader func(fallbackRequest), beforeMember ...func(fallbackRequest)) *handoffFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	track, user := uuid.New(), uuid.New()
	db := sql.OpenDB(&handoffStore{track})
	t.Cleanup(func() { db.Close() })
	const n = rtp.FramesPerPacket
	render := &handoffRenderer{Renderer: zonestest.NewRenderer(zonestest.Options{}), rate: 48000, bits: 24, pcm: framePCM(1, n+17, 6)}
	service := zones.NewService(db, zones.Options{Renderer: render})
	t.Cleanup(service.Close)
	rate, bits := 48000, 24
	caps := zones.Capabilities{StreamFormats: []zones.StreamFormatCapability{{Codec: "alac", MIMEType: "audio/alac", Lossless: true, MaxSampleRate: &rate, MaxBitDepth: &bits}}, DSD: "none", MaxChannels: 2, Volume: "number"}
	lead := zones.ManagedDevice{Kind: "airplay", UDN: "airplay:02:00:00:00:00:84", Name: "主设备", MaxSampleRate: rate, Capabilities: caps}
	member := lead
	member.UDN = "airplay:02:00:00:00:00:85"
	provider := &zonestest.GroupOutputs{Service: service, Devices: []zones.ManagedDevice{lead, member}}
	service.SetManagedOutputs(provider)
	snapshot, err := service.Snapshot(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	var main, peer zones.Device
	for _, d := range snapshot.Devices {
		if d.ExternalID == lead.UDN {
			main = d
		} else if d.ExternalID == member.UDN {
			peer = d
		}
	}
	claim, err := service.ClaimOutput(ctx, user, main.DeviceID, zones.ClaimOutputInput{Protocol: 1, Managed: true, Capabilities: caps})
	if err != nil {
		t.Fatal(err)
	}
	if grouped {
		if _, err := service.AddGroupMember(ctx, user, main.ZoneID, peer.DeviceID, false); err != nil {
			t.Fatal(err)
		}
		if _, err := service.SetSyncDelay(ctx, user, peer.DeviceID, 200); err != nil {
			t.Fatal(err)
		}
	}
	// 当前主输出已认领。通过控制面开两次流，为接续投影提供一条真正可打开的新柄。
	service.SetManagedOutputs(nil)
	open := func() zones.Zone {
		z, err := service.Command(ctx, user, main.ZoneID, zones.Command{Command: "play_tracks", TrackIDs: []string{track}})
		if err != nil {
			t.Fatal(err)
		}
		if z.Zone.Stream == nil {
			t.Fatalf("渲染器未建立流：%+v", z.Zone)
		}
		return z.Zone
	}
	var closes atomic.Int32
	onControl := func(req fallbackRequest) {
		if strings.HasPrefix(req.line, "TEARDOWN ") {
			closes.Add(1)
		}
	}
	mainReceiver := newFallbackReceiver(t, func(req fallbackRequest) {
		onControl(req)
		if beforeLeader != nil {
			beforeLeader(req)
		}
	})
	receivers := []*fallbackReceiver{mainReceiver}
	if grouped {
		receivers = append(receivers, newFallbackReceiver(t, func(req fallbackRequest) {
			onControl(req)
			for _, hook := range beforeMember {
				hook(req)
			}
		}))
	}
	device := Device{Kind: "airplay", UDN: lead.UDN, Capabilities: Capabilities{AirPlay: &airplay.Info{AirPlayAddress: mainReceiver.address}}}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	manager := &outputManager{zones: service, logger: logger}
	o := &deviceOutput{ctx: ctx, manager: manager, deviceID: main.DeviceID, sessionID: claim.SessionID, zoneID: main.ZoneID}
	o.actor.ID = user
	p := &airplayOutput{deviceOutput: o, zone: open(), receiver: airplayReceiver(device)}
	p.borrow = func(run context.Context, row zones.GroupMember) (*deviceOutput, error) {
		memberDevice := Device{Kind: "airplay", UDN: row.UDN, Capabilities: Capabilities{AirPlay: &airplay.Info{AirPlayAddress: receivers[1].address}}}
		return &deviceOutput{manager: manager, ctx: run, borrowed: make(chan struct{}), device: memberDevice}, nil
	}
	t.Cleanup(p.closeSender)
	t.Cleanup(p.closeSource)
	return &handoffFixture{p, render, receivers, &closes, open}
}

func TestAirPlayOutputHandoffAfterDrain(t *testing.T) {
	for _, grouped := range []bool{false, true} {
		t.Run(fmt.Sprintf("group=%t", grouped), func(t *testing.T) {
			f := newHandoffFixture(t, grouped, nil)
			p, render := f.airplayOutput, f.render
			const n = rtp.FramesPerPacket
			if err := p.applyState(); err != nil {
				t.Fatal(err)
			}
			if got := p.group != nil; got != grouped {
				t.Fatalf("编组状态 %t", got)
			}
			old := p.zone.Stream
			render.rate, render.bits, render.pcm = 44100, 16, framePCM(70001, n, 4)
			for !p.eof {
				block := <-p.source.blocks
				if block.err != nil && !errors.Is(block.err, io.EOF) {
					t.Fatal(block.err)
				}
				if errors.Is(block.err, io.EOF) {
					next := f.open()
					p.zone.NextStream = next.Stream
				}
				if err := p.consume(block); err != nil {
					t.Fatal(err)
				}
			}
			if f.closes.Load() != 0 || render.opens != 1 || p.rate != 48000 || p.seq == nil || *p.seq != old.Seq {
				t.Fatal("旧格式排空前已打开新会话")
			}
			next := *p.zone.NextStream
			// 刻意延迟下一流的格式投影；排空结束后没有理由继续发静音或重复读 Body。
			p.zone.NextStream = &zones.Stream{Seq: next.Seq}
			drainAirPlayContent(t, p)
			tail := make([]byte, n*6)
			copy(tail, framePCM(n+1, 17, 6))
			for _, receiver := range f.receivers {
				stream := <-receiver.streams
				stream.expectPCM(t, framePCM(1, n, 6), 24)
				stream.expectPCM(t, tail, 24)
			}
			if got := p.sender.PlayedFrames(); got != n+17 {
				t.Fatalf("换流前播放头 %d", got)
			}
			// 下一流已经由测试控制面创建，旧流报告的响应会带回该投影。
			p.awaitingFrames = false
			if err := p.finishDrain(); err != nil {
				t.Fatal(err)
			}
			if render.opens != 1 || f.closes.Load() != 0 {
				t.Fatal("下一流格式未就绪便发生交接")
			}
			checkAirPlayDrainSleeps(t, p)
			gone := next
			gone.Seq += 100
			p.zone.NextStream = &gone
			if err := p.applyState(); !errors.Is(err, zones.ErrStreamGone) {
				t.Fatalf("打开失效句柄：%v", err)
			}
			if err := p.applyState(); err != nil {
				t.Fatalf("同一失效句柄被重复打开：%v", err)
			}
			if !p.drainComplete || render.opens != 1 || p.stopDrain != nil {
				t.Fatal("等待期间重新排空或打开会话")
			}
			checkAirPlayDrainSleeps(t, p)
			p.zone.NextStream = &next
			if err := p.applyState(); err != nil {
				t.Fatal(err)
			}
			wantCloses := int32(1)
			if grouped {
				wantCloses++
			}
			if f.closes.Load() != wantCloses || render.opens != 2 || *p.seq != next.Seq || p.rate != 44100 || p.bits != 16 || p.drainComplete {
				t.Fatalf("新格式启动：已关旧会话 %d，读流次数 %d，格式 %d/%d", f.closes.Load(), render.opens, p.rate, p.bits)
			}
			first := <-p.source.blocks
			if !bytes.Equal(first.bytes, render.pcm) {
				t.Fatal("新格式首包不是标记帧 70001 开始的 PCM")
			}
			if err := p.consume(first); err != nil {
				t.Fatal(err)
			}
			if p.sender.FramesSent() != n {
				t.Fatal("新会话未实际发送首包")
			}
			for _, receiver := range f.receivers {
				stream := <-receiver.streams
				stream.expectPCM(t, render.pcm, 16)
			}
			// 新流走到结尾，下一柄在排空后消失。控制面只应收到一次 ended。
			p.zone.Stream = &next
			p.zone.NextStream = &zones.Stream{Seq: next.Seq + 200}
			if err := p.consume(<-p.source.blocks); err != nil {
				t.Fatal(err)
			}
			drainAirPlayContent(t, p)
			p.awaitingFrames = false
			if err := p.finishDrain(); err != nil {
				t.Fatal(err)
			}
			if p.endedReported {
				t.Fatal("下一柄尚未消失便报告 ended")
			}
			p.zone.NextStream = nil
			if err := p.applyState(); err != nil {
				t.Fatal(err)
			}
			if !p.endedReported || p.zone.Stream != nil || p.zone.Intent != "pause" {
				t.Fatalf("流尾上报后的投影 %+v", p.zone)
			}
			// 重放同一份旧投影，观察是否又向已经释放的会话发送报告。
			p.zone.Intent = "play"
			p.zone.Stream = &next
			p.seq = &next.Seq
			saved := p.sessionID
			p.sessionID = uuid.New()
			if err := p.applyState(); err != nil {
				t.Fatalf("重复报告 ended：%v", err)
			}
			p.sessionID = saved
		})
	}
}

func TestAirPlayOutputLeaderHandshakeUsesGroupDeadline(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	f := newHandoffFixture(t, true, func(r fallbackRequest) {
		if strings.HasPrefix(r.line, "GET /info ") {
			<-release
		}
	})
	start := time.Now()
	err := f.applyState()
	took := time.Since(start)
	if err == nil || took < airplayStartWindow-100*time.Millisecond || took > airplayStartWindow+500*time.Millisecond {
		t.Fatalf("主设备阻塞时共同起播耗时 %v，返回 %v", took, err)
	}
}
