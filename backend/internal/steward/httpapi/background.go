package httpapi

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/secret"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func (h *Handlers) OnModelSettingsChanged(wake func()) { h.modelWake = wake }

// BackgroundParams 由调度器提供本次整理批次、首条消息或待重审方案。
type BackgroundParams struct {
	// DailyOutputBudget 用最近检查的日余量减去输入；无日限额返回零，余额不足返回负数。
	DailyOutputBudget    func(int64) int64
	RemainingItemBudget  func() (int, int64)
	ChargeEstimatedUsage func(context.Context, int64) error

	RequestBudget int64
	Verified      bool

	ClaimDigests     map[string]string
	UserID           string
	ItemID           string
	ConversationID   string
	Model            string
	Text             string
	SystemSuffix     string
	Selection        func(string) ([]provider.ToolCall, error)
	StepLimit        int
	OnToolCalls      func(context.Context, int) error
	WebSearchEnabled func(context.Context) bool
	BeforeRequest    func(context.Context) error
	BeforeStep       func(context.Context) error
	Usage            func(context.Context, runtime.UsageKind, provider.Usage)
	Escalate         func(context.Context, runtime.PlanItem, runtime.Review, runtime.ReviewItem) (string, error)
}

func (h *Handlers) backgroundConfig(ctx context.Context, userID string) (identity.User, runtime.UserSettings, string, error) {
	user, err := h.guard.EnabledUser(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && user.Role != "admin") {
		return user, runtime.UserSettings{}, "", &ModelUnavailable{Reason: "enabler_unavailable"}
	}
	if err != nil {
		return user, runtime.UserSettings{}, "", err
	}
	settings, key, err := h.resolveModelConfig(ctx, userID)
	return user, settings, key, err
}

// BackgroundModelIdentity 的两个摘要只在后台比较，不对外公开。
func (h *Handlers) BackgroundModelIdentity(ctx context.Context, actor, override string) (model, configKey, modelKey, reason string, err error) {
	raw, err := h.store.GetModelSettings(ctx, actor)
	if err != nil {
		return "", "", "", "", err
	}
	settings, _, err := backgroundModelConfig(raw, actor, h.secrets, override, false, true)
	var unavailable *ModelUnavailable
	if errors.As(err, &unavailable) {
		reason = unavailable.Reason
	} else if err != nil {
		return "", "", "", "", err
	}
	hash := func(v any) string { data, _ := json.Marshal(v); return fmt.Sprintf("%x", sha256.Sum256(data)) }
	modelKey = hash([]string{settings.Endpoint, settings.Protocol, settings.Model})
	var cipher []byte
	if raw.Key != nil {
		cipher = raw.Key.Ciphertext
	}
	var overrides manualOverrides
	if len(raw.Overrides) > 0 {
		if err = json.Unmarshal(raw.Overrides, &overrides); err != nil {
			return "", "", "", "", err
		}
	}
	_, support, err := effectiveSettings(raw)
	configKey = hash([]any{actor, modelKey, cipher, support, overrides.ToolSupport})
	if err != nil {
		return "", "", "", "", err
	}
	if reason == "tool_unsupported" && overrides.ToolSupport != nil {
		reason = "tool_unsupported_override"
	}
	return settings.Model, configKey, modelKey, reason, nil
}

func (h *Handlers) curationConfig(ctx context.Context, actor, override string, verified, needsTools bool) (identity.User, runtime.UserSettings, string, error) {
	user, err := h.guard.EnabledUser(ctx, actor)
	if errors.Is(err, sql.ErrNoRows) || err == nil && user.Role != "admin" {
		return user, runtime.UserSettings{}, "", &ModelUnavailable{Reason: "enabler_unavailable"}
	}
	if err != nil {
		return user, runtime.UserSettings{}, "", err
	}
	raw, err := h.store.GetModelSettings(ctx, actor)
	if err != nil {
		return user, raw, "", err
	}
	settings, key, err := backgroundModelConfig(raw, actor, h.secrets, override, verified, needsTools)
	return user, settings, key, err
}

