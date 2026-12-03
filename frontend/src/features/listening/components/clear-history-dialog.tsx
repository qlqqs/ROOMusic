import { ConfirmDialog, FailureNotice } from "../../../shared/ui";
import type { ClearHistoryState } from "../hooks/use-clear-play-history";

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
  const failed = state.status === "failed" ? state : null;
  return (
    <ConfirmDialog
      open={open}
      title="清除播放历史？"
      confirmLabel={failed === null ? "清除播放历史" : "重试清除"}
      pending={state.status === "pending"}
      error={failed === null ? undefined : <FailureNotice error={failed.error} context="write" title={failed.uncertain ? "无法确认结果" : "无法清除播放历史"} />}
      onConfirm={onConfirm}
      onCancel={onCancel}
    >
      <p>全部播放记录都将被清除，且无法恢复。</p>
    </ConfirmDialog>
  );
}
