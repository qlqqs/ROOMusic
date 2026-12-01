package upnp

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"time"

	"github.com/qlqq/roomusic/backend/internal/zones"
)

type Output struct {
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
	ctx                   context.Context
	zone                  zones.Zone
	seq                   *int64
	path, state           string
	volume                int
	seconds               float64
	started               time.Time
	lastRel               time.Duration
	useClock, needsStream bool
}

func (o Output) Run(ctx context.Context, sub *zones.Subscription) zones.ReleaseOutputInput {
	s := outputSession{Output: &o, ctx: ctx, volume: -1}
	s.run(sub)
	return zones.ReleaseOutputInput{StreamSeq: s.seq, StreamSeconds: s.position()}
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
		case <-sub.Done:
			subscriptionClosed = true
		case msg, ok := <-sub.Events:
			if !ok {
				subscriptionClosed = true
				break
			}
			if !msg.ApplyToOutput(&o.zone, o.ZoneID, o.DeviceID) {
				continue
			}
			err = o.apply()
		case <-timer.C:
			poll = true
			d, ok := o.Registry.Lookup(o.Device.UDN)
			if !ok || !d.Online {
				return
			}
			o.Device = d.Device
			// 上一轮控制动作失败时先重试，避免把未执行的指令识别为遥控操作。
			err = o.apply()
			if err == nil {
				err = o.poll()
			}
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
	o.Stopping()
	if o.path != "" {
		// 关闭开关时先停止渲染器，再关闭发现网络；进程退出也要尽力停止。
		d := o.Device
		d.discoveryContext = nil
		if err := d.Stop(context.Background()); err != nil {
			o.Logger.Warn("停止渲染器失败", "module", "upnp", "udn", d.UDN, "error", err)
		}
	}
}

func (o *outputSession) apply() error {
	if o.Device.Capabilities.Volume == "number" {
		if volume, ok := o.Zones.ManagedOutputVolume(o.UserID, o.SessionID); ok {
			desired := int(math.Round(volume * 100))
			if desired != o.volume {
				if err := o.Device.SetVolume(o.ctx, desired); err != nil {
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
				if err := o.Device.Stop(o.ctx); err != nil {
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
			return o.push(z.Stream)
		}
		if o.needsStream {
			fault := "stream_lost"
			return o.report("fault", "paused", &fault)
		}
		if o.state != "PLAYING" {
			if err := o.Device.Play(o.ctx); err != nil {
				return err
			}
			o.setState("PLAYING")
			return o.report("status", "playing", nil)
		}
	} else if o.state == "PLAYING" {
		if err := o.Device.Pause(o.ctx); err != nil {
			return err
		}
		if o.Device.Capabilities.Pause {
			o.setState("PAUSED_PLAYBACK")
		} else {
			o.setState("STOPPED")
			o.needsStream = true
		}
		return o.report("status", "paused", nil)
	}
	return nil
}

func (o *outputSession) push(stream *zones.Stream) error {
	info, err := o.Zones.UPnPStream(o.UserID, o.SessionID, stream.Seq)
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
	state, err := o.Device.GetTransportInfo(o.ctx)
	if err != nil {
		return err
	}
	if state == "PLAYING" || state == "TRANSITIONING" {
		if err := o.Device.Stop(o.ctx); err != nil {
			return err
		}
	}
	uri := o.BaseURL + info.Path
	meta := TrackMetadata{URI: uri, MIMEType: stream.MimeType}
	if len(stream.Segments) > 0 {
		t := stream.Segments[0].Track
		meta.Title, meta.Artist, meta.Album = t.Title, t.Artist, t.Release.Title
		if t.Release.Artwork != nil {
			meta.ArtURI = uri + "/artwork"
		}
	}
	if err := o.Device.SetAVTransportURI(o.ctx, uri, BuildDIDL(meta)); err != nil {
		return err
	}
	o.path, o.seq = info.Path, &stream.Seq
	o.state = "STOPPED"
	o.seconds, o.lastRel = 0, 0
	o.started = time.Time{}
	o.useClock, o.needsStream = false, false
	if err := o.Device.Play(o.ctx); err != nil {
		return err
	}
	o.setState("PLAYING")
	return o.report("status", "playing", nil)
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
