package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"runtime/debug"
	"testing"
)

func TestMemoryLimit(t *testing.T) {
	const mib, gib = int64(1) << 20, int64(1) << 30
	const cgroupLimit = "/sys/fs/cgroup/memory.max"
	unset := map[string]string{}
	machine := func(totalMiB int64) map[string]string {
		return map[string]string{"/proc/meminfo": fmt.Sprintf("MemTotal:       %d kB\nMemFree:        1024 kB\n", totalMiB*1024)}
	}
	contained := func(totalMiB int64, limit string) map[string]string {
		files := machine(totalMiB)
		files[cgroupLimit] = limit
		return files
	}
	for _, testCase := range []struct {
		name       string
		env, files map[string]string
		limit      int64
		source     string
	}{
		{"环境变量指定取值", map[string]string{"GOMEMLIMIT": "4GiB"}, machine(8192), 0, "env"},
		{"环境变量关闭上限", map[string]string{"GOMEMLIMIT": "off"}, machine(8192), 0, "env"},
		{"有环境变量时不读内存", map[string]string{"GOMEMLIMIT": "4GiB"}, nil, 0, "env"},
		{"空的环境变量按未设置", map[string]string{"GOMEMLIMIT": ""}, machine(8192), 4 * gib, "auto"},
		{"可用内存的一半", unset, machine(8192), 4 * gib, "auto"},
		{"容器上限更小时取它的一半", unset, contained(8192, "4294967296\n"), 2 * gib, "auto"},
		{"容器不限制时按物理内存", unset, contained(8192, "max\n"), 4 * gib, "auto"},
		{"一半略高于下限", unset, machine(1538), 769 * mib, "auto"},
		{"一半等于下限", unset, machine(1536), 768 * mib, "auto"},
		{"一半低于下限时取下限", unset, machine(1024), 768 * mib, "auto"},
		{"下限不超过可用内存", unset, machine(512), 512 * mib, "auto"},
		{"容器上限低于下限", unset, contained(8192, "268435456\n"), 256 * mib, "auto"},
		{"读不到内存", unset, nil, 0, "unset"},
		{"空的环境变量且读不到内存", map[string]string{"GOMEMLIMIT": ""}, nil, 0, "unset"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			limit, source := memoryLimit(
				func(name string) (string, bool) { value, ok := testCase.env[name]; return value, ok },
				func(path string) ([]byte, error) {
					content, ok := testCase.files[path]
					if !ok {
						return nil, fs.ErrNotExist
					}
					return []byte(content), nil
				})
			if limit != testCase.limit || source != testCase.source {
				t.Fatalf("内存上限 = %d、%s，期望 %d、%s", limit, source, testCase.limit, testCase.source)
			}
		})
	}
}

// 启动日志与运行时里实际生效的上限一致；环境变量由 Go 运行时处理，这里不能改动它。
func TestConfigureMemoryLimit(t *testing.T) {
	previous := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(previous) })
	configure := func(value string) (limit, source string, applied int64) {
		t.Helper()
		t.Setenv("GOMEMLIMIT", value)
		debug.SetMemoryLimit(math.MaxInt64)
		var log bytes.Buffer
		configureMemoryLimit(slog.New(slog.NewJSONHandler(&log, nil)))
		var record struct{ Event, Limit, Source string }
		if err := json.Unmarshal(log.Bytes(), &record); err != nil || record.Event != "platform.memory.limit" {
			t.Fatalf("启动日志 %s，%v", log.String(), err)
		}
		return record.Limit, record.Source, debug.SetMemoryLimit(-1)
	}
	for _, value := range []string{"off", "3GiB"} {
		if limit, source, applied := configure(value); limit != value || source != "env" || applied != math.MaxInt64 {
			t.Errorf("GOMEMLIMIT=%s：日志 %s、%s，生效的上限 %d", value, limit, source, applied)
		}
	}
	limit, source, applied := configure("")
	if source != "auto" || applied == math.MaxInt64 || limit != fmt.Sprintf("%dMiB", applied>>20) {
		t.Errorf("自动取值：日志 %s、%s，生效的上限 %d", limit, source, applied)
	}
}
