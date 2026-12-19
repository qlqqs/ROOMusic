package model

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

type schedulingConditions struct {
	curation.ModelProgress
	sources              []string
	config               Configuration
	verified             bool
	modelBusy            bool
	correctionsOnly      bool
	correctionAutoPaused bool
	settings             curation.Settings
}

// 按待定项目标检查来源。没有注册网络搜索的调度器仍可处理发行项。
func (s *Scheduler) targetSources(ctx context.Context, p *schedulingConditions) error {
	sources := []string{"musicbrainz", "web_search"}
	if curation.ArtistWebActor(ctx) != "" {
		sources = []string{"web_search"}
	}
	for _, source := range sources {
		err := s.sources.Check(ctx, source)
		if err == nil {
			p.sources = append(p.sources, source)
			continue
		}
		var failure *operations.Failure
		if !errors.As(err, &failure) {
			return err
		}
		switch failure.Code {
		case "scan_running":
			p.State = "waiting_for_scan"
			return nil
		case "curation_paused":
			p.State = "paused"
			return nil
		case "curation_disabled":
			p.State = "disabled"
			return nil
		case "not_found", "source_disabled", "search_unconfigured":
			continue
		default:
			return err
		}
	}
	// 库内核对也受扫描闸门约束，即使两个出站源都关闭。
	if len(p.sources) == 0 {
		running, err := s.sources.ScanRunning(ctx)
		if err != nil {
			return err
		}
		if running {
			p.State = "waiting_for_scan"
		}
	}
	return nil
}

func (p schedulingConditions) allows(kind TaskKind) bool {
	switch kind {
	case SelectCandidate, VerifyEvidence, Rejudge:
		return p.settings.JudgementEnabled && !p.settings.JudgementPaused &&
			(kind != SelectCandidate || slices.Contains(p.sources, "musicbrainz"))
	case Correction, DescriptionModel:
		return p.settings.CorrectionEnabled && !p.settings.CorrectionPaused && !p.correctionAutoPaused &&
			(kind != DescriptionModel || slices.Contains(p.sources, "web_search"))
	case ArtistWeb:
		return slices.Contains(p.sources, "web_search")
	default:
		return true
	}
}

func (s *Scheduler) conditions(ctx context.Context, checkBudget bool) (schedulingConditions, string, error) {
	return s.modelConditions(ctx, checkBudget, false)
}

