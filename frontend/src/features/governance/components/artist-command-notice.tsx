import { Link } from "@tanstack/react-router";
import { describeFailure, isHttpFailure } from "../../../shared/api";
import { Button, Notice, ToastButton, useResultToast, type ToastInput } from "../../../shared/ui";
import type { ArtistCommand, ArtistCommandResult, ArtistCommandState } from "../hooks/use-artist-commands";
import { artistFailureMessages } from "./governance-messages";
import { UndoOperationButton } from "./undo-operation-button";

type ArtistCommandNoticeProps = {
  state: ArtistCommandState;
  /** 只显示与这位艺人有关的结果（作为目标或另一方）；null 是不限（候选页）。 */
  artistId: string | null;
  /** 失败由打开着的对话框显示时，这里不重复。 */
  hideFailure: boolean;
  /** 刚忽略的提示可以马上恢复（反向操作，不是撤销）。 */
  onUnignore?: ((command: ArtistCommand, result: ArtistCommandResult) => void) | undefined;
  onRetry: () => void;
};

function successText(command: ArtistCommand, result: ArtistCommandResult): string {
  switch (result.kind) {
    case "merge":
      return command.kind === "merge" ? `已把“${command.source.name}”并入“${command.artist.name}”，“${command.source.name}”成为别名。` : "已合并。";
    case "split":
      return command.kind === "split" ? `已拆出“${command.targetName}”。` : "已拆开。";
    case "rename":
      return result.result.name_source === "auto" ? `主名改回了最常见的写法：“${result.result.display_name}”。` : `主名已改为“${result.result.display_name}”。`;
    case "alias_add":
      return `已添加别名“${result.result.name}”，按它能搜到这位艺人。`;
    case "alias_remove":
      return `已删除别名“${result.result.name}”。`;
    case "ignore":
      if (command.kind !== "ignore") return "已更新。";
      return result.result.ignored ? `以后不再提示“${command.artist.name}”和“${command.other.name}”重复。` : `已恢复“${command.artist.name}”和“${command.other.name}”的提示。`;
  }
}

/** 可以撤销的结果（合并、改名、添加或删除别名）：提示里直接带“撤销”。拆开不能撤销，忽略提示用“恢复提示”。 */
function undoableOperation(result: ArtistCommandResult): string | null {
  switch (result.kind) {
    case "merge":
    case "rename":
    case "alias_add":
    case "alias_remove":
      return result.result.operation_id;
    default:
      return null;
  }
}

function involves(command: ArtistCommand, artistId: string): boolean {
  if (command.artist.id === artistId) return true;
  if (command.kind === "merge") return command.source.id === artistId;
  if (command.kind === "ignore") return command.other.id === artistId;
  return false;
}

function successToast(command: ArtistCommand, result: ArtistCommandResult, artistId: string | null, onUnignore: ArtistCommandNoticeProps["onUnignore"]): ToastInput {
  const operationId = undoableOperation(result);
  const links = (
    <>
      {result.kind === "split" ? (
        <Link to="/artists/$artistId" params={{ artistId: result.result.target.id }}>
          {command.kind === "split" ? `打开“${command.targetName}”` : "打开新艺人"}
        </Link>
      ) : null}
      {result.kind === "merge" && command.kind === "merge" && artistId === null ? (
        <Link to="/artists/$artistId" params={{ artistId: command.artist.id }}>
          打开“{command.artist.name}”
        </Link>
      ) : null}
      {result.kind === "ignore" && result.result.ignored && onUnignore !== undefined ? <Button onClick={() => onUnignore(command, result)}>恢复提示</Button> : null}
      {operationId === null ? null : <UndoOperationButton operationId={operationId} />}
    </>
  );
  const hasAction = operationId !== null || result.kind === "split" || (result.kind === "merge" && artistId === null) || (result.kind === "ignore" && result.result.ignored && onUnignore !== undefined);
  return { key: TOAST_KEY, tone: "success", message: successText(command, result), ...(hasAction ? { action: links } : {}) };
}

const TOAST_KEY = "artist-command";

/**
 * 艺人治理的结果，弹在顶部（不占页面位置）：成功几秒后消失，能撤销的带“撤销”，拆开带去新艺人页的链接，忽略提示带“恢复提示”；
 * 明确的拒绝与结果不确定不自动消失，不确定时可以重试。失败由打开着的对话框显示时这里不弹。
 */
export function ArtistCommandNotice({ state, artistId, hideFailure, onUnignore, onRetry }: ArtistCommandNoticeProps) {
  useResultToast(state, () => {
    if (state.status === "idle" || state.status === "pending") return null;
    if (artistId !== null && !involves(state.command, artistId)) return null;
    if (state.status === "succeeded") return successToast(state.command, state.result, artistId, onUnignore);
    if (hideFailure) return null;
    if (!state.uncertain && isHttpFailure(state.failure, 409, "revision_conflict")) {
      return { key: TOAST_KEY, tone: "warning", title: "艺人刚被修改过", message: "页面已刷新。请看过之后再操作。" };
    }
    const description =
      state.failure === null
        ? { message: "发生了未预期的错误，请刷新页面后重试。", requestId: null }
        : describeFailure(state.failure, { context: "write", messages: artistFailureMessages });
    return {
      key: TOAST_KEY,
      tone: "error",
      title: state.uncertain ? "结果未确认" : "操作没有完成",
      requestId: description.requestId,
      message: description.message,
      ...(state.uncertain ? { action: <ToastButton onClick={onRetry}>重试</ToastButton> } : {}),
    };
  });
  return null;
}

/** 对话框里的失败：与上面同一套文案，结果不确定时由对话框的主按钮变成“重试”。 */
export function ArtistDialogFailure({ state, kind }: { state: ArtistCommandState; kind: ArtistCommand["kind"] }) {
  if (state.status !== "failed" || state.command.kind !== kind) return null;
  if (!state.uncertain && isHttpFailure(state.failure, 409, "revision_conflict")) {
    return (
      <Notice tone="warning" title="艺人刚被修改过">
        页面已刷新。请再确认一次。
      </Notice>
    );
  }
  const description =
    state.failure === null
      ? { message: "发生了未预期的错误，请刷新页面后重试。", requestId: null }
      : describeFailure(state.failure, { context: "write", messages: artistFailureMessages });
  return (
    <Notice tone="error" title={state.uncertain ? "结果未确认" : "没有完成"} requestId={description.requestId}>
      {description.message}
    </Notice>
  );
}
