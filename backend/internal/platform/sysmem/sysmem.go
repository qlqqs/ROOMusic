// Package sysmem 探测本进程可用的内存总量，供按内存取默认值的参数共用。
package sysmem

import (
	"bytes"
	"strconv"
)

// cgroup 内存上限的位置：v2 在前，没有该文件时才读 v1。
var limitFiles = []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"}

// Available 返回物理内存与 cgroup 上限中较小的字节数，readFile 通常是 os.ReadFile。
// 读不到物理内存时 ok 为 false，由调用方决定默认值。
func Available(readFile func(string) ([]byte, error)) (size uint64, ok bool) {
	data, err := readFile("/proc/meminfo")
	if err != nil {
		return 0, false
	}
	total, ok := totalMemory(data)
	if !ok {
		return 0, false
	}
	for _, path := range limitFiles {
		data, err := readFile(path)
		if err != nil {
			continue
		}
		// v2 不限制时写 max，v1 写一个远大于物理内存的数，两者都等于没有上限。
		if limit, err := strconv.ParseUint(string(bytes.TrimSpace(data)), 10, 64); err == nil {
			return min(total, limit), true
		}
		break
	}
	return total, true
}

func totalMemory(meminfo []byte) (uint64, bool) {
	for line := range bytes.Lines(meminfo) {
		fields := bytes.Fields(line)
		if len(fields) < 2 || string(fields[0]) != "MemTotal:" {
			continue
		}
		kib, err := strconv.ParseUint(string(fields[1]), 10, 64)
		return kib * 1024, err == nil
	}
	return 0, false
}