func (s *Scheduler) modelConditions(ctx context.Context, checkBudget, allowTextCorrections bool) (p schedulingConditions, actor string, err error) {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	settings, err := s.writer.Settings(ctx)
	if err != nil {
		return p, "", err
	}
	p.Model, p.DailyTokenLimit = settings.Model, settings.DailyTokenLimit
	p.settings = settings
	p.Concurrency = settings.ModelConcurrency
	now := s.options.Now()
	if checkBudget {
		p.Today, err = s.writer.TodayUsage(ctx, now)
		if err != nil {
			return p, "", err
		}
	}
	p.RequestBudget = settings.MaxRequestTokens
	p.ContextHint = i18n.T("使用本机模型时，发送与回复之和不要超过模型服务实际加载的上下文长度。", "For a local model, keep the tokens sent plus the reply within the context length loaded by the model service.").In(i18n.FromContext(ctx))
	manualActor := curation.ArtistWebActor(ctx)
	if (manualActor == "" && (settings.EnabledBy == nil || settings.Enabled && !settings.Active)) || s.launcher == nil {
		reason := "not_configured"
		p.UnavailableReason = &reason
		p.State = "disabled"
		if settings.Enabled {
			reason = "enabler_unavailable"
			p.State = "unavailable"
		}
		return p, "", nil
	}
	actor = manualActor
	if actor == "" {
		actor = settings.EnabledBy.ID
	}
	p.config, err = s.launcher.Availability(ctx, actor, settings.Model)
	if err != nil {
		return p, actor, err
	}
	p.Model = p.config.Model
	if p.config.Window > 0 {
		p.ContextWindow = &p.config.Window
		var capped bool
		p.RequestBudget, capped = curation.EffectiveRequestBudget(settings.MaxRequestTokens, p.config.Window, settings.RequestOutputLimit())
		if capped {
			p.ContextHint = i18n.Tf("模型上下文 %d token，单次实际最多发送 %d token。", "The model's context window is %d tokens. You can send up to %d tokens per request.", p.config.Window, p.RequestBudget).In(i18n.FromContext(ctx))
		}
	}
	state, err := s.writer.ModelState(ctx)
	if err == nil && state.ConfigKey != p.config.Key {
		// 单行暂停记录属于正在使用的端点。状态轮询和其他队列不能覆盖它。
		s.mu.RLock()
		for work := range s.active {
			if work.config != p.config.Key {
				p.modelBusy = true
				break
			}
		}
		s.mu.RUnlock()
		if !p.modelBusy && manualActor == "" && state.ConfigKey != "" {
			owner, e := s.writer.ReadyArtistWebActor(ctx, now)
			if e != nil {
				return p, actor, e
			}
			p.modelBusy = owner != "" && actor != owner
		}
		if !p.modelBusy && (manualActor != "" || settings.Enabled) {
			state, err = s.writer.SyncModelConfig(ctx, p.config.Key, p.config.ModelKey)
		} else {
			state = curation.ModelState{}
		}
	}
	if err != nil {
		return p, actor, err
	}
	p.verified = state.Verified
	reason := p.config.Reason
	if reason == "tool_unsupported" && state.Verified {
		reason = ""
	}
	if allowTextCorrections && manualActor == "" && (reason == "tool_unsupported" || reason == "tool_unsupported_override") {
		p.correctionsOnly = true
		reason = ""
	}
	p.Configured = reason != "not_configured"
	if reason != "" {
		p.UnavailableReason = &reason
		p.State = "unavailable"
		if p.Configured {
			kind := "configuration"
			p.PauseKind = &kind
			detail := i18n.T("模型不支持工具调用", "The model does not support tool calls.")
			if reason == "key_needs_reentry" {
				detail = i18n.T("模型密钥需要重新输入", "Enter the model API key again.")
			}
			p.ReasonText = detail
			message := detail.In(i18n.FromContext(ctx))
			p.ReasonDetail = &message
			p.CanRetry = reason == "tool_unsupported"
			if state.Pause != nil {
				p.PauseKind, p.ReasonDetail, p.RetryAt = state.Pause, state.Detail, state.RetryAt
				p.ReasonText = state.DetailText
			}
		}
	} else {
		s.mu.RLock()
		cooling := now.Before(s.providerUntil)
		s.mu.RUnlock()
		p.State = "idle"
		p.CanRetry = true
		p.PauseKind, p.ReasonDetail, p.RetryAt = state.Pause, state.Detail, state.RetryAt
		p.ReasonText = state.DetailText
		if state.Pause != nil && *state.Pause == "temporary" && state.RetryAt != nil && !state.RetryAt.After(now) {
			p.PauseKind, p.ReasonDetail, p.RetryAt = nil, nil, nil
		}
		if p.PauseKind != nil && checkBudget {
			p.State = "unavailable"
			r := *p.PauseKind
			if r == "temporary" {
				r = "provider_error"
				p.CanRetry = false
			}
			p.UnavailableReason = &r
		} else if checkBudget && cooling {
			p.State = "unavailable"
			r := "provider_error"
			p.UnavailableReason = &r
		}
	}
	if checkBudget && p.Today.AtLimit(p.DailyTokenLimit) {
		p.State = "limit_reached"
		kind := "daily_limit"
		p.PauseKind = &kind
		retry := curation.NextBudgetDay(now)
		p.RetryAt = &retry
		p.CanRetry = false
	}
	if manualActor == "" && !settings.Enabled {
		p.State = "disabled"
		p.CanRetry = false
	} else if manualActor == "" && settings.Paused {
		p.State = "paused"
		p.CanRetry = false
	} else if p.State == "idle" || p.State == "limit_reached" {
		if err = s.targetSources(ctx, &p); err != nil {
			return p, actor, err
		}
	}
	if manualActor == "" && p.State == "idle" && (allowTextCorrections || settings.CorrectionEnabled) {
		// 手动重试修正也受拒绝率暂停约束。
		err = s.db.QueryRowContext(ctx, `SELECT correction_pause IS NOT NULL FROM curation_model_state WHERE id`).Scan(&p.correctionAutoPaused)
	}
	return p, actor, err
}

