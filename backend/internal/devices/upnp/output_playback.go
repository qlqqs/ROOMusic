package upnp

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"time"

	"github.com/qlqq/roomusic/backend/internal/zones"
)

// SonosRooms 在主输出协程内协调物理成员与外部控制。
type SonosRooms interface {
	Reconcile(context.Context, Device, zones.Zone, bool) error
}

var errSwitchProtocol = errors.New("Sonos 输出已切换到 AirPlay")
var ErrExternalGroup = errors.New("Sonos 主房间已加入外部组")
var ErrExternalControl = errors.New("Sonos 房间已交给其他控制器")

type Output struct {
	SonosRooms                                   SonosRooms
	Zones                                        *zones.Service
	Registry                                     *Registry
	UserID, DeviceID, ZoneID, SessionID, BaseURL string
	Device                                       Device
	Logger                                       *slog.Logger
	// 先标记占用正在退出，收尾的 SOAP 请求期间不能再复用这个会话。
	Stopping context.CancelFunc
}

type outputSession struct {
	*Output
	ctx                                          context.Context
	zone                                         zones.Zone
	fileReady                                    <-chan struct{}
	seq                                          *int64
	path, state                                  string
	volume                                       int
	seconds                                      float64
	started                                      time.Time
	lastRel                                      time.Duration
	useClock, needsStream                        bool
	nextPath                                     string
	retiredPaths                                 map[string]bool
	invalidNextSeq                               int64
	nextSeq, rejectedNextSeq                     int64
	nextUnsupported, external, switchPath, ended bool
	// 推流被拒后到点再推；到点前不推流也不轮询。
	retry <-chan time.Time
}

func (o Output) Run(ctx context.Context, sub *zones.Subscription) zones.ReleaseOutputInput {
	position, _ := o.RunSwitchable(ctx, sub)
	return position
}

func (o Output) RunSwitchable(ctx context.Context, sub *zones.Subscription) (zones.ReleaseOutputInput, bool) {
	s := outputSession{Output: &o, ctx: ctx, volume: -1}
	s.run(sub)
	return zones.ReleaseOutputInput{StreamSeq: s.seq, StreamSeconds: s.position()}, s.switchPath
}
func (o *outputSession) run(sub *zones.Subscription) {
	defer func() { o.finish(sub) }()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	failures := 0
	for o.ctx.Err() == nil {
		before := o.state
		var err error
		var poll bool
		var subscriptionClosed bool
		select {
		case <-o.ctx.Done():
			return
		case <-o.fileReady:
			o.fileReady = nil
			err = o.step(false)
		case <-o.retry:
			o.retry = nil
			err = o.step(false)
		case <-sub.Done:
			subscriptionClosed = true
		case msg, ok := <-sub.Events:
			if !ok {
				subscriptionClosed = true
				break
			}
			if !msg.ApplyToOutput(&o.zone, o.ZoneID, o.DeviceID) && !(o.SonosRooms != nil && msg.Kind == "device" && o.zone.Group != nil) {
				continue
			}
			err = o.step(false)
		case <-timer.C:
			poll = true
			d, ok := o.Registry.Lookup(o.Device.UDN)
			if !ok || !d.Online {
				return
			}
			o.Device = d.Device
			// 上一轮控制动作失败时先重试，避免把未执行的指令识别为遥控操作。
			err = o.step(true)
			timer.Reset(o.interval())
		}
		if subscriptionClosed {
			next, err := o.resubscribe()
			if err != nil {
				return
			}
			sub = next
			continue
		}
		if errors.Is(err, errSwitchProtocol) {
			o.switchPath = true
			return
		}
		if errors.Is(err, ErrExternalControl) {
			o.external = true
			o.setState("PAUSED_PLAYBACK")
			return
		}
		if errors.Is(err, zones.ErrGroupChanged) {
			continue
		}
		if errors.Is(err, zones.ErrSonosRendering) {
			continue
		}
		if errors.Is(err, zones.ErrOutputSuperseded) || errors.Is(err, zones.ErrOutputUnknown) {
			return
		}
		// 换流事件已经排队。
		if errors.Is(err, zones.ErrStreamGone) {
			continue
		}
		if err != nil {
			if o.ctx.Err() != nil {
				return
			}
			var communication *communicationError
			if !errors.As(err, &communication) {
				o.Logger.Warn("输出操作失败", "udn", o.Device.UDN, "error", err)
				continue
			}
			failures++
			o.Logger.Warn("渲染器控制失败", "event", "upnp.output.failed", "udn", o.Device.UDN, "count", failures, "error", err)
			if failures >= 3 {
				o.Registry.offline(o.Device.UDN)
				return
			}
		} else if poll || before != o.state {
			failures = 0
			if !poll {
				timer.Reset(o.interval())
			}
		}
	}
}

