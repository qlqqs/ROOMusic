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

func diagnosisTool(name string) bool {
	switch name {
	case "query_database", "get_runtime_snapshot", "list_instance_directory", "read_instance_file", "get_runtime_environment",
		"get_scan_status", "list_scans", "list_recent_logs", "get_system_status", "search_project_issues", "file_issue_report", "web_search", "fetch_page":
		return true
	}
	return false
}

func runDiagnoses(ctx context.Context, s *reports.Service, w *curation.Writer, api *stewardapi.Handlers, logger *slog.Logger) {
	for {
		select {
		case <-ctx.Done():
			return
		case record := <-s.Logs.Errors():
			if err := investigate(ctx, s, w, api, record); err != nil && ctx.Err() == nil {
				logger.WarnContext(ctx, "后台问题调查失败", "event", "steward.diagnosis.failed", "module", "steward")
			}
		}
	}
}

func investigate(ctx context.Context, s *reports.Service, w *curation.Writer, api *stewardapi.Handlers, record diagnostics.LogRecord) (err error) {
	if id, ok := record.Fields["conversation_id"].(string); ok {
		var diagnosis bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM steward_conversations WHERE id::text=$1 AND kind='diagnosis')`, id).Scan(&diagnosis); err != nil || diagnosis {
			return err
		}
	}
	settings, err := w.Settings(ctx)
	if err != nil || !settings.Active || settings.Paused {
		return err
	}
	actor := settings.EnabledBy.ID
	model, configKey, _, reason, err := api.BackgroundModelIdentity(ctx, actor, settings.Model)
	if err != nil {
		return err
	}
	verified := false
	if reason == "tool_unsupported" {
		state, err := w.ModelState(ctx)
		if err != nil {
			return err
		}
		verified = state.ConfigKey == configKey && state.Verified
	}
	if reason != "" && !verified {
		return nil
	}
	now := time.Now()
	checkpoint, err := w.BeforeModelItem(ctx, actor, now)
	if err != nil || checkpoint.Reason != "" {
		return err
	}
	end := curation.NextBudgetDay(now)
	id, err := s.Reserve(ctx, actor, diagnostics.BuildSummary()["version"], reports.Signature(record), end.AddDate(0, 0, -1), end)
	if err != nil || id == "" {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if e := s.Finish(cleanup, id); e != nil {
			err = errors.Join(err, e)
		}
	}()
	var remaining *int64
	var chargeErr error
	before := func(ctx context.Context) error {
		if chargeErr != nil {
			return chargeErr
		}
		settings, err := w.Settings(ctx)
		if err != nil {
			return err
		}
		if !settings.Active || settings.EnabledBy.ID != actor || settings.Paused {
			return runtime.ErrRunStopped
		}
		remaining = nil
		if settings.DailyTokenLimit != nil {
			used, err := w.TodayUsage(ctx, time.Now())
			if err != nil {
				return err
			}
			n := *settings.DailyTokenLimit - used.InputTokens - used.OutputTokens
			if n <= 0 {
				return runtime.ErrRunStopped
			}
			remaining = &n
		}
		return nil
	}
	budget := func(input int64) int64 {
		if remaining == nil {
			return 0
		}
		if *remaining <= input {
			return -1
		}
		return *remaining - input
	}
	value := func(n *int64) int64 {
		if n == nil {
			return 0
		}
		return *n
	}
	usage := func(ctx context.Context, _ runtime.UsageKind, u provider.Usage) {
		if e := w.AddModelUsage(ctx, time.Now(), value(u.InputTokens), value(u.OutputTokens), value(u.CachedInputTokens), value(u.CacheWriteTokens)); e != nil {
			chargeErr = e
		}
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	params := stewardapi.BackgroundParams{
		Diagnosis: true, UserID: actor, ConversationID: id, Model: model, Verified: verified,
		Text: "触发调查的日志记录（JSON）\n" + string(raw), SystemSuffix: "\n" + diagnosisPrompt,
		BeforeRequest: before, DailyOutputBudget: budget, RequestBudget: settings.MaxRequestTokens,
		Usage: usage, WebSearchEnabled: func(context.Context) bool { return true },
	}
	run, err := api.StartBackground(diagnostics.DuringDiagnosis(ctx), params)
	if err != nil {
		return err
	}
	_, err = run.Wait(context.WithoutCancel(ctx))
	if err != nil {
		return err
	}
	return chargeErr
}
