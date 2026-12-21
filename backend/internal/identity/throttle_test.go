package identity

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type throttleClock struct{ now time.Time }

func newThrottleClock() *throttleClock {
	return &throttleClock{now: time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)}
}

func (c *throttleClock) read() time.Time         { return c.now }
func (c *throttleClock) advance(d time.Duration) { c.now = c.now.Add(d) }

// throttleContext 给每次 Begin 设上限：名额排队写错时测试报错而不是挂起。
func throttleContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func beginThrottle(t *testing.T, limiter *LoginThrottle, username, source string, fingerprint [8]byte) *Attempt {
	t.Helper()
	attempt, err := limiter.Begin(throttleContext(t), username, source, fingerprint)
	if err != nil || attempt == nil {
		t.Fatalf("开始尝试 %q/%q：attempt=%v err=%v", username, source, attempt, err)
	}
	return attempt
}

// failThrottle 占一个核对名额并记一次失败，返回带失败快照的尝试。
func failThrottle(t *testing.T, limiter *LoginThrottle, username, source string, fingerprint [8]byte) *Attempt {
	t.Helper()
	attempt := beginThrottle(t, limiter, username, source, fingerprint)
	attempt.Failed()
	return attempt
}

func failPassword(t *testing.T, limiter *LoginThrottle, userID string, fingerprint [8]byte) *Attempt {
	t.Helper()
	attempt, err := limiter.BeginPassword(throttleContext(t), userID, fingerprint)
	if err != nil || attempt == nil {
		t.Fatalf("开始改密码核对 %q：attempt=%v err=%v", userID, attempt, err)
	}
	attempt.Failed()
	return attempt
}

func requireThrottle(t *testing.T, attempt *Attempt, err error, scope string, wait time.Duration) *ThrottledError {
	t.Helper()
	var throttled *ThrottledError
	if attempt != nil || !errors.As(err, &throttled) {
		t.Fatalf("应拒绝且不返回尝试：attempt=%v err=%v", attempt, err)
	}
	if throttled.Scope != scope || throttled.RetryAfter != wait {
		t.Fatalf("限速结果：%+v，期望 %s/%s", throttled, scope, wait)
	}
	return throttled
}

func throttleAccount(limiter *LoginThrottle, username, source string) *accountState {
	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	return limiter.accounts[accountKey{username: sha256.Sum256([]byte(username)), source: source}]
}

// waitQueued 等到该组合有请求在排队（等待通道已建立），证明后续断言走的是排队路径。
func waitQueued(t *testing.T, limiter *LoginThrottle, username, source string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		limiter.mu.Lock()
		state := limiter.accounts[accountKey{username: sha256.Sum256([]byte(username)), source: source}]
		queued := state != nil && state.released != nil
		limiter.mu.Unlock()
		if queued {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("请求没有进入排队")
}

func TestLoginThrottleThresholdBackoffAndRejectedAttemptsDoNotCount(t *testing.T) {
	clock := newThrottleClock()
	limiter := NewLoginThrottle(clock.read)
	fingerprint := [8]byte{1}
	for failure := 1; failure <= 4; failure++ {
		attempt := failThrottle(t, limiter, "curator", "source-a", fingerprint)
		if attempt.Failures() != failure || attempt.LockedFor() != 0 {
			t.Fatalf("第 %d 次不应锁定：%d/%s", failure, attempt.Failures(), attempt.LockedFor())
		}
	}
	for index, wait := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute} {
		attempt := failThrottle(t, limiter, "curator", "source-a", fingerprint)
		if attempt.Failures() != index+5 || attempt.LockedFor() != wait {
			t.Fatalf("第 %d 次：%d/%s，期望 %s", index+5, attempt.Failures(), attempt.LockedFor(), wait)
		}
		// 多次拒绝既不加账号次数，也不加来源额度或延长等待。
		clock.advance(wait - time.Nanosecond)
		for rejected := 0; rejected < 35; rejected++ {
			next, err := limiter.Begin(context.Background(), "curator", "source-a", fingerprint)
			requireThrottle(t, next, err, "account", time.Nanosecond)
		}
		if index == 0 && len(limiter.sources["source-a"].failures) != 5 {
			t.Fatalf("来源窗口记了 %d 次，期望只记 5 次真实失败", len(limiter.sources["source-a"].failures))
		}
		clock.advance(time.Nanosecond)
	}
}

