import { formatDateTime } from "../../../shared/lib/time";
import { ConfirmDialog, FailureNotice, useResultToast } from "../../../shared/ui";
import type { RevertScope } from "../api/endpoints";
import { skippedSummary } from "../curation-text";
import type { ScopeRevertState } from "../hooks/use-scope-revert";
import styles from "./curation-sections.module.css";
import { useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/** 要撤销的范围与它的说明：按批给出开始时间与还能撤的条数；按来源给出源名、条数（读不到时为 null）与源是否还开着。 */
export type ScopeRevertTarget =
  | { scope: RevertScope & { kind: "batch" }; openedAt: string; remaining: number; ongoing: boolean }
  | { scope: RevertScope & { kind: "provider" }; name: string; total: number | null; sourceEnabled: boolean };

/**
 * 按批或按来源撤销前的确认。撤销分段进行（每段至多 100 条，同一个幂等键），进行中不能关闭，礼貌播报已撤销的条数；
 * 网络中断时停在原处，“继续撤销”用同一个键从中断的地方接着做。结果在对话框外就近显示（见 ScopeRevertResult）。
 */
export function ScopeRevertDialog({
  target,
  state,
  onConfirm,
  onResume,
  onCancel,
}: {
  target: ScopeRevertTarget | null;
  state: ScopeRevertState;
  onConfirm: () => void;
  onResume: () => void;
  onCancel: () => void;
}) {
  const m = useMessages(curationMessages);
  const running = state.phase === "running";
  const interrupted = state.phase === "interrupted";
  const open = target !== null && (state.phase === "idle" || running || interrupted);
  return (
    <ConfirmDialog
      open={open}
      title={target !== null && "name" in target ? m.revertFromQuestion(target.name) : m.revertBatchQuestion}
      confirmLabel={interrupted ? m.continueRevert : m.revert}
      pending={running}
      error={interrupted ? <FailureNotice error={state.error} context="write" title={m.revertedPartial(state.reverted)} /> : undefined}
      onConfirm={interrupted ? onResume : onConfirm}
      onCancel={onCancel}
    >
      {target === null ? null : <ScopeDescription target={target} />}
      <p className={styles.groupNote}>{m.ignoreNote}</p>
      {running ? (
        <p role="status" aria-live="polite">
          {m.revertedProgress(state.reverted)}
        </p>
      ) : null}
    </ConfirmDialog>
  );
}

function ScopeDescription({ target }: { target: ScopeRevertTarget }) {
  const m = useMessages(curationMessages);
  if (target.scope.kind === "batch" && "openedAt" in target) {
    return (
      <>
        <p>
          {m.batchRevertBody(formatDateTime(target.openedAt), target.remaining)}
        </p>
        {target.ongoing ? <p className={styles.groupNote}>{m.batchOngoing}</p> : null}
      </>
    );
  }
  if ("name" in target) {
    return (
      <>
        <p>
          {m.sourceRevertBody(target.name, target.total)}
        </p>
        {target.sourceEnabled ? <p className={styles.groupNote}>{m.sourceStillEnabled}</p> : null}
      </>
    );
  }
  return null;
}

/** 撤销完成后的结果：撤了多少、跳过了多少与原因；按批时写这一批的权威总数。 */
export function ScopeRevertResult({ state }: { state: ScopeRevertState }) {
  const m = useMessages(curationMessages);
  useResultToast(state.phase === "done" ? state : null, () => {
    if (state.phase !== "done") return null;
    const reasons = skippedSummary(state.skipped);
    const head = state.batch === null
      ? m.revertedEntries(state.atLeast, state.reverted)
      : m.batchSummary(state.batch.operations, state.batch.reverted);
    return {
      tone: reasons.length === 0 ? "success" : "info",
      ...(reasons.length === 0 ? {} : { duration: null }),
      message: (
        <>
          {head}
          {m.skippedEntriesTail(state.skipped.length)}
          {reasons.length === 0 ? null : (
            <ul className={styles.resultList}>
              {reasons.map((reason) => (
                <li key={reason}>{reason}</li>
              ))}
            </ul>
          )}
        </>
      ),
    };
  });
  return null;
}
