package diagnostics

import (
	"strings"
	"testing"
)

func TestStewardGroupStacks(t *testing.T) {
	const dump = `goroutine 10 [semacquire, 2 minutes]:
synthetic.waitForGate(0xaaa)
	/fixture/worker.go:14 +0x20
created by synthetic.start in goroutine 30
	/fixture/worker.go:5 +0x15

goroutine 11 [semacquire, 5 minutes]:
synthetic.waitForGate(0xbbb)
	/fixture/worker.go:14 +0x20
created by synthetic.start in goroutine 31
	/fixture/worker.go:5 +0x15

goroutine 12 [runnable]:
synthetic.waitForGate(0xccc)
	/fixture/worker.go:14 +0x20
created by synthetic.start in goroutine 32
	/fixture/worker.go:5 +0x15

goroutine 13 [chan receive, 5 minutes]:
synthetic.receive(0xddd)
	/fixture/worker.go:22 +0x30

goroutine 14 [semacquire, 1 minutes]:
synthetic.otherGate(0xeee)
	/fixture/worker.go:24 +0x40`
	groups := groupStacks(dump, "")
	expected := []struct {
		state, stack string
		count        int
		wait         int64
	}{
		{"semacquire", "synthetic.waitForGate()", 2, 300},
		{"chan receive", "synthetic.receive()", 1, 300},
		{"semacquire", "synthetic.otherGate()", 1, 60},
		{"runnable", "synthetic.waitForGate()", 1, 0},
	}
	if len(groups) != len(expected) {
		t.Fatalf("归并得到 %d 组，期望 %d 组", len(groups), len(expected))
	}
	for i, want := range expected {
		got := groups[i]
		if got.State != want.state || got.Count != want.count || got.LongestWaitSeconds != want.wait ||
			!strings.HasPrefix(got.Stack, want.stack+"\n") || strings.Contains(got.Stack, "in goroutine") {
			t.Errorf("第 %d 组为 %+v，期望状态 %s、栈顶 %s、数量 %d、等待 %d 秒",
				i+1, got, want.state, want.stack, want.count, want.wait)
		}
	}
	if filtered := groupStacks(dump, "synthetic.waitForGate"); len(filtered) != 2 ||
		filtered[0] != groups[0] || filtered[1] != groups[3] {
		t.Errorf("函数名过滤结果：%+v", filtered)
	}
	if filtered := groupStacks(dump, "synthetic.missing"); len(filtered) != 0 {
		t.Errorf("无匹配仍返回 %d 组", len(filtered))
	}
}
