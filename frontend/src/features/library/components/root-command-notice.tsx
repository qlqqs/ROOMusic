import { Play } from "lucide-react";
import { describeError, isHttpFailure } from "../../../shared/api";
import { Notice, ToastButton, type ToastInput, useResultToast } from "../../../shared/ui";
import type { RootCommandResult, RootCommandState } from "../hooks/use-root-commands";
import { rootFailureMessages } from "./root-messages";
import { messagesFor } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

type RootCommandNoticeProps = {
  state: RootCommandState;
  /** 用同一个幂等键重试上一个命令（只在结果不确定时提供）。 */
  onRetry: () => void;
  /** 新添加了一个可以扫描的目录时，提示里直接给“扫描改动”（不用回到页面上方找）；不给时没有这个按钮。 */
  onStartScan?: (() => void) | undefined;
  /** 显示在对话框里，不弹出。 */
  inline?: boolean;
};

/** 不扫描的子文件夹的增删在对话框里完成，列表本身就是结果，页面上不再提示。 */
function successText(result: RootCommandResult): { tone: "success" | "info" | "warning"; text: string } | null {
  const m = messagesFor(libraryMessages);
  switch (result.kind) {
    case "create":
      if (result.root.status === "disabled") {
        return { tone: "warning", text: m.rootAddedDisabled(result.root.name) };
      }
      return result.alreadyListed
        ? { tone: "info", text: m.rootAddedInfo(result.root.name) }
        : { tone: "success", text: m.rootAdded(result.root.name) };
    case "disable":
      return { tone: "success", text: m.rootDisabled(result.name) };
    case "restore":
      return { tone: "success", text: m.rootRestored(result.name) };
    case "relocate":
      return { tone: "success", text: m.rootRelocated(result.name) };
    case "remove":
      return { tone: "success", text: m.rootRemoved(result.name) };
    case "exclude":
    case "unexclude":
      return null;
  }
}

function resultOf({ state, onRetry, onStartScan }: RootCommandNoticeProps): ToastInput | null {
  const m = messagesFor(libraryMessages);
  if (state.status === "succeeded") {
    const success = successText(state.result);
    const { result } = state;
    const scannable = result.kind === "create" && !result.alreadyListed && result.root.status === "active" && onStartScan !== undefined;
    if (success === null) return null;
    return { key: TOAST_KEY, tone: success.tone, message: success.text, ...(scannable ? { action: <ToastButton variant="primary" icon={<Play size={16} />} onClick={onStartScan}>{m.scanChanges}</ToastButton> } : {}) };
  }
  if (state.status !== "failed") return null;
  if (state.command.kind === "create" && isHttpFailure(state.failure, 400, "invalid_library_path")) return null;
  const description = describeError(state.error, { context: "write", messages: rootFailureMessages });
  return {
    key: TOAST_KEY,
    tone: "error",
    title: state.uncertain ? m.outcomeUnknown : m.actionFailed,
    requestId: description.requestId,
    message: description.message,
    ...(state.uncertain ? { action: <ToastButton onClick={onRetry}>{m.retry}</ToastButton> } : {}),
  };
}

const TOAST_KEY = "root-command";

/**
 * 目录命令的结果：成功、明确的拒绝（4xx）与结果不确定（连接中断、无效响应、5xx）各有不同的文案和下一步。
 * 页面上的结果弹在顶部（不占页面位置）；对话框里（inline）的失败留在对话框里。路径被拒绝（invalid_library_path）显示在输入框旁，这里不重复。
 */
export function RootCommandNotice(props: RootCommandNoticeProps) {
  const { inline = false, state } = props;
  useResultToast(state, () => (inline ? null : resultOf(props)));
  if (!inline) return null;
  const result = resultOf(props);
  if (result === null) return null;
  return (
    <Notice tone={result.tone ?? "info"} {...(result.title === undefined ? {} : { title: result.title })} requestId={result.requestId ?? null} action={result.action}>
      {result.message}
    </Notice>
  );
}
