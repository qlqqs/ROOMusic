package program

import (
	"context"
	"database/sql"
	"math"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

const rateWindow = 5 * time.Minute

type rateBucket struct {
	second          int64
	requests, items int64
}

type queueMetrics struct {
	state, reason, source string
	buckets               [rateWindow / time.Second]rateBucket
}

func (w *Worker) queueMetricsLocked(subject string) *queueMetrics {
	m := w.metrics[subject]
	if m == nil {
		m = &queueMetrics{state: "idle"}
		w.metrics[subject] = m
	}
	return m
}

func (w *Worker) setQueueState(subject, state, reason string, pause *sources.QueuePause) {
	w.mu.Lock()
	defer w.mu.Unlock()
	m := w.queueMetricsLocked(subject)
	m.state, m.reason, m.source = state, reason, ""
	if pause != nil {
		m.source = pause.Source
	}
}

func (w *Worker) cooling(subject string) bool {
	w.mu.RLock()
	m := w.metrics[subject]
	source := ""
	if m != nil {
		source = m.source
	}
	w.mu.RUnlock()
	return source != "" && w.policy.Pause(source) != nil
}

func (w *Worker) nextDelay(ctx context.Context) (time.Duration, error) {
	var due sql.NullTime
	now := w.opts.Now()
	err := w.db.QueryRowContext(ctx, `SELECT min(next_attempt_at) FROM curation_work_states WHERE subject IN ('release','plugin_release') AND next_attempt_at>$1
        AND (status='unmatched' OR status='try_later' AND result ? 'retry')`, now).Scan(&due)
	if err != nil {
		return 0, err
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	delay := w.opts.PollInterval
	if due.Valid {
		delay = min(delay, due.Time.Sub(now))
	}
	for _, m := range w.metrics {
		if m.source != "" {
			if pause := w.policy.Pause(m.source); pause != nil {
				delay = min(delay, pause.RetryAt.Sub(now))
			}
		}
	}
	return delay, nil
}

func (w *Worker) recordQueueEvent(subject string, request bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	m := w.queueMetricsLocked(subject)
	second := w.opts.Now().Unix()
	b := &m.buckets[uint64(second)%uint64(len(m.buckets))]
	if b.second != second {
		*b = rateBucket{second: second}
	}
	if request {
		b.requests++
	} else {
		w.lastCompletion = w.opts.Now()
		b.items++
	}
}

// 最近五分钟的实测速度包含请求间隔和来源冷却。缓存命中不触发请求计数。
func (w *Worker) queueSnapshot(subject string, now time.Time) (curation.QueueProgress, string, string) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p := curation.QueueProgress{ID: subject, State: "idle"}
	m := w.metrics[subject]
	if m == nil {
		return p, "", ""
	}
	p.State = m.state
	elapsed := min(rateWindow, now.Sub(w.created)).Seconds()
	if elapsed > 0 {
		var requests, items int64
		start, end := now.Add(-rateWindow).Unix(), now.Unix()
		for _, b := range m.buckets {
			if b.second > start && b.second <= end {
				requests += b.requests
				items += b.items
			}
		}
		if requests > 0 {
			speed := float64(requests) / elapsed
			p.SuccessfulRequestsPerSecond = &speed
		}
		if items > 0 {
			speed := float64(items) / elapsed
			p.CompletedItemsPerSecond = &speed
		}
	}
	return p, m.reason, m.source
}

// 同一队列可有多个来源，任一可用时保留该队列自己的统计。
func inactiveQueueSource(subject string, list []curation.SourceSettings) *curation.SourceSettings {
	var caps []sources.Capability
	switch subject {
	case "release":
		caps = []sources.Capability{sources.ReleaseLookup}
	case "plugin_release":
		caps = []sources.Capability{sources.AlbumSearch, sources.TrackSearch}
	case "fingerprint":
		caps = []sources.Capability{sources.FingerprintLookup}
	case "lyrics":
		caps = []sources.Capability{sources.LyricsLookup}
	case "artwork":
		caps = []sources.Capability{sources.CoverArt, sources.AlbumTracks}
	case "album_description":
		caps = []sources.Capability{sources.ReleaseDescriptionLookup}
	case "artist_media":
		caps = []sources.Capability{sources.ArtistImageLookup, sources.ArtistBioLookup}
	}
	var inactive *curation.SourceSettings
	for i := range list {
		s := &list[i]
		if !slices.ContainsFunc(caps, func(cap sources.Capability) bool { return slices.Contains(s.Capabilities, cap) }) {
			continue
		}
		if s.Active {
			return nil
		}
		if inactive == nil {
			inactive = s
		}
	}
	return inactive
}

type subjectCounts struct {
	remaining, ready, stable int64
	waitSource, waitReason   *string
	retryAt                  *time.Time
}

func (w *Worker) allQueueCounts(ctx context.Context, now time.Time) (map[string]subjectCounts, error) {
	query := queueCandidates("work.subject=ANY($1::text[])") + `, totals AS (
 SELECT subject,count(*) remaining,count(*) FILTER(WHERE stable AND due AND dependencies_ready) ready,
 count(*) FILTER(WHERE stable) stable FROM candidates GROUP BY subject
 ), waits AS (
 SELECT DISTINCT ON(subject) subject,retry_source,retry_reason,next_attempt_at FROM candidates
 WHERE subject IN ('release','plugin_release') AND stable AND NOT due AND retry_source IS NOT NULL
 ORDER BY subject,next_attempt_at,target_id)
 SELECT subject,remaining,ready,stable,retry_source,retry_reason,next_attempt_at FROM totals LEFT JOIN waits USING(subject)`
	rows, err := w.db.QueryContext(ctx, query, curation.ProgramQueueSubjects[:], now, w.policy.Pause("musicbrainz") != nil)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]subjectCounts)
	for rows.Next() {
		var subject string
		var c subjectCounts
		if err := rows.Scan(&subject, &c.remaining, &c.ready, &c.stable, &c.waitSource, &c.waitReason, &c.retryAt); err != nil {
			return nil, err
		}
		out[subject] = c
	}
	return out, rows.Err()
}

