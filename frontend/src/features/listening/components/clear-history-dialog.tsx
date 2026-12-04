import { ConfirmDialog, FailureNotice } from "../../../shared/ui";
import type { ClearHistoryState } from "../hooks/use-clear-play-history";
import { useMessages } from "../../../shared/i18n";
import { listeningMessages } from "../messages";

type ClearHistoryDialogProps = {
  open: boolean;
  state: ClearHistoryState;
  onConfirm: () => void;
  onCancel: () => void;
};

/**
 * 清除播放历史前的确认：说明后果（不能恢复）。
 * 失败时对话框保持打开，错误显示在其中，“确认”变成“重试清除”（清除是幂等的，重试安全）。
 */
export function ClearHistoryDialog({ open, state, onConfirm, onCancel }: ClearHistoryDialogProps) {
  const m = useMessages(listeningMessages);
  const failed = state.status === "failed" ? state : null;
  return (
    <ConfirmDialog
      open={open}
      title={m.clearHistoryQuestion}
      confirmLabel={failed === null ? m.clearHistory : m.retryClear}
      pending={state.status === "pending"}
      error={failed === null ? undefined : <FailureNotice error={failed.error} context="write" title={failed.uncertain ? m.outcomeUnknown : m.clearFailed} />}
      onConfirm={onConfirm}
      onCancel={onCancel}
    >
      <p>{m.clearBody}</p>
    </ConfirmDialog>
  );
}