func (o *outputSession) resubscribe() (*zones.Subscription, error) {
	if err := o.ctx.Err(); err != nil {
		return nil, err
	}
	o.Logger.Warn("托管输出订阅已关闭，正在重新订阅", "event", "devices.output.resubscribing", "module", "upnp", "zone_id", o.ZoneID)
	return o.Zones.SubscribeOutput(o.ctx, o.UserID, o.SessionID)
}

func (o *outputSession) interval() time.Duration {
	if o.state == "PLAYING" {
		return time.Second
	}
	return 5 * time.Second
}

func (r *Registry) offline(udn string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if rec := r.records[udn]; rec != nil {
		rec.advertisedUntil, rec.manualUntil = time.Time{}, time.Time{}
		rec.refreshed = time.Time{}
	}
}

func (o *outputSession) finish(sub *zones.Subscription) {
	sub.Close()
	if o.Stopping != nil {
		o.Stopping()
	}
	if o.path != "" && !o.external {
		// 关闭开关时先停止渲染器，再关闭发现网络；进程退出也要尽力停止。
		d := o.Device
		d.discoveryContext = nil
		if o.SonosRooms != nil {
			ctx := context.Background()
			g, err := d.GetZoneGroupState(ctx)
			room, ok := g.RoomGroup(d.Sonos.UUID)
			if err != nil || !ok || room.Coordinator != d.Sonos.UUID {
				return
			}
			uri, _, err := d.TrackPosition(ctx)
			if err != nil || uri != o.BaseURL+o.path && (o.nextPath == "" || uri != o.BaseURL+o.nextPath) {
				return
			}
		}
		if err := d.Stop(context.Background()); err != nil {
			o.Logger.Warn("停止渲染器失败", "module", "upnp", "udn", d.UDN, "error", err)
		}
	}
}

func (o *outputSession) step(poll bool) error {
	if o.SonosRooms != nil {
		base := o.ctx
		ctx, cancel, err := o.Zones.GroupControl(base, o.UserID, o.SessionID, "sonos")
		if errors.Is(err, zones.ErrGroupChanged) {
			return errSwitchProtocol
		}
		if err != nil {
			return err
		}
		o.ctx = ctx
		defer func() { cancel(); o.ctx = base }()
	}
	err := o.apply()
	// 等待重推时不轮询：Sonos 轮询会把设备上还没换掉的地址当成外部控制。
	if err == nil && poll && o.retry == nil {
		err = o.poll()
	}
	if errors.Is(err, ErrExternalGroup) {
		if err := o.Zones.DisbandExternalGroup(o.ctx, o.UserID, o.SessionID); err != nil {
			return err
		}
		return ErrExternalControl
	}
	if errors.Is(err, ErrExternalControl) {
		if err := o.remote("pause"); err != nil {
			return err
		}
		return ErrExternalControl
	}
	if o.ctx.Err() != nil {
		return zones.ErrGroupChanged
	}
	return err
}

func (o *outputSession) apply() error {
	if o.SonosRooms != nil {
		if err := o.SonosRooms.Reconcile(o.ctx, o.Device, o.zone, o.path != ""); err != nil {
			return err
		}
	} else if o.Device.Capabilities.Volume == "number" {
		if volume, ok := o.Zones.ManagedOutputVolume(o.UserID, o.SessionID); ok {
			desired := int(math.Round(volume * 100))
			if desired != o.volume {
				// 被拒的值也记成已发送，同一个值不再重试。
				if err := o.Device.SetVolume(o.ctx, desired); err != nil && !o.refused("SetVolume", err) {
					return err
				}
				o.volume = desired
			}
		}
	}
	z := o.zone
	if z.Stream == nil {
		if o.path != "" {
			if o.state != "STOPPED" {
				if err := o.stop(); err != nil {
					return err
				}
			}
			o.seq, o.path = nil, ""
			o.setState("STOPPED")
			o.needsStream = false
		}
		return nil
	}
	if z.Intent == "play" {
		if o.seq == nil || *o.seq != z.Stream.Seq {
			if o.SonosRooms != nil && z.Stream.Format == nil {
				if z.NextStream != nil && z.NextStream.Format != nil {
					return o.push(z.NextStream)
				}
				return nil
			}
			return o.push(z.Stream)
		}
		if o.ended {
			if z.NextStream != nil {
				if z.NextStream.Seq == o.invalidNextSeq {
					return nil
				}
				return o.push(z.NextStream)
			}
			return o.report("ended", "paused", nil)
		}
		if o.needsStream {
			return o.streamLost()
		}
		if o.state != "PLAYING" {
			if err := o.Device.Play(o.ctx); err != nil {
				if !o.refused("Play", err) {
					return err
				}
				return o.streamLost()
			}
			o.setState("PLAYING")
			return o.report("status", "playing", nil)
		}
	} else if o.state == "PLAYING" {
		paused, err := o.pause()
		if err != nil {
			return err
		}
		if paused {
			o.setState("PAUSED_PLAYBACK")
		} else {
			o.setState("STOPPED")
			o.needsStream = true
		}
		return o.report("status", "paused", nil)
	}
	if o.SonosRooms != nil && o.path != "" {
		return o.prepareNext()
	}
	return nil
}

