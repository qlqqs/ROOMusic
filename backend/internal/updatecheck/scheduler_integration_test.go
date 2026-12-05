package updatecheck

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

const (
	mockLatestVersion = "99.0.0"
	mockReleaseURL    = "https://github.com/qlqqs/ROOMusic/releases/tag/v99.0.0"
)

func newUpdateCheckScheduler(t *testing.T) (*sql.DB, *upstreammock.Server, Options) {
	t.Helper()
	dsn := postgrestest.NewSchema(t, "update_check_scheduler_")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	db, err := postgres.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	mock, err := upstreammock.New(upstreammock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(mock)
	t.Cleanup(server.Close)
	return db, mock, Options{Version: "1.2.3", MockURL: server.URL}
}

func setGitHubScenario(t *testing.T, mock *upstreammock.Server, scenario string) {
	t.Helper()
	w := httptest.NewRecorder()
	mock.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/_mock/scenarios/github", strings.NewReader(`{"scenario":"`+scenario+`"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("切换 GitHub 情景 %q：%d %s", scenario, w.Code, w.Body)
	}
}

func assertGitHubRequests(t *testing.T, mock *upstreammock.Server, want int) {
	t.Helper()
	w := httptest.NewRecorder()
	mock.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/_mock/requests?service=github", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("读取 GitHub 请求：%d %s", w.Code, w.Body)
	}
	var requests []json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &requests); err != nil {
		t.Fatal(err)
	}
	if len(requests) != want {
		t.Errorf("GitHub 请求次数 = %d，期望 %d", len(requests), want)
	}
}

func execUpdateCheckSQL(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func readUpdateCheckStatus(t *testing.T, s *Service) Status {
	t.Helper()
	state, err := s.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func assertLatestRelease(t *testing.T, state Status) {
	t.Helper()
	if state.LatestVersion == nil || state.ReleaseURL == nil {
		t.Fatal("缺少上游的最新版本或发布地址")
	}
	if *state.LatestVersion != mockLatestVersion || *state.ReleaseURL != mockReleaseURL {
		t.Errorf("最新版本及地址 = %q 和 %q，期望 %q 和 %q", *state.LatestVersion, *state.ReleaseURL, mockLatestVersion, mockReleaseURL)
	}
}

func TestPostgreSQLUpdateCheckSchedulerRecordsSuccessAndFailures(t *testing.T) {
	db, mock, opts := newUpdateCheckScheduler(t)
	ctx := t.Context()
	s := New(db, opts)
	execUpdateCheckSQL(t, db, `UPDATE update_check SET last_attempt_at=now()-interval '25 hours', last_error='network' WHERE id`)

	s.cycle(ctx, ctx)
	first := readUpdateCheckStatus(t, s)
	assertGitHubRequests(t, mock, 1)
	assertLatestRelease(t, first)
	if first.LastSuccessAt == nil || first.LastAttemptAt == nil || first.LastSuccessAt.Before(*first.LastAttemptAt) {
		t.Fatalf("成功时间不符：%+v", first)
	}
	if first.LastError != nil || !first.UpdateAvailable {
		t.Errorf("成功应清空错误并显示有新版本：%+v", first)
	}
	for _, version := range []string{mockLatestVersion, "99.0.1"} {
		t.Run("当前版本_"+version, func(t *testing.T) {
			current := opts
			current.Version = version
			state := readUpdateCheckStatus(t, New(db, current))
			assertLatestRelease(t, state)
			if state.UpdateAvailable {
				t.Errorf("当前为 %s 时不应提示有新版本", version)
			}
		})
	}

	for i, tc := range []struct{ scenario, code string }{
		{"forbidden", "http_403"},
		{"invalid_tag", "invalid_response"},
		{"prerelease", "invalid_response"},
		{"invalid_html_url", "invalid_response"},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			setGitHubScenario(t, mock, tc.scenario)
			execUpdateCheckSQL(t, db, `UPDATE update_check SET last_attempt_at=now()-interval '25 hours' WHERE id`)
			before := readUpdateCheckStatus(t, s)
			s.cycle(t.Context(), t.Context())
			got := readUpdateCheckStatus(t, s)
			if got.LastAttemptAt == nil || before.LastAttemptAt == nil || !got.LastAttemptAt.After(*before.LastAttemptAt) {
				t.Errorf("失败后尝试时间未更新：%+v", got)
			}
			if got.LastError == nil || *got.LastError != tc.code {
				t.Errorf("失败状态 = %+v，期望错误码 %q", got, tc.code)
			}
			assertLatestRelease(t, got)
			if got.LastSuccessAt == nil || !got.LastSuccessAt.Equal(*first.LastSuccessAt) || !got.UpdateAvailable {
				t.Errorf("失败后应保留上一次成功时间及新版本提示：%+v", got)
			}
			s.cycle(t.Context(), t.Context())
			assertGitHubRequests(t, mock, i+2)
		})
	}
}

