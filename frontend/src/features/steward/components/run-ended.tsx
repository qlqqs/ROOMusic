import { TriangleAlert } from "lucide-react";
import { describeFailure } from "../../../shared/api";
import { Button, buttonClassName } from "../../../shared/ui";
import type { RunEndDTO } from "../api/decoders";
import type { RunEnd } from "../run/run-store";
import { AgentSettingsLink } from "./settings-link";
import styles from "./thread.module.css";

type Ended = RunEnd | { kind: "incomplete" };

/** 模型接口失败的原因（error_code 与 error_kind 按合同第 6 节的分类表）。 */
function providerReason(end: RunEndDTO): string {
  switch (end.error_code) {
    case "provider_timeout":
      return "模型接口响应超时";
    case "egress_denied":
      return "不允许连接此接口地址";
    case "provider_no_tool_support":
      return "此模型不支持调用工具";
  }
  switch (end.error_kind) {
    case "authentication":
      return "模型接口认证失败";
    case "rate_limit":
      return "模型接口限流或额度不足";
    case "model_not_found":
      return "模型接口中没有此模型";
    case "invalid_response":
      return "模型接口返回的内容无法识别";
    case "stream_interrupted":
      return "模型接口的响应中断";
    case "unreachable":
      return "连不上模型接口";
    default:
      return "模型接口出错";
  }
}

type Note = { tone: "warning" | "calm"; title: string; detail?: string | undefined; action?: "retry" | "continue"; settings?: boolean };

function noteOf(ended: Ended, hasSteps: boolean): Note | null {
  const saved = hasSteps ? "已查询到的信息已保存。" : "";
  switch (ended.kind) {
    case "incomplete":
      return { tone: "warning", title: "本次回答未完成", action: "continue" };
    case "disconnected":
      // 运行不随连接停止（C10）：重新接回也没接上时，回答可能还在后台继续。
      return { tone: "warning", title: "连接已断开，无法继续接收本次回答", detail: `${saved}回答可能仍在后台继续，可以刷新页面查看最新结果。`, action: "continue" };
    case "request_failed":
      return { tone: "warning", title: "未发送", detail: describeFailure(ended.failure, { context: "write", messages: requestMessages }).message };
    case "done": {
      const end = ended.end;
      switch (end.reason) {
        case "completed":
        case "awaiting_confirmation":
        case "awaiting_answer":
        case "review_unavailable":
          // 等用户确认方案，或审查不可用（C7）：方案与审查的区块写明了下一步，不另加说明。
          return null;
        case "cancelled":
          return { tone: "calm", title: "已停止" };
        case "curation_stopped":
          return { tone: "calm", title: "自动整理已停止", detail: "总开关停用、暂停、启用者变动或今日用量已达上限时，后台会在此步骤后停止；条件恢复后将继续处理。" };
        case "step_limit":
          // 上限由服务端给出（后台整理可能另有上限），没有时不写这一句。
          return { tone: "warning", title: "查询步数已用完，回答未完成", ...(end.step_limit === undefined ? {} : { detail: `单次回答最多请求模型 ${end.step_limit} 次。` }), action: "continue" };
        case "token_limit":
          return { tone: "warning", title: "用量已达上限，回答未完成", detail: "本次回答使用的 token 已达上限，或模型单次输出过长。", action: "continue" };
        case "context_limit":
          return { tone: "warning", title: "对话过长，本次回答未完成", detail: end.message || "本次请求超过模型可用的上下文空间。" };
        case "provider_error": {
          const message = end.message ?? "";
          const status = end.status_code === undefined ? "" : `接口返回 ${end.status_code}${message === "" ? "" : `：${message}`}。`;
          const detail = (status === "" && message !== "" ? `${message}。` : status) + saved;
          return { tone: "warning", title: `${providerReason(end)}，本次回答未完成`, detail: detail || undefined, action: "retry", settings: true };
        }
        case "internal_error":
          return { tone: "warning", title: "管家运行时发生内部错误，本次回答未完成", detail: saved || undefined, action: "retry" };
        default:
          // 没有 reason：运行中存储失败（合同第 5 节）。
          return { tone: "warning", title: "保存对话时出错，本次回答未完成", detail: saved || undefined, action: "retry" };
      }
    }
  }
}

// 开始流之前的拒绝（合同 4.5 与第 10 节）。
const requestMessages: Readonly<Record<string, string>> = {
  conversation_busy: "此对话正在回答，请等待结束或先停止。",
  steward_not_configured: "尚未配置模型，请先在设置中检查。",
  provider_no_tool_support: "当前模型不支持调用工具，请更换模型。",
  egress_denied: "不允许连接此接口地址。成员只能使用公网地址；内网地址需要管理员在“成员可以连接的内网地址”中添加。",
  provider_timeout: "模型接口响应超时，请稍后重试。",
  provider_unreachable: "无法连接模型接口，请检查接口地址。",
  nothing_to_continue: "上一次回答已完成，没有需要继续的内容。",
  steward_disabled: "管理员已暂时停用成员的管家功能。",
  not_found: "此对话不存在或已被删除。",
  // 503 的原因不显示服务端的说明，这里写明；同时运行的会话超过上限（steward_run_limit）等 409 显示服务端给的原因。
  steward_shutting_down: "服务正在关闭，请稍后重试。",
};

/**
 * 运行没有正常结束时跟在过程后面的说明：原因、接口返回的状态与信息，以及下一步（重试、继续、检查模型设置）。
 * 重试与继续都从现有历史接着跑，不重复追加用户消息；只在落库内容确实没有完成时给出（否则继续接口必得 nothing_to_continue）。
 * 说明文字是 live region，按钮放在它外面。样式同过程的账簿：左侧一条警示色细线；“已停止”这类平静的结束只有一行次要色小字。
 */
export function RunEnded({ ended, hasSteps, canContinue, busy, onContinue }: { ended: Ended; hasSteps: boolean; canContinue: boolean; busy: boolean; onContinue: () => void }) {
  const note = noteOf(ended, hasSteps);
  if (note === null) return null;
  const action = canContinue ? note.action : undefined;
  return (
    <div className={styles.ended} data-tone={note.tone}>
      {note.tone === "calm" ? null : <TriangleAlert size={14} aria-hidden="true" />}
      <div>
        <div role="status">
          <p>{note.title}</p>
          {note.detail === undefined ? null : <p className={styles.endedDetail}>{note.detail}</p>}
        </div>
        {action === undefined && note.settings !== true ? null : (
          <div className={styles.endedActions}>
            {action === undefined ? null : (
              <Button variant="primary" busy={busy} onClick={onContinue}>
                {action === "retry" ? "重试" : "继续"}
              </Button>
            )}
            {note.settings === true ? <AgentSettingsLink className={buttonClassName("secondary")}>检查模型设置</AgentSettingsLink> : null}
          </div>
        )}
      </div>
    </div>
  );
}
