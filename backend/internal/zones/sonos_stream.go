package zones

import (
	"errors"
	"io"
	"os"
	"sync/atomic"
)

var ErrSonosRendering = errors.New("Sonos 音频文件正在渲染")

type sonosFile struct {
	path  string
	ready chan struct{}
	err   error
}

// 写入和播放头独立推进；句柄关闭会终止渲染、撤销令牌并移除文件。
func (s *Service) prepareSonosFile(userID string, z *zoneRuntime, h *renderHandle) {
	media := &sonosFile{ready: make(chan struct{})}
	f, openErr := os.CreateTemp(s.options.TempDir, "sonos-*.flac")
	if openErr == nil {
		media.path = f.Name()
	}
	h.file, h.taken = media, true
	zoneID := z.persisted.ZoneID
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		media.err = openErr
		if openErr == nil {
			n, err := io.Copy(f, h.session.Body())
			media.err = errors.Join(err, f.Close())
			if n == 0 && media.err == nil {
				media.err = io.ErrUnexpectedEOF
			}
		}
		close(media.ready)
		if media.err != nil {
			select {
			case <-h.done:
				return
			default:
			}
			s.reportAsync("sonos_file", userID, zoneID, media.err)
			s.deliverRenderEvent(userID, z, h, Event{Kind: "file_failed", EntryID: h.entryID})
		}
	}()
}

func (s *Service) SonosStream(userID, sessionID string, seq int64) (UPnPStreamInfo, error) {
	out, err := s.findOutput(userID, sessionID)
	if err != nil {
		return UPnPStreamInfo{}, err
	}
	z := out.zone
	z.mu.Lock()
	defer z.mu.Unlock()
	h := z.handleFor(&seq)
	if outputError(out) != nil || !out.managed || h == nil || h.file == nil {
		return UPnPStreamInfo{}, ErrStreamGone
	}
	select {
	case <-h.file.ready:
	default:
		return UPnPStreamInfo{Ready: h.file.ready}, ErrSonosRendering
	}
	if h.file.err != nil {
		return UPnPStreamInfo{}, ErrStreamGone
	}
	if h.upnp == nil {
		h.upnp = s.newStreamToken(out, h)
		s.upnpStreams.Store(h.upnp.key, h.upnp)
	}
	info := UPnPStreamInfo{Path: "/sonos/streams/" + h.upnp.key + "/audio.flac", Delivered: h.delivered.Load()}
	if c, ok := h.session.(interface{ CompletedDuration() float64 }); ok {
		info.DurationSeconds = c.CompletedDuration()
	}
	return info, nil
}

type SonosStreamFile struct {
	*os.File
	Done      <-chan struct{}
	delivered *atomic.Bool
}

func (f SonosStreamFile) MarkDelivered() { f.delivered.Store(true) }

func (s *Service) OpenSonosFile(key string) (SonosStreamFile, error) {
	value, ok := s.upnpStreams.Load(key)
	if !ok || s.closed.Load() {
		return SonosStreamFile{}, ErrStreamGone
	}
	t := value.(*upnpStreamToken)
	z := t.output.zone
	z.mu.Lock()
	defer z.mu.Unlock()
	h := t.handle
	if h == nil || h.file == nil || h.upnp != t || outputError(t.output) != nil {
		return SonosStreamFile{}, ErrStreamGone
	}
	f, err := os.Open(h.file.path)
	return SonosStreamFile{File: f, Done: h.done, delivered: &h.delivered}, err
}

// 区锁内重新选择后继，已有文件仍适用时保留其令牌。
func (s *Service) refreshSonosNext(user string, z *zoneRuntime, current *renderHandle) {
	next, ok := s.nextRenderEntry(z, current.entryID)
	if ok {
		if h := z.nextHandle; h == nil || h.entryID != next.EntryID {
			s.openNext(user, z, next.EntryID, 0)
		}
	} else if z.nextHandle != nil {
		z.clearNext()
	}
}
