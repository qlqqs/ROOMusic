import { ConfirmDialog, FailureNotice, useResultToast } from "../../../shared/ui";
import type { RelaxedMatchCountsDTO, RelaxedScope } from "../api/decoders";
import { skippedSummary } from "../curation-text";
import type { RelaxedRevertState } from "../hooks/use-relaxed-matches";
import styles from "./curation-sections.module.css";
import { useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/** 整批撤销放宽规则匹配的确认框：分段进行，写明会留下“不再提出”；中断时可以继续。 */
export function RelaxedRevertDialog({
  target,
  counts,
  state,
  onConfirm,
  onResume,
  onCancel,
}: {
  target: RelaxedScope | null;
  counts: RelaxedMatchCountsDTO | undefined;
  state: RelaxedRevertState;
  onConfirm: () => void;
  onResume: () => void;
  onCancel: () => void;
}) {
  const m = useMessages(curationMessages);
  const running = state.phase === "running";
  const interrupted = state.phase === "interrupted";
  const open = target !== null && (state.phase === "idle" || running || interrupted);
  const total = counts === undefined || target === null ? null : target === "all" ? counts.all : counts.version_uncertain;
  const what = target === "version_uncertain" ? m.relaxedUncertain : m.relaxedAll;
  return (
    <ConfirmDialog
      open={open}
      title={m.revertQuestion(what)}
      confirmLabel={interrupted ? m.continueRevert : m.revert}
      pending={running}
      error={interrupted ? <FailureNotice error={state.error} context="write" title={m.revertedAlbumsPartial(state.releases)} /> : undefined}
      onConfirm={interrupted ? onResume : onConfirm}
      onCancel={onCancel}
    >
      <p>
        {m.relaxedBody(total)}
      </p>
      <p className={styles.groupNote}>{m.relaxedNote}</p>
      {running ? (
        <p role="status" aria-live="polite">
          {m.revertedAlbumsProgress(state.releases)}
        </p>
      ) : null}
    </ConfirmDialog>
  );
}

/** 撤销做完的结果弹在顶部：撤了多少张、跳过了几项与原因（有跳过时不自动消失）。 */
export function RelaxedRevertResult({ state }: { state: RelaxedRevertState }) {
  const m = useMessages(curationMessages);
  useResultToast(state.phase === "done" ? state : null, () => {
    if (state.phase !== "done") return null;
    const reasons = skippedSummary(state.skipped);
    return {
      tone: reasons.length === 0 ? "success" : "info",
      ...(reasons.length === 0 ? {} : { duration: null }),
      message: (
        <>
          {m.revertedAlbums(state.atLeast, state.releases)}
          {m.skippedItemsTail(state.skipped.length)}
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
