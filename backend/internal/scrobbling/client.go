package scrobbling

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type track struct {
	playID, trackID, title, artist, album, albumArtist, recordingMBID, releaseMBID string
	start                                                                          time.Time
	durationMS, position                                                           int
	history                                                                        bool
}

type retryError struct{ delay time.Duration }

var errListenRejected = fmt.Errorf("upstream_rejected: %w", ErrUnavailable)
var errRemoteMissing = errors.New("remote_not_found")

func (*retryError) Error() string { return "upstream_unavailable" }
func (*retryError) Unwrap() error { return ErrUnavailable }

// 同一地址的授权、计次和正在播放共享许可，闲置地址不会永久占用限速表。
type rateEntry struct {
	limiter  *sources.Limiter
	users    int
	until    time.Time
	cooldown time.Time
}
type addressLimits struct {
	mu     sync.Mutex
	byHost map[string]*rateEntry
}

func (l *addressLimits) acquire(host string) (*rateEntry, func(time.Duration)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.byHost == nil {
		l.byHost = make(map[string]*rateEntry)
	}
	for k, v := range l.byHost {
		if v.users == 0 && now.After(v.until) {
			delete(l.byHost, k)
		}
	}
	entry := l.byHost[host]
	if entry == nil {
		entry = &rateEntry{limiter: sources.NewLimiter(time.Second, nil, nil)}
		l.byHost[host] = entry
	}
	entry.users++
	return entry, func(delay time.Duration) {
		l.mu.Lock()
		defer l.mu.Unlock()
		entry.users--
		expiry := time.Now().Add(max(delay, time.Second))
		if expiry.After(entry.until) {
			entry.until = expiry
		}
	}
}

func (s *Service) request(ctx context.Context, tx *sql.Tx, role string, req *http.Request, result any, lastfm bool) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client, err := s.client(ctx, tx, role)
	if err != nil {
		return ErrUnavailable
	}
	defer client.CloseIdleConnections()
	req = req.WithContext(ctx)
	req.Header.Set("User-Agent", sources.UserAgent())
	entry, release := s.rates.acquire(strings.ToLower(req.URL.Hostname()) + ":" + effectivePort(req))
	var delay time.Duration
	defer func() { release(delay) }()
	return entry.limiter.Do(ctx, func() error {
		s.rates.mu.Lock()
		cooldown := time.Until(entry.cooldown)
		s.rates.mu.Unlock()
		if cooldown > 0 {
			return &retryError{cooldown}
		}
		resp, err := client.Do(req)
		if errors.Is(err, egress.ErrDenied) {
			return egress.ErrDenied
		}
		if err != nil {
			return ErrUnavailable
		}
		defer resp.Body.Close()
		if resp.StatusCode == 429 || resp.StatusCode >= 500 || resp.Header.Get("X-RateLimit-Remaining") == "0" {
			for _, header := range []string{"X-RateLimit-Reset-In", "Retry-After"} {
				value := resp.Header.Get(header)
				if seconds, err := strconv.ParseInt(value, 10, 32); err == nil && seconds > 0 {
					delay = time.Duration(seconds) * time.Second
					break
				}
				if t, err := http.ParseTime(value); err == nil && t.After(time.Now()) {
					delay = time.Until(t)
					break
				}
			}
			if resp.StatusCode == http.StatusTooManyRequests && delay == 0 {
				delay = 30 * time.Second
			}
			if delay > 0 {
				s.rates.mu.Lock()
				entry.cooldown = time.Now().Add(delay)
				s.rates.mu.Unlock()
			}
			if resp.StatusCode == 429 || resp.StatusCode >= 500 {
				return &retryError{delay}
			}
		}
		if !lastfm && resp.StatusCode == 401 {
			return ErrCredential
		}
		if !lastfm && resp.StatusCode == http.StatusBadRequest {
			return errListenRejected
		}
		if !lastfm && resp.StatusCode == http.StatusNotFound {
			return errRemoteMissing
		}
		if !lastfm && resp.StatusCode != 200 {
			return ErrUnavailable
		}
		// Last.fm 的 400 仍可能包含授权错误，先解析其协议错误代码。
		if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(result); err != nil {
			if resp.StatusCode == http.StatusBadRequest {
				return errListenRejected
			}
			return ErrUnavailable
		}
		if lastfm {
			if err := result.(*lastResponse).failure(); err != nil {
				if err == ErrUnavailable && resp.StatusCode == http.StatusBadRequest {
					return errListenRejected
				}
				return err
			}
		}
		if resp.StatusCode == http.StatusBadRequest {
			return errListenRejected
		}
		if resp.StatusCode != 200 {
			return ErrUnavailable
		}
		return nil
	})
}

func effectivePort(req *http.Request) string {
	if p := req.URL.Port(); p != "" {
		return p
	}
	if req.URL.Scheme == "https" {
		return "443"
	}
	return "80"
}

type batchResult struct {
	done      []string
	delivered []string
	sent      bool
	nextLimit int
}
