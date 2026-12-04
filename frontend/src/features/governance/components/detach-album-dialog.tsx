import { ConfirmDialog, FailureNotice } from "../../../shared/ui";
import type { ReleaseCommands, ReleaseTarget } from "../hooks/use-release-commands";
import { governanceFailureMessages } from "./governance-messages";
import { useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

type DetachAlbumDialogProps = {
  /** 要移出的版本；null 表示对话框关闭。revision 是页面读到的人工修改版本号，提交时作为预期版本。 */
  release: (ReleaseTarget & { revision: number }) | null;
  /** 这个版本是这张专辑生效中的默认版本：要说明移出之后专辑改按自动规则显示，它回来时会重新成为默认版本。 */
  isDefault: boolean;
  commands: ReleaseCommands;
  onClose: () => void;
};

/**
 * 把这个版本移出为独立专辑前确认，并说明结果：它成为单独的一张专辑，原来的专辑和其他版本不受影响，之后可以撤销。
 * 结果不确定时对话框保持打开，“确认”变成用同一个幂等键“重试移出”；成功或明确的拒绝（例如 409）关闭对话框，由页面上的提示说明结果。
 */
export function DetachAlbumDialog({ release, isDefault, commands, onClose }: DetachAlbumDialogProps) {
  const m = useMessages(governanceMessages);
  const { state } = commands;
  const pending = state.status === "pending" && state.command.kind === "detach";
  const uncertainFailure = state.status === "failed" && state.command.kind === "detach" && state.uncertain ? state : null;

  // 成功之后页面已经带到新的专辑（命令 hook 的 onMoved），这里只关闭对话框。
  const callbacks = {
    onSucceeded: onClose,
    onFailed: (_failure: unknown, uncertain: boolean) => {
      if (!uncertain) onClose();
    },
  };

  return (
    <ConfirmDialog
      open={release !== null}
      title={m.daTitle}
      confirmLabel={uncertainFailure === null ? m.daDetach : m.daRetry}
      pending={pending}
      error={
        uncertainFailure === null ? undefined : (
          <FailureNotice error={uncertainFailure.error} context="write" messages={governanceFailureMessages} title={m.outcomeUnknown} />
        )
      }
      onConfirm={() => {
        if (release === null) return;
        if (uncertainFailure === null) commands.submit({ kind: "detach", release, revision: release.revision }, callbacks);
        else commands.retry(callbacks);
      }}
      onCancel={() => {
        commands.dismiss();
        onClose();
      }}
    >
      <p>{m.daLead(release?.title ?? "")}</p>
      {isDefault ? <p>{m.daDefault}</p> : null}
      <p>{m.undoableLater}</p>
    </ConfirmDialog>
  );
}
