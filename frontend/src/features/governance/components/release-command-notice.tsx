import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { describeFailure, isHttpFailure } from "../../../shared/api";
import { ToastButton, useResultToast, type ToastInput } from "../../../shared/ui";
import type { ClaimResultDTO } from "../api/decoders";
import { claimResultText } from "../claim-text";
import type { ReleaseCommand, ReleaseCommandResult, ReleaseCommandState, RevertSubject } from "../hooks/use-release-commands";
import { correctionFieldLabels, reviewIssueLabel } from "../labels";
import { governanceFailureMessages } from "./governance-messages";

type ReleaseCommandNoticeProps = {
  state: ReleaseCommandState;
  /** 只显示这个发行的结果：同一个页面换到别的专辑后，上一张专辑的结果不再出现。null 是不限发行（操作记录页）。 */
  releaseId: string | null;
  /** 失败由打开着的对话框显示时，这里不重复。 */
  hideFailure: boolean;
  /** 撤销刚刚成功的操作；只在成功提示里提供。没有提供（操作记录页只做撤销）时成功提示没有“撤销”。 */
  onUndo?: (command: ReleaseCommand, result: ReleaseCommandResult) => void;
  /** 用同一个幂等键重试上一个命令（只在结果不确定时提供）。 */
  onRetry: () => void;
  /** 成功提示里“撤销”之后的附加操作（队列页的“下一项”）。 */
  extraAction?: ReactNode | undefined;
};

const revertedText: Readonly<Record<RevertSubject, string>> = {
  correct: "已撤销这次修改，相关字段恢复到修改之前的状态。",
  join: "已撤销归组，这个版本回到了原来的专辑。",
  detach: "已撤销移出，这个版本回到了原来的专辑。",
  group: "已撤销这次归组调整，这个版本回到了原来的专辑。",
  default: "已撤销默认版本的调整。",
  review: "已撤销这次核对，问题恢复到之前的状态。",
  claim: "已撤销这次认领，修改还给了旧版本。",
  merge: "已撤销合并，被并入的版本恢复为单独的发行。",
  artist: "已撤销，艺人恢复到这次操作之前的样子。",
  other: "已撤销。",
};

function successText(command: ReleaseCommand, result: ReleaseCommandResult): string {
  switch (result.kind) {
    case "correct":
      return `已保存修改：${(command.kind === "correct" ? command.fields : []).map((field) => correctionFieldLabels[field]).join("、")}。`;
    case "join":
      return `已把这个版本归入《${result.groupTitle}》。`;
    case "detach":
      return "已把这个版本移出为独立专辑。";
    case "default":
      return result.result.default_release_id === null
        ? "已改回自动选择：这张专辑默认显示年份最早的版本。"
        : "已把这个版本设为默认版本。";
    case "claim":
      return claimResultText(command.kind === "claim" ? command.source.title : "", command.release.title, result.result);
    case "merge":
      return `已把《${command.kind === "merge" ? command.source.title : ""}》并入这个版本。`;
    case "review": {
      const label = reviewIssueLabel(result.result.issue);
      return result.result.reviewed ? `已把“${label}”标记为已核对。` : `已取消“${label}”的核对。`;
    }
    case "revert":
      return revertedText[command.kind === "revert" ? command.subject : "other"];
  }
}

/** 认领成功之后“打开这张专辑”：新版本现在所在的专辑（认领可能把它归入了旧版本原来的专辑）。 */
function OpenClaimedAlbum({ command, result }: { command: ReleaseCommand; result: ClaimResultDTO }) {
  return (
    <Link to="/albums/$groupId" params={{ groupId: result.group_id }} search={{ release: command.release.id }}>
      打开这张专辑
    </Link>
  );
}

const TOAST_KEY = "release-command";

function warning(title: string, message: string): ToastInput {
  return { key: TOAST_KEY, tone: "warning", title, message };
}

function resultToast({ state, releaseId, hideFailure, onUndo, onRetry, extraAction }: ReleaseCommandNoticeProps): ToastInput | null {
  if (state.status === "idle" || (releaseId !== null && state.command.release.id !== releaseId)) return null;
  if (state.status === "pending") return state.command.kind === "revert" ? { key: TOAST_KEY, message: "正在撤销…", duration: null } : null;
  if (state.status === "succeeded") {
    const { command, result } = state;
    const undo = result.kind === "revert" || onUndo === undefined ? null : <ToastButton onClick={() => onUndo(command, result)}>撤销</ToastButton>;
    const open = result.kind === "claim" ? <OpenClaimedAlbum command={command} result={result.result} /> : null;
    const hasAction = undo !== null || open !== null || extraAction !== undefined;
    return {
      key: TOAST_KEY,
      tone: "success",
      message: successText(command, result),
      ...(hasAction
        ? {
            action: (
              <>
                {open}
                {undo}
                {extraAction}
              </>
            ),
          }
        : {}),
    };
  }
  if (hideFailure) return null;
  if (!state.uncertain && isHttpFailure(state.failure, 409, "issue_changed")) return warning("这个问题刚刚变了", "扫描刚刚改变了这个问题，已重新读取，请看过之后再核对。");
  if (!state.uncertain && state.command.kind === "claim" && (isHttpFailure(state.failure, 409, "claim_changed") || isHttpFailure(state.failure, 409, "revision_conflict"))) {
    return warning("两个版本刚被改动过", "预览之后又有扫描或修改，已重新读取。请看过新的预览再认领。");
  }
  if (!state.uncertain && state.command.kind === "claim" && isHttpFailure(state.failure, 409, "not_claimable")) return warning("这个旧版本现在不需要认领", "可能它的文件回来了，或者已经认领过了。");
  if (!state.uncertain && state.command.kind === "revert" && state.command.subject === "merge" && isHttpFailure(state.failure, 409, "revert_conflict")) {
    return warning("这次合并现在不能撤销", "被并入的版本之后又被改动过，或者合并之后又有人工的归组、认领或合并。");
  }
  if (!state.uncertain && isHttpFailure(state.failure, 409, "revision_conflict")) return warning("这张专辑刚被修改过", "页面已刷新。请核对当前内容后再重新操作。");
  const description =
    state.failure === null
      ? { message: "发生了未预期的错误，请刷新页面后重试。", requestId: null }
      : describeFailure(state.failure, { context: "write", messages: governanceFailureMessages });
  return {
    key: TOAST_KEY,
    tone: "error",
    title: state.uncertain ? "结果未确认" : "操作没有完成",
    requestId: description.requestId,
    message: description.message,
    ...(state.uncertain ? { action: <ToastButton onClick={onRetry}>重试</ToastButton> } : {}),
  };
}

/**
 * 管理员写操作的结果（编辑、归组、默认版本、认领、撤销），弹在顶部（不占页面位置）：成功、明确的拒绝与结果不确定各有不同的文案和下一步。
 * 成功提示里有“撤销”（撤销本身的成功提示没有）；正在撤销时先弹一条，结果出来后换掉它。
 */
export function ReleaseCommandNotice(props: ReleaseCommandNoticeProps) {
  useResultToast(props.state, () => resultToast(props));
  return null;
}
