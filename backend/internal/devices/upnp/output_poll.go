package upnp

import (
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/zones"
)

func (o *outputSession) poll() error {
	state, err := o.Device.GetTransportInfo(o.ctx)
	if err != nil {
		return err
	}
	if o.seq == nil {
		return nil
	}
	if state == "TRANSITIONING" {
		return nil
	}
	wasPlaying := o.state == "PLAYING"
	promoted := false
	var rel time.Duration
	if o.SonosRooms != nil || state == "PLAYING" {
		uri, position, err := o.Device.TrackPosition(o.ctx)
		if err != nil {
			return err
		}
		rel = position
		if o.SonosRooms != nil && uri != "" {
			switch {
			case o.nextPath != "" && uri == o.BaseURL+o.nextPath:
				seq := o.nextSeq
				result, err := o.Zones.ReportOutput(o.ctx, o.UserID, o.SessionID, zones.ReportOutputInput{Kind: "status", Status: "playing", StreamSeq: &seq, StreamSeconds: rel.Seconds()})
				if err != nil {
					return err
				}
				o.zone = result.Zone
				if o.zone.Stream == nil || o.zone.Stream.Seq != seq {
					o.invalidNextSeq = seq
					o.retireNext()
					return o.skipRetired()
				}
				promoted = true
				o.retiredPaths = nil
				o.seq, o.path = &seq, o.nextPath
				o.nextSeq, o.nextPath = 0, ""
				o.seconds, o.lastRel, o.useClock = rel.Seconds(), rel, false
				o.started = time.Now()
			case o.retiredPaths[uri]:
				return o.skipRetired()
			case uri != o.BaseURL+o.path:
				if coordinator, ok := strings.CutPrefix(uri, "x-rincon:"); ok && coordinator != "" && coordinator != o.Device.Sonos.UUID {
					return ErrExternalGroup
				}
				return ErrExternalControl
			}
		}
	}
	if state == "PLAYING" {
		now := time.Now()
		if !wasPlaying {
			o.setState(state)
		}
		if wasPlaying && !promoted && rel <= o.lastRel {
			o.useClock = true
		}
		if !o.useClock {
			o.seconds = rel.Seconds()
			o.started = now
		}
		o.lastRel = rel
		if !wasPlaying && o.zone.Intent == "pause" {
			if err := o.remote("play"); err != nil {
				return err
			}
		}
		return o.report("status", "playing", nil)
	}
	if state != "PAUSED_PLAYBACK" && state != "STOPPED" && state != "NO_MEDIA_PRESENT" {
		return nil
	}
	if wasPlaying {
		o.setState(state)
		if state != "PAUSED_PLAYBACK" {
			ended, err := o.atEnd()
			if err != nil {
				return err
			}
			if ended {
				if o.zone.NextStream != nil {
					o.ended = true
					return o.push(o.zone.NextStream)
				}
				return o.report("ended", "paused", nil)
			}
			o.needsStream = true
		}
		if o.zone.Intent == "play" {
			if err := o.remote("pause"); err != nil {
				return err
			}
		}
		return o.report("status", "paused", nil)
	}
	return nil
}

// 设备可能已将整首短曲缓存起来；交付完毕时仍需核对实际播放头，区分遥控 Stop。
func (o *outputSession) atEnd() (bool, error) {
	info, err := o.streamInfo(*o.seq)
	if err != nil || !info.Delivered {
		return false, err
	}
	if info.DurationSeconds > 0 {
		return o.position()+1 >= info.DurationSeconds, nil
	}
	stream := o.zone.Stream
	if stream == nil || len(stream.Segments) == 0 {
		return true, nil
	}
	last := stream.Segments[len(stream.Segments)-1]
	if last.Track.DurationSeconds == nil {
		return true, nil
	}
	end := last.StreamStartSeconds + *last.Track.DurationSeconds - last.TrackStartSeconds
	return o.position()+1 >= end, nil
}

func (o *outputSession) remote(command string) error {
	result, err := o.Zones.CommandFromOutput(o.ctx, o.UserID, o.SessionID, command)
	if err == nil {
		o.zone = result.Zone
	}
	return err
}

// 已经切入撤销文件时，从控制面的有效后继继续。新文件尚未完成时保持停止。
func (o *outputSession) skipRetired() error {
	if !o.ended {
		if err := o.Device.Stop(o.ctx); err != nil {
			return err
		}
		o.ended = true
		o.setState("STOPPED")
	}
	return o.apply()
}
