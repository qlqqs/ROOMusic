import { ConfirmDialog, FailureNotice } from "../../../shared/ui";
import type { HistoryItemDTO } from "../api/decoders";
import { historyTitleOf } from "../format";
import type { RemoveTrackState } from "../hooks/use-remove-history-track";
import { useMessages } from "../../../shared/i18n";
import { listeningMessages } from "../messages";

type RemoveTrackDialogProps = {
  /** 要移除的曲目；null 时对话框关闭。 */
  item: HistoryItemDTO | null;
  state: RemoveTrackState;
  onConfirm: () => void;
  onCancel: () => void;
};

/**
 * 从历史中移除一首曲目前的确认：说明后果（不能恢复）。
 * 失败时对话框保持打开，错误显示在其中，“确认”变成“重试移除”（移除是幂等的删除，重试安全）。
 */
export function RemoveTrackDialog({ item, state, onConfirm, onCancel }: RemoveTrackDialogProps) {
  const m = useMessages(listeningMessages);
  const failed = state.status === "failed" ? state : null;
  return (
    <ConfirmDialog
      open={item !== null}
      title={m.removeQuestion}
      confirmLabel={failed === null ? m.removeFromHistory : m.retryRemove}
      pending={state.status === "pending"}
      error={failed === null ? undefined : <FailureNotice error={failed.error} context="write" title={failed.uncertain ? m.outcomeUnknown : m.removeFailed} />}
      onConfirm={onConfirm}
      onCancel={onCancel}
    >
      {item === null ? null : (
        <p>{m.removeBody(historyTitleOf(item))}</p>
      )}
    </ConfirmDialog>
  );
}