func (o *outputSession) push(stream *zones.Stream) error {
	if o.retry != nil {
		return nil
	}
	info, err := o.streamInfo(stream.Seq)
	if err != nil {
		return err
	}
	if info.Path == o.path {
		// HTTP 重连已从当前播放头重新开流，设备的 RelTime 可能仍从旧 URI 起算。
		o.seq = &stream.Seq
		o.needsStream = false
		o.useClock = true
		o.seconds = 0
		if o.state == "PLAYING" {
			o.started = time.Now()
		}
		return nil
	}
	// 查询被拒当作没在播放；停止被拒照常推流。
	state, err := o.Device.GetTransportInfo(o.ctx)
	if err != nil && !o.refused("GetTransportInfo", err) {
		return err
	}
	if state == "PLAYING" || state == "TRANSITIONING" {
		if err := o.stop(); err != nil {
			return err
		}
	}
	uri, metadata := o.resource(stream, info.Path)
	rejected := o.Device.SetAVTransportURI(o.ctx, uri, metadata)
	// 通信失败时不能记下这条流，否则下一轮不会重新推流。
	if rejected != nil && !o.refused("SetAVTransportURI", rejected) {
		return rejected
	}
	finishedSeq, finishedPath, finishedSeconds := o.seq, o.path, o.position()
	wasNext := o.zone.NextStream != nil && o.zone.NextStream.Seq == stream.Seq
	// 放弃这条流。推的是下一条流时退回播完的当前流并标记已放完，等播放区换来新的下一条流再推：
	// 不退回的话下一轮 seq 对不上，会把播完的当前流重推一遍；位置归零后再报 ended 会映射回这条流的第一首。
	abandon := func() {
		o.retiredPaths = map[string]bool{uri: true}
		o.invalidNextSeq = stream.Seq
		o.ended = wasNext
		if wasNext {
			o.seq, o.path, o.seconds = finishedSeq, finishedPath, finishedSeconds
		}
	}
	o.ended = false
	o.nextPath, o.nextSeq = "", 0
	o.path, o.seq = info.Path, &stream.Seq
	o.retiredPaths = nil
	o.state = "STOPPED"
	o.seconds, o.lastRel = 0, 0
	o.started = time.Time{}
	o.useClock, o.needsStream = false, false
	if rejected == nil {
		if err := o.Device.Play(o.ctx); err != nil {
			if !o.refused("Play", err) {
				return err
			}
			rejected = err
		}
	}
	if rejected != nil {
		// 隔开重推：设备刚停下或刚唤醒时的短暂拒绝不能一下子用完播放区的续流次数。
		o.retry = time.After(time.Second)
		// 被拒时先记下这条流再报流中断：回报按 seq 匹配，不先记会被当成旧流的回报丢掉。
		err := o.streamLost()
		if wasNext {
			abandon()
		}
		return err
	}
	o.setState("PLAYING")
	if err := o.report("status", "playing", nil); err != nil {
		return err
	}
	if o.SonosRooms != nil && (o.zone.Stream == nil || o.zone.Stream.Seq != stream.Seq) {
		if err := o.stop(); err != nil {
			return err
		}
		o.setState("STOPPED")
		abandon()
		if wasNext && o.zone.Stream != nil && o.zone.NextStream != nil && o.zone.NextStream.Seq != stream.Seq {
			return o.push(o.zone.NextStream)
		}
		return nil
	}
	if o.SonosRooms != nil {
		return o.prepareNext()
	}
	return nil
}

func (o *outputSession) position() float64 {
	if !o.started.IsZero() {
		return o.seconds + time.Since(o.started).Seconds()
	}
	return o.seconds
}

func (o *outputSession) setState(state string) {
	o.seconds = o.position()
	o.started = time.Time{}
	if state == "PLAYING" {
		o.started = time.Now()
	}
	o.state = state
}