func TestPostgreSQLUpdateCheckSchedulerDisabled(t *testing.T) {
	db, mock, opts := newUpdateCheckScheduler(t)
	s := New(db, opts)
	ctx := t.Context()
	execUpdateCheckSQL(t, db, `UPDATE update_check SET latest_version=$1, release_url=$2 WHERE id`, mockLatestVersion, mockReleaseURL)
	if err := s.SetEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	if delay := s.cycle(ctx, ctx); delay != 5*time.Minute {
		t.Errorf("关闭后等待 %v，期望 5 分钟", delay)
	}
	assertGitHubRequests(t, mock, 0)
	got := readUpdateCheckStatus(t, s)
	if got.Enabled || got.UpdateAvailable || got.LatestVersion != nil || got.ReleaseURL != nil || got.LastAttemptAt != nil {
		t.Errorf("关闭后应隐藏新版本且无尝试记录：%+v", got)
	}
	if err := s.SetEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	got = readUpdateCheckStatus(t, s)
	assertLatestRelease(t, got)
	if !got.UpdateAvailable {
		t.Errorf("重新开启后应显示已保存的新版本：%+v", got)
	}
}

func TestPostgreSQLUpdateCheckSchedulerDoesNotStart(t *testing.T) {
	db, mock, opts := newUpdateCheckScheduler(t)
	for _, tc := range []struct {
		name string
		opts Options
	}{
		{"部署强制关闭", Options{Version: opts.Version, MockURL: opts.MockURL, ForcedOff: true}},
		{"开发构建", Options{MockURL: opts.MockURL}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New(db, tc.opts)
			if tc.opts.ForcedOff {
				if err := s.SetEnabled(t.Context(), true); !errors.Is(err, ErrForcedOff) {
					t.Errorf("SetEnabled() 错误 = %v，期望 ErrForcedOff", err)
				}
			}
			// 预先发出唤醒信号，确认即使已有唤醒，Run 也直接返回。
			s.wake <- struct{}{}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			s.Run(ctx)
			if ctx.Err() != nil {
				t.Error("Run 一直执行至上下文到期")
			}
			if got := readUpdateCheckStatus(t, s); got.LastAttemptAt != nil {
				t.Errorf("后台调度不应登记尝试：%+v", got)
			}
			assertGitHubRequests(t, mock, 0)
		})
	}
}

func TestPostgreSQLUpdateCheckSchedulerWaits24Hours(t *testing.T) {
	db, mock, opts := newUpdateCheckScheduler(t)
	ctx := t.Context()
	s := New(db, opts)
	if delay := s.cycle(ctx, ctx); delay <= 24*time.Hour-time.Minute || delay > 24*time.Hour {
		t.Errorf("首次检查后等待 %v，期望接近 24 小时", delay)
	}

	execUpdateCheckSQL(t, db, `UPDATE update_check SET last_attempt_at=now()-interval '23 hours 59 minutes' WHERE id`)
	first := readUpdateCheckStatus(t, s)
	restarted := New(db, opts)
	if delay := restarted.cycle(ctx, ctx); delay <= 0 || delay > time.Minute {
		t.Errorf("重启后等待 %v，期望距离上次尝试满 24 小时", delay)
	}
	assertGitHubRequests(t, mock, 1)
	got := readUpdateCheckStatus(t, restarted)
	if got.LastAttemptAt == nil || first.LastAttemptAt == nil || !got.LastAttemptAt.Equal(*first.LastAttemptAt) {
		t.Errorf("24 小时内不应改写尝试时间：%+v", got)
	}
}

func TestPostgreSQLUpdateCheckSchedulerConcurrentAttempts(t *testing.T) {
	db, mock, opts := newUpdateCheckScheduler(t)
	execUpdateCheckSQL(t, db, `UPDATE update_check SET last_attempt_at=now()-interval '25 hours' WHERE id`)
	before := readUpdateCheckStatus(t, New(db, opts))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	lock, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback()
	if _, err := lock.ExecContext(ctx, `SELECT id FROM update_check WHERE id FOR UPDATE`); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{}, 2)
	for range 2 {
		s := New(db, opts)
		go func() {
			s.cycle(ctx, ctx)
			done <- struct{}{}
		}()
	}

	// 两个调度器都读取旧状态并抵达同一行的 UPDATE 后，再让它们竞争登记。
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var attempts int
		err := db.QueryRowContext(ctx, `SELECT count(*) FROM pg_locks WHERE relation='update_check'::regclass
			AND mode='RowExclusiveLock' AND granted`).Scan(&attempts)
		if err != nil {
			t.Fatal(err)
		}
		if attempts == 2 {
			break
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal("两个调度器未同时抵达登记语句")
		}
	}
	if err := lock.Commit(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatal("并发调度未完成")
		}
	}
	assertGitHubRequests(t, mock, 1)
	got := readUpdateCheckStatus(t, New(db, opts))
	assertLatestRelease(t, got)
	if got.LastAttemptAt == nil || before.LastAttemptAt == nil || !got.LastAttemptAt.After(*before.LastAttemptAt) || got.LastSuccessAt == nil {
		t.Errorf("并发调度应留下成功的检查记录：%+v", got)
	}
}
