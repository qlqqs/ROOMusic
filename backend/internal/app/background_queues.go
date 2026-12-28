package app

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/shortcache"
	"github.com/qlqq/roomusic/backend/internal/playback"
)

type backgroundQueue struct {
	ID         string     `json:"id"`
	State      string     `json:"state"`
	Reason     *string    `json:"reason"`
	Remaining  int64      `json:"remaining"`
	ETASeconds *int64     `json:"eta_seconds"`
	RetryAt    *time.Time `json:"retry_at"`
	// SourceName 是限流或连不上的来源名称，其他原因为空。
	SourceName *string `json:"source_name"`
}

type backgroundQueues struct {
	guard    *identity.Guard
	writer   *curation.Writer
	sources  *curation.Sources
	program  curation.ProgramStatus
	model    *model.Scheduler
	analysis playback.AnalysisProgressProvider
	// rows 缓存整理各队列的行，管理接口与管家工具共用。声音与响度两行另有计数缓存，状态每次现取。
	rows shortcache.Cache[[]backgroundQueue]
}

func (q *backgroundQueues) serve(w http.ResponseWriter, r *http.Request) {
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

func (q *backgroundQueues) load(ctx context.Context) ([]backgroundQueue, error) {
	key, err := q.writer.ProgressCacheKey(ctx, q.program, q.sources)
	if err != nil {
		return nil, err
	}
	rows, err := q.rows.Get(key, func() ([]backgroundQueue, error) {
		// 读取由同时到达的请求共用，发起者离开时不取消。
		return q.loadCuration(context.WithoutCancel(ctx))
	})
	if err != nil {
		return nil, err
	}
	audio, loudness, err := q.analysis.LoadQueueProgress(ctx)
	if err != nil {
		return nil, err
	}
	return slices.Concat(rows, []backgroundQueue{
		analysisQueue("sonic", audio.Sonic.AnalysisCounts, audio.Sonic.RemainingSeconds), analysisQueue("loudness", loudness, nil),
	}), nil
}

func (q *backgroundQueues) loadCuration(ctx context.Context) ([]backgroundQueue, error) {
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
	rows := make([]backgroundQueue, 0, 12)
	for i, id := range curation.ProgramQueueSubjects {
		row := programQueue(id, settings, queues[i], counts.IdentificationPlugins)
		if row.sourceBlocked() && queues[i].Source != nil {
			name := q.sources.SourceName(ctx, *queues[i].Source)
			row.SourceName = &name
		}
		rows = append(rows, row)
	}
	rows = append(rows, modelQueue("local", settings, status, counts.Local, nil),
		modelQueue("correction", settings, status, counts.Correction, counts.CorrectionPause),
		modelQueue("judgement", settings, status, counts.Judgement, nil))
	// 配置标志只影响艺人队列的启动按钮，此处只读取当前状态和余量。
	artists, err := q.model.ArtistWebQueue(ctx, false)
	if err != nil {
		return nil, err
	}
	artistRow := backgroundQueue{ID: "artist_web", Remaining: int64(artists.Queued + artists.Running)}
	artistRow.setProgress(artists.State == "running", nil)
	// 全库入队尚未落库第一页时没有待处理项，ArtistWebQueue 仍报运行中，这一行也显示运行中，不显示已完成。
	if artists.State == "running" && artistRow.Remaining == 0 {
		artistRow.State = "running"
	}
	if artists.RetryAt != nil && artists.State == "running" {
		artistRow.block("paused", "daily_limit", artists.RetryAt)
	}
	return append(rows, artistRow, modelQueue("description_model", settings, status, counts.Description, nil)), nil
}

func (q *backgroundQueue) block(state, reason string, retry *time.Time) {
	q.State, q.Reason, q.RetryAt = state, &reason, retry
}

// sourceBlocked 表示队列因外部来源限流或连不上而暂停。
func (q *backgroundQueue) sourceBlocked() bool {
	return q.State == "paused" && q.Reason != nil && (*q.Reason == "rate_limited" || *q.Reason == "source_unavailable")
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
	case p.RetryAt != nil:
		row.block("waiting", "waiting_for_retry", p.RetryAt)
	default:
		row.setProgress(p.State == "running", p.ETASeconds)
	}
	return row
}

func modelQueue(id string, settings curation.Settings, model curation.ModelProgress, count curation.ModelQueueCount, autoPause *string) backgroundQueue {
	row := backgroundQueue{ID: id, Remaining: count.Remaining}
	if row.curationUnavailable(settings) {
		return row
	}
	enabled, paused := settings.ModelLayer(id)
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
