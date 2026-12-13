package runtime

import (
	"context"
	"encoding/json"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"log/slog"
	"time"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

// Runner 执行一次多步对话，可并发用于不同会话。
type Runner struct {
	memories MemoryReader
	store    RunStore
	registry *tool.Registry
	logger   *slog.Logger
	evidence ReviewEvidenceReader
}

// NewRunner 注入存储、已完成注册的工具表和日志器，不执行任何 I/O。
func NewRunner(store RunStore, registry *tool.Registry, logger *slog.Logger) *Runner {
	return &Runner{store: store, registry: registry, logger: logger}
}

// DeferredToolInfo 按当前注册信息展示历史工具调用。
func (r *Runner) DeferredToolInfo(name string, locale i18n.Locale) *tool.DeferredInfo {
	return r.registry.DeferredInfo(name, locale)
}

func (r *Runner) WritesSharedData(name string) bool {
	return r.registry.WritesSharedData(name)
}

// UsageKind 区分共享每日额度的三种模型请求。
type UsageKind string

const (
	UsageMain    UsageKind = "main"
	UsageReview  UsageKind = "review"
	UsageSummary UsageKind = "summary"
)

// RunParams 是入口已取得的调用者身份、会话及模型配置，不包含端点密钥。
type RunParams struct {
	// DailyOutputBudget 用最近检查的日余量减去输入；无日限额返回零，余额不足返回负数。
	DailyOutputBudget    func(int64) int64
	RemainingItemBudget  func() (int, int64)
	ChargeEstimatedUsage func(context.Context, int64) error

	RequestBudget      int64
	RequestOutputLimit int64
	BackgroundClaims   map[string]string
	// Selection 把一次无工具选择的文本答复转换为后端操作，操作单独留档。
	Selection        func(string) ([]provider.ToolCall, error)
	OnToolCalls      func(context.Context, int) error
	StepLimit        int
	BackgroundItemID string
	Background       bool
	BeforeRequest    func(context.Context) error
	BeforeStep       func(context.Context) error
	Usage            func(context.Context, UsageKind, provider.Usage)
	SkipMemory       bool
	SystemSuffix     string
	Escalate         func(context.Context, PlanItem, Review, ReviewItem) (string, error)
	// Check 在运行开始及后台凭据复查时执行。
	Check func(context.Context) error
	// Finished 释放运行独占的出站资源。
	Finished               func()
	Protocol               provider.Protocol
	Endpoint               string
	NativeSearch           bool
	ReviewPlanID           string
	ReasoningEffort        string
	EffortUnsupportedModel string
	ReviewModel            string
	Decision               *PlanDecision
	// Caller 来自已认证入口。
	Caller tool.Caller
	// ConversationID 是当前用户的会话标识。
	ConversationID string
	// ConversationOwnerID 在管理员共用调查会话时指定存储归属。
	ConversationOwnerID string
	// Text 是本次新发的用户消息。
	Text string
	// Context 是本次提供的界面状态。
	Context json.RawMessage
	// Continue 表示从已有历史继续，不追加用户消息或修改标题。
	Continue bool
	// DisplayName 是调用者当前设置中的管家名字。
	DisplayName string
	// Locale 是对话所属账号的语言（users.locale，没有时为简体中文），决定管家给用户看的文字用哪种语言写；前台和后台运行相同。
	Locale i18n.Locale
	// Provider 是调用方按用户配置构造的适配器。
	Provider provider.Provider
	// Model 是本次使用的模型名。
	Model string
	// ModelContextWindow 取自同一端点、协议和模型的探测结果，零值表示未知。
	ModelContextWindow int64
	// Started 在原子占用会话成功后、执行模型请求之前调用，供传输层开始响应。
	Started func()
	// TakeQueued 按发送顺序取走本批插话，取走后即不可撤回。
	TakeQueued func() []QueuedInput
}

func (p RunParams) conversationInputBudget() int64 {
	if p.ModelContextWindow <= 0 {
		return contextInputLimit
	}
	reserve := min(int64(8192), max(int64(1), p.ModelContextWindow/8))
	return min(int64(contextInputLimit), p.ModelContextWindow-reserve)
}

// Messages 必须明确指定 max_tokens，给回复的额度不能超出同一请求剩余的窗口。
func (p RunParams) fitConversationOutput(req provider.Request, input int64) provider.Request {
	if p.Protocol == provider.ProtocolMessages && p.ModelContextWindow > 0 {
		remaining := p.ModelContextWindow - input
		if remaining > 0 && (req.MaxOutputTokens == 0 || int64(req.MaxOutputTokens) > remaining) {
			req.MaxOutputTokens = int(remaining)
		}
	}
	return req
}

func (p RunParams) modelEffort(model string) string {
	if model != "" && p.EffortUnsupportedModel == model {
		return ""
	}
	return p.ReasoningEffort
}

// EventType 区分运行事件，不涉及任何传输协议。
type EventType string

const (
	EventRunStarted       EventType = "run_started"
	EventInputQueued      EventType = "input_queued"
	EventInputWithdrawn   EventType = "input_withdrawn"
	EventInputAccepted    EventType = "input_accepted"
	EventInputReturned    EventType = "input_returned"
	EventHistoryCompacted EventType = "history_compacted"
	EventHistoryGap       EventType = "history_gap"
	EventReviewStarted    EventType = "review_started"
	EventReviewFinished   EventType = "review_finished"
	EventPlan             EventType = "plan"
	EventSearch           EventType = "search"
	EventCitations        EventType = "citations"
	// EventText 表示助手文本增量。
	EventText EventType = "text"
	// EventToolStarted 表示开始执行工具。
	EventToolStarted EventType = "tool_started"
	// EventToolFinished 表示工具结果已落库。
	EventToolFinished EventType = "tool_finished"
	// EventUsage 表示当前模型步骤的最终用量快照。
	EventUsage EventType = "usage"
	// EventDone 表示运行结束且已尝试释放会话。
	EventDone EventType = "done"
)

// EndReason 是运行结束的稳定原因。
type EndReason string

const (
	EndItemLimit            EndReason = "item_limit"
	EndCurationStopped      EndReason = "curation_stopped"
	EndReviewUnavailable    EndReason = "review_unavailable"
	EndAwaitingAnswer       EndReason = "awaiting_answer"
	EndAwaitingConfirmation EndReason = "awaiting_confirmation"
	// EndInternalError 表示运行发生内部异常。
	EndInternalError EndReason = "internal_error"
	// EndCompleted 表示模型给出了不含工具请求的回答。
	EndCompleted EndReason = "completed"
	// EndStepLimit 表示达到模型调用次数上限。
	EndStepLimit       EndReason = "step_limit"
	EndContextLimit    EndReason = "context_limit"
	EndContextTooSmall EndReason = "context_too_small"
	// EndTokenLimit 表示达到运行用量或单次输出上限。
	EndTokenLimit EndReason = "token_limit"
	// EndCancelled 表示请求上下文已取消或超时。
	EndCancelled EndReason = "cancelled"
	// EndProviderError 表示模型调用失败或流未完整结束。
	EndProviderError EndReason = "provider_error"
)

// RunEnd 是运行结果，模型错误只携带可展示的信息。
type RunEnd struct {
	ProviderFailure *provider.Error `json:"-"`
	// StatusCode 是模型端点返回的 HTTP 状态，无响应时为零。
	StatusCode int `json:"status_code,omitempty"`
	// Reason 是结束原因。
	Reason    EndReason `json:"reason"`
	StepLimit int       `json:"step_limit,omitempty"`
	// ErrorKind 仅在模型错误时提供。
	ErrorKind provider.ErrorKind `json:"error_kind,omitempty"`
	// Message 是模型适配器已脱敏的信息或固定说明。
	Message string `json:"message,omitempty"`
}

// ToolStarted 描述即将调用的工具。
type ToolStarted struct {
	Write      bool             `json:"write,omitempty"`
	Label      string           `json:"label,omitempty"`
	Sensitive  bool             `json:"sensitive,omitempty"`
	UserFields []tool.UserField `json:"user_fields,omitempty"`

	// CallID 是模型给出的调用标识。
	CallID string `json:"call_id"`
	// Name 是请求的工具名。
	Name string `json:"name"`
	// Input 是完整工具参数。
	Input json.RawMessage `json:"input"`
}

// ToolFinished 描述一次已开始调用的持久化结果。
type ToolFinished struct {
	Label      string           `json:"label,omitempty"`
	Sensitive  bool             `json:"sensitive,omitempty"`
	UserFields []tool.UserField `json:"user_fields,omitempty"`

	// CallID 是模型给出的调用标识。
	CallID string `json:"call_id"`
	// Status 是 succeeded 或 failed。
	Status string `json:"status"`
	// Output 是未添加来源标记的结果 JSON。
	Output json.RawMessage `json:"output"`
	// Truncated 表示工具输出已截断。
	Truncated bool `json:"truncated"`
	// Untrusted 表示输出含不可信资料。
	Untrusted bool `json:"untrusted"`
	// ErrorCode 是失败时的稳定错误码。
	ErrorCode string `json:"error_code,omitempty"`
}

// Event 由 Type 选择载荷；不向接收方暴露助手的不透明块。
type Event struct {
	Queued           *QueuedInput `json:"queued,omitempty"`
	QueuedID         string       `json:"queued_id,omitempty"`
	QueuedIDs        []string     `json:"queued_ids,omitempty"`
	MessageID        string       `json:"message_id,omitempty"`
	ThroughMessageID string       `json:"through_message_id,omitempty"`
	Seq              uint64       `json:"seq,omitempty"`
	Failure          error        `json:"-"`
	*provider.Search
	Citations []provider.Citation `json:"citations,omitempty"`
	PlanID    string              `json:"plan_id,omitempty"`
	Model     string              `json:"model,omitempty"`
	Review    *Review             `json:"review,omitempty"`
	Plan      *Plan               `json:"plan,omitempty"`
	// Type 是事件类型。
	Type      EventType  `json:"type"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	// Step 是从一开始的模型调用序号。
	Step int `json:"step,omitempty"`
	// Text 是文本增量。
	Text string `json:"text,omitempty"`
	// ToolStarted 是开始载荷。
	ToolStarted *ToolStarted `json:"tool_started,omitempty"`
	// ToolFinished 是结果载荷。
	ToolFinished *ToolFinished `json:"tool_finished,omitempty"`
	// Usage 是当前步骤用量，未知的计数仍为 nil。
	Usage *provider.Usage `json:"usage,omitempty"`
	// End 是最终结果。
	End *RunEnd `json:"end,omitempty"`
}

// EventSink 同步、按序接收事件，不得阻塞等待运行结束或修改事件载荷。
// Supervisor 接收事件后独立保存和分发；传输失败只影响订阅。
type EventSink func(Event)