func (s *Scheduler) ArtistWebQueue(ctx context.Context, configured bool) (curation.ArtistWebQueueStatus, error) {
	return s.writer.ArtistWebQueue(ctx, configured, s.options.Now())
}

// RedoModelStatus 复用调度器的配置、暂停与额度判断，阶段轮询无需再汇总全库待定项。
func (s *Scheduler) RedoModelStatus(ctx context.Context) (curation.ModelProgress, error) {
	conditions, _, err := s.conditions(ctx, true)
	return conditions.ModelProgress, err
}

func (s *Scheduler) ModelStatus(ctx context.Context) (curation.ModelProgress, error) {
	conditions, _, err := s.conditions(ctx, true)
	p := conditions.ModelProgress
	if err != nil {
		return p, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE status IN ('waiting_model','waiting_route')),count(*) FILTER (WHERE status='in_progress'),
 0,count(*) FILTER (WHERE status='shelved')
 FROM curation_pending_items p WHERE p.status IN ('waiting_model','waiting_route','in_progress','shelved') AND p.artist_web_generation IS NULL AND `+curation.PendingReviewItemSQL).Scan(&p.Items.WaitingModel, &p.Items.InProgress, &p.Items.WaitingHuman, &p.Items.Shelved)
	if err != nil {
		return p, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE status IN ('waiting_model','waiting_route')),
 count(*) FILTER (WHERE resolution='rejudge_unchanged'),count(*) FILTER (WHERE resolution IN ('rejudge_replaced','rejudge_replaced_forced')),
 count(*) FILTER (WHERE resolution='rejudge_superseded'),count(*) FILTER (WHERE resolution='rejudge_failed' OR status='shelved')
 FROM curation_pending_items WHERE kind='rejudge'`).Scan(&p.Rejudge.Waiting, &p.Rejudge.Unchanged, &p.Rejudge.Replaced, &p.Rejudge.Superseded, &p.Rejudge.Failed)
	s.mu.RLock()
	p.Running = s.running
	if s.probing {
		p.Running++
	}
	p.CanRetry = p.CanRetry && !conditions.modelBusy && s.slotsUsed() < p.Concurrency
	s.mu.RUnlock()
	if p.State == "idle" && p.Running > 0 {
		p.State = "running"
	}
	return p, err
}
func (s *Scheduler) RetryModel(ctx context.Context) (curation.ModelProgress, error) {
	p, actor, err := s.conditions(ctx, true)
	if err != nil {
		return p.ModelProgress, err
	}
	if p.CanRetry && !p.modelBusy {
		if err = s.probe(ctx, p, actor, true); err != nil {
			return p.ModelProgress, err
		}
	}
	return s.ModelStatus(ctx)
}

func (s *Scheduler) probe(ctx context.Context, p schedulingConditions, actor string, manual bool) error {
	s.mu.Lock()
	if s.probing || s.slotsUsed() >= p.Concurrency {
		s.mu.Unlock()
		return nil
	}
	s.probing = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.probing = false; s.mu.Unlock(); s.Wake() }()
	now := s.options.Now()
	if !manual {
		ok, err := s.writer.StartQuotaProbe(ctx, p.config.Key, now)
		if err != nil || !ok {
			return err
		}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	in, out, f, err := s.launcher.Probe(probeCtx, actor, p.Model, manual)
	if in+out > 0 {
		if usageErr := s.writer.AddModelUsage(ctx, now, in, out, 0, 0); usageErr != nil {
			return usageErr
		}
	}
	if err != nil {
		return err
	}
	if f != nil {
		hardPause := p.PauseKind != nil && (*p.PauseKind == "configuration" || *p.PauseKind == "empty_replies")
		if f.Class == "empty_reply" || f.Class == "request_rejected" || manual && hardPause && f.Class != "configuration" {
			return s.writer.RecordProbeDetail(ctx, p.config.Key, f.MessageText())
		}
		return s.writer.SetModelFailure(ctx, p.config.Key, *f, now)
	}
	return s.writer.ModelProbeSucceeded(ctx, p.config.Key, manual)
}