func TestLoginThrottleSuccessClearsOnlyThisCombination(t *testing.T) {
	limiter := NewLoginThrottle(newThrottleClock().read)
	for i := 0; i < 4; i++ {
		failThrottle(t, limiter, "curator", "source-a", [8]byte{})
		failThrottle(t, limiter, "curator", "source-b", [8]byte{})
	}
	success := beginThrottle(t, limiter, "curator", "source-a", [8]byte{})
	success.Succeeded()
	success.Succeeded()
	for failure := 1; failure <= 4; failure++ {
		attempt := failThrottle(t, limiter, "curator", "source-a", [8]byte{})
		if attempt.Failures() != failure || attempt.LockedFor() != 0 {
			t.Fatalf("成功后未清零：%d/%s", attempt.Failures(), attempt.LockedFor())
		}
	}
	other := failThrottle(t, limiter, "curator", "source-b", [8]byte{})
	if other.Failures() != 5 || other.LockedFor() != time.Minute {
		t.Fatal("成功不应清除另一来源")
	}
	a, err := limiter.Begin(context.Background(), "curator", "source-b", [8]byte{})
	requireThrottle(t, a, err, "account", time.Minute)
}

func TestLoginThrottleSourceIsolationAndExactUsername(t *testing.T) {
	limiter := NewLoginThrottle(newThrottleClock().read)
	for i := 0; i < 5; i++ {
		failThrottle(t, limiter, "curator", "source-a", [8]byte{})
	}
	a, err := limiter.Begin(context.Background(), "curator", "source-a", [8]byte{})
	requireThrottle(t, a, err, "account", time.Minute)
	for _, pair := range [][2]string{{"curator", "source-b"}, {"Curator", "source-a"}, {" curator", "source-a"}, {"curator ", "source-a"}} {
		if failThrottle(t, limiter, pair[0], pair[1], [8]byte{}).Failures() != 1 {
			t.Fatal("来源或原样用户名没有隔离")
		}
	}
}

func TestLoginThrottleSourceLimitPauseAndRejectedAttemptsDoNotCount(t *testing.T) {
	clock := newThrottleClock()
	limiter := NewLoginThrottle(clock.read)
	for i := 0; i < 30; i++ {
		failThrottle(t, limiter, fmt.Sprint(i), "source-a", [8]byte{})
	}
	a, err := limiter.Begin(context.Background(), "next", "source-a", [8]byte{})
	if !requireThrottle(t, a, err, "source", time.Minute).Started {
		t.Fatal("第 31 次应开始来源暂停")
	}
	failThrottle(t, limiter, "next", "source-b", [8]byte{})
	clock.advance(30 * time.Second)
	for i := 0; i < 35; i++ {
		a, err = limiter.Begin(context.Background(), "next", "source-a", [8]byte{})
		if requireThrottle(t, a, err, "source", 30*time.Second).Started {
			t.Fatal("重复拒绝不应重新开始暂停")
		}
	}
	clock.advance(30 * time.Second)
	if failThrottle(t, limiter, "next", "source-a", [8]byte{}).Failures() != 1 {
		t.Fatal("被拒绝的尝试被计数")
	}
	if len(limiter.sources["source-a"].failures) != 1 {
		t.Fatal("暂停期间不应增加来源额度")
	}
}

