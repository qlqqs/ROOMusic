package sources

import (
	"context"
	"slices"
	"sync"
	"time"
)

// QueuePriority 决定同时等候一个来源的后台工作怎样取得下一次许可。
type QueuePriority uint8

const (
	QueueNormal QueuePriority = iota
	QueueModelLookup
	QueueLocalComplete
	QueueArtistMedia
)

type queueKey struct{}
type identificationKey struct{}

// WithIdentification 区分识别请求的无效响应和影响整个来源的临时故障。
func WithIdentification(ctx context.Context) context.Context {
	return context.WithValue(ctx, identificationKey{}, true)
}

type queueRequest struct {
	policy   *QueuePolicy
	priority QueuePriority
	success  func(string)
	own      *ownPauses
}

// ownPauses 记下本次工作的请求自己引起的暂停。插件的上游先失败、插件随后才返回错误，两步算同一次。
type ownPauses struct {
	mu    sync.Mutex
	until map[string]time.Time
}

type QueuePause struct {
	Source  string
	Reason  string
	RetryAt time.Time
	// Caused 表示暂停由本次工作的请求引起；碰上别的请求引起的暂停时为假。
	Caused bool
}

func (p *QueuePause) Error() string { return p.Source + ": " + p.Reason }
func (p *QueuePause) Unwrap() error { return ErrTryLater }

type queueSourceState struct {
	pause        QueuePause
	level        int
	networkError bool
}

// QueuePolicy 在当前实例的各队列之间共享，每个来源单独记录冷却窗口。
// 窗口内称为“暂停”；窗口已过、还没有真实成功的称为“未恢复”，此时只该发试探请求。
type QueuePolicy struct {
	mu               sync.Mutex
	now              func() time.Time
	sources          map[string]queueSourceState
	changed          chan struct{}
	recoveredSources map[string]bool
	checks           map[string]SourceCheck
}

// SourceCheck 把来源最近一次成功的请求或插件调用再做一遍，返回这次有没有成功。
type SourceCheck func(context.Context) bool

func NewQueuePolicy(now func() time.Time) *QueuePolicy {
	if now == nil {
		now = time.Now
	}
	return &QueuePolicy{now: now, sources: make(map[string]queueSourceState), changed: make(chan struct{}, 1), recoveredSources: make(map[string]bool), checks: make(map[string]SourceCheck)}
}

// Context 将限速优先级与实际出站成功的回调附在本次工作上，保留原有来源闸门。
func (q *QueuePolicy) Context(ctx context.Context, priority QueuePriority, success func(string)) context.Context {
	if _, ok := ctx.Value(backgroundKey{}).(caller); !ok {
		ctx = WithBackground(ctx)
	}
	return context.WithValue(ctx, queueKey{}, queueRequest{q, priority, success, &ownPauses{until: make(map[string]time.Time)}})
}

// attribute 标出本次工作自己引起的暂停。窗口被别的请求重开或延长后期限不同，不再算自己的。
func (r queueRequest) attribute(pause *QueuePause) *QueuePause {
	if pause == nil {
		return nil
	}
	r.own.mu.Lock()
	defer r.own.mu.Unlock()
	if pause.Caused {
		r.own.until[pause.Source] = pause.RetryAt
	} else if until, ok := r.own.until[pause.Source]; ok && until.Equal(pause.RetryAt) {
		pause.Caused = true
	}
	return pause
}

func (q *QueuePolicy) Pause(source string) *QueuePause {
	q.mu.Lock()
	defer q.mu.Unlock()
	pause := q.sources[source].pause
	if q.now().Before(pause.RetryAt) {
		return &pause
	}
	return nil
}

func QueueRecoveryTime(ctx context.Context, source string) time.Time {
	if queue, ok := ctx.Value(queueKey{}).(queueRequest); ok {
		if pause := queue.policy.Pause(source); pause != nil {
			return pause.RetryAt
		}
	}
	return time.Time{}
}

// Unavailable 用于返回暂时不可用但没有 HTTP 响应详情的来源。
func (q *QueuePolicy) Unavailable(ctx context.Context, source string) *QueuePause {
	pause := q.failed(source, "source_unavailable", 0, false)
	if queue, ok := ctx.Value(queueKey{}).(queueRequest); ok {
		return queue.attribute(pause)
	}
	return pause
}

func (q *QueuePolicy) failed(source, reason string, retryAfter time.Duration, network bool) *QueuePause {
	q.mu.Lock()
	defer q.mu.Unlock()
	s := q.sources[source]
	now := q.now()
	if now.Before(s.pause.RetryAt) {
		if until := now.Add(retryAfter); until.After(s.pause.RetryAt) {
			s.pause.RetryAt = until
			q.sources[source] = s
		}
		return &s.pause
	}
	if network && !s.networkError {
		s.networkError = true
		q.sources[source] = s
		return nil
	}
	s.networkError = false
	s.level = min(8, s.level+1)
	cooldown := max(min(3*time.Minute, SourceRetryDelay(s.level-1)), retryAfter)
	s.pause = QueuePause{Source: source, Reason: reason, RetryAt: now.Add(cooldown)}
	q.sources[source] = s
	opened := s.pause
	opened.Caused = true
	return &opened
}

