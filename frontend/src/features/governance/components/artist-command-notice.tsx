import { Link } from "@tanstack/react-router";
import { describeFailure, isHttpFailure } from "../../../shared/api";
import { Button, Notice, ToastButton, type ToastInput, useResultToast } from "../../../shared/ui";
import type { ArtistCommand, ArtistCommandResult, ArtistCommandState } from "../hooks/use-artist-commands";
import { artistFailureMessages } from "./governance-messages";
import { UndoOperationButton } from "./undo-operation-button";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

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
  const m = messagesFor(governanceMessages);
  switch (result.kind) {
    case "merge":
      return command.kind === "merge" ? m.anMergedInto(command.source.name, command.artist.name) : m.anMerged;
    case "split":
      return command.kind === "split" ? m.anSplitOut(command.targetName) : m.anSplit;
    case "rename":
      return result.result.name_source === "auto" ? m.anAutoName(result.result.display_name) : m.anRenamed(result.result.display_name);
    case "alias_add":
      return m.anAliasAdded(result.result.name);
    case "alias_remove":
      return m.anAliasRemoved(result.result.name);
    case "ignore":
      if (command.kind !== "ignore") return m.anUpdated;
      return result.result.ignored ? m.anIgnored(command.artist.name, command.other.name) : m.anRestored(command.artist.name, command.other.name);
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
  const m = messagesFor(governanceMessages);
  const operationId = undoableOperation(result);
  const links = (
    <>
      {result.kind === "split" ? (
        <Link to="/artists/$artistId" params={{ artistId: result.result.target.id }}>
          {command.kind === "split" ? m.openNamed(command.targetName) : m.anOpenNew}
        </Link>
      ) : null}
      {result.kind === "merge" && command.kind === "merge" && artistId === null ? (
        <Link to="/artists/$artistId" params={{ artistId: command.artist.id }}>
          {m.openNamed(command.artist.name)}
        </Link>
      ) : null}
      {result.kind === "ignore" && result.result.ignored && onUnignore !== undefined ? <Button onClick={() => onUnignore(command, result)}>{m.anRestoreHint}</Button> : null}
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
  const m = useMessages(governanceMessages);
  useResultToast(state, () => {
    if (state.status === "idle" || state.status === "pending") return null;
    if (artistId !== null && !involves(state.command, artistId)) return null;
    if (state.status === "succeeded") return successToast(state.command, state.result, artistId, onUnignore);
    if (hideFailure) return null;
    if (!state.uncertain && isHttpFailure(state.failure, 409, "revision_conflict")) {
      return { key: TOAST_KEY, tone: "warning", title: m.anChanged, message: m.anChangedBody };
    }
    const description =
      state.failure === null
        ? { message: m.unknownError, requestId: null }
        : describeFailure(state.failure, { context: "write", messages: artistFailureMessages });
    return {
      key: TOAST_KEY,
      tone: "error",
      title: state.uncertain ? m.outcomeUnknown : m.actionFailed,
      requestId: description.requestId,
      message: description.message,
      ...(state.uncertain ? { action: <ToastButton onClick={onRetry}>{m.retry}</ToastButton> } : {}),
    };
  });
  return null;
}

/** 对话框里的失败：与上面同一套文案，结果不确定时由对话框的主按钮变成“重试”。 */
export function ArtistDialogFailure({ state, kind }: { state: ArtistCommandState; kind: ArtistCommand["kind"] }) {
  const m = useMessages(governanceMessages);
  if (state.status !== "failed" || state.command.kind !== kind) return null;
  if (!state.uncertain && isHttpFailure(state.failure, 409, "revision_conflict")) {
    return (
      <Notice tone="warning" title={m.anChanged}>
        {m.anConfirmAgain}
      </Notice>
    );
  }
  const description =
    state.failure === null
      ? { message: m.unknownError, requestId: null }
      : describeFailure(state.failure, { context: "write", messages: artistFailureMessages });
  return (
    <Notice tone="error" title={state.uncertain ? m.outcomeUnknown : m.anFailed} requestId={description.requestId}>
      {description.message}
    </Notice>
  );
}
