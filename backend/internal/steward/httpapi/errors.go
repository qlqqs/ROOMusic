package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/memory"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

type problem struct {
	status  int
	code    string
	message i18n.Text
}

var (
	notConfiguredProblem = problem{409, "steward_not_configured", i18n.Zh("请先设置模型服务地址、协议与对话模型，或重新填写无法解密的密钥。")}
	disabledProblem      = problem{403, "steward_disabled", i18n.Zh("管理员已停用成员的管家功能。")}
	busyProblem          = problem{409, "conversation_busy", i18n.Zh("此会话正在运行。")}
	deniedProblem        = problem{403, "egress_denied", i18n.Zh("无法访问此服务地址。")}
	internalProblem      = problem{500, "internal", i18n.Zh("管家暂时无法处理请求。")}
	databaseProblem      = problem{503, "database_unavailable", i18n.Zh("管家数据暂时不可用。")}
)

func writeProblem(w http.ResponseWriter, r *http.Request, p problem) {
	httpserver.WriteError(w, r, p.status, p.code, p.message)
}

func storeProblem(err error) problem {
	switch {
	case errors.Is(err, memory.ErrInvalidInput):
		return problem{400, "invalid_input", i18n.Zh("记忆内容须为 1 至 500 字，且须使用有效的记忆标识。")}
	case errors.Is(err, memory.ErrLimitReached):
		return problem{409, "memory_limit_reached", i18n.Zh("最多保存 50 条记忆。请先删除部分记忆。")}
	case errors.Is(err, memory.ErrNotFound):
		return problem{404, "not_found", i18n.Zh("记忆不存在。")}
	case errors.Is(err, runtime.ErrRunLimit):
		return problem{409, "steward_run_limit", i18n.Zh("最多同时运行 3 个会话。请等待或停止一个回答。")}
	case errors.Is(err, runtime.ErrNotRunning):
		return problem{409, "not_running", i18n.Zh("当前没有正在生成的回答。")}
	case errors.Is(err, runtime.ErrQueueFull):
		return problem{409, "queue_full", i18n.Zh("最多可有 5 条待处理的插话。请等待已有插话开始处理。")}
	case errors.Is(err, runtime.ErrQueuedAccepted):
		return problem{409, "already_accepted", i18n.Zh("插话已开始并入，无法撤回。")}
	case errors.Is(err, runtime.ErrRunInvalidated):
		return problem{409, "steward_run_invalidated", i18n.Zh("会话运行所需的凭据已变化。请重新发起会话。")}
	case errors.Is(err, runtime.ErrSupervisorClosed):
		return problem{503, "steward_shutting_down", i18n.Zh("管家正在关闭。")}
	case errors.Is(err, runtime.ErrReviewNotApplicable):
		return problem{409, "review_not_applicable", i18n.Zh("当前会话模式不适用独立审查。")}
	case errors.Is(err, runtime.ErrPlanNotFound):
		return problem{404, "plan_not_found", i18n.Zh("方案不存在或已处理。")}
	case errors.Is(err, runtime.ErrPlanExpired):
		return problem{409, "plan_expired", i18n.Zh("方案已过期。")}
	case errors.Is(err, runtime.ErrPlanDigestMismatch):
		return problem{409, "plan_digest_mismatch", i18n.Zh("方案内容已变化。")}
	case errors.Is(err, runtime.ErrNotFound):
		return problem{404, "not_found", i18n.Zh("会话或放行项不存在。")}
	case errors.Is(err, runtime.ErrCurationConversation):
		return problem{409, "curation_conversation", i18n.Zh("自动整理会话的模式不能更改。")}
	case errors.Is(err, runtime.ErrCurationPlan):
		return problem{409, "curation_plan", i18n.Zh("后台方案由自动整理处理。")}
	case errors.Is(err, runtime.ErrConversationBusy):
		return busyProblem
	case errors.Is(err, runtime.ErrNothingToContinue):
		return problem{409, "nothing_to_continue", i18n.Zh("此会话没有可继续的回答。")}
	case errors.Is(err, runtime.ErrInvalidInput):
		return problem{400, "invalid_input", i18n.Zh("请求参数无效。")}
	default:
		return databaseProblem
	}
}

func providerProblem(kind provider.ErrorKind) problem {
	switch kind {
	case provider.ErrorTimeout:
		return problem{503, "provider_timeout", i18n.Zh("模型服务请求超时。")}
	case provider.ErrorEgressDenied:
		return deniedProblem
	case provider.ErrorToolUnsupported:
		return problem{422, "provider_no_tool_support", i18n.Zh("模型不支持工具调用。")}
	case provider.ErrorAuthentication:
		return problem{503, "provider_unreachable", i18n.Zh("无法通过模型服务认证。请检查密钥。")}
	case provider.ErrorModelNotFound:
		return problem{503, "provider_unreachable", i18n.Zh("模型不存在。请检查模型名称。")}
	case provider.ErrorRateLimit:
		return problem{503, "provider_unreachable", i18n.Zh("模型服务达到请求频率上限或额度不足。")}
	case provider.ErrorInvalidResponse:
		return problem{503, "provider_unreachable", i18n.Zh("模型服务返回的内容格式无效。")}
	case provider.ErrorStreamInterrupted:
		return problem{503, "provider_unreachable", i18n.Zh("模型服务的响应已中断。")}
	case provider.ErrorUnreachable:
		return problem{503, "provider_unreachable", i18n.Zh("无法连接模型服务。请检查服务地址。")}
	default:
		return problem{503, "provider_unreachable", i18n.Zh("无法完成模型请求。")}
	}
}

func outboundProblem(err error) problem {
	var timeout net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
		return providerProblem(provider.ErrorTimeout)
	}
	if errors.Is(err, egress.ErrDenied) {
		return deniedProblem
	}
	var failure *provider.Error
	if errors.As(err, &failure) {
		return providerProblem(failure.Kind)
	}
	return providerProblem(provider.ErrorUnreachable)
}

func (h *Handlers) writeStoreError(w http.ResponseWriter, r *http.Request, err error) {
	p := storeProblem(err)
	if p.status >= 500 {
		h.logFailure(r, p.code)
	}
	writeProblem(w, r, p)
}

func (h *Handlers) logFailure(r *http.Request, code string) {
	// 不输出原始错误，数据库错误可能携带请求字段或密文。
	h.logger.ErrorContext(r.Context(), "管家请求失败", "event", "steward.request.failed", "message", "管家请求失败",
		"module", "steward", "request_id", r.Header.Get("X-Request-ID"), "error_code", code)
}

type settingsOutboundError struct{ error }
type settingsSecretError struct{ error }

func (h *Handlers) writeSettingsError(w http.ResponseWriter, r *http.Request, err error) {
	var secret *settingsSecretError
	if errors.As(err, &secret) {
		h.logFailure(r, "internal")
		writeProblem(w, r, internalProblem)
		return
	}
	var outbound *settingsOutboundError
	if errors.As(err, &outbound) {
		writeProblem(w, r, outboundProblem(outbound.error))
		return
	}
	h.writeStoreError(w, r, err)
}