// SourceRetryDelay 按此前已排定的连续重试次数计算下一次等待。
func SourceRetryDelay(previous int) time.Duration {
	return min(10*time.Minute, 5*time.Second<<min(previous, 7))
}

// recovered 记一次真实成功。check 供以后核对来源，为空时沿用上一次记下的。
func (q *QueuePolicy) recovered(source string, check SourceCheck) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if s := q.sources[source]; !s.pause.RetryAt.IsZero() {
		q.recoveredSources[source] = true
		select {
		case q.changed <- struct{}{}:
		default:
		}
	}
	delete(q.sources, source)
	if check != nil {
		q.checks[source] = check
	}
}

// Abandon 清掉已停用来源的失败记录：它不会再有成功的请求，等它的工作要按恢复处理，重新排队后跳过它。
func (q *QueuePolicy) Abandon(source string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.sources, source)
	q.recoveredSources[source] = true
}

type sourceCheckKey struct{}

// Works 核对来源：把它最近一次成功的请求再发一次。known 为假表示启动以来还没有成功过的请求。
// 成功按恢复处理；失败不再加长来源的退避，引起核对的那次失败已经加过。
func (q *QueuePolicy) Works(ctx context.Context, source string) (works, known bool) {
	q.mu.Lock()
	check := q.checks[source]
	q.mu.Unlock()
	if check == nil {
		return false, false
	}
	if !check(context.WithValue(ctx, sourceCheckKey{}, true)) {
		return false, true
	}
	q.recovered(source, nil)
	return true, true
}

// QueueRecovered 供一次调用发多个上游请求的来源（插件）宣布恢复：成败看整次调用，不看单个请求。
func QueueRecovered(ctx context.Context, source string, check SourceCheck) {
	if queue, ok := ctx.Value(queueKey{}).(queueRequest); ok {
		queue.policy.recovered(source, check)
	}
}

type outboundKey struct{}

// Outbound 记下一次调用向上游请求的情况。
type Outbound struct {
	mu       sync.Mutex
	answered bool
	cached   []func()
}

// TrackOutbound 开始记录 ctx 上的请求。
func TrackOutbound(ctx context.Context) (context.Context, *Outbound) {
	o := &Outbound{}
	return context.WithValue(ctx, outboundKey{}, o), o
}

// Answered 报告有没有真正出站并成功的请求（2xx 或 404），命中缓存不算。
func (o *Outbound) Answered() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.answered
}

// Discard 删掉这次用到的缓存响应，下次重新请求上游。
func (o *Outbound) Discard() {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, remove := range o.cached {
		remove()
	}
	o.cached = nil
}

func markOutbound(ctx context.Context) {
	if o, ok := ctx.Value(outboundKey{}).(*Outbound); ok {
		o.mu.Lock()
		o.answered = true
		o.mu.Unlock()
	}
}

func (r *Requester) trackCached(ctx context.Context, key string) {
	if o, ok := ctx.Value(outboundKey{}).(*Outbound); ok {
		o.mu.Lock()
		o.cached = append(o.cached, func() { r.cache.remove(ctx, key) })
		o.mu.Unlock()
	}
}

// Unrecovered 列出还没恢复的来源，expired 是其中窗口已过、可以试探的。
func (q *QueuePolicy) Unrecovered() (all, expired []string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.now()
	for id, s := range q.sources {
		if s.pause.RetryAt.IsZero() {
			continue
		}
		all = append(all, id)
		if !now.Before(s.pause.RetryAt) {
			expired = append(expired, id)
		}
	}
	slices.Sort(all)
	slices.Sort(expired)
	return all, expired
}

// NextRetry 返回最早到期的暂停窗口，没有时为零。
func (q *QueuePolicy) NextRetry() time.Time {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.now()
	var next time.Time
	for _, s := range q.sources {
		if at := s.pause.RetryAt; now.Before(at) && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	return next
}

// HasFailure 在冷却已到期、首个真实响应尚未回来时仍为真。
func (q *QueuePolicy) HasFailure(id string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return !q.sources[id].pause.RetryAt.IsZero()
}

func (q *QueuePolicy) Changes() <-chan struct{} { return q.changed }

func (q *QueuePolicy) RecoveredSources() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	var ids []string
	for id := range q.recoveredSources {
		if q.sources[id].pause.RetryAt.IsZero() {
			ids = append(ids, id)
		}
	}
	clear(q.recoveredSources)
	return ids
}

// RestorePause 在重启后的首次取项前恢复持久等待行记录的期限。
func (q *QueuePolicy) RestorePause(p QueuePause) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.now().Before(p.RetryAt) && p.RetryAt.After(q.sources[p.Source].pause.RetryAt) {
		q.sources[p.Source] = queueSourceState{pause: p, level: 1}
	}
}

type limiterWaitKey struct{}

// WithLimiterWait 在等候来源限速前调用 begin、等完后调用它返回的函数，调用方据此把排队时间排除在自己的时限外。
func WithLimiterWait(ctx context.Context, begin func() (end func())) context.Context {
	return context.WithValue(ctx, limiterWaitKey{}, begin)
}

func limiterWait(ctx context.Context) func() {
	if begin, ok := ctx.Value(limiterWaitKey{}).(func() func()); ok {
		return begin()
	}
	return func() {}
}
