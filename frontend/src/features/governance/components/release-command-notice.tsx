import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { describeFailure, isHttpFailure } from "../../../shared/api";
import { ToastButton, type ToastInput, useResultToast } from "../../../shared/ui";
import type { ClaimResultDTO } from "../api/decoders";
import { claimResultText } from "../claim-text";
import type { ReleaseCommand, ReleaseCommandResult, ReleaseCommandState, RevertSubject } from "../hooks/use-release-commands";
import { correctionFieldLabels, reviewIssueLabel } from "../labels";
import { governanceFailureMessages } from "./governance-messages";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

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
  get correct() { return messagesFor(governanceMessages).rvdCorrect; },
  get join() { return messagesFor(governanceMessages).rvdJoin; },
  get detach() { return messagesFor(governanceMessages).rvdDetach; },
  get group() { return messagesFor(governanceMessages).rvdGroup; },
  get default() { return messagesFor(governanceMessages).rvdDefault; },
  get review() { return messagesFor(governanceMessages).rvdReview; },
  get claim() { return messagesFor(governanceMessages).rvdClaim; },
  get merge() { return messagesFor(governanceMessages).rvdMerge; },
  get artist() { return messagesFor(governanceMessages).rvdArtist; },
  get other() { return messagesFor(governanceMessages).rvdOther; },
};

function successText(command: ReleaseCommand, result: ReleaseCommandResult): string {
  const m = messagesFor(governanceMessages);
  switch (result.kind) {
    case "correct":
      return m.rcSaved((command.kind === "correct" ? command.fields : []).map((field) => correctionFieldLabels[field]).join(m.listJoin));
    case "join":
      return m.rcJoined(result.groupTitle);
    case "detach":
      return m.rcDetached;
    case "default":
      return result.result.default_release_id === null
        ? m.rcDefaultAuto
        : m.rcDefaultSet;
    case "claim":
      return claimResultText(command.kind === "claim" ? command.source.title : "", command.release.title, result.result);
    case "merge":
      return m.rcMerged(command.kind === "merge" ? command.source.title : "");
    case "review": {
      const label = reviewIssueLabel(result.result.issue);
      return result.result.reviewed ? m.rcReviewed(label) : m.rcUnreviewed(label);
    }
    case "revert":
      return revertedText[command.kind === "revert" ? command.subject : "other"];
  }
}

/** 认领成功之后“打开这张专辑”：新版本现在所在的专辑（认领可能把它归入了旧版本原来的专辑）。 */
function OpenClaimedAlbum({ command, result }: { command: ReleaseCommand; result: ClaimResultDTO }) {
  const m = useMessages(governanceMessages);
  return (
    <Link to="/albums/$groupId" params={{ groupId: result.group_id }} search={{ release: command.release.id }}>
      {m.openAlbum}
    </Link>
  );
}

const TOAST_KEY = "release-command";

function warning(title: string, message: string): ToastInput {
  return { key: TOAST_KEY, tone: "warning", title, message };
}

function resultToast({ state, releaseId, hideFailure, onUndo, onRetry, extraAction }: ReleaseCommandNoticeProps): ToastInput | null {
  const m = messagesFor(governanceMessages);
  if (state.status === "idle" || (releaseId !== null && state.command.release.id !== releaseId)) return null;
  if (state.status === "pending") return state.command.kind === "revert" ? { key: TOAST_KEY, message: m.reverting, duration: null } : null;
  if (state.status === "succeeded") {
    const { command, result } = state;
    const undo = result.kind === "revert" || onUndo === undefined ? null : <ToastButton onClick={() => onUndo(command, result)}>{m.undo}</ToastButton>;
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
  if (!state.uncertain && isHttpFailure(state.failure, 409, "issue_changed")) return warning(m.wIssueChanged, m.wIssueChangedBody);
  if (!state.uncertain && state.command.kind === "claim" && (isHttpFailure(state.failure, 409, "claim_changed") || isHttpFailure(state.failure, 409, "revision_conflict"))) {
    return warning(m.wClaimChanged, m.wClaimChangedBody);
  }
  if (!state.uncertain && state.command.kind === "claim" && isHttpFailure(state.failure, 409, "not_claimable")) return warning(m.wNotClaimable, m.wNotClaimableBody);
  if (!state.uncertain && state.command.kind === "revert" && state.command.subject === "merge" && isHttpFailure(state.failure, 409, "revert_conflict")) {
    return warning(m.wMergeRevert, m.wMergeRevertBody);
  }
  if (!state.uncertain && isHttpFailure(state.failure, 409, "revision_conflict")) return warning(m.wRevision, m.wRevisionBody);
  const description =
    state.failure === null
      ? { message: m.unknownError, requestId: null }
      : describeFailure(state.failure, { context: "write", messages: governanceFailureMessages });
  return {
    key: TOAST_KEY,
    tone: "error",
    title: state.uncertain ? m.outcomeUnknown : m.actionFailed,
    requestId: description.requestId,
    message: description.message,
    ...(state.uncertain ? { action: <ToastButton onClick={onRetry}>{m.retry}</ToastButton> } : {}),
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
