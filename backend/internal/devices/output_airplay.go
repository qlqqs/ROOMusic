package devices

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"syscall"
	"time"

	"github.com/qlqq/roomusic/backend/internal/devices/airplay"
	"github.com/qlqq/roomusic/backend/internal/devices/airplay/rtp"
	"github.com/qlqq/roomusic/backend/internal/devices/airplay/rtsp"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

// 一次只向渲染器预读一个 RTP 包。暂停时保留尚未发送的块，换流则丢弃旧块。
type pcmBlock struct {
	bytes []byte
	err   error
}
type pcmSource struct {
	body   io.ReadCloser
	blocks chan pcmBlock
	done   chan struct{}
	stop   context.CancelFunc
}

func readPCM(parent context.Context, body io.ReadCloser, blockBytes int) *pcmSource {
	ctx, cancel := context.WithCancel(parent)
	source := &pcmSource{body: body, blocks: make(chan pcmBlock), done: make(chan struct{}), stop: cancel}
	go func() {
		defer close(source.done)
		for {
			data := make([]byte, blockBytes)
			n, err := io.ReadFull(body, data)
			if errors.Is(err, io.ErrUnexpectedEOF) {
				err = io.EOF
			}
			select {
			case source.blocks <- pcmBlock{bytes: data[:n], err: err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return source
}
func (p *pcmSource) close(ended bool) {
	p.stop()
	// 已读至自然流尾的会话继续按播放头派发事件，晋升接续流时由 zones 关闭。
	if !ended {
		p.body.Close()
	}
	<-p.done
}

type airplayOutput struct {
	*deviceOutput
	protocolContext              context.Context
	zone                         zones.Zone
	seq                          *int64
	clock                        airplay.PTPSource
	receiver                     airplay.Device
	sonosReceiver                func(context.Context, Device) (airplay.Device, error)
	credentials                  *airplay.CredentialStore
	registry                     deviceRegistry
	sender                       *airplay.Sender
	group                        *airplayGroup
	borrow                       func(context.Context, zones.GroupMember) (*deviceOutput, error)
	source                       *pcmSource
	drained                      chan error
	stopDrain                    context.CancelFunc
	rate, bits                   int
	startFrame                   uint64
	accepted                     uint64
	audibleSeq                   *int64
	audibleStart                 uint64
	awaitingFrames               bool
	paused, eof                  bool
	drainComplete, endedReported bool
	goneSeq                      *int64
	metadataEntry                string
	volumeSent                   *float64
}

func (p *airplayOutput) runContext() context.Context {
	if p.protocolContext != nil {
		return p.protocolContext
	}
	return p.deviceOutput.ctx
}

func (o *airplayOutput) resubscribe() (*zones.Subscription, error) {
	if err := o.runContext().Err(); err != nil {
		return nil, err
	}
	o.manager.logger.Warn("托管输出订阅已关闭，正在重新订阅", "event", "devices.output.resubscribing", "module", "airplay", "zone_id", o.zoneID)
	return o.manager.zones.SubscribeOutput(o.runContext(), o.actor.ID, o.sessionID)
}

func (p *airplayOutput) run(sub *zones.Subscription) {
	err := p.serve(sub)
	seq, seconds := p.heardPosition()
	position := zones.ReleaseOutputInput{StreamSeq: seq, StreamSeconds: seconds}
	if err != nil && p.runContext().Err() == nil {
		p.manager.logger.Warn("AirPlay 输出中断", "event", "airplay.output.disconnected", "udn", p.receiver.Key, "error", err)
		row, online := p.registry.Lookup(p.receiver.Key)
		if p.seq != nil && p.zone.Intent == "play" && online && row.Online && connectionLost(err) {
			// 接收端被其他发送端接管时，控制连接会关闭；由当前持有者发布设备端暂停。
			if _, pauseErr := p.manager.zones.CommandFromOutput(p.runContext(), p.actor.ID, p.sessionID, "pause"); pauseErr != nil {
				p.manager.logger.Warn("AirPlay 设备端暂停回报失败", "zone_id", p.zoneID, "error", pauseErr)
			}
		}
	}
	p.cancel()
	p.closeSource()
	p.closeSender()
	p.manager.finishMembers(p.deviceOutput)
	p.release(position)
}

func connectionLost(err error) bool {
	var status *rtsp.StatusError
	if errors.As(err, &status) {
		return status.Code == 454
	}
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

func (p *airplayOutput) serve(sub *zones.Subscription) error {
	defer func() { sub.Close() }()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		var packets <-chan pcmBlock
		var memberEvents <-chan airplayMemberEvent
		var publish chan<- airplayState
		var state airplayState
		var drainTick <-chan time.Time
		var clockLoss, recovered <-chan error
		if p.group != nil {
			memberEvents = p.group.events
			if len(p.group.states) > 0 {
				publish, state = p.group.publish, p.group.states[0]
			}
			recovered = p.group.recovered
			if p.group.recovered == nil {
				clockLoss = p.sender.GroupClockLoss()
			}
			if (p.eof && !p.drainComplete || len(p.group.replay) > 0) && !p.paused {
				drainTick = time.After(max(time.Duration(0), time.Until(p.group.next)))
			}
		}
		if !p.paused && !p.eof && p.source != nil && (p.group == nil || len(p.group.replay) == 0) {
			packets = p.source.blocks
		}
		// 共同首包已可读时优先分发，避免状态写库持有区锁时又处理投影事件。
		if p.group != nil && p.group.firstPending {
			select {
			case block := <-packets:
				if err := p.consume(block); err != nil {
					return err
				}
				continue
			default:
			}
		}
		var disconnected <-chan struct{}
		var fallbacks <-chan error
		if p.sender != nil {
			disconnected = p.sender.Done()
			fallbacks = p.sender.Fallbacks()
		}
		var subscriptionClosed bool
		select {
		case <-p.runContext().Done():
			return nil
		case publish <- state:
			p.group.states = p.group.states[1:]
		case event := <-memberEvents:
			if err := p.group.onMember(event, p.paused); err != nil {
				return err
			}
		case cause := <-clockLoss:
			p.group.recovered = p.sender.RebuildGroupClock(p.group.ctx, cause)
			p.group.leaderTrack.played.Store(p.sender.PlayedFrames())
		case err := <-recovered:
			if err := p.group.finishRecovery(err); err != nil {
				return err
			}
			p.syncGroup(false)
			p.manager.logger.Warn("AirPlay 主设备已用 NTP 恢复编组播放", "zone_id", p.zoneID, "error", p.sender.FallbackReason())
		case <-drainTick:
			if len(p.group.replay) > 0 {
				if err := p.group.replayPacket(); err != nil {
					return err
				}
				if len(p.group.replay) == 0 && p.zone.Group == nil {
					p.syncGroup(false)
					if err := p.applyState(); err != nil && !errors.Is(err, zones.ErrStreamGone) {
						return err
					}
				}
				continue
			}
			done, err := p.group.drainPacket()
			if err != nil {
				return err
			}
			if done {
				if err := p.finishDrain(); err != nil && !errors.Is(err, zones.ErrStreamGone) {
					return err
				}
			}
		case cause := <-fallbacks:
			p.manager.logger.Warn("AirPlay 输出已改用 NTP 计时", "event", "airplay.output.fallback", "module", "airplay", "zone_id", p.zoneID, "udn", p.receiver.Key, "error", cause)
		case <-disconnected:
			if err := p.sender.Err(); err != nil {
				return err
			}
			return io.EOF
		case <-ticker.C:
			row, ok := p.registry.Lookup(p.receiver.Key)
			if !ok || !row.Online {
				return errors.New("AirPlay 接收端已离线")
			}
			if p.seq != nil && p.sender != nil && !p.drainComplete && (p.group == nil || !p.group.firstPending) {
				if err := p.reportPosition("status"); err != nil {
					return err
				}
			}
		case <-sub.Done:
			subscriptionClosed = true
		case msg, ok := <-sub.Events:
			if !ok {
				subscriptionClosed = true
				break
			}
			if msg.ApplyToOutput(&p.zone, p.zoneID, p.deviceID) || (p.zone.Group != nil && msg.Kind == "device") {
				if err := p.applyState(); err != nil && !errors.Is(err, zones.ErrStreamGone) {
					return err
				}
			}
		case block := <-packets:
			if err := p.consume(block); err != nil {
				return err
			}
		case err := <-p.drained:
			p.stopDrain()
			p.stopDrain, p.drained = nil, nil
			if err != nil {
				return err
			}
			if err := p.finishDrain(); err != nil && !errors.Is(err, zones.ErrStreamGone) {
				return err
			}
		}
		if subscriptionClosed {
			next, err := p.resubscribe()
			if err != nil {
				return err
			}
			sub = next
		}
	}
}

func (p *airplayOutput) consume(block pcmBlock) error {
	if len(block.bytes) > 0 {
		if len(block.bytes)%(2*p.bits/8) != 0 {
			return errors.New("渲染 PCM 尾块未对齐音频帧")
		}
		var err error
		if p.group != nil {
			err = p.group.write(block.bytes)
		} else {
			err = p.sender.WritePCM(p.runContext(), block.bytes)
		}
		if err != nil {
			return err
		}
		p.accepted += uint64(len(block.bytes) / (2 * p.bits / 8))
		if err := p.reportFirstFrame(); err != nil {
			return err
		}
	}
	if block.err != nil {
		if !errors.Is(block.err, io.EOF) {
			return block.err
		}
		p.eof = true
		if err := p.applyState(); err != nil && !errors.Is(err, zones.ErrStreamGone) {
			return err
		}
	}
	return nil
}

// 记住本次排空的终点。下一柄尚未就绪时，只在流状态更新后尝试交接。
func (p *airplayOutput) finishDrain() error {
	p.drainComplete = true
	if err := p.reportFirstFrame(); err != nil {
		return err
	}
	return p.applyState()
}

func (p *airplayOutput) senderConfig(rate, bits int) airplay.SenderConfig {
	return airplay.SenderConfig{SampleRate: rate, BitDepth: bits, Credentials: p.credentials, PTP: p.clock}
}

func (p *airplayOutput) syncGroup(newStream bool) {
	if p.sender == nil || (p.group == nil && p.zone.Group == nil) {
		return
	}
	roster := p.groupRoster()
	if len(roster) == 0 {
		if p.group != nil && p.group.recovered == nil && len(p.group.replay) == 0 {
			p.group.close()
			p.sender.EndGroup(p.group.tail, p.group.history, p.group.leaderDelay)
			p.group = nil
		}
		return
	}
	if p.group == nil {
		p.cancelDrain()
		p.group = newAirPlayGroup(p, p.rate, p.bits)
		p.group.attachLeader(p.sender)
	}
	p.group.reconcile(roster, newStream)
}

func (p *airplayOutput) closeSource() {
	p.cancelDrain()
	if p.source != nil {
		p.source.close(p.eof)
		p.source = nil
	}
}
func (p *airplayOutput) cancelDrain() {
	if p.stopDrain != nil {
		p.stopDrain()
		<-p.drained
		p.stopDrain, p.drained = nil, nil
	}
}

func (p *airplayOutput) groupRoster() []zones.GroupMember {
	roster := p.manager.zones.ProtocolMembers(p.actor.ID, p.sessionID, "airplay")
	if len(roster) <= 1 {
		return nil
	}
	// 格式不符或已经结束渲染的成员也可能持有空闲租约。
	p.manager.mu.Lock()
	defer p.manager.mu.Unlock()
	for _, row := range roster {
		if row.State == "offline" {
			if o := p.manager.owners[row.UDN]; o != nil && o.leader == p.deviceOutput {
				o.cancel()
			}
		}
	}
	return roster
}

func (p *airplayOutput) idleMembers() error {
	roster := p.groupRoster()
	for _, row := range roster {
		if row.DeviceID == p.deviceID {
			continue
		}
		p.manager.mu.Lock()
		owner := p.manager.owners[row.UDN]
		owned := owner != nil && owner.leader == p.deviceOutput && owner.ctx.Err() == nil

		p.manager.mu.Unlock()
		if owned && row.State != "offline" && row.State != "busy" && row.State != "waiting" {
			if err := p.manager.zones.ReportGroupMemberAt(p.runContext(), p.actor.ID, p.sessionID, row.DeviceID, "waiting", row.Epoch); err != nil && !errors.Is(err, zones.ErrNotFound) && !errors.Is(err, zones.ErrGroupChanged) {
				return err
			}
		}
	}
	return nil
}

func (p *airplayOutput) closeSender() {
	if p.group != nil {
		p.group.close()
		p.group = nil
	}
	if p.sender != nil {
		p.sender.Close()
		p.sender = nil
	}
	p.volumeSent, p.metadataEntry = nil, ""
	p.paused = false
}

func (p *airplayOutput) applyState() error {
	z := p.zone
	if p.device.Kind == "sonos" && (z.Group == nil || z.Group.Protocol != "airplay") {
		return errChangeOutputProtocol
	}
	if z.Stream == nil {
		p.closeSource()
		p.closeSender()
		p.seq, p.audibleSeq = nil, nil
		return p.idleMembers()
	}
	p.syncGroup(false)
	if z.Intent == "pause" {
		if p.sender != nil && !p.paused {
			p.cancelDrain()
			var err error
			if p.group != nil {
				err = p.group.pause()
			} else {
				err = p.sender.Pause(p.runContext())
			}
			if err != nil {
				return err
			}
			p.paused = true
			if err := p.reportPosition("status"); err != nil {
				return err
			}
		}
		return p.updateControls()
	}
	if p.seq == nil || (*p.seq != z.Stream.Seq && (z.NextStream == nil || *p.seq != z.NextStream.Seq)) {
		return p.startStream(z.Stream, false)
	}
	if p.paused {
		if err := p.resume(); err != nil {
			return err
		}
		p.paused = false
		if p.group == nil {
			p.volumeSent, p.metadataEntry = nil, ""
			if err := p.reportPosition("status"); err != nil {
				return err
			}
		}
	}
	if p.eof {
		if z.NextStream != nil && z.NextStream.Seq != *p.seq && (p.drainComplete || p.sameFormat(z.NextStream)) {
			return p.startStream(z.NextStream, true)
		}
		if p.drainComplete && !p.endedReported && (z.NextStream == nil || z.NextStream.Seq == *p.seq) {
			p.endedReported = true
			if err := p.reportPosition("ended"); err != nil {
				return err
			}
			return p.applyState()
		}
		if !p.drainComplete && p.group == nil && p.stopDrain == nil && p.sender != nil {
			ctx, cancel := context.WithCancel(p.runContext())
			done := make(chan error, 1)
			p.stopDrain, p.drained = cancel, done
			go func(sender *airplay.Sender) { done <- sender.Drain(ctx) }(p.sender)
		}
	}
	return p.updateControls()
}

func (p *airplayOutput) resume() error {
	if p.group != nil {
		return p.group.resume(p.updateVolume)
	}
	return p.sender.Resume(p.runContext())
}

func (p *airplayOutput) sameFormat(stream *zones.Stream) bool {
	f := stream.Format
	return f != nil && f.BitDepth != nil && f.SampleRate == p.rate && *f.BitDepth == p.bits
}

func (p *airplayOutput) startStream(stream *zones.Stream, continuation bool) error {
	if stream.Format == nil || p.goneSeq != nil && stream.Seq == *p.goneSeq {
		return nil
	}
	rate, bits := stream.Format.SampleRate, stream.Format.BitDepth
	if bits == nil || (*bits != 16 && *bits != 24) || (rate != 44100 && rate != 48000) || stream.Format.Channels != 2 {
		return errors.New("AirPlay 渲染流格式无效")
	}
	reader, err := p.manager.zones.OpenAirPlayPCM(p.actor.ID, p.sessionID, stream.Seq)
	if errors.Is(err, zones.ErrStreamGone) {
		p.goneSeq = &stream.Seq
	}
	if err != nil {
		return err
	}
	p.closeSource()
	if p.sender != nil && !p.sameFormat(stream) {
		p.closeSender()
	}
	newSender := p.sender == nil
	if newSender {
		cfg := p.senderConfig(rate, *bits)
		cfg.RequiredPTP = p.receiver.PTPRequired
		openCtx := p.runContext()
		if roster := p.groupRoster(); len(roster) > 0 {
			p.group = newAirPlayGroup(p, rate, *bits)
			p.group.startWindow()
			p.group.reconcile(roster, true)
			var cancel context.CancelFunc
			openCtx, cancel = context.WithDeadline(p.runContext(), p.group.deadline)
			defer cancel()
		}
		p.sender, err = airplay.OpenSender(openCtx, p.receiver, cfg)
		if err == nil {
			err = openCtx.Err()
		}
		if err == nil && p.group != nil {
			p.group.attachLeader(p.sender)
		}
		if err == nil {
			p.manager.logger.Info("AirPlay 输出已连接", "event", "airplay.output.connected", "udn", p.receiver.Key, "protocol", p.sender.Protocol(), "timing", p.sender.TimingProtocol(), "sample_rate", rate, "bit_depth", *bits, "fallback", p.sender.FallbackReason())
			p.accepted = 0
		}
	} else if !continuation {
		if p.group != nil {
			err = p.group.reset()
		} else {
			err = p.sender.Flush(p.runContext())
		}
		p.accepted = p.sender.FramesSent()
	}
	if err != nil {
		reader.Close()
		return err
	}
	p.rate, p.bits = rate, *bits
	if !newSender {
		p.syncGroup(true)
	}
	if p.paused {
		if err = p.resume(); err != nil {
			reader.Close()
			return err
		}
		p.paused = false
	}
	if continuation && p.seq != nil && p.accepted > 0 {
		p.audibleSeq, p.audibleStart = p.seq, p.startFrame
	} else {
		p.audibleSeq = nil
	}
	p.awaitingFrames = true
	p.eof, p.drainComplete, p.endedReported, p.goneSeq = false, false, false, nil
	p.seq = &stream.Seq
	p.startFrame = p.accepted
	p.source = readPCM(p.runContext(), reader, rtp.FramesPerPacket*2*p.bits/8)
	if p.group != nil && p.group.firstPending {
		if p.group.deadline.IsZero() {
			return nil
		}
		ctx, cancel := context.WithDeadline(p.runContext(), p.group.deadline)
		defer cancel()
		if err := p.updateVolume(ctx); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return p.group.waitReady()
	}
	if err := p.reportPosition("status"); err != nil {
		return err
	}
	return p.updateControls()
}

// 跨渲染流边界时，发送器已开始写下一首，接收端仍可能在播上一首。
func (p *airplayOutput) heardPosition() (*int64, float64) {
	if p.sender == nil || p.seq == nil {
		return nil, 0
	}
	played := p.sender.PlayedFrames()
	seq, origin := p.seq, p.startFrame
	if played <= p.startFrame && p.audibleSeq != nil {
		seq, origin = p.audibleSeq, p.audibleStart
	}
	if played <= origin {
		return seq, 0
	}
	return seq, float64(played-origin) / float64(p.rate)
}

func (p *airplayOutput) reportFirstFrame() error {
	if !p.awaitingFrames || p.sender.PlayedFrames() <= p.startFrame {
		return nil
	}
	if err := p.reportPosition("status"); err != nil {
		return err
	}
	return p.updateControls()
}

func (p *airplayOutput) reportPosition(kind string) error {
	seq, seconds := p.heardPosition()
	status := "playing"
	if p.paused {
		status = "paused"
	} else if p.awaitingFrames && seq == p.seq && seconds == 0 {
		status = "buffering"
	}
	if seq == p.seq && seconds > 0 {
		p.awaitingFrames = false
		p.audibleSeq = nil
	}
	r, err := p.manager.zones.ReportOutput(p.runContext(), p.actor.ID, p.sessionID, zones.ReportOutputInput{Kind: kind, Status: status, StreamSeq: seq, StreamSeconds: seconds})
	if err == nil {
		p.zone = r.Zone
	}
	return err
}

func (p *airplayOutput) updateControls() error {
	if p.sender == nil {
		return nil
	}
	if p.group != nil && p.group.firstPending {
		return nil
	}
	if err := p.updateVolume(p.runContext()); err != nil {
		return err
	}
	current := p.zone.Current
	if current == nil || current.EntryID == p.metadataEntry {
		return nil
	}
	meta := airplay.Metadata{Title: current.Track.Title, Artist: current.Track.Artist, Album: current.Track.Release.Title}
	if art := current.Track.Release.Artwork; art != nil && p.manager.artwork != nil {
		mime, bytes, err := p.manager.artwork(p.runContext(), art.ResourceID, false)
		if err == nil && (mime == "image/jpeg" || mime == "image/png") {
			meta.ArtworkType, meta.Artwork = mime, bytes
		}
	}
	if err := p.sender.SetMetadata(p.runContext(), meta); err != nil {
		return err
	}
	p.metadataEntry = current.EntryID
	return nil
}

func (p *airplayOutput) updateVolume(ctx context.Context) error {
	if level, ok := p.manager.zones.ManagedOutputVolume(p.actor.ID, p.sessionID); ok && (p.volumeSent == nil || *p.volumeSent != level) {
		// 被拒的值也记成已发送，同一个值不再重试。
		if err := p.sender.SetVolume(ctx, level, level == 0); err != nil && !airplayRefused(p.manager.logger, p.receiver.Key, err) {
			return err
		}
		p.volumeSent = &level
	}
	return nil
}

// airplayRefused 在接收端明确拒绝调音量时记一条警告并返回 true；会话丢失、断线等返回 false。
func airplayRefused(logger *slog.Logger, key string, err error) bool {
	if !airplay.Rejected(err) {
		return false
	}
	logger.Warn("设备拒绝了命令", "event", "devices.output.rejected", "module", "airplay", "udn", key, "action", "SET_PARAMETER volume", "error", err)
	return true
}
