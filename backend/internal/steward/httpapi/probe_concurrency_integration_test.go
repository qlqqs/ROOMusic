package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// 连接测试在事务外等待上游，不占数据库连接也不锁设置行；全实例最多两个同时连上游。
func TestPostgreSQLStewardHTTPProbeOutsideTransactionAndLimited(t *testing.T) {
	f := newAPIFixture(t)
	gate := make(chan struct{})
	var active, peak atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for {
			old := peak.Load()
			if n <= old || peak.CompareAndSwap(old, n) {
				break
			}
		}
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
		switch {
		case r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"data":[{"id":"synthetic-model"}]}`)
		case r.URL.Path == "/v1/responses":
			http.NotFound(w, r)
		default:
			_, _ = io.WriteString(w, apiModelResponse("openai", 1, true))
		}
	}))
	defer s.Close()
	u, _ := url.Parse(s.URL)
	port, _ := strconv.Atoi(u.Port())
	apiStatus(t, f.request("admin", "POST", "admin/steward/egress-allowlist", map[string]any{"host": u.Hostname(), "port": port}), 200, "")
	roles := []string{"admin", "member", "other"}
	var users []string
	for _, role := range roles {
		apiStatus(t, f.request(role, "PUT", "me/steward/settings", map[string]any{"endpoint": s.URL, "protocol": "openai", "model": "synthetic-model", "key": apiSyntheticKey}), 200, "")
		users = append(users, f.users[role])
	}

	var wg sync.WaitGroup
	results := make([]*httptest.ResponseRecorder, len(roles))
	for i, role := range roles {
		wg.Go(func() {
			results[i] = f.requestTimeout(role, "POST", "me/steward/settings/probe", map[string]string{"endpoint": s.URL, "model": "synthetic-model", "key": apiSyntheticKey}, 30*time.Second)
		})
	}
	deadline := time.Now().Add(10 * time.Second)
	for active.Load() < 2 {
		if time.Now().After(deadline) {
			close(gate)
			wg.Wait()
			t.Fatalf("两个探测未连上上游，当前 %d", active.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
	// 给第三个探测留出连上游的时间，它应在信号量上等待。
	time.Sleep(300 * time.Millisecond)
	stats := f.db.Stats()
	lockErr := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		tx, err := f.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var n int
		return tx.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT FROM steward_user_settings WHERE user_id=ANY($1::uuid[]) FOR UPDATE NOWAIT) locked`, users).Scan(&n)
	}()
	waiting := active.Load()
	close(gate)
	wg.Wait()

	if waiting != 2 {
		t.Errorf("同时连上游的探测 %d 个，期望上限 2", waiting)
	}
	if stats.InUse != 0 {
		t.Errorf("探测等待上游时占用 %d 个数据库连接", stats.InUse)
	}
	if lockErr != nil {
		t.Errorf("探测等待上游时设置行被锁：%v", lockErr)
	}
	if got := peak.Load(); got > 2 {
		t.Errorf("上游并发峰值 %d，期望不超过 2", got)
	}
	for i, w := range results {
		apiStatus(t, w, 200, "")
		stored, err := f.store.GetUserSettings(context.Background(), users[i])
		if err != nil || stored.Probe == nil || stored.Protocol != "openai" {
			t.Errorf("%s 的探测结果未保存：%+v %v", roles[i], stored, err)
		}
	}
}
