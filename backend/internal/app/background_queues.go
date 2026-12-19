package app

import (
	"context"
	"net/http"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/playback"
)

type backgroundQueue struct {
	ID         string     `json:"id"`
	State      string     `json:"state"`
	Reason     *string    `json:"reason"`
	Remaining  int64      `json:"remaining"`
	ETASeconds *int64     `json:"eta_seconds"`
	RetryAt    *time.Time `json:"retry_at"`
}

type backgroundQueues struct {
	guard    *identity.Guard
	writer   *curation.Writer
	program  curation.ProgramStatus
	model    *model.Scheduler
	analysis playback.AnalysisProgressProvider
}

func (q backgroundQueues) serve(w http.ResponseWriter, r *http.Request) {
	if _, ok := q.guard.RequireAdmin(w, r); !ok {
		return
	}
	rows, err := q.load(r.Context())
	if err != nil {
		httpserver.WriteError(w, r, http.StatusServiceUnavailable, "database_unavailable", i18n.T("暂时无法读取后台队列。", "Background queues are temporarily unavailable."))
		return
	}
	httpserver.WriteJSON(w, http.StatusOK, map[string]any{"items": rows})
}

func (q backgroundQueues) load(ctx context.Context) ([]backgroundQueue, error) {
	settings, err := q.writer.Settings(ctx)
	if err != nil {
		return nil, err
	}
	queues, err := q.program.QueueProgress(ctx)
	if err != nil {
		return nil, err
	}
	status, err := q.model.RedoModelStatus(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := q.writer.ModelQueueCounts(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]backgroundQueue, 0, 14)
	for i, id := range curation.ProgramQueueSubjects {
		rows = append(rows, programQueue(id, settings, queues[i], counts.IdentificationPlugins))
	}
	rows = append(rows, modelQueue("local", settings, status, counts.Local, true, false, nil),
		modelQueue("correction", settings, status, counts.Correction, settings.CorrectionEnabled, settings.CorrectionPaused, counts.CorrectionPause),
		modelQueue("judgement", settings, status, counts.Judgement, settings.JudgementEnabled, settings.JudgementPaused, nil))
	// 配置标志只影响手动联网队列的启动按钮，此处只读取当前状态和余量。
	artists, err := q.model.ArtistWebQueue(ctx, false)
	if err != nil {
		return nil, err
	}
	descriptions, err := q.model.DescriptionModelQueue(ctx, false)
	if err != nil {
		return nil, err
	}
	rows = append(rows, webQueue("artist_web", artists), webQueue("description_model", descriptions.ArtistWebQueueStatus))
	audio, loudness, err := q.analysis.LoadQueueProgress(ctx)
	if err != nil {
		return nil, err
	}
	return append(rows, analysisQueue("sonic", audio.Sonic.AnalysisCounts, audio.Sonic.RemainingSeconds), analysisQueue("loudness", loudness, nil)), nil
}

func (q *backgroundQueue) block(state, reason string, retry *time.Time) {
	q.State, q.Reason, q.RetryAt = state, &reason, retry
}

func (q *backgroundQueue) setProgress(running bool, eta *int64) {
	switch {
	case q.Remaining == 0:
		q.State = "done"
	case running:
		q.State, q.ETASeconds = "running", eta
	default:
		q.State = "idle"
	}
}

func (q *backgroundQueue) curationUnavailable(settings curation.Settings) bool {
	switch {
	case !settings.Enabled:
		q.block("disabled", "curation_off", nil)
	case !settings.Active:
		q.block("stopped", "enabler_unavailable", nil)
	case settings.Paused:
		q.block("paused", "curation_paused", nil)
	default:
		return false
	}
	return true
}

func programQueue(id string, settings curation.Settings, p curation.QueueProgress, plugins bool) backgroundQueue {
	row := backgroundQueue{ID: id, Remaining: p.Remaining}
	if row.curationUnavailable(settings) {
		return row
	}
	reason := ""
	if p.PauseReason != nil {
		reason = *p.PauseReason
	}
	if p.InactiveReason != nil {
		reason = *p.InactiveReason
	}
	switch {
	case reason == "key_invalid" || reason == "key_missing" || reason == "bundled_key_rejected" || p.MissingKey != "":
		row.block("disabled", "key_missing", nil)
	case p.State == "disabled" || reason == "source_disabled" || id == "plugin_release" && !plugins:
		row.block("disabled", "source_off", nil)
	case p.State == "waiting_for_scan" || reason == "waiting_for_scan":
		row.block("waiting", "waiting_for_scan", p.RetryAt)
	case reason == "rate_limited" || reason == "source_unavailable":
		row.block("paused", reason, p.RetryAt)
	case reason == "waiting_for_stability" || reason == "waiting_for_fingerprint":
		row.block("waiting", "waiting_for_identification", p.RetryAt)
	case p.RetryAt != nil || reason == "waiting_retry":
		row.block("waiting", "waiting_for_retry", p.RetryAt)
	default:
		row.setProgress(p.State == "running", p.ETASeconds)
	}
	return row
}

func modelQueue(id string, settings curation.Settings, model curation.ModelProgress, count curation.ModelQueueCount, enabled, paused bool, autoPause *string) backgroundQueue {
	row := backgroundQueue{ID: id, Remaining: count.Remaining}
	if row.curationUnavailable(settings) {
		return row
	}
	switch {
	case !model.Configured:
		row.block("unconfigured", "model_missing", nil)
	case !enabled:
		row.block("disabled", "layer_off", nil)
	case autoPause != nil:
		row.block("auto_paused", "correction_rejections", nil)
	case paused:
		row.block("paused", "layer_paused", nil)
	case model.State == "limit_reached":
		row.block("paused", "daily_limit", model.RetryAt)
	case model.State == "waiting_for_scan":
		row.block("waiting", "waiting_for_scan", nil)
	case model.State == "unavailable" && model.UnavailableReason != nil && !(id == "correction" && (*model.UnavailableReason == "tool_unsupported" || *model.UnavailableReason == "tool_unsupported_override")):
		row.block("paused", "model_paused", model.RetryAt)
	default:
		var eta *int64
		if n := count.CompletedLastHour; n > 0 {
			seconds := (count.Remaining*3600 + n - 1) / n
			eta = &seconds
		}
		row.setProgress(true, eta)
	}
	return row
}

func analysisQueue(id string, counts playback.AnalysisCounts, eta *int64) backgroundQueue {
	row := backgroundQueue{ID: id, Remaining: counts.Total - counts.Analyzed - counts.Failed}
	switch counts.State {
	case "off":
		reason := "loudness_off"
		if counts.LoudnessMode == "playback" {
			reason = "loudness_playback"
		}
		row.block("disabled", reason, nil)
	case "unavailable":
		reason := "source_off"
		if id == "sonic" {
			reason = "sonic_off"
		}
		row.block("disabled", reason, nil)
	case "waiting_for_scan":
		row.block("waiting", "waiting_for_scan", nil)
	case "paused":
		row.block("paused", "sonic_paused", nil)
	default:
		row.setProgress(counts.State == "running", eta)
	}
	return row
}

func webQueue(id string, status curation.ArtistWebQueueStatus) backgroundQueue {
	row := backgroundQueue{ID: id, Remaining: int64(status.Queued + status.Running)}
	row.setProgress(status.State == "running", nil)
	if status.RetryAt != nil && status.State == "running" {
		row.block("paused", "daily_limit", status.RetryAt)
	}
	return row
}