func (w *Worker) QueueProgress(ctx context.Context) (curation.ProgramQueues, error) {
	var result curation.ProgramQueues
	now := w.opts.Now()
	global := w.State()
	list, err := w.sources.List(ctx)
	if err != nil {
		return result, err
	}
	counts, err := w.allQueueCounts(ctx, now)
	if err != nil {
		return result, err
	}
	for i, subject := range curation.ProgramQueueSubjects {
		p, reason, source := w.queueSnapshot(subject, now)
		c := counts[subject]
		remaining, ready, stable := c.remaining, c.ready, c.stable
		p.Remaining, p.Ready = remaining, ready
		if global != "running" && p.State == "running" {
			p.State = "idle"
		}
		if source != "" {
			if pause := w.policy.Pause(source); pause != nil {
				reason = pause.Reason
				p.Source, p.RetryAt = &pause.Source, &pause.RetryAt
			} else {
				p.State, reason = "idle", ""
			}
		}
		if remaining > 0 && ready == 0 && c.waitSource != nil && c.waitReason != nil && c.retryAt != nil {
			p.State, reason = "paused", *c.waitReason
			p.Source, p.RetryAt = c.waitSource, c.retryAt
			if active := w.policy.Pause(*p.Source); active != nil {
				p.RetryAt = &active.RetryAt
				reason = active.Reason
			}
		}
		inactive := inactiveQueueSource(subject, list)
		switch {
		case global == "disabled" || global == "paused" || global == "waiting_for_scan":
			p.State, reason = global, global
			p.Source, p.RetryAt = nil, nil
		case inactive != nil:
			p.State, reason = "disabled", "source_disabled"
			p.Source, p.RetryAt, p.InactiveReason = &inactive.ID, nil, inactive.InactiveReason
			for _, key := range inactive.Keys {
				if !key.Optional && !key.Configured {
					p.MissingKey = key.Name
					break
				}
			}
			p.Ready = 0
		case p.Remaining == 0:
			p.State = "idle"
			reason = ""
			p.Source, p.RetryAt = nil, nil
		case p.State != "running" && reason != "source_disabled" && p.RetryAt == nil:
			p.State, reason = "idle", ""
			if p.Ready == 0 && (stable == 0 || subject != "plugin_release") {
				reason = "waiting_for_stability"
				if stable > 0 {
					reason = "waiting_for_fingerprint"
				}
			}
		}
		if reason != "" {
			p.PauseReason = &reason
			if subject != "release" || global == "disabled" || global == "paused" || global == "waiting_for_scan" {
				p.Ready = 0
			}
		}
		if p.InactiveReason != nil {
			p.ETASeconds = nil
		} else if remaining == 0 {
			eta := int64(0)
			p.ETASeconds = &eta
		} else if p.CompletedItemsPerSecond != nil && (reason == "" || p.RetryAt != nil) {
			seconds := float64(remaining) / *p.CompletedItemsPerSecond
			if p.RetryAt != nil {
				seconds += max(0, p.RetryAt.Sub(now).Seconds())
			}
			eta := int64(math.Ceil(seconds))
			p.ETASeconds = &eta
		}
		result[i] = p
	}
	return result, nil
}
