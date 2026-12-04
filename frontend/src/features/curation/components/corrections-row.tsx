import { Link } from "@tanstack/react-router";
import { Archive, ChevronRight, Hourglass, PenLine } from "lucide-react";
import { formatCount } from "../../../shared/lib/number";
import { SettingRow, useResultToast } from "../../../shared/ui";
import type { CorrectionProgressDTO } from "../api/decoders";
import { correctionPauseText, skippedSummary } from "../curation-text";
import { IconCount, IconCounts } from "./icon-counts";
import styles from "./curation-sections.module.css";

/**
 * 设置 › 曲库 › 自动整理里的“模型修正”一行（ADR 0010 第 3 节）：模型只依据本地文件名、目录名与标签修正扫描的解读，每个值都核对过出处。
 * 写当前仍生效的已修正张数（链到“外部匹配 › 模型修正”）；待修正（含正在修正）与搁置的目录数只在不为 0 时出现；
 * 拒绝率过高而暂停时另起一行写明原因。继续修正与重新修正搁置的目录在“目录与扫描 › 全库处理”，逐张的修正与撤销在外部匹配页。
 */
export function CorrectionsRow({ correction }: { correction: CorrectionProgressDTO }) {
  const pending = correction.waiting + correction.in_progress;
  const paused = correction.pause_reason !== null;
  return (
    <>
      <SettingRow label="模型修正" description="模型依据本地文件名、目录名和标签修正扫描结果，每个值都核对过来源。" plainLabel>
        <span className={styles.footerRow}>
          {pending > 0 || correction.shelved > 0 ? (
            <IconCounts>
              {pending > 0 ? <IconCount icon={<Hourglass size={16} aria-hidden="true" />} label="待修正" count={pending} unit="个目录" /> : null}
              {correction.shelved > 0 ? <IconCount icon={<Archive size={16} aria-hidden="true" />} label="搁置" count={correction.shelved} unit="个目录" /> : null}
            </IconCounts>
          ) : null}
          <Link to="/inbox" search={{ view: "done", category: "corrected" }} className={styles.countLink} aria-label={`已修正 ${formatCount(correction.corrected_releases)} 张，在已处理中查看`}>
            <PenLine size={16} aria-hidden="true" />
            <span aria-hidden="true">{formatCount(correction.corrected_releases)} 张</span>
            <ChevronRight size={16} aria-hidden="true" />
          </Link>
        </span>
      </SettingRow>
      {paused ? (
        <SettingRow label="修正已暂停" plainLabel>
          <span className={styles.value}>{correctionPauseText(correction.rejection_rate)}</span>
        </SettingRow>
      ) : null}
    </>
  );
}

/** 撤销的结果：撤掉几次修正，跳过的按原因汇总。 */
export function RevertResult({ reverted, skipped }: { reverted: number; skipped: readonly { code: string }[] }) {
  useResultToast(skipped, () => {
    const reasons = skippedSummary(skipped);
    return {
      tone: reasons.length === 0 ? "success" : "info",
      ...(reasons.length === 0 ? {} : { duration: null }),
      message: (
        <>
          {`撤销 ${formatCount(reverted)} 次修正`}
          {skipped.length === 0 ? "。" : `，跳过 ${formatCount(skipped.length)} 项：`}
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