func (o *outputSession) report(kind, status string, fault *string) error {
	r, err := o.Zones.ReportOutput(o.ctx, o.UserID, o.SessionID, zones.ReportOutputInput{Kind: kind, Status: status, Fault: fault, StreamSeq: o.seq, StreamSeconds: o.position()})
	if err == nil {
		o.zone = r.Zone
	}
	return err
}

// stop 在会话内停止渲染器；被拒当作已经停下。暂停时轮询读到仍在播放会改回来；清空播放后不再轮询，由设备放完缓冲。
func (o *outputSession) stop() error {
	if err := o.Device.Stop(o.ctx); err != nil && !o.refused("Stop", err) {
		return err
	}
	return nil
}

// pause 返回 true 表示设备已暂停、托管流保留；没有暂停能力或暂停被拒时改用停止并返回 false，继续时重新推流。
func (o *outputSession) pause() (bool, error) {
	if !o.Device.Capabilities.Pause {
		return false, o.stop()
	}
	err := o.Device.Pause(o.ctx)
	if err == nil {
		return true, nil
	}
	if !o.refused("Pause", err) {
		return false, err
	}
	return false, o.stop()
}

func (o *outputSession) streamLost() error {
	fault := "stream_lost"
	return o.report("fault", "paused", &fault)
}

// refused 在设备明确拒绝时记一条警告并返回 true，调用方按已执行或流中断继续；其他错误返回 false。
func (o *outputSession) refused(action string, err error) bool {
	if !Rejected(err) {
		return false
	}
	module := "upnp"
	if o.SonosRooms != nil {
		module = "sonos"
	}
	o.Logger.Warn("设备拒绝了命令", "event", "devices.output.rejected", "module", module, "udn", o.Device.UDN, "action", action, "error", err)
	return true
}

func (o *outputSession) streamInfo(seq int64) (zones.UPnPStreamInfo, error) {
	if o.SonosRooms != nil {
		info, err := o.Zones.SonosStream(o.UserID, o.SessionID, seq)
		if errors.Is(err, zones.ErrSonosRendering) {
			o.fileReady = info.Ready
		}
		return info, err
	}
	return o.Zones.UPnPStream(o.UserID, o.SessionID, seq)
}
func (o *outputSession) resource(stream *zones.Stream, path string) (string, string) {
	uri := o.BaseURL + path
	meta := TrackMetadata{Finite: o.SonosRooms != nil, URI: uri, MIMEType: stream.MimeType}
	if len(stream.Segments) > 0 {
		t := stream.Segments[0].Track
		meta.Title, meta.Artist, meta.Album = t.Title, t.Artist, t.Release.Title
		if t.Release.Artwork != nil && o.SonosRooms == nil {
			meta.ArtURI = uri + "/artwork"
		}
	}
	return uri, BuildDIDL(meta)
}
func (o *outputSession) prepareNext() error {
	next := o.zone.NextStream
	if next != nil && (next.Format == nil || next.Seq == o.invalidNextSeq) {
		next = nil
	}
	if o.nextPath != "" && (next == nil || next.Seq != o.nextSeq) {
		// 音箱可能已经缓存了旧文件；先撤销预置，再等待新文件完成。
		err := o.Device.SetNextURI(o.ctx, "", "")
		var fault *ActionFault
		if err != nil && !errors.As(err, &fault) {
			return err
		}
		o.retireNext()
		if fault != nil {
			o.nextUnsupported = fault.Code == "401"
			current, _, err := o.Device.TrackPosition(o.ctx)
			if err != nil {
				return err
			}
			if o.retiredPaths[current] {
				return o.skipRetired()
			}
			if err := o.stop(); err != nil {
				return err
			}
			o.setState("STOPPED")
			return o.streamLost()
		}
	}
	if next == nil || o.nextUnsupported || next.Seq == o.nextSeq || next.Seq == o.rejectedNextSeq {
		return nil
	}
	info, err := o.streamInfo(next.Seq)
	if errors.Is(err, zones.ErrSonosRendering) {
		return nil
	}
	if err != nil {
		return err
	}
	uri, meta := o.resource(next, info.Path)
	err = o.Device.SetNextURI(o.ctx, uri, meta)
	var fault *ActionFault
	if errors.As(err, &fault) {
		o.nextUnsupported = fault.Code == "401"
		o.rejectedNextSeq = next.Seq
		return nil
	}
	if err == nil {
		o.nextSeq, o.nextPath = next.Seq, info.Path
	}
	return err
}

func (o *outputSession) retireNext() {
	if o.retiredPaths == nil {
		o.retiredPaths = map[string]bool{}
	}
	o.retiredPaths[o.BaseURL+o.nextPath] = true
	o.nextPath, o.nextSeq = "", 0
}
