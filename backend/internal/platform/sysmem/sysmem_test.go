package sysmem

import (
	"io/fs"
	"testing"
)

const (
	gib = uint64(1) << 30

	meminfoPath = "/proc/meminfo"
	cgroupV2    = "/sys/fs/cgroup/memory.max"
	cgroupV1    = "/sys/fs/cgroup/memory/memory.limit_in_bytes"

	// MemTotal 不在首行，且有名字相近的行，确认按完整字段名取值。
	meminfo8GiB = "MemTotalExtra:  1 kB\nMemTotal:        8388608 kB\nMemFree:         1024 kB\n"
)

func TestAvailable(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  uint64
		ok    bool
	}{
		{"只有物理内存", map[string]string{meminfoPath: meminfo8GiB}, 8 * gib, true},
		{"v2 有上限", map[string]string{meminfoPath: meminfo8GiB, cgroupV2: "2147483648\n"}, 2 * gib, true},
		{"v2 为 max 时不再读 v1", map[string]string{meminfoPath: meminfo8GiB, cgroupV2: "max\n", cgroupV1: "1073741824\n"}, 8 * gib, true},
		{"v2 优先于 v1", map[string]string{meminfoPath: meminfo8GiB, cgroupV2: "4294967296\n", cgroupV1: "1073741824\n"}, 4 * gib, true},
		{"没有 v2 时读 v1", map[string]string{meminfoPath: meminfo8GiB, cgroupV1: "1073741824\n"}, gib, true},
		{"v1 不限制时的超大值", map[string]string{meminfoPath: meminfo8GiB, cgroupV1: "9223372036854771712\n"}, 8 * gib, true},
		{"上限大于物理内存", map[string]string{meminfoPath: meminfo8GiB, cgroupV2: "17179869184\n"}, 8 * gib, true},
		{"读不到 meminfo", map[string]string{cgroupV2: "2147483648\n"}, 0, false},
		{"meminfo 没有 MemTotal", map[string]string{meminfoPath: "MemFree: 1024 kB\n", cgroupV2: "2147483648\n"}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Available(func(path string) ([]byte, error) {
				content, found := tc.files[path]
				if !found {
					return nil, fs.ErrNotExist
				}
				return []byte(content), nil
			})
			if got != tc.want || ok != tc.ok {
				t.Fatalf("可用内存 = %d, %t，预期 %d, %t", got, ok, tc.want, tc.ok)
			}
		})
	}
}