func TestLoginThrottleSourceSlidingWindowBoundary(t *testing.T) {
	for _, elapsed := range []time.Duration{time.Minute - time.Nanosecond, time.Minute, 61 * time.Second} {
		t.Run(elapsed.String(), func(t *testing.T) {
			clock := newThrottleClock()
			limiter := NewLoginThrottle(clock.read)
			failThrottle(t, limiter, "first", "source", [8]byte{})
			clock.advance(time.Second)
			for i := 1; i < 30; i++ {
				failThrottle(t, limiter, fmt.Sprint(i), "source", [8]byte{})
			}
			clock.advance(elapsed - time.Second)
			a, err := limiter.Begin(context.Background(), "next", "source", [8]byte{})
			if elapsed < time.Minute {
				requireThrottle(t, a, err, "source", time.Minute)
				return
			}
			if err != nil || a == nil {
				t.Fatalf("满一分钟的失败应过期：%v", err)
			}
			a.Failed()
			want := 30
			if elapsed == 61*time.Second {
				want = 1
			}
			if got := len(limiter.sources["source"].failures); got != want {
				t.Fatalf("窗口保留 %d，期望 %d", got, want)
			}
		})
	}
}

// 并发猜错密码：同时核对的数量不超过剩余失败额度，锁定前最多核对阈值次。
func TestLoginThrottleConcurrentWrongPasswordsBoundedByThreshold(t *testing.T) {
	limiter := NewLoginThrottle(newThrottleClock().read)
	start := make(chan struct{})
	results := make(chan error, 16)
	var verified atomic.Int32
	var group sync.WaitGroup
	for i := 0; i < 16; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			attempt, err := limiter.Begin(throttleContext(t), "curator", "source", [8]byte{})
			if err == nil {
				verified.Add(1)
				time.Sleep(time.Millisecond)
				attempt.Failed()
			}
			results <- err
		}()
	}
	close(start)
	group.Wait()
	close(results)
	denied := 0
	for err := range results {
		if err == nil {
			continue
		}
		requireThrottle(t, nil, err, "account", time.Minute)
		denied++
	}
	if verified.Load() != accountThreshold || denied != 16-accountThreshold {
		t.Fatalf("锁定前核对了 %d 次、拒绝 %d 次，期望核对 %d 次", verified.Load(), denied, accountThreshold)
	}
}

// 同一组正确凭据的并发核对：全部放行、排队而不是拒绝，不留下失败计数或来源失败。
func TestLoginThrottleConcurrentCorrectCredentialsNeverCount(t *testing.T) {
	limiter := NewLoginThrottle(newThrottleClock().read)
	start := make(chan struct{})
	errs := make(chan error, 20)
	var holding, peak atomic.Int32
	var group sync.WaitGroup
	for i := 0; i < 20; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			attempt, err := limiter.Begin(throttleContext(t), "curator", "source", [8]byte{7})
			if err != nil {
				errs <- err
				return
			}
			now := holding.Add(1)
			for {
				seen := peak.Load()
				if now <= seen || peak.CompareAndSwap(seen, now) {
					break
				}
			}
			time.Sleep(5 * time.Millisecond)
			holding.Add(-1)
			attempt.Succeeded()
		}()
	}
	close(start)
	group.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("正确凭据的并发请求被拒绝：%v", err)
	}
	if peak.Load() > accountThreshold {
		t.Fatalf("同时核对 %d 个，超过名额 %d", peak.Load(), accountThreshold)
	}
	if state := throttleAccount(limiter, "curator", "source"); state != nil {
		t.Fatalf("正确凭据留下了账号状态：failures=%d inflight=%d", state.failures, state.inflight)
	}
	if limiter.sources["source"] != nil {
		t.Fatal("正确凭据计入了来源失败")
	}
	// 失败计数为 0：之后仍有完整的 5 次额度。
	for failure := 1; failure <= accountThreshold; failure++ {
		if got := failThrottle(t, limiter, "curator", "source", [8]byte{7}).Failures(); got != failure {
			t.Fatalf("第 %d 次失败计为 %d", failure, got)
		}
	}
}

