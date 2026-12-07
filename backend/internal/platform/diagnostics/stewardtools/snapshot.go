package stewardtools

import (
	"database/sql"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
)

type stackGroup struct {
	State              string `json:"state"`
	Count              int    `json:"count"`
	LongestWaitSeconds int64  `json:"longest_wait_seconds"`
	Stack              string `json:"stack"`
}

var frameArgs = regexp.MustCompile(`\([^()]*\)$`)
var parentGoroutine = regexp.MustCompile(` in goroutine [0-9]+$`)

func groupStacks(dump, filter string) []stackGroup {
	groups := map[string]*stackGroup{}
	for block := range strings.SplitSeq(strings.TrimSpace(dump), "\n\n") {
		header, body, ok := strings.Cut(block, "\n")
		if !ok {
			continue
		}
		_, state, ok := strings.Cut(header, "[")
		if !ok {
			continue
		}
		state = strings.TrimSuffix(state, "]:")
		var wait int64
		tags := strings.Split(state, ", ")
		states := tags[:0]
		for _, tag := range tags {
			if count, ok := strings.CutSuffix(tag, " minutes"); ok {
				minutes, err := strconv.ParseInt(count, 10, 64)
				if err == nil {
					wait = minutes * 60
					continue
				}
			}
			states = append(states, tag)
		}
		state = strings.Join(states, ", ")
		lines := strings.Split(body, "\n")
		for i, line := range lines {
			if strings.HasPrefix(line, "\t") {
				continue
			}
			line = parentGoroutine.ReplaceAllString(line, "")
			lines[i] = frameArgs.ReplaceAllString(line, "()")
		}
		stack := strings.Join(lines, "\n")
		if !strings.Contains(stack, filter) {
			continue
		}
		key := state + "\n" + stack
		group := groups[key]
		if group == nil {
			group = &stackGroup{State: state, Stack: stack}
			groups[key] = group
		}
		group.Count++
		group.LongestWaitSeconds = max(group.LongestWaitSeconds, wait)
	}
	out := make([]stackGroup, 0, len(groups))
	for _, g := range groups {
		out = append(out, *g)
	}
	slices.SortFunc(out, func(a, b stackGroup) int {
		if a.LongestWaitSeconds != b.LongestWaitSeconds {
			if a.LongestWaitSeconds > b.LongestWaitSeconds {
				return -1
			}
			return 1
		}
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		if a.Stack != b.Stack {
			return strings.Compare(a.Stack, b.Stack)
		}
		return strings.Compare(a.State, b.State)
	})
	return out
}

func poolStats(pool *sql.DB) *sql.DBStats {
	if pool == nil {
		return nil
	}
	stats := pool.Stats()
	return &stats
}

func runtimeSnapshot(service *diagnostics.Service, input instanceInput) any {
	size := 64 << 10
	var stacks []byte
	for {
		stacks = make([]byte, size)
		n := runtime.Stack(stacks, true)
		if n < len(stacks) {
			stacks = stacks[:n]
			break
		}
		size *= 2
	}
	groups := groupStacks(string(stacks), input.Filter)
	limit := input.Limit
	if limit == 0 {
		limit = 25
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return map[string]any{"uptime_seconds": int64(time.Since(service.StartedAt).Seconds()), "goroutine_count": runtime.NumGoroutine(), "groups": groups[:min(len(groups), limit)], "total_groups": len(groups),
		"memory":        map[string]any{"heap_alloc": m.HeapAlloc, "heap_inuse": m.HeapInuse, "heap_objects": m.HeapObjects, "stack_inuse": m.StackInuse, "sys": m.Sys, "num_gc": m.NumGC},
		"database_pool": poolStats(service.Database), "read_only_database_pool": poolStats(service.ReadOnlyDatabase)}
}
