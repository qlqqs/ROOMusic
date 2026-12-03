package runtime

import (
	"context"
	"crypto/sha256"
	"testing"
)

func TestCompiledCacheDiscardKeepsInFlightCall(t *testing.T) {
	e, dir, wasm := sandboxFixture(t, "upstream_fetch")
	replacement := buildFixture(t, dir, "sandbox")
	const id = "fixture"
	cached := func() *cachedPlugin {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.compiled[id]
	}
	call := func(payload string) {
		t.Helper()
		result, err := callFixture(t.Context(), e, wasm, id, "lyrics", []byte("{}"), func(context.Context, []byte) []byte {
			return []byte(payload)
		})
		if err != nil || result.Code != 0 || string(result.Output) != payload {
			t.Fatalf("调用回传 %s，退出码 %d，错误 %v", result.Output, result.Code, err)
		}
	}
	call(`{"call":"warm"}`)
	old := cached()
	if old == nil {
		t.Fatal("首次调用后没有缓存编译模块")
	}
	call(`{"call":"reuse"}`)
	if cached() != old {
		t.Fatal("相同文件应复用已编译模块")
	}

	entered := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	type outcome struct {
		result Result
		err    error
	}
	done := make(chan outcome, 1)
	resume := make(chan struct{})
	exited := make(chan struct{})
	defer func() {
		cancel()
		<-exited
	}()
	go func() {
		defer close(exited)
		result, err := callFixture(ctx, e, wasm, id, "lyrics", []byte("{}"), func(ctx context.Context, _ []byte) []byte {
			close(entered)
			select {
			case <-resume:
			case <-ctx.Done():
			}
			return []byte(`{"call":"in-flight"}`)
		})
		done <- outcome{result, err}
	}()
	select {
	case <-entered:
	case got := <-done:
		t.Fatalf("在途调用未进入宿主函数，结果 %+v，错误 %v", got.result, got.err)
	}

	e.DiscardCompiled(id)
	if cached() != nil {
		t.Fatal("丢弃后仍能取得旧缓存")
	}
	call(`{"call":"after-discard"}`)
	recompiled := cached()
	if recompiled == nil || recompiled == old || recompiled.plugin == old.plugin {
		t.Fatal("丢弃后调用同一文件应重新编译")
	}
	close(resume)
	if got := <-done; got.err != nil || got.result.Code != 0 || string(got.result.Output) != `{"call":"in-flight"}` {
		t.Fatalf("丢弃缓存影响在途调用，结果 %+v，错误 %v", got.result, got.err)
	}
	result, err := callFixture(t.Context(), e, replacement, id, "output_boundary", []byte("3"), nil)
	if err != nil || result.Code != 0 || string(result.Output) != `"aaa"` {
		t.Fatalf("同标识新文件应执行新模块，结果 %s，错误 %v", result.Output, err)
	}
	if current := cached(); current == nil || current == recompiled || current.hash != sha256.Sum256(replacement) {
		t.Fatal("文件哈希变化后缓存应保存新编译模块")
	}
}
