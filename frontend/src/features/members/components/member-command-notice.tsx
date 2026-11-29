import { describeFailure, isHttpFailure } from "../../../shared/api";
import { Notice, useResultToast, type ToastInput } from "../../../shared/ui";
import type { MemberCommand, MemberCommandState } from "../hooks/use-member-commands";
import { memberFailureMessages, resetPasswordFailureMessages } from "./member-messages";

type MemberCommandNoticeProps = {
  state: MemberCommandState;
  /** 新建成员失败显示在新建对话框里；成功和其他操作的结果弹在顶部。 */
  scope: "create" | "list";
};

function successText(command: MemberCommand): string {
  switch (command.kind) {
    case "create":
      return `已创建成员“${command.username}”。`;
    case "disable":
      return `已停用成员“${command.member.username}”，对方已退出登录。`;
    case "enable":
      return `已重新启用成员“${command.member.username}”。`;
    case "revoke":
      return `已撤销成员“${command.member.username}”的全部会话，对方需要重新登录。`;
    case "reset-password":
      return `已重置“${command.member.username}”的密码。`;
  }
}

/** 结果的文字：成功、明确的拒绝（4xx）与结果不确定；不属于这个位置的结果是 null。 */
function resultOf(state: MemberCommandState, scope: MemberCommandNoticeProps["scope"]): ToastInput | null {
  if (state.status !== "succeeded" && state.status !== "failed") return null;
  const inDialog = state.status === "failed" && state.command.kind === "create";
  if (inDialog !== (scope === "create")) return null;
  if (state.status === "succeeded") return { key: "member-command", tone: "success", message: successText(state.command) };
  if (state.command.kind === "create" && isHttpFailure(state.failure, 409, "username_taken")) return null;
  const resetting = state.command.kind === "reset-password";
  const description =
    state.failure === null
      ? { message: "发生了未预期的错误，请刷新页面后重试。", requestId: null }
      : describeFailure(state.failure, { context: "write", messages: resetting ? resetPasswordFailureMessages : memberFailureMessages });
  // 列表看不出密码有没有换：重置的结果不确定时直接请用户再重置一次（再设一次同样的密码没有坏处）。
  if (resetting && state.uncertain) {
    return { key: "member-command", tone: "error", title: "结果未确认", requestId: description.requestId, message: "不确定密码有没有重置好，可以再重置一次。" };
  }
  return {
    key: "member-command",
    tone: "error",
    title: state.uncertain ? "结果未确认" : "操作没有完成",
    requestId: description.requestId,
    message: state.uncertain ? `${description.message}列表已刷新，请看一下成员现在的状态再操作。` : description.message,
  };
}

/**
 * 成员命令的结果。列表上的操作弹在顶部（不占页面位置）；新建成员的失败留在新建对话框里。
 * 成员写操作没有幂等保证，所以不提供“重试”：结果不确定时列表已经刷新，请用户核对后再决定。
 * 用户名重复显示在用户名输入框旁，这里不重复。
 */
export function MemberCommandNotice({ state, scope }: MemberCommandNoticeProps) {
  useResultToast(state, () => (scope === "list" ? resultOf(state, scope) : null));
  if (scope === "list") return null;
  const result = resultOf(state, scope);
  if (result === null) return null;
  return (
    <Notice tone={result.tone ?? "error"} {...(result.title === undefined ? {} : { title: result.title })} requestId={result.requestId ?? null}>
      {result.message}
    </Notice>
  );
}
