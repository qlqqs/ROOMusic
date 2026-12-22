package identity

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"
	"time"
)

// sourceBegin 在协程里开始一次登录核对，结果从通道取回；排队时协程阻塞在等待通道上。
type sourceBegin struct {
	attempt *Attempt
	err     error
}

func beginAsync(limiter *LoginThrottle, ctx context.Context, username, source string) <-chan sourceBegin {
	result := make(chan sourceBegin, 1)
	go func() {
		attempt, err := limiter.Begin(ctx, username, source, [8]byte{})
		result <- sourceBegin{attempt, err}
	}()
	return result
}

// collect 取回已经返回的结果，仍在排队的留在 pending。
func collect(pending []<-chan sourceBegin) (started []*Attempt, errs []error, still []<-chan sourceBegin) {
	for _, ch := range pending {
		select {
		case r := <-ch:
			if r.attempt != nil {
				started = append(started, r.attempt)
			}
			if r.err != nil {
				errs = append(errs, r.err)
			}
		default:
			still = append(still, ch)
		}
	}
	return started, errs, still
}

// 同一来源换着用户名并发：核对中的数量不超过来源额度减去窗口内失败数，结束一个才放行一个。
func TestLoginThrottleSourceInflightBounded(t *testing.T) {
	for _, failures := range []int{0, 5} {
		t.Run(fmt.Sprintf("已有失败%d次", failures), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				limiter := NewLoginThrottle(newThrottleClock().read)
				for i := range failures {
					failThrottle(t, limiter, fmt.Sprint("failed-", i), "source", [8]byte{})
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var pending []<-chan sourceBegin
				for i := range sourceLimit + 6 {
					pending = append(pending, beginAsync(limiter, ctx, fmt.Sprint("user-", i), "source"))
				}
				synctest.Wait()
				started, errs, pending := collect(pending)
				if len(errs) != 0 {
					t.Fatalf("名额用完应排队而不是报错：%v", errs)
				}
				if want := sourceLimit - failures; len(started) != want {
					t.Fatalf("同时核对 %d 个，期望 %d 个", len(started), want)
				}
				started[0].Succeeded()
				synctest.Wait()
				next, errs, pending := collect(pending)
				if len(next) != 1 || len(errs) != 0 {
					t.Fatalf("结束一个核对后放行 %d 个、报错 %v，期望正好放行一个", len(next), errs)
				}
				cancel()
				synctest.Wait()
				for _, attempt := range append(started[1:], next...) {
					attempt.Abandon()
				}
				if _, _, still := collect(pending); len(still) != 0 {
					t.Fatal("取消后仍有请求在排队")
				}
			})
		})
	}
}

// 改密码按用户限速，不占来源名额：来源名额用完时照常核对。
func TestLoginThrottlePasswordSkipsSourceInflight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limiter := NewLoginThrottle(newThrottleClock().read)
		var held []*Attempt
		for i := range sourceLimit {
			held = append(held, beginThrottle(t, limiter, fmt.Sprint("user-", i), "", [8]byte{}))
		}
		for i := range sourceLimit + 5 {
			attempt, err := limiter.BeginPassword(throttleContext(t), fmt.Sprint("member-", i), [8]byte{})
			if err != nil || attempt == nil {
				t.Fatalf("改密码核对被来源名额挡住：attempt=%v err=%v", attempt, err)
			}
			defer attempt.Succeeded()
		}
		for _, attempt := range held {
			attempt.Succeeded()
		}
	})
}

// 清理过期状态与满表淘汰都不能移除仍有核对中的来源，否则名额计数丢失、额度被绕过。
func TestLoginThrottleSourceWithInflightSurvivesSweepAndEviction(t *testing.T) {
	for _, tc := range []struct {
		name  string
		evict bool
	}{{"清理", false}, {"满表淘汰", true}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				clock := newThrottleClock()
				limiter := NewLoginThrottle(clock.read)
				var held []*Attempt
				for i := range sourceLimit {
					held = append(held, beginThrottle(t, limiter, fmt.Sprint("user-", i), "busy", [8]byte{}))
				}
				clock.advance(time.Minute)
				if tc.evict {
					// 其他来源都有更晚的失败，最旧的是没有失败记录的 busy。
					for i := 0; len(limiter.sources) < maxSources; i++ {
						failThrottle(t, limiter, "curator", fmt.Sprint("other-", i), [8]byte{})
					}
					failThrottle(t, limiter, "curator", "overflow", [8]byte{})
				} else {
					beginThrottle(t, limiter, "curator", "other", [8]byte{}).Succeeded()
				}
				ctx, cancel := context.WithCancel(context.Background())
				late := beginAsync(limiter, ctx, "late", "busy")
				synctest.Wait()
				select {
				case r := <-late:
					t.Fatalf("来源被移除后名额计数丢失，放行了第 %d 个：%+v", sourceLimit+1, r)
				default:
				}
				cancel()
				synctest.Wait()
				for _, attempt := range held {
					attempt.Succeeded()
				}
			})
		})
	}
}

// 已锁定的账号立即得到账号等待，不先在来源名额上排队。
func TestLoginThrottleLockedAccountNotQueuedOnSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limiter := NewLoginThrottle(newThrottleClock().read)
		for range accountThreshold {
			failThrottle(t, limiter, "victim", "source", [8]byte{})
		}
		var held []*Attempt
		for i := range sourceLimit - accountThreshold {
			held = append(held, beginThrottle(t, limiter, fmt.Sprint("user-", i), "source", [8]byte{}))
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		result := beginAsync(limiter, ctx, "victim", "source")
		synctest.Wait()
		select {
		case r := <-result:
			requireThrottle(t, r.attempt, r.err, "account", time.Minute)
		default:
			t.Fatal("已锁定的账号在来源名额上排队")
		}
		for _, attempt := range held {
			attempt.Succeeded()
		}
	})
}

// 排队期间核对中的请求都失败、来源进入暂停：排队的请求醒来得到来源等待，不再核对。
func TestLoginThrottleQueuedSourceRequestSeesPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limiter := NewLoginThrottle(newThrottleClock().read)
		var held []*Attempt
		for i := range sourceLimit {
			held = append(held, beginThrottle(t, limiter, fmt.Sprint("user-", i), "source", [8]byte{}))
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		late := beginAsync(limiter, ctx, "late", "source")
		synctest.Wait()
		select {
		case r := <-late:
			t.Fatalf("来源名额已满仍放行：%+v", r)
		default:
		}
		for _, attempt := range held {
			attempt.Failed()
		}
		synctest.Wait()
		select {
		case r := <-late:
			if !requireThrottle(t, r.attempt, r.err, "source", sourcePause).Started {
				t.Fatal("醒来的请求应开始来源暂停")
			}
		default:
			t.Fatal("来源暂停后排队的请求没有醒来")
		}
	})
}
