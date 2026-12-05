// Package runtime 封装插件引擎和宿主调用约定。
package runtime

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"sync"
	"time"

	extism "github.com/extism/go-sdk"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

const Timeout = 10 * time.Second

// 来宾模块与 Extism 的交换区各有一份线性内存，共享 64 MiB 预算。
const pagesPerMemory = 512

var ErrExport = i18n.NewError(i18n.T("插件与当前运行环境不兼容", "The plugin is incompatible with this runtime"))

func invalidExport(detail i18n.Text) error {
	return i18n.WrapError(i18n.T(ErrExport.Zh+"："+detail.Zh, ErrExport.En+". "+detail.En), ErrExport)
}

type Engine struct {
	exportNames []string
	config      wazero.RuntimeConfig
	cache       wazero.CompilationCache
	logger      *slog.Logger
	mu          sync.Mutex
	slots       map[string]*quota
	compiled    map[string]*cachedPlugin
}

type quota struct {
	active           chan struct{}
	users            int
	compilationEpoch uint64
}

type Fetch func(context.Context, []byte) []byte
type Result struct {
	Code    uint32
	Output  []byte
	Exports map[string]bool
}

func New(dir string, logger *slog.Logger, optionalExports ...string) (*Engine, error) {
	if _, ok := os.LookupEnv("EXTISM_ENABLE_WASI_OUTPUT"); ok {
		return nil, errors.New("插件沙箱要求取消 EXTISM_ENABLE_WASI_OUTPUT")
	}
	cache, err := wazero.NewCompilationCacheWithDir(dir)
	if err != nil {
		return nil, err
	}
	config, mode := engineConfig()
	logger.Info("插件运行时已就绪", "mode", mode, "cache", "plugins/.cache")
	return &Engine{
		exportNames: append([]string{"describe"}, optionalExports...),
		config:      config.WithCompilationCache(cache).WithMemoryLimitPages(pagesPerMemory).WithCloseOnContextDone(true),
		cache:       cache,
		logger:      logger,
		slots:       make(map[string]*quota),
		compiled:    make(map[string]*cachedPlugin),
	}, nil
}

// 显式探测当前系统的可执行内存权限，编译器不可用时选择解释器。
func engineConfig() (cfg wazero.RuntimeConfig, mode string) {
	defer func() {
		if recover() != nil {
			cfg, mode = wazero.NewRuntimeConfigInterpreter(), "interpreter"
		}
	}()
	cfg = wazero.NewRuntimeConfigCompiler()
	r := wazero.NewRuntimeWithConfig(context.Background(), cfg)
	_ = r.Close(context.Background())
	return cfg, "compiler"
}

func (e *Engine) acquire(ctx context.Context, id string) (func(), error) {
	e.mu.Lock()
	q := e.slots[id]
	if q == nil {
		q = &quota{active: make(chan struct{}, 2)}
		e.slots[id] = q
	}
	q.users++
	e.mu.Unlock()
	release := func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		q.users--
		if q.users == 0 {
			delete(e.slots, id)
		}
	}
	select {
	case q.active <- struct{}{}:
		return func() { <-q.active; release() }, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
}

// SDK 只暴露导出名称，在预检时通过相同编译缓存检查 ABI 的真实签名。
func (e *Engine) exports(ctx context.Context, wasm []byte) (map[string]bool, error) {
	r := wazero.NewRuntimeWithConfig(ctx, e.config)
	defer r.Close(context.Background())
	mod, err := r.CompileModule(ctx, wasm)
	if err != nil {
		return nil, err
	}
	functions := mod.ExportedFunctions()
	result := map[string]bool{}
	if functions["describe"] == nil {
		return nil, invalidExport(i18n.T("插件缺少功能声明。", "The plugin is missing its capability declaration."))
	}
	for _, name := range e.exportNames {
		def := functions[name]
		if def == nil {
			continue
		}
		if len(def.ParamTypes()) != 0 || len(def.ResultTypes()) != 1 || def.ResultTypes()[0] != api.ValueTypeI32 {
			return nil, invalidExport(i18n.Tf("%s 的函数签名无效，应无参数并返回 32 位整数。", "%s has an invalid function signature. It must take no arguments and return a 32-bit integer.", name))
		}
		result[name] = true
	}
	return result, nil
}

func (e *Engine) Call(ctx context.Context, id string, load func(context.Context) ([]byte, error), name string, input []byte, fetch Fetch) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	release, err := e.acquire(ctx, id)
	if err != nil {
		return Result{}, err
	}
	defer release()
	epoch := e.compilationEpoch(id)
	wasm, err := load(ctx)
	if err != nil {
		return Result{}, err
	}
	res := Result{}
	if name == "describe" {
		res.Exports, err = e.exports(ctx, wasm)
		if err != nil {
			return Result{}, err
		}
	}
	host := &callHost{id: id, fetch: fetch, logger: e.logger}
	ctx = context.WithValue(ctx, callHostKey{}, host)
	compiled, releaseCompiled, err := e.compiledForCall(ctx, id, epoch, wasm, name == "describe")
	if err != nil {
		return Result{}, err
	}
	defer releaseCompiled()
	p, err := compiled.Instance(ctx, extism.PluginInstanceConfig{ModuleConfig: wazero.NewModuleConfig().WithSysWalltime().WithSysNanotime().WithRandSource(rand.Reader)})
	if err != nil {
		return Result{}, err
	}
	defer p.Close(context.Background())
	p.SetLogger(func(l extism.LogLevel, msg string) {
		if l >= extism.LogLevelInfo {
			host.log(ctx, slog.LevelInfo, msg)
		}
	})
	res.Code, res.Output, err = p.CallWithContext(ctx, name, input)
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if err != nil {
		return Result{}, errors.New("插件执行失败")
	}
	if len(res.Output) > 256<<10 || res.Code == 0 && !json.Valid(res.Output) {
		return Result{}, errors.New("插件输出不是有效的限长 JSON")
	}
	return res, nil
}
