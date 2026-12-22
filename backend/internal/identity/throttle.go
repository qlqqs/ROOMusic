package identity

import (
	"context"
	"crypto/sha256"
	"net/netip"
	"sync"
	"time"
)

const (
	accountThreshold = 5
	baseWait         = time.Minute
	maxWait          = 15 * time.Minute
	accountForget    = 24 * time.Hour
	sourceLimit      = 30
	sourceWindow     = time.Minute
	sourcePause      = time.Minute
	maxAccounts      = 10000
	maxSources       = 4096
)

// SourceOf 只解析 TCP 对端；IPv4 保留完整地址，IPv6 按 /64 合并，不读取转发头。
func SourceOf(remoteAddr string) string {
	addressPort, err := netip.ParseAddrPort(remoteAddr)
	address := addressPort.Addr()
	if err != nil {
		address, err = netip.ParseAddr(remoteAddr)
		if err != nil {
			return "unknown"
		}
	}
	address = address.WithZone("").Unmap()
	if address.Is4() {
		return address.String()
	}
	return netip.PrefixFrom(address, 64).Masked().String()
}

// LoginThrottle 拥有单实例内的有界限速状态；时钟由装配方注入，没有后台协程。
// 只有核对失败才计数：同一组合同时核对的数量不超过剩余失败额度，超出的请求排队等待，
// 因此锁定前能尝试的猜测数以阈值为上界，合法的并发请求也不会被当成失败。
// 同一来源换着用户名并发也一样：核对中的请求占来源名额，名额用完时排队。
type LoginThrottle struct {
	mu        sync.Mutex
	now       func() time.Time
	accounts  map[accountKey]*accountState
	sources   map[string]*sourceState
	lastSweep time.Time
}

type accountKey struct {
	username [32]byte
	source   string
	password bool // 改密码使用独立命名空间，不能与登录用户名碰撞。
}

type accountState struct {
	fingerprint [8]byte
	failures    int
	lastFailure time.Time
	lockedUntil time.Time
	inflight    int
	released    chan struct{} // 有核对结束时关闭并换新，唤醒排队的请求。
}

type sourceState struct {
	failures    []time.Time
	pausedUntil time.Time
	lastFailure time.Time
	inflight    int
	released    chan struct{} // 有核对结束时关闭并换新，唤醒排队的请求。
}

// ThrottledError 表示尚需等待；Started 仅在来源暂停刚开始的那次拒绝时为真。
type ThrottledError struct {
	Scope      string
	RetryAfter time.Duration
	Started    bool
}

func (e *ThrottledError) Error() string { return "too many attempts" }

// Attempt 占用一个核对名额；核对后必须调用 Succeeded、Failed 或 Abandon 之一释放名额。
type Attempt struct {
	throttle  *LoginThrottle
	key       accountKey
	account   *accountState
	source    *sourceState // 改密码不计入来源，为 nil。
	failures  int
	lockedFor time.Duration
	done      bool
}

// NewLoginThrottle 创建限速器；nil 时钟使用真实时间。
func NewLoginThrottle(now func() time.Time) *LoginThrottle {
	if now == nil {
		now = time.Now
	}
	return &LoginThrottle{now: now, accounts: make(map[accountKey]*accountState), sources: make(map[string]*sourceState)}
}

// Begin 在核对密码前原子检查来源与账号，并占用一个核对名额；source 应来自 SourceOf。
// 名额用满时排队，直到有核对结束、账号被锁定或 ctx 结束。
func (t *LoginThrottle) Begin(ctx context.Context, username, source string, fingerprint [8]byte) (*Attempt, error) {
	return t.begin(ctx, accountKey{username: sha256.Sum256([]byte(username)), source: source}, fingerprint)
}

// BeginPassword 按用户 ID 限制当前密码核对，不占用登录的来源额度。
func (t *LoginThrottle) BeginPassword(ctx context.Context, userID string, fingerprint [8]byte) (*Attempt, error) {
	return t.begin(ctx, accountKey{username: sha256.Sum256([]byte("password:" + userID)), password: true}, fingerprint)
}

