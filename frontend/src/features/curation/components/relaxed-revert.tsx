import { formatCount } from "../../../shared/lib/number";
import { ConfirmDialog, FailureNotice, useResultToast } from "../../../shared/ui";
import type { RelaxedMatchCountsDTO, RelaxedScope } from "../api/decoders";
import { skippedSummary } from "../curation-text";
import type { RelaxedRevertState } from "../hooks/use-relaxed-matches";
import styles from "./curation-sections.module.css";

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
  const running = state.phase === "running";
  const interrupted = state.phase === "interrupted";
  const open = target !== null && (state.phase === "idle" || running || interrupted);
  const total = counts === undefined || target === null ? null : target === "all" ? counts.all : counts.version_uncertain;
  const what = target === "version_uncertain" ? "版本存疑的放宽规则匹配" : "全部放宽规则匹配";
  return (
    <ConfirmDialog
      open={open}
      title={`撤销${what}？`}
      confirmLabel={interrupted ? "继续撤销" : "撤销"}
      pending={running}
      error={interrupted ? <FailureNotice error={state.error} context="write" title={`已撤销 ${formatCount(state.releases)} 张，还没有做完`} /> : undefined}
      onConfirm={interrupted ? onResume : onConfirm}
      onCancel={onCancel}
    >
      <p>
        撤掉{total === null ? "这些" : ` ${formatCount(total)} 张`}专辑的外部对应，以及随对应自动补上的资料（之后被别的修改接管的保留）。
      </p>
      <p className={styles.groupNote}>撤销之后，这些对应不会再自动提出；需要时可以在“曲库 › 记录 › 不再提出”里清除。</p>
      {running ? (
        <p role="status" aria-live="polite">
          已撤销 {formatCount(state.releases)} 张…
        </p>
      ) : null}
    </ConfirmDialog>
  );
}

/** 撤销做完的结果弹在顶部：撤了多少张、跳过了几项与原因（有跳过时不自动消失）。 */
export function RelaxedRevertResult({ state }: { state: RelaxedRevertState }) {
  useResultToast(state.phase === "done" ? state : null, () => {
    if (state.phase !== "done") return null;
    const reasons = skippedSummary(state.skipped);
    return {
      tone: reasons.length === 0 ? "success" : "info",
      ...(reasons.length === 0 ? {} : { duration: null }),
      message: (
        <>
          {`${state.atLeast ? "至少" : ""}撤销了 ${formatCount(state.releases)} 张`}
          {state.skipped.length === 0 ? "。" : `，跳过 ${formatCount(state.skipped.length)} 项：`}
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