func TestLoginThrottleQueuedAttemptThrottledWhenAccountLocks(t *testing.T) {
	limiter := NewLoginThrottle(newThrottleClock().read)
	held := make([]*Attempt, accountThreshold)
	for i := range held {
		held[i] = beginThrottle(t, limiter, "curator", "source", [8]byte{})
	}
	queued := make(chan error, 1)
	go func() {
		attempt, err := limiter.Begin(throttleContext(t), "curator", "source", [8]byte{})
		if attempt != nil {
			attempt.Abandon()
		}
		queued <- err
	}()
	waitQueued(t, limiter, "curator", "source")
	for _, attempt := range held {
		attempt.Failed()
	}
	requireThrottle(t, nil, <-queued, "account", time.Minute)
}

func TestLoginThrottleQueuedAttemptHonoursContextAndProceedsOnRelease(t *testing.T) {
	limiter := NewLoginThrottle(newThrottleClock().read)
	held := make([]*Attempt, accountThreshold)
	for i := range held {
		held[i] = beginThrottle(t, limiter, "curator", "source", [8]byte{})
	}
	ctx, cancel := context.WithCancel(context.Background())
	canceled := make(chan error, 1)
	go func() {
		attempt, err := limiter.Begin(ctx, "curator", "source", [8]byte{})
		if attempt != nil {
			attempt.Abandon()
		}
		canceled <- err
	}()
	waitQueued(t, limiter, "curator", "source")
	cancel()
	if err := <-canceled; !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后应退出排队：%v", err)
	}
	if state := throttleAccount(limiter, "curator", "source"); state.inflight != accountThreshold || state.failures != 0 {
		t.Fatalf("取消的排队请求改变了状态：inflight=%d failures=%d", state.inflight, state.failures)
	}
	proceeded := make(chan *Attempt, 1)
	go func() {
		attempt, err := limiter.Begin(throttleContext(t), "curator", "source", [8]byte{})
		if err != nil {
			t.Error(err)
		}
		proceeded <- attempt
	}()
	waitQueued(t, limiter, "curator", "source")
	held[0].Succeeded()
	if attempt := <-proceeded; attempt == nil {
		t.Fatal("名额释放后排队请求应继续")
	} else {
		attempt.Succeeded()
	}
	for _, attempt := range held[1:] {
		attempt.Succeeded()
	}
	if throttleAccount(limiter, "curator", "source") != nil {
		t.Fatal("全部成功后应清除账号状态")
	}
}

// 底层故障用 Abandon：只释放名额，既不清掉已有失败，也不新记失败。
func TestLoginThrottleAbandonKeepsFailures(t *testing.T) {
	limiter := NewLoginThrottle(newThrottleClock().read)
	for i := 0; i < 3; i++ {
		failThrottle(t, limiter, "curator", "source", [8]byte{})
	}
	abandoned := beginThrottle(t, limiter, "curator", "source", [8]byte{})
	abandoned.Abandon()
	abandoned.Failed()
	if abandoned.Failures() != 0 {
		t.Fatal("已结束的尝试不能再记失败")
	}
	if state := throttleAccount(limiter, "curator", "source"); state.failures != 3 || state.inflight != 0 {
		t.Fatalf("Abandon 后 failures=%d inflight=%d，期望 3/0", state.failures, state.inflight)
	}
	if got := len(limiter.sources["source"].failures); got != 3 {
		t.Fatalf("来源窗口 %d 次，期望 3 次", got)
	}
	if got := failThrottle(t, limiter, "curator", "source", [8]byte{}).Failures(); got != 4 {
		t.Fatalf("Abandon 之后的失败计为 %d，期望 4", got)
	}
}

