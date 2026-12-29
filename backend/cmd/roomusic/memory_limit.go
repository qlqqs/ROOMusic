package main

import (
	"fmt"
	"log/slog"
	"os"
	"runtime/debug"

	"github.com/qlqq/roomusic/backend/internal/platform/sysmem"
)

const (
	memoryLimitEnv = "GOMEMLIMIT"
	// 上限低于常驻数据时回收会一直占用 CPU，内存很小的机器也留出这么多。
	minMemoryLimit = 768 << 20
)

// 启动日志里内存上限的来源。
const (
	memoryLimitFromEnv = "env"
	memoryLimitAuto    = "auto"
	memoryLimitUnset   = "unset"
)

// memoryLimit 决定 Go 内存软上限。环境里已有 GOMEMLIMIT 时由 Go 运行时自己处理；否则取可用内存的一半，
// 另一半留给同机的数据库、分析子进程与页缓存。只有来源为 auto 时 limit 有效。
func memoryLimit(lookupEnv func(string) (string, bool), readFile func(string) ([]byte, error)) (limit int64, source string) {
	// Go 运行时把空值当作没有设置。
	if value, _ := lookupEnv(memoryLimitEnv); value != "" {
		return 0, memoryLimitFromEnv
	}
	available, ok := sysmem.Available(readFile)
	if !ok {
		return 0, memoryLimitUnset
	}
	return int64(min(max(available/2, minMemoryLimit), available)), memoryLimitAuto
}

// configureMemoryLimit 在分配大块内存之前设好软上限：默认的回收节奏允许堆涨到存活数据的两倍。
func configureMemoryLimit(logger *slog.Logger) {
	limit, source := memoryLimit(os.LookupEnv, os.ReadFile)
	value := "off"
	switch source {
	case memoryLimitFromEnv:
		value = os.Getenv(memoryLimitEnv)
	case memoryLimitAuto:
		debug.SetMemoryLimit(limit)
		value = fmt.Sprintf("%dMiB", limit>>20)
	}
	logger.Info("Go 内存软上限", "event", "platform.memory.limit", "module", "platform", "limit", value, "source", source)
}
