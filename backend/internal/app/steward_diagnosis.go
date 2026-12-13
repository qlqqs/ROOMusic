package app

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/sources"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/reports"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

//go:embed diagnosis-prompt.md
var diagnosisPrompt string

func newIssueReports(db *sql.DB, c config.Server, d *diagnostics.Service) *reports.Service {
	base := "https://api.github.com"
	if c.UpstreamMockURL != "" {
		base = strings.TrimRight(c.UpstreamMockURL, "/") + "/github"
	}
	opts := sources.NewMockHost(c.UpstreamMockURL).EgressOptions(egress.Options{Timeout: 10 * time.Second})
	return &reports.Service{DB: db, Logs: d.Logs, Runtime: featureRuntime(c), Origins: append([]string{c.PublicURL}, c.AllowedOrigins...), GitHubBase: base, Egress: opts}
}

func diagnosisTool(definition tool.Definition) bool {
	return definition.Scope == tool.ScopeRead || definition.Name == "file_issue_report"
}

type diagnosisBackground interface {
	BackgroundModelIdentity(ctx context.Context, actor, override string) (model, configKey, modelKey, reason string, err error)
	BackgroundContextWindow(ctx context.Context, actor, override string) (int64, error)
	StartBackground(context.Context, stewardapi.BackgroundParams) (*runtime.Run, error)
}

type diagnosisScheduler struct {
	reports       *reports.Service
	writer        *curation.Writer
	conversations *runtime.Store
	background    diagnosisBackground
}

func (d *diagnosisScheduler) run(ctx context.Context, logger *slog.Logger) {
	for {
		select {
		case <-ctx.Done():
			return
		case record := <-d.reports.Logs.Errors():
			if err := d.investigate(ctx, record); err != nil && ctx.Err() == nil {
				logger.WarnContext(ctx, "后台问题调查失败", "event", "steward.diagnosis.failed", "module", "steward")
			}
		}
	}
}

func (d *diagnosisScheduler) investigate(ctx context.Context, record diagnostics.LogRecord) (err error) {
	if id, ok := record.Fields["conversation_id"].(string); ok {
		diagnosis, err := d.conversations.IsDiagnosisConversation(ctx, id)
		if err != nil || diagnosis {
			return err
		}
	}
	params, err := d.reserve(ctx, record)
	if err != nil || params.ConversationID == "" {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if finishErr := d.reports.Finish(cleanup, params.ConversationID); finishErr != nil {
			err = errors.Join(err, finishErr)
		}
	}()
	return d.execute(ctx, params, record)
}

func (d *diagnosisScheduler) reserve(ctx context.Context, record diagnostics.LogRecord) (stewardapi.BackgroundParams, error) {
	var params stewardapi.BackgroundParams
	settings, err := d.writer.Settings(ctx)
	if err != nil || !settings.Active || settings.Paused {
		return params, err
	}
	actor := settings.EnabledBy.ID
	model, configKey, _, reason, err := d.background.BackgroundModelIdentity(ctx, actor, settings.Model)
	if err != nil {
		return params, err
	}
	verified := false
	if reason == "tool_unsupported" {
		state, err := d.writer.ModelState(ctx)
		if err != nil {
			return params, err
		}
		verified = state.ConfigKey == configKey && state.Verified
	}
	if reason != "" && !verified {
		return params, nil
	}
	window, err := d.background.BackgroundContextWindow(ctx, actor, settings.Model)
	if err != nil {
		return params, err
	}
	budget, _ := curation.EffectiveRequestBudget(settings.MaxRequestTokens, window, settings.RequestOutputLimit())
	if budget == 0 {
		return params, nil
	}
	now := time.Now()
	checkpoint, err := d.writer.BeforeModelItem(ctx, actor, now)
	if err != nil || checkpoint.Reason != "" {
		return params, err
	}
	end := curation.NextBudgetDay(now)
	id, err := d.reports.Reserve(ctx, actor, diagnostics.BuildSummary()["version"], reports.Signature(record), end.AddDate(0, 0, -1), end)
	return stewardapi.BackgroundParams{Diagnosis: true, UserID: actor, ConversationID: id, Model: model, Verified: verified, RequestBudget: budget, RequestOutputLimit: settings.RequestOutputLimit()}, err
}

func (d *diagnosisScheduler) execute(ctx context.Context, params stewardapi.BackgroundParams, record diagnostics.LogRecord) error {
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	budget := diagnosisBudget{writer: d.writer, actor: params.UserID}
	params.Text = "触发调查的日志记录（JSON）\n" + string(raw)
	params.SystemSuffix = "\n" + diagnosisPrompt
	params.WebSearchEnabled = func(context.Context) bool { return true }
	params.BeforeRequest, params.DailyOutputBudget, params.Usage = budget.beforeRequest, budget.outputBudget, budget.charge
	run, err := d.background.StartBackground(diagnostics.DuringDiagnosis(ctx), params)
	if err != nil {
		return err
	}
	if _, err := run.Wait(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	return budget.chargeErr
}

type diagnosisBudget struct {
	writer    *curation.Writer
	actor     string
	remaining *int64
	chargeErr error
}

func (b *diagnosisBudget) beforeRequest(ctx context.Context) error {
	if b.chargeErr != nil {
		return b.chargeErr
	}
	settings, err := b.writer.Settings(ctx)
	if err != nil {
		return err
	}
	if !settings.Active || settings.EnabledBy.ID != b.actor || settings.Paused {
		return runtime.ErrRunStopped
	}
	b.remaining = nil
	if settings.DailyTokenLimit != nil {
		used, err := b.writer.TodayUsage(ctx, time.Now())
		if err != nil {
			return err
		}
		n := *settings.DailyTokenLimit - used.InputTokens - used.OutputTokens
		if n <= 0 {
			return runtime.ErrRunStopped
		}
		b.remaining = &n
	}
	return nil
}

func (b *diagnosisBudget) outputBudget(input int64) int64 {
	if b.remaining == nil {
		return 0
	}
	if *b.remaining <= input {
		return -1
	}
	return *b.remaining - input
}

func (b *diagnosisBudget) charge(ctx context.Context, _ runtime.UsageKind, u provider.Usage) {
	value := func(n *int64) int64 {
		if n == nil {
			return 0
		}
		return *n
	}
	if err := b.writer.AddModelUsage(ctx, time.Now(), value(u.InputTokens), value(u.OutputTokens), value(u.CachedInputTokens), value(u.CacheWriteTokens)); err != nil {
		b.chargeErr = err
	}
}
