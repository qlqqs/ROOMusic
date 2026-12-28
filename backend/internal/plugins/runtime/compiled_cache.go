package runtime

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"strings"

	extism "github.com/extism/go-sdk"
)

type cachedPlugin struct {
	hash    [sha256.Size]byte
	ready   chan struct{}
	plugin  *extism.CompiledPlugin
	err     error
	users   int
	retired bool
}

func (e *Engine) compilationEpoch(id string) uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.slots[id].compilationEpoch
}

// DiscardCompiled 丢弃该插件的编译模块。已开始的调用退出后再关闭模块。
func (e *Engine) DiscardCompiled(id string) {
	e.mu.Lock()
	if slot := e.slots[id]; slot != nil {
		slot.compilationEpoch++
	}
	retired := e.retireCompiled(id)
	e.mu.Unlock()
	if retired != nil {
		_ = retired.Close(context.Background())
	}
}

// 持有 e.mu 时摘下缓存，交给最后一个使用者关闭。
func (e *Engine) retireCompiled(id string) *extism.CompiledPlugin {
	entry := e.compiled[id]
	if entry == nil {
		return nil
	}
	delete(e.compiled, id)
	entry.retired = true
	if entry.users == 0 {
		return entry.plugin
	}
	return nil
}

func (e *Engine) Close(ctx context.Context) error {
	e.mu.Lock()
	var compiled []*extism.CompiledPlugin
	for id := range e.compiled {
		if c := e.retireCompiled(id); c != nil {
			compiled = append(compiled, c)
		}
	}
	e.mu.Unlock()
	var err error
	for _, p := range compiled {
		err = errors.Join(err, p.Close(ctx))
	}
	return errors.Join(err, e.cache.Close(ctx))
}

func (e *Engine) compiledForCall(ctx context.Context, id string, epoch uint64, wasm []byte, preview bool) (*extism.CompiledPlugin, func(), error) {
	if preview {
		// 未安装的预检包只在本次调用内持有编译模块。
		return e.compileEphemeral(ctx, wasm)
	}
	hash := sha256.Sum256(wasm)
	e.mu.Lock()
	if epoch != e.slots[id].compilationEpoch {
		e.mu.Unlock()
		// 校验文件后发生停用时，在途调用不能将旧版本放回缓存。
		return e.compileEphemeral(ctx, wasm)
	}
	entry := e.compiled[id]
	var retired *extism.CompiledPlugin
	compile := entry == nil || entry.hash != hash
	if compile {
		retired = e.retireCompiled(id)
		entry = &cachedPlugin{hash: hash, ready: make(chan struct{})}
		e.compiled[id] = entry
	}
	entry.users++
	e.mu.Unlock()
	if retired != nil {
		_ = retired.Close(context.Background())
	}
	release := func() {
		e.mu.Lock()
		entry.users--
		closeNow := entry.users == 0 && entry.retired && entry.plugin != nil
		e.mu.Unlock()
		if closeNow {
			_ = entry.plugin.Close(context.Background())
		}
	}
	if compile {
		plugin, err := e.compile(ctx, wasm)
		e.mu.Lock()
		entry.plugin, entry.err = plugin, err
		if err != nil && e.compiled[id] == entry {
			e.retireCompiled(id)
		}
		close(entry.ready)
		e.mu.Unlock()
	} else {
		select {
		case <-entry.ready:
		case <-ctx.Done():
			release()
			return nil, nil, ctx.Err()
		}
	}
	if entry.err != nil {
		release()
		return nil, nil, entry.err
	}
	return entry.plugin, release, nil
}

func (e *Engine) compileEphemeral(ctx context.Context, wasm []byte) (*extism.CompiledPlugin, func(), error) {
	compiled, err := e.compile(ctx, wasm)
	if err != nil {
		return nil, nil, err
	}
	return compiled, func() { _ = compiled.Close(context.Background()) }, nil
}

type callHostKey struct{}

type callHost struct {
	id     string
	fetch  Fetch
	logger *slog.Logger
	logs   int
}

func (h *callHost) log(ctx context.Context, level slog.Level, msg string) {
	if h.logs < 50 {
		h.logs++
		h.logger.Log(ctx, level, "插件日志", "plugin", h.id, "message", strings.ToValidUTF8(msg[:min(len(msg), 1024)], ""))
	}
}

func readGuest(ctx context.Context, p *extism.CurrentPlugin, ptr uint64, maxBytes uint64) ([]byte, bool) {
	n, err := p.LengthWithContext(ctx, ptr)
	if err != nil || n > maxBytes {
		return nil, false
	}
	b, err := p.ReadBytes(ptr)
	return b, err == nil
}

// 编译模块共用宿主函数，出站许可与日志额度从本次调用的上下文读取。
func (e *Engine) compile(ctx context.Context, wasm []byte) (*extism.CompiledPlugin, error) {
	i64 := []extism.ValueType{extism.ValueTypeI64}
	upstream := extism.NewHostFunctionWithStack("upstream_fetch", func(ctx context.Context, p *extism.CurrentPlugin, s []uint64) {
		h := ctx.Value(callHostKey{}).(*callHost)
		out := []byte(`{"error":"invalid_request"}`)
		if b, ok := readGuest(ctx, p, s[0], 64<<10); ok && h.fetch != nil {
			out = h.fetch(ctx, b)
		}
		s[0], _ = p.WriteBytes(out)
	}, i64, i64)
	logging := extism.NewHostFunctionWithStack("log", func(ctx context.Context, p *extism.CurrentPlugin, s []uint64) {
		h := ctx.Value(callHostKey{}).(*callHost)
		if h.logs >= 50 {
			return
		}
		level, _ := readGuest(ctx, p, s[0], 10)
		msg, ok := readGuest(ctx, p, s[1], 1024)
		if ok {
			var l slog.Level
			_ = l.UnmarshalText(level)
			h.log(ctx, l, string(msg))
		}
	}, i64, nil)
	// 时限由 Call 的计时器经上下文执行；这里再设 Timeout 会把限速等待也算进去。
	manifest := extism.Manifest{Wasm: []extism.Wasm{extism.WasmData{Data: wasm}}, Memory: &extism.ManifestMemory{MaxPages: pagesPerMemory}}
	return extism.NewCompiledPlugin(ctx, manifest, extism.PluginConfig{EnableWasi: true, RuntimeConfig: e.config}, []extism.HostFunction{upstream, logging})
}