// 后台在建连前的预检也使用相同的配置、超时及连接失败分类。
func backgroundOutboundFailure(err error) error {
	var outbound *settingsOutboundError
	if !errors.As(err, &outbound) {
		return err
	}
	var failure *provider.Error
	if errors.As(outbound.error, &failure) {
		return failure
	}
	problem := outboundProblem(outbound.error)
	kind := provider.ErrorUnreachable
	switch problem.code {
	case "egress_denied":
		kind = provider.ErrorEgressDenied
	case "provider_timeout":
		kind = provider.ErrorTimeout
	}
	return &provider.Error{Kind: kind, Code: problem.code, Message: problem.message}
}

func (h *Handlers) ProbeCurationModel(ctx context.Context, actor, model string, tools bool) (provider.Usage, error) {
	user, settings, key, err := h.curationConfig(ctx, actor, model, true, true)
	if err != nil {
		return provider.Usage{}, err
	}
	p, closeClient, err := h.openModel(ctx, user, settings, key)
	if err != nil {
		return provider.Usage{}, backgroundOutboundFailure(err)
	}
	defer closeClient()
	support, u, err := provider.ProbeModel(provider.SingleAttempt(ctx), p, settings.Model, tools)
	if err == nil && support != provider.ToolSupportSupported {
		err = &provider.Error{Class: "empty_reply", Message: "模型没有给出预期的测试回复"}
	}
	return u, err
}

func (h *Handlers) EstimateCuration(ctx context.Context, r *runtime.Runner, p BackgroundParams) (int64, error) {
	user, settings, _, err := h.curationConfig(ctx, p.UserID, p.Model, p.Verified, true)
	if err != nil {
		return 0, err
	}
	return r.EstimateBackground(ctx, runtime.RunParams{Caller: tool.Caller{User: user, Source: tool.SourceCuration, Mode: "steward"},
		ReasoningEffort: settings.ReasoningEffort, EffortUnsupportedModel: settings.EffortUnsupportedModel,
		Model: settings.Model, Protocol: provider.Protocol(settings.Protocol), Endpoint: settings.Endpoint, DisplayName: settings.DisplayName,
		Selection: p.Selection, SystemSuffix: p.SystemSuffix, RequestBudget: p.RequestBudget, Text: p.Text})
}

// BackgroundAvailability 检查开启者与有效模型配置，不发起模型请求。
func (h *Handlers) BackgroundAvailability(ctx context.Context, userID string) (model, reason string, err error) {
	_, settings, _, err := h.backgroundConfig(ctx, userID)
	var unavailable *ModelUnavailable
	if errors.As(err, &unavailable) {
		return settings.Model, unavailable.Reason, nil
	}
	return settings.Model, "", err
}

// BackgroundSearchReadiness 与运行入口使用相同的配置、密钥和搜索能力判定。
func BackgroundSearchReadiness(settings runtime.UserSettings, userID string, secrets *secret.Store) (modelReady, searchReady bool) {
	_, _, err := modelConfig(settings, userID, secrets)
	switch settings.SearchSource {
	case "searxng":
		searchReady = settings.SearXNGURL != ""
	case "tavily":
		if settings.SearchKey != nil {
			_, keyErr := secrets.Open(userID, secret.SearchKeyPurpose, settings.SearchKey.Ciphertext)
			searchReady = keyErr == nil
		}
	case "native":
		searchReady = nativeSearchEnabled(settings)
	}
	return err == nil, searchReady
}

func nativeSearchEnabled(settings runtime.UserSettings) bool {
	return settings.SearchSource == "native" && effectiveNativeSearch(settings, settingsUpdate(settings)) == provider.NativeSearchSupported
}

