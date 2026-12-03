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
  correct: "已撤销此次修改，相关字段已恢复为修改前的状态",
  join: "已撤销归组，此发行已回到原专辑",
  detach: "已撤销移出，此发行已回到原专辑",
  group: "已撤销此次归组调整，此发行已回到原专辑",
  default: "已撤销默认发行调整",
  review: "已撤销此次核对，问题已恢复为之前的状态",
  claim: "已撤销此次认领，修改已还给旧发行",
  merge: "已撤销合并，被并入的发行已恢复为独立发行",
  artist: "已撤销，艺人已恢复为此次操作前的状态",
  other: "已撤销",
};

function successText(command: ReleaseCommand, result: ReleaseCommandResult): string {
  switch (result.kind) {
    case "correct":
      return `已保存修改：${(command.kind === "correct" ? command.fields : []).map((field) => correctionFieldLabels[field]).join("、")}`;
    case "join":
      return `已将此发行归入《${result.groupTitle}》`;
    case "detach":
      return "已将此发行移出为独立专辑";
    case "default":
      return result.result.default_release_id === null
        ? "已恢复为自动选择：此专辑默认显示年份最早的发行"
        : "已将此发行设为默认发行";
    case "claim":
      return claimResultText(command.kind === "claim" ? command.source.title : "", command.release.title, result.result);
    case "merge":
      return `已将《${command.kind === "merge" ? command.source.title : ""}》并入此发行`;
    case "review": {
      const label = reviewIssueLabel(result.result.issue);
      return result.result.reviewed ? `已将“${label}”标记为已核对` : `已取消“${label}”的核对`;
    }
    case "revert":
      return revertedText[command.kind === "revert" ? command.subject : "other"];
  }
}

/** 认领成功之后“打开这张专辑”：新版本现在所在的专辑（认领可能把它归入了旧版本原来的专辑）。 */
function OpenClaimedAlbum({ command, result }: { command: ReleaseCommand; result: ClaimResultDTO }) {
  return (
    <Link to="/albums/$groupId" params={{ groupId: result.group_id }} search={{ release: command.release.id }}>
      打开此专辑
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
  if (!state.uncertain && isHttpFailure(state.failure, 409, "issue_changed")) return warning("此问题已发生变化", "扫描改变了此问题，已重新加载，请查看后再核对。");
  if (!state.uncertain && state.command.kind === "claim" && (isHttpFailure(state.failure, 409, "claim_changed") || isHttpFailure(state.failure, 409, "revision_conflict"))) {
    return warning("两个发行已被修改", "预览后有新的扫描或修改，已重新加载。请查看新的预览后再认领。");
  }
  if (!state.uncertain && state.command.kind === "claim" && isHttpFailure(state.failure, 409, "not_claimable")) return warning("此旧发行已无需认领", "可能其文件已恢复，或已被认领。");
  if (!state.uncertain && state.command.kind === "revert" && state.command.subject === "merge" && isHttpFailure(state.failure, 409, "revert_conflict")) {
    return warning("此次合并无法撤销", "被并入的发行之后已被修改，或合并后又有人工归组、认领或合并。");
  }
  if (!state.uncertain && isHttpFailure(state.failure, 409, "revision_conflict")) return warning("此专辑已被修改", "页面已刷新。请核对当前内容后再重新操作。");
  const description =
    state.failure === null
      ? { message: "发生未知错误，请刷新页面后重试。", requestId: null }
      : describeFailure(state.failure, { context: "write", messages: governanceFailureMessages });
  return {
    key: TOAST_KEY,
    tone: "error",
    title: state.uncertain ? "无法确认结果" : "无法完成操作",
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
