package stewardtools

import (
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
)

func TestStewardRuntimeSnapshot(t *testing.T) {
	release := make(chan struct{})
	ready := make(chan struct{})
	done := make(chan struct{})
	go stewardSnapshotWaitFixture(ready, release, done)
	defer func() {
		close(release)
		<-done
	}()
	<-ready

	registry := newInstanceTestRegistry(t, &diagnostics.Service{StartedAt: time.Now()})
	input := map[string]any{"filter": "stewardSnapshotWaitFixture", "limit": 1}
	deadline := time.Now().Add(3 * time.Second)
	for {
		raw, err := invokeInstanceTestTool(t, registry, "get_runtime_snapshot", input)
		if err != nil {
			t.Fatal(err)
		}
		var snapshot struct {
			Groups []struct {
				State              string `json:"state"`
				Count              int    `json:"count"`
				LongestWaitSeconds int64  `json:"longest_wait_seconds"`
				Stack              string `json:"stack"`
			} `json:"groups"`
			TotalGroups    int `json:"total_groups"`
			GoroutineCount int `json:"goroutine_count"`
			Memory         struct {
				HeapAlloc uint64 `json:"heap_alloc"`
			} `json:"memory"`
		}
		decodeInstanceTestJSON(t, raw, &snapshot)
		if len(snapshot.Groups) == 1 && snapshot.Groups[0].State == "chan receive" {
			group := snapshot.Groups[0]
			if group.Count != 1 || group.LongestWaitSeconds != 0 ||
				!strings.Contains(group.Stack, "stewardSnapshotWaitFixture()") ||
				snapshot.TotalGroups != 1 || snapshot.GoroutineCount < 2 || snapshot.Memory.HeapAlloc == 0 {
				t.Errorf("实际阻塞 goroutine 的快照数据异常：%+v", snapshot)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("快照未看到实际等待的 goroutine，最近结果 %+v", snapshot.Groups)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func stewardSnapshotWaitFixture(ready, release, done chan struct{}) {
	defer close(done)
	close(ready)
	<-release
}
