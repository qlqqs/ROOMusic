import { Link } from "@tanstack/react-router";
import { Archive, ChevronRight, Hourglass, PenLine } from "lucide-react";
import { SettingRow, useResultToast } from "../../../shared/ui";
import type { CorrectionProgressDTO } from "../api/decoders";
import { correctionPauseText, skippedSummary } from "../curation-text";
import { useCorrectionSummary } from "../hooks/use-corrections";
import { IconCount, IconCounts } from "./icon-counts";
import styles from "./curation-sections.module.css";
import { useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/**
 * 设置 › 曲库 › 自动整理里的“模型修正”一行（ADR 0010 第 3 节）：模型只依据本地文件名、目录名与标签修正扫描的解读，每个值都核对过出处。
 * 写当前仍生效的已修正张数（链到“外部匹配 › 模型修正”，总数按需另读，读到前不显示）；待修正（含正在修正）与搁置的目录数只在不为 0 时出现；
 * 拒绝率过高而暂停时另起一行写明原因。继续修正与重新修正搁置的目录在“目录与扫描 › 全库处理”，逐张的修正与撤销在外部匹配页。
 */
export function CorrectionsRow({ correction }: { correction: CorrectionProgressDTO }) {
  const m = useMessages(curationMessages);
  const pending = correction.waiting + correction.in_progress;
  const paused = correction.pause_reason !== null;
  const corrected = useCorrectionSummary(pending).data?.corrected_releases;
  return (
    <>
      <SettingRow label={m.modelCorrection} description={m.modelCorrectionDescription} plainLabel>
        <span className={styles.footerRow}>
          {pending > 0 || correction.shelved > 0 ? (
            <IconCounts>
              {pending > 0 ? <IconCount icon={<Hourglass size={16} aria-hidden="true" />} label={m.toCorrect} count={pending} unit={m.folderUnit} /> : null}
              {correction.shelved > 0 ? <IconCount icon={<Archive size={16} aria-hidden="true" />} label={m.shelved} count={correction.shelved} unit={m.folderUnit} /> : null}
            </IconCounts>
          ) : null}
          {corrected === undefined ? null : (
            <Link to="/inbox" search={{ view: "done", category: "corrected" }} className={styles.countLink} aria-label={m.correctedLink(corrected)}>
              <PenLine size={16} aria-hidden="true" />
              <span aria-hidden="true">{m.albumsCount(corrected)}</span>
              <ChevronRight size={16} aria-hidden="true" />
            </Link>
          )}
        </span>
      </SettingRow>
      {paused ? (
        <SettingRow label={m.correctionPausedLabel} plainLabel>
          <span className={styles.value}>{correctionPauseText(correction.rejection_rate)}</span>
        </SettingRow>
      ) : null}
    </>
  );
}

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