// StartBackground 启动独立于管理员登录会话的自动整理运行。
func (h *Handlers) StartBackground(ctx context.Context, p BackgroundParams) (*runtime.Run, error) {
	user, settings, key, err := h.curationConfig(ctx, p.UserID, p.Model, p.Verified, true)
	if err != nil {
		return nil, err
	}
	model, closeClient, err := h.openModel(ctx, user, settings, key)
	if err != nil {
		return nil, backgroundOutboundFailure(err)
	}
	if p.Model == "" {
		p.Model = settings.Model
	}
	nativeSearch := nativeSearchEnabled(settings) && p.WebSearchEnabled != nil && p.WebSearchEnabled(ctx)
	beforeStep := p.BeforeStep
	if nativeSearch {
		beforeStep = func(ctx context.Context) error {
			if !p.WebSearchEnabled(ctx) {
				return runtime.ErrRunStopped
			}
			if p.BeforeStep != nil {
				return p.BeforeStep(ctx)
			}
			return nil
		}
	}
	run, err := h.supervisor.Start(ctx, runtime.RunParams{
		DailyOutputBudget: p.DailyOutputBudget, RemainingItemBudget: p.RemainingItemBudget, ChargeEstimatedUsage: p.ChargeEstimatedUsage, RequestBudget: p.RequestBudget, Background: true, BackgroundItemID: p.ItemID, BackgroundClaims: p.ClaimDigests, Selection: p.Selection, OnToolCalls: p.OnToolCalls, StepLimit: p.StepLimit, NativeSearch: nativeSearch, ConversationID: p.ConversationID, Text: p.Text,
		Caller:          tool.Caller{User: user, Source: tool.SourceCuration, Mode: "steward"},
		ReasoningEffort: settings.ReasoningEffort, EffortUnsupportedModel: settings.EffortUnsupportedModel,
		Provider: model, Model: p.Model, Protocol: provider.Protocol(settings.Protocol),
		Endpoint: settings.Endpoint, DisplayName: settings.DisplayName, SkipMemory: true, SystemSuffix: p.SystemSuffix,
		BeforeRequest: p.BeforeRequest, BeforeStep: beforeStep, Usage: p.Usage, Finished: closeClient,
		Check: func(ctx context.Context) error { return h.checkModelKey(ctx, p.UserID, settings) },
	})
	if err != nil {
		closeClient()
	}
	return run, err
}

var ErrFillToolReply = errors.New("试填模型返回工具调用")
var ErrFillOutputLimit = errors.New("试填模型达到输出上限")

// FillTrialText 复用整理模型的认证与出站策略，直接读单个响应流。
func (h *Handlers) FillTrialText(ctx context.Context, actor, override, system, input string, budget int64, remainingDay ...int64) (string, provider.Usage, error) {
	var usage provider.Usage
	user, settings, key, err := h.curationConfig(ctx, actor, override, true, false)
	if err != nil {
		return "", usage, err
	}
	p, closeClient, err := h.openModel(ctx, user, settings, key)
	if err != nil {
		return "", usage, backgroundOutboundFailure(err)
	}
	defer closeClient()
	req := provider.Request{Model: settings.Model, System: system, ReasoningEffort: reasoningEffort(settings, settings.Model), Messages: []provider.Message{{Role: provider.RoleUser, Content: []provider.ContentBlock{{Type: provider.BlockText, Text: input}}}}}
	size, err := provider.RequestTokens(provider.Protocol(settings.Protocol), settings.Endpoint, req)
	if err != nil {
		return "", usage, err
	}
	if size > budget {
		return "", usage, &ModelUnavailable{Reason: "request_budget"}
	}
	if len(remainingDay) > 0 && remainingDay[0] >= 0 {
		if remainingDay[0] <= size {
			return "", usage, &ModelUnavailable{Reason: "daily_limit"}
		}
		req.MaxOutputTokens = int(remainingDay[0] - size)
	}
	stream, err := p.Stream(provider.SingleAttempt(ctx), req)
	if err != nil {
		return "", usage, err
	}
	defer stream.Close()
	var answer strings.Builder
	safeAnswer := func() string {
		v := answer.String()
		if key != "" && strings.Contains(v, key) {
			return ""
		}
		return v
	}
	for {
		ev, err := stream.Next()
		if err != nil {
			return safeAnswer(), usage, err
		}
		switch ev.Type {
		case provider.EventText:
			answer.WriteString(ev.Text)
		case provider.EventUsage:
			if ev.Usage != nil {
				usage = *ev.Usage
			}
		case provider.EventToolCall, provider.EventSearch:
			return safeAnswer(), usage, ErrFillToolReply
		case provider.EventDone:
			if ev.Finish != nil && ev.Finish.Reason == provider.FinishOutputLimit {
				return safeAnswer(), usage, ErrFillOutputLimit
			}
			return safeAnswer(), usage, nil
		}
	}
}
