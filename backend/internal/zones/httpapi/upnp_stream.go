package httpapi

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

type StreamArtwork func(ctx context.Context, resourceID string, head bool) (mime string, data []byte, err error)

func (h *Handlers) WithStreamArtwork(read StreamArtwork) *Handlers {
	h.streamArtwork = read
	return h
}

func (h *Handlers) upnpResource(artwork bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h.serveUPnPResource(w, r, artwork)
	}
}

func (h *Handlers) serveUPnPResource(w http.ResponseWriter, r *http.Request, artwork bool) {
	source, ok := h.streamSource(w, r)
	if !ok {
		return
	}
	stream, err := h.service.OpenUPnPStream(r.Context(), r.PathValue("token"), !artwork && r.Method == http.MethodGet)
	if !h.streamFound(w, r, source, err) {
		return
	}
	if artwork {
		h.serveUPnPArtwork(w, r, stream.ArtworkID)
		return
	}
	streamingHeaders(w, stream.MimeType)
	w.Header().Set("Accept-Ranges", "none")
	w.Header().Set("transferMode.dlna.org", "Streaming")
	w.Header().Set("contentFeatures.dlna.org", "DLNA.ORG_OP=00;DLNA.ORG_CI=1;DLNA.ORG_FLAGS=01700000000000000000000000000000")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	defer stream.FinishDelivery()
	r, finish := h.responseLifetime(w, r, stream.Done)
	defer finish()
	if http.NewResponseController(w).Flush() == nil && copyStream(r.Context(), w, stream.Body) {
		stream.MarkDelivered()
	}
}

func (h *Handlers) serveUPnPArtwork(w http.ResponseWriter, r *http.Request, resourceID string) {
	if resourceID == "" || h.streamArtwork == nil {
		httpserver.WriteError(w, r, http.StatusNotFound, "not_found", i18n.T("封面不存在。", "Cover art not found."))
		return
	}
	head := r.Method == http.MethodHead
	mime, data, err := h.streamArtwork(r.Context(), resourceID, head)
	if err != nil {
		httpserver.WriteError(w, r, http.StatusNotFound, "not_found", i18n.T("封面不存在。", "Cover art not found."))
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if !head {
		_, _ = w.Write(data)
	}
}

func (h *Handlers) streamThrottled(w http.ResponseWriter, r *http.Request, err error) bool {
	if err == nil {
		return false
	}
	throttled := err.(*identity.ThrottledError)
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(throttled.RetryAfter.Seconds()))))
	httpserver.WriteError(w, r, http.StatusTooManyRequests, "too_many_attempts", i18n.T("请稍后重试。", "Try again later."))
	return true
}

func (h *Handlers) streamSource(w http.ResponseWriter, r *http.Request) (string, bool) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		httpserver.WriteError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", i18n.T("请求的操作不受支持。", "The requested action is not supported."))
		return "", false
	}
	source := identity.SourceOf(r.RemoteAddr)
	if h.streamThrottled(w, r, h.streamThrottle.Check(source)) {
		return "", false
	}
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	ip := peer.Addr().Unmap()
	if err != nil {
		ip, _ = netip.ParseAddr(r.RemoteAddr)
		ip = ip.Unmap()
	}
	local := ip.IsLoopback() || ip.Is4() && (ip.IsPrivate() || ip.IsLinkLocalUnicast())

	if !local {
		h.streamFound(w, r, source, zones.ErrStreamGone)
		return "", false
	}
	return source, true
}
func (h *Handlers) streamFound(w http.ResponseWriter, r *http.Request, source string, err error) bool {
	if errors.Is(err, zones.ErrStreamGone) {
		if !h.streamThrottled(w, r, h.streamThrottle.Failed(source)) {
			httpserver.WriteError(w, r, http.StatusNotFound, "not_found", i18n.T("音频流不存在。", "Audio stream not found."))
		}
		return false
	}
	if err != nil {
		writeError(w, r, err)
		return false
	}
	return true
}
func (h *Handlers) sonosFile(w http.ResponseWriter, r *http.Request) {
	source, ok := h.streamSource(w, r)
	if !ok {
		return
	}
	file, err := h.service.OpenSonosFile(r.PathValue("token"))
	if !h.streamFound(w, r, source, err) {
		return
	}
	defer file.Close()
	r, finish := h.responseLifetime(w, r, file.Done)
	defer finish()
	w.Header().Set("Content-Type", "audio/flac")
	response := &sonosContentWriter{mediaContentWriter: mediaContentWriter{w}}
	http.ServeContent(response, r, "audio.flac", time.Time{}, file)
	if r.Method == http.MethodGet && response.expected > 0 && response.written == response.expected {
		file.MarkDelivered()
	}
}

// 完整交付一次 GET 或字节范围后，输出轮询才可用播放头判断自然结束。
type sonosContentWriter struct {
	mediaContentWriter
	expected, written int64
}

func (w *sonosContentWriter) WriteHeader(status int) {
	if status == http.StatusOK || status == http.StatusPartialContent {
		w.expected, _ = strconv.ParseInt(w.Header().Get("Content-Length"), 10, 64)
	}
	w.mediaContentWriter.WriteHeader(status)
}
func (w *sonosContentWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.written += int64(n)
	return n, err
}
