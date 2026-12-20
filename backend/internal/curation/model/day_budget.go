package model

import (
	"context"
	"sync"
)

// dayBudget 让在途的模型请求按回复上限占用日余量，返回后按实际用量结算，并发请求合计不超过日上限。
// 整理和手动艺人联网的请求都由本进程的调度器发出，占用只留在内存，不落库。
type dayBudget struct {
	mu    sync.Mutex
	holds map[*dayHold]int64
}

// dayHold 是一个批次或会话的占用。同一持有者的请求依次发出，新的占用替换旧的。
type dayHold struct {
	// waiting 表示上次预留时余量被其他在途请求占着，等它们结算后再试，不延到次日。
	waiting bool
}

// reserveDay 为持有者预留 n 和本次回复上限，n 是本次输入加本持有者尚未记账的用量。
// 余量按尚未占用的并发槽位均分，后领取的项也能在并发上限内发出。
// 返回回复上限；0 表示没有日上限，-1 表示余量不足。
func (s *Scheduler) reserveDay(ctx context.Context, h *dayHold, limit *int64, slots int, n int64) (int64, error) {
	h.waiting = false
	if limit == nil {
		return 0, nil
	}
	b := &s.day
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.holds, h)
	// 在锁内读取已记账用量，结算的记账和释放也在锁内，两者不会同时漏算或重复计算。
	today, err := s.writer.TodayUsage(ctx, s.options.Now())
	if err != nil {
		return -1, err
	}
	available := *limit - today.InputTokens - today.OutputTokens - n
	for _, held := range b.holds {
		available -= held
	}
	output := available / int64(max(1, slots-len(b.holds)))
	if output < 1 {
		h.waiting = len(b.holds) > 0
		return -1, nil
	}
	b.holds[h] = n + output
	return output, nil
}

// settleDay 在同一把锁内记账并释放占用。记账失败时保留占用，由 releaseDay 收尾。
func (s *Scheduler) settleDay(h *dayHold, record func() error) error {
	b := &s.day
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := record(); err != nil {
		return err
	}
	delete(b.holds, h)
	return nil
}

func (s *Scheduler) releaseDay(h *dayHold) {
	s.day.mu.Lock()
	delete(s.day.holds, h)
	s.day.mu.Unlock()
}

// dayHeld 判断日余量是否已被在途请求占满；此时等它们结算，不领取新项。
func (s *Scheduler) dayHeld(p schedulingConditions) bool {
	if p.DailyTokenLimit == nil {
		return false
	}
	s.day.mu.Lock()
	defer s.day.mu.Unlock()
	held := int64(0)
	for _, n := range s.day.holds {
		held += n
	}
	return len(s.day.holds) > 0 && *p.DailyTokenLimit-p.Today.InputTokens-p.Today.OutputTokens-held <= 0
}
