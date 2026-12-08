import { Timer } from "lucide-react";
import { formatSpokenDuration } from "../../../shared/lib/duration";
import type { ScanDTO } from "../api/decoders";
import { scanPhase, scanPhaseNotes } from "../scan-status";
import { ScanModeTag } from "./scan-mode-tag";
import { ScanPhaseTag } from "./scan-phase-tag";
import { ScanTriggerLabel } from "./scan-trigger-tag";
import styles from "./scan-header-meta.module.css";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

/** 已结束的扫描用了多久（秒）；没有结束时间或时间无法解析时为 null。运行中不写时长，免得每秒刷新。 */
function durationSeconds(scan: ScanDTO): number | null {
  if (scan.finished_at === null) return null;
  const seconds = (Date.parse(scan.finished_at) - Date.parse(scan.started_at)) / 1000;
  return Number.isFinite(seconds) && seconds >= 0 ? seconds : null;
}

/**
 * 扫描详情标题下的一行：阶段标签、触发方式、完整重扫（只在完整重扫时）与用时；不是成功的阶段再写一句说明（失败、取消之类保留了什么）。
 * 成功时不再写“扫描完成。”，阶段标签已经说清楚。
 */
export function ScanHeaderMeta({ scan }: { scan: ScanDTO }) {
  const m = useMessages(libraryMessages);
  const phase = scanPhase(scan);
  const seconds = durationSeconds(scan);
  const note = phase === "succeeded" ? null : scanPhaseNotes[phase];
  return (
    <span className={styles.meta}>
      <span className={styles.line}>
        {/* 礼貌型 live region：只在阶段变化时播报一次，轮询得到相同的阶段不会重复播报。 */}
        <span role="status">
          <ScanPhaseTag phase={phase} />
        </span>
        <ScanTriggerLabel trigger={scan.trigger} className={styles.item} />
        <ScanModeTag mode={scan.mode} />
        {seconds === null ? null : (
          <span className={styles.item}>
            <Timer size={14} aria-hidden="true" />
            {m.scanTook(formatSpokenDuration(seconds))}
          </span>
        )}
      </span>
      {note === null ? null : <span className={styles.note}>{note}</span>}
    </span>
  );
}
