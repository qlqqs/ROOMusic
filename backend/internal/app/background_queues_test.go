package app

import (
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
)

func TestBackgroundQueueStatePriority(t *testing.T) {
	retryAt := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	rejections, unavailable := "correction_rejections", "provider_error"
	settings := curation.Settings{}
	progress := curation.ModelProgress{State: "unavailable", UnavailableReason: &unavailable, RetryAt: &retryAt}
	settings.CorrectionPaused = true
	auto := &rejections
	count := curation.ModelQueueCount{Remaining: 5, CompletedLastHour: 3}
	check := func(name, state, reason string, eta int64, retry bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			row := modelQueue("correction", settings, progress, count, auto)
			requireBackgroundState(t, row, state, reason)
			if row.Remaining != count.Remaining {
				t.Errorf("剩余 = %d，期望 %d", row.Remaining, count.Remaining)
			}
			if eta == 0 && row.ETASeconds != nil || eta != 0 && (row.ETASeconds == nil || *row.ETASeconds != eta) {
				t.Errorf("预计秒数 = %v，期望 %d（0 表示 null）", row.ETASeconds, eta)
			}
			if !retry && row.RetryAt != nil || retry && (row.RetryAt == nil || !row.RetryAt.Equal(retryAt)) {
				t.Errorf("重试时间 = %v，期望有值 %t", row.RetryAt, retry)
			}
		})
	}
	settings.Paused = true
	check("off", "disabled", "curation_off", 0, false)
	settings.Enabled = true
	check("enabler", "stopped", "enabler_unavailable", 0, false)
	settings.Active = true
	check("paused", "paused", "curation_paused", 0, false)
	settings.Paused = false
	check("missing-model", "unconfigured", "model_missing", 0, false)
	progress.Configured = true
	check("layer-off", "disabled", "layer_off", 0, false)
	settings.CorrectionEnabled = true
	check("auto-paused", "auto_paused", "correction_rejections", 0, false)
	auto = nil
	check("layer-paused", "paused", "layer_paused", 0, false)
	settings.CorrectionPaused = false
	check("model-paused", "paused", "model_paused", 0, true)
	progress.State = "limit_reached"
	check("daily-limit", "paused", "daily_limit", 0, true)
	progress.State = "idle"
	check("running", "running", "", 6000, false)
	count.CompletedLastHour = 0
	check("running-no-sample", "running", "", 0, false)
	count = curation.ModelQueueCount{CompletedLastHour: 3}
	check("done", "done", "", 0, false)

	artist := backgroundQueue{ID: "artist_web", Remaining: 1}
	artist.setProgress(false, nil)
	requireBackgroundState(t, artist, "idle", "")
}

func requireBackgroundState(t *testing.T, row backgroundQueue, state, reason string) {
	t.Helper()
	gotReason := ""
	if row.Reason != nil {
		gotReason = *row.Reason
	}
	if row.State != state || gotReason != reason || (reason == "" && row.Reason != nil) {
		t.Errorf("%s 状态 = (%q, %q)，期望 (%q, %q)", row.ID, row.State, gotReason, state, reason)
	}
}
