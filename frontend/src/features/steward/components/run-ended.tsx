import { TriangleAlert } from "lucide-react";
import { describeFailure } from "../../../shared/api";
import { Button, buttonClassName } from "../../../shared/ui";
import type { RunEndDTO } from "../api/decoders";
import type { RunEnd } from "../run/run-store";
import { AgentSettingsLink } from "./settings-link";
import styles from "./thread.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

type Ended = RunEnd | { kind: "incomplete" };

/** 模型接口失败的原因（error_code 与 error_kind 按合同第 6 节的分类表）。 */
function providerReason(end: RunEndDTO): string {
  const m = messagesFor(stewardMessages);
  switch (end.error_code) {
    case "provider_timeout":
      return m.peTimeout;
    case "egress_denied":
      return m.peEgress;
    case "provider_no_tool_support":
      return m.peNoTools;
  }
  switch (end.error_kind) {
    case "authentication":
      return m.peAuth;
    case "rate_limit":
      return m.peRate;
    case "model_not_found":
      return m.peModel;
    case "invalid_response":
      return m.peInvalid;
    case "stream_interrupted":
      return m.peStream;
    case "unreachable":
      return m.peUnreachable;
    default:
      return m.peOther;
  }
}

type Note = { tone: "warning" | "calm"; title: string; detail?: string | undefined; action?: "retry" | "continue"; settings?: boolean };

function noteOf(ended: Ended, hasSteps: boolean): Note | null {
  const m = messagesFor(stewardMessages);
  const saved = hasSteps ? m.savedInfo : "";
  switch (ended.kind) {
    case "incomplete":
      return { tone: "warning", title: m.incomplete, action: "continue" };
    case "disconnected":
      // 运行不随连接停止（C10）：重新接回也没接上时，回答可能还在后台继续。
      return { tone: "warning", title: m.disconnected, detail: m.disconnectedDetail(saved), action: "continue" };
    case "request_failed":
      return { tone: "warning", title: m.notSent, detail: describeFailure(ended.failure, { context: "write", messages: requestMessages }).message };
    case "done": {
      const end = ended.end;
      // 没有 reason：运行中存储失败（合同第 5 节）。
      if (end.reason === undefined) return { tone: "warning", title: m.saveError, detail: saved || undefined, action: "retry" };
      switch (end.reason) {
        case "completed":
        case "awaiting_confirmation":
        case "awaiting_answer":
        case "review_unavailable":
        case "other":
          // 等用户确认方案，或审查不可用（C7）：方案与审查的区块写明了下一步，不另加说明。前端不认识的原因也按普通结束处理。
          return null;
        case "cancelled":
          return { tone: "calm", title: m.stopped };
        case "curation_stopped":
          return { tone: "calm", title: m.curationStopped, detail: m.curationStoppedDetail };
        case "item_limit":
          return { tone: "calm", title: m.itemLimit };
        case "step_limit":
          // 上限由服务端给出（后台整理可能另有上限），没有时不写这一句。
          return { tone: "warning", title: m.stepLimit, ...(end.step_limit === undefined ? {} : { detail: m.stepLimitDetail(end.step_limit) }), action: "continue" };
        case "token_limit":
          return { tone: "warning", title: m.tokenLimit, detail: m.tokenLimitDetail, action: "continue" };
        case "context_limit":
          return { tone: "warning", title: m.contextLimit, detail: end.message || m.contextLimitDetail };
        case "context_too_small":
          return { tone: "warning", title: m.contextTooSmall, detail: end.message || m.contextTooSmallDetail, settings: true };
        case "provider_error": {
          const message = end.message ?? "";
          const status = end.status_code === undefined ? "" : m.statusReturned(end.status_code, message);
          const detail = [status === "" && message !== "" ? m.messageSentence(message) : status, saved].filter((part) => part !== "").join(m.sentenceJoin);
          return { tone: "warning", title: m.providerIncomplete(providerReason(end)), detail: detail || undefined, action: "retry", settings: true };
        }
        case "internal_error":
          return { tone: "warning", title: m.internalError, detail: saved || undefined, action: "retry" };
      }
    }
  }
}

// 开始流之前的拒绝（合同 4.5 与第 10 节）。
const requestMessages: Readonly<Record<string, string>> = {
  get conversation_busy() { return messagesFor(stewardMessages).reqBusy; },
  get steward_not_configured() { return messagesFor(stewardMessages).reqNotConfigured; },
  get provider_no_tool_support() { return messagesFor(stewardMessages).reqNoTools; },
  get egress_denied() { return messagesFor(stewardMessages).reqEgress; },
  get provider_timeout() { return messagesFor(stewardMessages).reqTimeout; },
  get provider_unreachable() { return messagesFor(stewardMessages).reqUnreachable; },
  get nothing_to_continue() { return messagesFor(stewardMessages).reqNothing; },
  get steward_disabled() { return messagesFor(stewardMessages).stewardDisabled; },
  get not_found() { return messagesFor(stewardMessages).reqNotFound; },
  // 503 的原因不显示服务端的说明，这里写明；同时运行的会话超过上限（steward_run_limit）等 409 显示服务端给的原因。
  get steward_shutting_down() { return messagesFor(stewardMessages).reqShuttingDown; },
};

/**
 * 运行没有正常结束时跟在过程后面的说明：原因、接口返回的状态与信息，以及下一步（重试、继续、检查模型设置）。
 * 重试与继续都从现有历史接着跑，不重复追加用户消息；只在落库内容确实没有完成时给出（否则继续接口必得 nothing_to_continue）。
 * 说明文字是 live region，按钮放在它外面。样式同过程的账簿：左侧一条警示色细线；“已停止”这类平静的结束只有一行次要色小字。
 */
export function RunEnded({ ended, hasSteps, canContinue, busy, onContinue }: { ended: Ended; hasSteps: boolean; canContinue: boolean; busy: boolean; onContinue: () => void }) {
  const m = useMessages(stewardMessages);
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
                {action === "retry" ? m.retry : m.continue}
              </Button>
            )}
            {note.settings === true ? <AgentSettingsLink className={buttonClassName("secondary")}>{m.checkModelSettings}</AgentSettingsLink> : null}
          </div>
        )}
      </div>
    </div>
  );
}
