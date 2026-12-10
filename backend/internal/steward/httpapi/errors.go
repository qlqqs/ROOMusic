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
	notConfiguredProblem = problem{409, "steward_not_configured", i18n.T("请先设置模型服务地址、协议与对话模型，或重新填写无法解密的密钥。", "Set the model provider address, protocol, and chat model, or re-enter the API key that could not be decrypted.")}
	disabledProblem      = problem{403, "steward_disabled", i18n.T("管理员已停用成员的管家功能。", "The administrator has disabled the Steward for members.")}
	busyProblem          = problem{409, "conversation_busy", i18n.T("此会话正在运行。", "This conversation is already running.")}
	deniedProblem        = problem{403, "egress_denied", i18n.T("无法访问此服务地址。", "Couldn't access this service address.")}
	internalProblem      = problem{500, "internal", i18n.T("管家暂时无法处理请求。", "The Steward is temporarily unable to process the request.")}
	databaseProblem      = problem{503, "database_unavailable", i18n.T("管家数据暂时不可用。", "Steward data is temporarily unavailable.")}
)

func writeProblem(w http.ResponseWriter, r *http.Request, p problem) {
	httpserver.WriteError(w, r, p.status, p.code, p.message)
}

func storeProblem(err error) problem {
	switch {
	case errors.Is(err, memory.ErrInvalidInput):
		return problem{400, "invalid_input", i18n.T("记忆内容须为 1 至 500 字，且须使用有效的记忆标识。", "The memory must be 1 to 500 characters and have a valid ID.")}
	case errors.Is(err, memory.ErrLimitReached):
		return problem{409, "memory_limit_reached", i18n.T("最多保存 50 条记忆。请先删除部分记忆。", "You can save up to 50 memories. Delete some memories first.")}
	case errors.Is(err, memory.ErrNotFound):
		return problem{404, "not_found", i18n.T("记忆不存在。", "Memory not found.")}
	case errors.Is(err, runtime.ErrRunLimit):
		return problem{409, "steward_run_limit", i18n.T("最多同时运行 3 个会话。请等待或停止一个回答。", "Up to 3 conversations can run at a time. Wait for a response to finish or stop one.")}
	case errors.Is(err, runtime.ErrNotRunning):
		return problem{409, "not_running", i18n.T("当前没有正在生成的回答。", "No response is being generated.")}
	case errors.Is(err, runtime.ErrQueueFull):
		return problem{409, "queue_full", i18n.T("最多可有 5 条待处理的插话。请等待已有插话开始处理。", "Up to 5 messages can be queued. Wait for the Steward to start processing them before sending more.")}
	case errors.Is(err, runtime.ErrQueuedAccepted):
		return problem{409, "already_accepted", i18n.T("插话已开始并入，无法撤回。", "The queued message is already being processed and cannot be withdrawn.")}
	case errors.Is(err, runtime.ErrRunInvalidated):
		return problem{409, "steward_run_invalidated", i18n.T("会话运行所需的凭据已变化。请重新发起会话。", "The credentials for this conversation have changed. Start the conversation again.")}
	case errors.Is(err, runtime.ErrSupervisorClosed):
		return problem{503, "steward_shutting_down", i18n.T("管家正在关闭。", "The Steward is shutting down.")}
	case errors.Is(err, runtime.ErrReviewNotApplicable):
		return problem{409, "review_not_applicable", i18n.T("当前会话模式不适用独立审查。", "Independent review is unavailable in this conversation mode.")}
	case errors.Is(err, runtime.ErrPlanNotFound):
		return problem{404, "plan_not_found", i18n.T("方案不存在或已处理。", "The plan was not found or has already been handled.")}
	case errors.Is(err, runtime.ErrPlanExpired):
		return problem{409, "plan_expired", i18n.T("方案已过期。", "The plan has expired.")}
	case errors.Is(err, runtime.ErrPlanDigestMismatch):
		return problem{409, "plan_digest_mismatch", i18n.T("方案内容已变化。", "The plan has changed.")}
	case errors.Is(err, runtime.ErrNotFound):
		return problem{404, "not_found", i18n.T("会话或放行项不存在。", "The conversation or approval was not found.")}
	case errors.Is(err, runtime.ErrCurationConversation):
		return problem{409, "curation_conversation", i18n.T("自动整理会话的模式不能更改。", "The mode of an automatic curation conversation cannot be changed.")}
	case errors.Is(err, runtime.ErrCurationPlan):
		return problem{409, "curation_plan", i18n.T("后台方案由自动整理处理。", "Automatic curation handles background plans.")}
	case errors.Is(err, runtime.ErrConversationBusy):
		return busyProblem
	case errors.Is(err, runtime.ErrNothingToContinue):
		return problem{409, "nothing_to_continue", i18n.T("此会话没有可继续的回答。", "This conversation has no response to continue.")}
	case errors.Is(err, runtime.ErrInvalidInput):
		return problem{400, "invalid_input", i18n.T("请求参数无效。", "The request parameters are invalid.")}
	default:
		return databaseProblem
	}
}

func providerProblem(kind provider.ErrorKind) problem {
	switch kind {
	case provider.ErrorTimeout:
		return problem{503, "provider_timeout", i18n.T("模型服务请求超时。", "The request to the model provider timed out.")}
	case provider.ErrorEgressDenied:
		return deniedProblem
	case provider.ErrorToolUnsupported:
		return problem{422, "provider_no_tool_support", i18n.T("模型不支持工具调用。", "The model does not support tool calls.")}
	case provider.ErrorAuthentication:
		return problem{503, "provider_unreachable", i18n.T("无法通过模型服务认证。请检查密钥。", "Couldn't authenticate with the model provider. Check the API key.")}
	case provider.ErrorModelNotFound:
		return problem{503, "provider_unreachable", i18n.T("模型不存在。请检查模型名称。", "Model not found. Check the model name.")}
	case provider.ErrorRateLimit:
		return problem{503, "provider_unreachable", i18n.T("模型服务达到请求频率上限或额度不足。", "The model provider's rate limit or quota has been reached.")}
	case provider.ErrorInvalidResponse:
		return problem{503, "provider_unreachable", i18n.T("模型服务返回的内容格式无效。", "The model provider returned a response in an invalid format.")}
	case provider.ErrorStreamInterrupted:
		return problem{503, "provider_unreachable", i18n.T("模型服务的响应已中断。", "The model provider's response was interrupted.")}
	case provider.ErrorUnreachable:
		return problem{503, "provider_unreachable", i18n.T("无法连接模型服务。请检查服务地址。", "Couldn't connect to the model provider. Check the service address.")}
	default:
		return problem{503, "provider_unreachable", i18n.T("无法完成模型请求。", "Couldn't complete the model request.")}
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
	if httpserver.ClientCanceled(r) {
		return
	}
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
