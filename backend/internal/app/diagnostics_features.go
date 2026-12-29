package app

import (
	"context"
	"runtime"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/insights"
	"github.com/qlqq/roomusic/backend/internal/networkproxy"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/sources/acoustid"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
	steward "github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/token"
	"github.com/qlqq/roomusic/backend/internal/updatecheck"
)

type diagnosticSettings struct {
	server   config.Server
	writer   *curation.Writer
	models   *steward.Store
	tokens   *token.Store
	sources  *curation.Sources
	acoustic *acoustid.Client
	proxy    *networkproxy.Service
	updates  *updatecheck.Service
	insights *insights.Service
}

type curationSummary struct {
	Enabled        bool    `json:"enabled"`
	Paused         bool    `json:"paused"`
	Active         bool    `json:"active"`
	InactiveReason *string `json:"inactive_reason"`
	ModelProtocol  *string `json:"model_protocol"`
	Model          *string `json:"model"`
}

type stewardSummary struct {
	MembersEnabled  *bool `json:"members_enabled"`
	ModelConfigured *bool `json:"model_configured"`
	HasMCPToken     *bool `json:"has_mcp_token"`
}

type sourceSummary struct {
	ID                            string          `json:"id"`
	Enabled                       bool            `json:"enabled"`
	Active                        bool            `json:"active"`
	InactiveReason                *string         `json:"inactive_reason"`
	Configured                    map[string]bool `json:"configured"`
	BundledApplicationKeyPresent  *bool           `json:"bundled_application_key_present,omitempty"`
	BundledApplicationKeyRejected *bool           `json:"bundled_application_key_rejected,omitempty"`
}

type proxySummary struct {
	Enabled bool   `json:"enabled"`
	Scheme  string `json:"scheme"`
}

type updateSummary struct {
	Enabled   bool `json:"enabled"`
	ForcedOff bool `json:"forced_off"`
}

type insightsSummary struct {
	Enabled bool `json:"enabled"`
}

type runtimeSummary struct {
	OS               string            `json:"os"`
	Arch             string            `json:"arch"`
	GoVersion        string            `json:"go_version"`
	Install          string            `json:"install"`
	Database         string            `json:"database"`
	Environment      string            `json:"environment"`
	OriginMode       config.OriginMode `json:"origin_mode"`
	AudioAnalysis    bool              `json:"audio_analysis"`
	ScanWorkers      int               `json:"scan_workers"`
	AnalysisWorkers  int               `json:"analysis_workers"`
	FFmpegPathCustom bool              `json:"ffmpeg_path_custom"`
	FPCalcPathCustom bool              `json:"fpcalc_path_custom"`
}

type diagnosticFeatures struct {
	Curation    *curationSummary `json:"curation"`
	Steward     stewardSummary   `json:"steward"`
	Sources     []sourceSummary  `json:"sources"`
	Proxy       *proxySummary    `json:"proxy"`
	UpdateCheck *updateSummary   `json:"update_check"`
	Insights    *insightsSummary `json:"insights"`
	Runtime     runtimeSummary   `json:"runtime"`
}

func (d diagnosticSettings) curationSummary(ctx context.Context) (*curationSummary, diagnostics.FeatureErrors) {
	s, err := d.writer.Settings(ctx)
	if err != nil {
		return nil, diagnostics.FeatureErrors{"features_curation_unavailable"}
	}
	out := &curationSummary{Enabled: s.Enabled, Paused: s.Paused, Active: s.Active, InactiveReason: s.InactiveReason}
	model, protocol := s.Model, ""
	if s.EnabledBy != nil {
		user, err := d.models.GetModelSettings(ctx, s.EnabledBy.ID)
		if err != nil {
			return out, diagnostics.FeatureErrors{"features_curation_model_unavailable"}
		}
		protocol, model, err = stewardapi.BackgroundModelSelection(user, s.Model)
		if err != nil {
			return out, diagnostics.FeatureErrors{"features_curation_model_unavailable"}
		}
	}
	model = diagnostics.RedactFieldText(model)
	out.Model, out.ModelProtocol = &model, &protocol
	return out, nil
}

func featureRuntime(s config.Server) runtimeSummary {
	return runtimeSummary{
		OS: runtime.GOOS, Arch: runtime.GOARCH, GoVersion: runtime.Version(),
		Install: config.InstallMethod(), Database: config.DatabaseType(),
		Environment: diagnostics.RedactFieldText(s.Environment), OriginMode: s.OriginMode,
		AudioAnalysis: s.AudioAnalysis, ScanWorkers: s.ScanWorkers, AnalysisWorkers: s.AnalysisWorkers,
		FFmpegPathCustom: s.FFmpegPath != "", FPCalcPathCustom: s.FPCalcPath != "",
	}
}

func (d diagnosticSettings) features(ctx context.Context) (any, error) {
	out := diagnosticFeatures{Runtime: featureRuntime(d.server)}
	var codes diagnostics.FeatureErrors
	out.Curation, codes = d.curationSummary(ctx)
	readBool := func(name string, read func(context.Context) (bool, error)) *bool {
		value, err := read(ctx)
		if err != nil {
			codes = append(codes, "features_steward_"+name+"_unavailable")
			return nil
		}
		return &value
	}
	out.Steward.MembersEnabled = readBool("members_enabled", d.models.GetMembersEnabled)
	out.Steward.ModelConfigured = readBool("model_configured", d.models.HasConfiguredModel)
	out.Steward.HasMCPToken = readBool("has_mcp_token", d.tokens.HasUnrevokedToken)

	items, err := d.sources.List(ctx)
	if err != nil {
		codes = append(codes, "features_sources_unavailable")
	} else {
		out.Sources = make([]sourceSummary, 0, len(items))
		for _, item := range items {
			source := sourceSummary{ID: item.ID, Enabled: item.Enabled, Active: item.Active, InactiveReason: item.InactiveReason, Configured: map[string]bool{}}
			for _, key := range item.Keys {
				source.Configured[key.Name] = key.Configured
			}
			if item.ID == "acoustid" {
				present := !slices.Contains(acoustid.Declaration().Keys, "application")
				rejected := d.acoustic.BundledKeyRejected()
				source.BundledApplicationKeyPresent, source.BundledApplicationKeyRejected = &present, &rejected
			}
			out.Sources = append(out.Sources, source)
		}
	}
	if p, err := d.proxy.Get(ctx); err != nil {
		codes = append(codes, "features_proxy_unavailable")
	} else {
		out.Proxy = &proxySummary{Enabled: p.Enabled, Scheme: p.Scheme}
	}
	if u, err := d.updates.Status(ctx); err != nil {
		codes = append(codes, "features_update_check_unavailable")
	} else {
		out.UpdateCheck = &updateSummary{Enabled: u.Enabled, ForcedOff: u.ForcedOff}
	}
	if enabled, err := d.insights.Enabled(ctx); err != nil {
		codes = append(codes, "features_insights_unavailable")
	} else {
		out.Insights = &insightsSummary{Enabled: enabled}
	}
	if len(codes) > 0 {
		return out, codes
	}
	return out, nil
}
