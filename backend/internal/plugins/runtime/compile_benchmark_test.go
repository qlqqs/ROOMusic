package runtime

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	extism "github.com/extism/go-sdk"
	"github.com/qlqq/roomusic/backend/internal/plugins/runtime/runtimetest"
	"github.com/tetratelabs/wazero"
)

func BenchmarkDescribeCompilation(b *testing.B) {
	dir := "../../../../temp"
	if err := os.MkdirAll(dir, 0700); err != nil {
		b.Fatal(err)
	}
	dir, err := os.MkdirTemp(dir, "plugin-benchmark-")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { os.RemoveAll(dir) })
	wasm := runtimetest.Build(b, dir, "../../../plugins/examples/lyrics-demo", "testdata/sandbox.go")
	cache, err := wazero.NewCompilationCacheWithDir(filepath.Join(dir, ".cache"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { cache.Close(context.Background()) })
	config, _ := engineConfig()
	config = config.WithCompilationCache(cache).WithMemoryLimitPages(pagesPerMemory).WithCloseOnContextDone(true)
	manifest := extism.Manifest{Wasm: []extism.Wasm{extism.WasmData{Data: wasm}}, Timeout: 10000, Memory: &extism.ManifestMemory{MaxPages: pagesPerMemory}}
	compile := func(b *testing.B) *extism.CompiledPlugin {
		b.Helper()
		compiled, err := extism.NewCompiledPlugin(b.Context(), manifest, extism.PluginConfig{EnableWasi: true, RuntimeConfig: config}, nil)
		if err != nil {
			b.Fatal(err)
		}
		return compiled
	}
	call := func(b *testing.B, compiled *extism.CompiledPlugin) {
		b.Helper()
		p, err := compiled.Instance(b.Context(), extism.PluginInstanceConfig{ModuleConfig: wazero.NewModuleConfig().WithSysWalltime().WithSysNanotime().WithRandSource(rand.Reader)})
		if err != nil {
			b.Fatal(err)
		}
		defer p.Close(context.Background())
		code, output, err := p.CallWithContext(b.Context(), "describe", []byte("{}"))
		if err != nil || code != 0 || string(output) != `{"capabilities":["lyrics"]}` {
			b.Fatalf("describe 失败，退出码 %d，输出 %s，错误 %v", code, output, err)
		}
	}
	b.Run("compile_each_call", func(b *testing.B) {
		for b.Loop() {
			compiled := compile(b)
			call(b, compiled)
			compiled.Close(context.Background())
		}
	})
	b.Run("reuse_compiled", func(b *testing.B) {
		compiled := compile(b)
		defer compiled.Close(context.Background())
		for b.Loop() {
			call(b, compiled)
		}
	})
}