func (t *LoginThrottle) begin(ctx context.Context, key accountKey, fingerprint [8]byte) (*Attempt, error) {
	for {
		attempt, wait, err := t.tryBegin(key, fingerprint)
		if attempt != nil || err != nil {
			return attempt, err
		}
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// tryBegin 返回占到的名额，或在名额用满时返回需要等待的通道。
func (t *LoginThrottle) tryBegin(key accountKey, fingerprint [8]byte) (*Attempt, <-chan struct{}, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if now.Sub(t.lastSweep) >= time.Minute {
		t.sweep(now)
	}
	if !key.password {
		if err := t.checkSourceLocked(key.source, now); err != nil {
			return nil, nil, err
		}
	}
	state := t.accounts[key]
	if state != nil && state.fingerprint != fingerprint {
		// 密码已变：旧状态脱离映射，仍在核对的旧尝试只改它自己的状态。
		delete(t.accounts, key)
		state = nil
	}
	if state != nil && state.failures > 0 && !now.Before(state.lastFailure.Add(accountForget)) {
		state.failures, state.lockedUntil = 0, time.Time{}
	}
	if state != nil && now.Before(state.lockedUntil) {
		return nil, nil, &ThrottledError{Scope: "account", RetryAfter: state.lockedUntil.Sub(now)}
	}
	var src *sourceState
	if !key.password {
		src = t.sources[key.source]
		if src == nil {
			t.makeSourceRoom(now)
			src = &sourceState{failures: make([]time.Time, 0, sourceLimit)}
			t.sources[key.source] = src
		}
		// 窗口内的失败和核对中的请求一起占名额，核对结果出来前不会超出来源额度。
		if src.inflight >= sourceLimit-len(src.failures) {
			if src.released == nil {
				src.released = make(chan struct{})
			}
			return nil, src.released, nil
		}
	}
	if state == nil {
		t.makeAccountRoom(now)
		state = &accountState{fingerprint: fingerprint}
		t.accounts[key] = state
	}
	if state.inflight >= max(1, accountThreshold-state.failures) {
		if state.released == nil {
			state.released = make(chan struct{})
		}
		return nil, state.released, nil
	}
	state.inflight++
	if src != nil {
		src.inflight++
	}
	return &Attempt{throttle: t, key: key, account: state, source: src}, nil, nil
}

// checkSource 不占额度，在查用户之前挡住已暂停或已耗尽额度的来源。
// Begin 会在同一把锁下再次核对，覆盖查库期间的并发失败。
func (t *LoginThrottle) checkSource(source string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.checkSourceLocked(source, t.now())
}

func (t *LoginThrottle) checkSourceLocked(source string, now time.Time) error {
	src := t.sources[source]
	if src == nil {
		return nil
	}
	if now.Before(src.pausedUntil) {
		return &ThrottledError{Scope: "source", RetryAfter: src.pausedUntil.Sub(now)}
	}
	src.prune(now)
	if len(src.failures) >= sourceLimit {
		src.pausedUntil = now.Add(sourcePause)
		return &ThrottledError{Scope: "source", RetryAfter: sourcePause, Started: true}
	}
	return nil
}

// recordSourceFailureLocked 把一次已确认的失败计入来源窗口。
func (t *LoginThrottle) recordSourceFailureLocked(source string, now time.Time) {
	src := t.sources[source]
	if src == nil {
		t.makeSourceRoom(now)
		src = &sourceState{failures: make([]time.Time, 0, sourceLimit)}
		t.sources[source] = src
	}
	src.failures = append(src.failures, now)
	src.lastFailure = now
}

func (s *sourceState) prune(now time.Time) {
	retained := s.failures[:0]
	for _, at := range s.failures {
		if at.After(now.Add(-sourceWindow)) {
			retained = append(retained, at)
		}
	}
	s.failures = retained
}

// Succeeded 释放名额并清除此组合的失败计数；旧尝试不能清除指纹更新、遗忘或淘汰后重建的状态。
func (a *Attempt) Succeeded() {
	a.finish(func(t *LoginThrottle, state *accountState, _ time.Time) {
		if t.accounts[a.key] == state {
			state.failures, state.lockedUntil = 0, time.Time{}
		}
	})
}

// Failed 释放名额并记一次失败：账号到阈值开始等待，登录还计入来源窗口。
func (a *Attempt) Failed() {
	a.finish(func(t *LoginThrottle, state *accountState, now time.Time) {
		state.failures++
		state.lastFailure = now
		a.failures = state.failures
		if state.failures >= accountThreshold {
			wait := maxWait
			if shift := state.failures - accountThreshold; shift < 4 {
				wait = baseWait << shift
			}
			state.lockedUntil = now.Add(wait)
			a.lockedFor = wait
		}
		if !a.key.password {
			t.recordSourceFailureLocked(a.key.source, now)
		}
	})
}

// Abandon 只释放名额，用于底层故障：既不算成功也不算失败。
func (a *Attempt) Abandon() {
	a.finish(func(*LoginThrottle, *accountState, time.Time) {})
}

func (a *Attempt) finish(record func(*LoginThrottle, *accountState, time.Time)) {
	t := a.throttle
	t.mu.Lock()
	defer t.mu.Unlock()
	if a.done {
		return
	}
	a.done = true
	state := a.account
	state.inflight--
	now := t.now()
	if src := a.source; src != nil {
		src.inflight--
	}
	record(t, state, now)
	if state.released != nil {
		close(state.released)
		state.released = nil
	}
	if state.inflight == 0 && state.failures == 0 && t.accounts[a.key] == state {
		delete(t.accounts, a.key)
	}
	if src := a.source; src != nil {
		if src.released != nil {
			close(src.released)
			src.released = nil
		}
		if src.inflight == 0 && len(src.failures) == 0 && !now.Before(src.pausedUntil) && t.sources[a.key.source] == src {
			delete(t.sources, a.key.source)
		}
	}
}

// Failures 返回 Failed 记录后的连续失败数快照，避免日志随并发尝试变化。
func (a *Attempt) Failures() int { return a.failures }

// LockedFor 返回本次失败触发的等待；没有触发时为零。
func (a *Attempt) LockedFor() time.Duration { return a.lockedFor }

func (t *LoginThrottle) sweep(now time.Time) {
	for key, state := range t.accounts {
		if state.inflight == 0 && !now.Before(state.lockedUntil) && !now.Before(state.lastFailure.Add(accountForget)) {
			delete(t.accounts, key)
		}
	}
	for source, state := range t.sources {
		state.prune(now)
		if state.inflight == 0 && len(state.failures) == 0 && !now.Before(state.pausedUntil) {
			delete(t.sources, source)
		}
	}
	t.lastSweep = now
}

func (t *LoginThrottle) makeAccountRoom(now time.Time) {
	if len(t.accounts) < maxAccounts {
		return
	}
	t.sweep(now)
	if len(t.accounts) < maxAccounts {
		return
	}
	// 只淘汰没有核对在进行的状态；全部在核对时允许短暂超出上限，数量受并发请求约束。
	var oldest *accountKey
	var oldestTime time.Time
	for key, state := range t.accounts {
		if state.inflight == 0 && (oldest == nil || state.lastFailure.Before(oldestTime)) {
			oldest, oldestTime = &key, state.lastFailure
		}
	}
	if oldest != nil {
		delete(t.accounts, *oldest)
	}
}

func (t *LoginThrottle) makeSourceRoom(now time.Time) {
	if len(t.sources) < maxSources {
		return
	}
	t.sweep(now)
	if len(t.sources) < maxSources {
		return
	}
	// 与账号相同：只淘汰没有核对在进行的来源，全部在核对时允许短暂超出上限。
	var oldest *string
	var oldestTime time.Time
	for source, state := range t.sources {
		if state.inflight == 0 && (oldest == nil || state.lastFailure.Before(oldestTime)) {
			oldest, oldestTime = &source, state.lastFailure
		}
	}
	if oldest != nil {
		delete(t.sources, *oldest)
	}
}

func RetryAfterSeconds(wait time.Duration) int64 {
	seconds := int64(wait / time.Second)
	if wait%time.Second != 0 {
		seconds++
	}
	return max(1, seconds)
}