func TestLoginThrottleFingerprintResetAndSourcePause(t *testing.T) {
	clock := newThrottleClock()
	limiter := NewLoginThrottle(clock.read)
	for i := 0; i < 5; i++ {
		failThrottle(t, limiter, "curator", "source", [8]byte{1})
	}
	replacement := failThrottle(t, limiter, "curator", "source", [8]byte{2})
	if replacement.Failures() != 1 || replacement.LockedFor() != 0 {
		t.Fatal("新指纹应立即解除账号锁")
	}
	for i := 0; i < 24; i++ {
		failThrottle(t, limiter, fmt.Sprint(i), "source", [8]byte{})
	}
	a, err := limiter.Begin(context.Background(), "curator", "source", [8]byte{3})
	requireThrottle(t, a, err, "source", time.Minute)
	clock.advance(time.Minute)
	if failThrottle(t, limiter, "curator", "source", [8]byte{3}).Failures() != 1 {
		t.Fatal("来源恢复后新密码应可尝试")
	}
}

func TestLoginThrottleForgetsAt24Hours(t *testing.T) {
	clock := newThrottleClock()
	limiter := NewLoginThrottle(clock.read)
	for i := 0; i < 5; i++ {
		failThrottle(t, limiter, "curator", "source", [8]byte{})
	}
	clock.advance(24*time.Hour - time.Nanosecond)
	if failThrottle(t, limiter, "curator", "source", [8]byte{}).Failures() != 6 {
		t.Fatal("未满 24 小时不应遗忘")
	}
	clock.advance(24 * time.Hour)
	attempt := failThrottle(t, limiter, "curator", "source", [8]byte{})
	if attempt.Failures() != 1 || attempt.LockedFor() != 0 {
		t.Fatal("最后一次失败满 24 小时应遗忘")
	}
}

func TestLoginThrottleBoundedAccountsEvictOldestAndSweep(t *testing.T) {
	clock := newThrottleClock()
	limiter := NewLoginThrottle(clock.read)
	// 最早建立但仍在核对的状态不能被淘汰，否则它的名额与失败会丢失。
	busy, err := limiter.BeginPassword(throttleContext(t), "busy", [8]byte{})
	if err != nil {
		t.Fatal(err)
	}
	oldest := failPassword(t, limiter, "oldest", [8]byte{})
	clock.advance(time.Nanosecond)
	for i := 2; i < maxAccounts; i++ {
		failPassword(t, limiter, fmt.Sprint(i), [8]byte{})
	}
	if len(limiter.accounts) != maxAccounts {
		t.Fatal("账号表未灌满")
	}
	latest := failPassword(t, limiter, "latest", [8]byte{})
	if latest.Failures() != 1 || len(limiter.accounts) != maxAccounts {
		t.Fatal("满表后应记录新键")
	}
	if _, ok := limiter.accounts[oldest.key]; ok {
		t.Fatal("应淘汰最旧的空闲账号")
	}
	if _, ok := limiter.accounts[busy.key]; !ok {
		t.Fatal("仍在核对的账号被淘汰")
	}
	busy.Abandon()
	clock.advance(24 * time.Hour)
	failThrottle(t, limiter, "sweep", "source", [8]byte{})
	if len(limiter.accounts) != 1 {
		t.Fatalf("过期账号未清理：%d", len(limiter.accounts))
	}
}

func TestLoginThrottleBoundedSourcesEvictOldestAndSweep(t *testing.T) {
	clock := newThrottleClock()
	limiter := NewLoginThrottle(clock.read)
	failThrottle(t, limiter, "curator", "oldest", [8]byte{})
	clock.advance(time.Nanosecond)
	for i := 1; i < maxSources; i++ {
		failThrottle(t, limiter, "curator", fmt.Sprint(i), [8]byte{})
	}
	failThrottle(t, limiter, "curator", "latest", [8]byte{})
	if len(limiter.sources) != maxSources || limiter.sources["latest"] == nil || limiter.sources["oldest"] != nil {
		t.Fatal("来源表应有界并淘汰最旧来源")
	}
	clock.advance(time.Minute)
	failThrottle(t, limiter, "curator", "sweep", [8]byte{})
	if len(limiter.sources) != 1 {
		t.Fatalf("窗口过期来源未清理：%d", len(limiter.sources))
	}
}

