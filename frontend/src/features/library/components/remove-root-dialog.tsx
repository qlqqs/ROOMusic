import { HardDrive, ListX } from "lucide-react";
import { ConfirmDialog, CountLead, FailureNotice, Notice } from "../../../shared/ui";
import type { RootCommands, RootTarget } from "../hooks/use-root-commands";
import { rootFailureMessages } from "./root-messages";
import styles from "./remove-root-dialog.module.css";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

/** 要移除的目录与其中已入库的曲目数（取自目录列表）。 */
export type RemoveTarget = RootTarget & { trackCount: number };

type RemoveRootDialogProps = {
  /** null 表示对话框关闭。 */
  root: RemoveTarget | null;
  commands: RootCommands;
  onClose: () => void;
};

/**
 * 移除已停用目录前的确认：曲目数放大写在主句，下面两行写清楚还会删什么、什么不会动，最后用警示写明不能撤销（没有入库曲目时只写没有曲目与文件不动）。
 * 结果不确定时对话框保持打开并在其中显示错误，“移除目录”变成用同一个幂等键“重试移除”；
 * 成功或明确的拒绝（目录已变化、正在扫描等）关闭对话框，由顶部提示说明结果。
 */
export function RemoveRootDialog({ root, commands, onClose }: RemoveRootDialogProps) {
  const m = useMessages(libraryMessages);
  const { state } = commands;
  const pending = state.status === "pending";
  const uncertainFailure = state.status === "failed" && state.uncertain ? state : null;

  const callbacks = {
    onSucceeded: onClose,
    onFailed: (_failure: unknown, uncertain: boolean) => {
      if (!uncertain) onClose();
    },
  };

  const trackCount = root?.trackCount ?? 0;
  return (
    <ConfirmDialog
      open={root !== null}
      title={m.removeRootQuestion(root?.name ?? "")}
      confirmLabel={uncertainFailure === null ? m.removeRoot : m.retryRemove}
      pending={pending}
      tone="danger"
      error={
        uncertainFailure === null ? undefined : (
          <FailureNotice error={uncertainFailure.error} context="write" messages={rootFailureMessages} title={m.outcomeUnknown} />
        )
      }
      onConfirm={() => {
        if (root === null) return;
        if (uncertainFailure === null) commands.submit({ kind: "remove", root }, callbacks);
        else commands.retry(callbacks);
      }}
      onCancel={() => {
        commands.dismiss();
        onClose();
      }}
    >
      <div className={styles.content}>
        {trackCount > 0 ? (
          <CountLead count={trackCount} unit={m.tracksUnit(trackCount)}>
            {m.removeRootLead}
          </CountLead>
        ) : (
          <p>{m.removeRootEmpty}</p>
        )}
        <ul className={styles.impacts}>
          {trackCount > 0 ? (
            <li>
              <ListX className={styles.icon} size={16} aria-hidden="true" />
              <span>{m.removeRootPersonal}</span>
            </li>
          ) : null}
          <li>
            <HardDrive className={styles.icon} size={16} aria-hidden="true" />
            <span>{m.removeRootFilesKept}</span>
          </li>
        </ul>
        {/* 没有入库曲目时只删目录登记，没有会丢的东西，不加警示。 */}
        {trackCount > 0 ? <Notice tone="warning">{m.removeRootIrreversible}</Notice> : null}
      </div>
    </ConfirmDialog>
  );
}
