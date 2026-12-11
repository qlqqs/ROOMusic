import { useResultToast } from "../../../shared/ui";
import { skippedSummary } from "../curation-text";
import styles from "./curation-sections.module.css";
import { useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/** 撤销的结果：撤掉几次修正，跳过的按原因汇总。 */
export function RevertResult({ reverted, skipped, atLeast = false }: { reverted: number; skipped: readonly { code: string }[]; atLeast?: boolean }) {
  const m = useMessages(curationMessages);
  useResultToast(skipped, () => {
    const reasons = skippedSummary(skipped);
    return {
      tone: reasons.length === 0 ? "success" : "info",
      ...(reasons.length === 0 ? {} : { duration: null }),
      message: (
        <>
          {m.revertedCorrections(reverted, atLeast)}
          {m.skippedItemsTail(skipped.length)}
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