// 密码更新后旧状态脱离映射：仍在核对的旧尝试成功，不能清掉新状态的失败。
func TestLoginThrottleStaleSuccessCannotClearReplacedState(t *testing.T) {
	limiter := NewLoginThrottle(newThrottleClock().read)
	old := beginThrottle(t, limiter, "curator", "source", [8]byte{1})
	current := failThrottle(t, limiter, "curator", "source", [8]byte{2})
	old.Succeeded()
	next := failThrottle(t, limiter, "curator", "source", [8]byte{2})
	if current.Failures() != 1 || next.Failures() != 2 {
		t.Fatal("旧尝试清除了重建状态")
	}
}

func TestLoginThrottlePasswordNamespaceHasNoSourceQuota(t *testing.T) {
	limiter := NewLoginThrottle(newThrottleClock().read)
	login := failThrottle(t, limiter, "password:member", "", [8]byte{})
	for i := 0; i < 35; i++ {
		if failPassword(t, limiter, fmt.Sprint(i), [8]byte{}).Failures() != 1 {
			t.Fatal("改密码不应占来源额度")
		}
	}
	for i := 1; i <= 5; i++ {
		if failPassword(t, limiter, "member", [8]byte{}).Failures() != i {
			t.Fatal("改密码命名空间应独立")
		}
	}
	a, err := limiter.BeginPassword(context.Background(), "member", [8]byte{})
	requireThrottle(t, a, err, "account", time.Minute)
	if failThrottle(t, limiter, "password:member", "", [8]byte{}).Failures() != 2 || login.Failures() != 1 {
		t.Fatal("登录不应与改密码键碰撞，次数快照应稳定")
	}
}

func TestLoginThrottlePasswordSuccessClearsSameFingerprint(t *testing.T) {
	limiter := NewLoginThrottle(newThrottleClock().read)
	for cycle := 0; cycle < 2; cycle++ {
		for failure := 1; failure <= 4; failure++ {
			if got := failPassword(t, limiter, "member", [8]byte{1}).Failures(); got != failure {
				t.Fatalf("改密码成功后未清零：第 %d 次计为 %d", failure, got)
			}
		}
		attempt, err := limiter.BeginPassword(throttleContext(t), "member", [8]byte{1})
		if err != nil {
			t.Fatal(err)
		}
		attempt.Succeeded()
	}
}

func TestSourceOf(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"192.0.2.5:1234", "192.0.2.5"}, {"192.0.2.5", "192.0.2.5"},
		{"[2001:db8:1:2::1234]:5678", "2001:db8:1:2::/64"}, {"2001:db8:1:2:ffff::1", "2001:db8:1:2::/64"},
		{"[fe80::1234%eth0]:443", "fe80::/64"}, {"fe80::abcd%eth1", "fe80::/64"},
		{"[::ffff:192.0.2.5]:80", "192.0.2.5"}, {"::ffff:192.0.2.5", "192.0.2.5"},
		{"garbage", "unknown"}, {"", "unknown"}, {"proxy.example:80", "unknown"}, {"192.0.2.5:99999", "unknown"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			if got := SourceOf(tc.input); got != tc.want {
				t.Fatalf("SourceOf(%q)=%q，期望 %q", tc.input, got, tc.want)
			}
		})
	}
}

// 直接核对键不存原始用户名，避免超长用户名成为驻留内存。
func TestLoginThrottleHashesUsernameKey(t *testing.T) {
	limiter := NewLoginThrottle(newThrottleClock().read)
	attempt := beginThrottle(t, limiter, "curator", "source", [8]byte{})
	if attempt.key.username != sha256.Sum256([]byte("curator")) {
		t.Fatal("账号键应只保留用户名摘要")
	}
}
