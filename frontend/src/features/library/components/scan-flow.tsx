import type { ReactNode } from "react";
import { formatCount, formatScanPercent } from "../../../shared/lib/number";
import { Meter, VisuallyHidden } from "../../../shared/ui";
import type { ChangeCountsDTO, ScanDTO, ScanReportDTO } from "../api/decoders";
import { progressCurrentFolderText, progressPercent, progressStageText, progressValueText } from "../scan-progress";
import { skippedFileCount } from "../scan-status";
import styles from "./scan-flow.module.css";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

/**
 * 曲目与专辑两段的来源：报告的计数；还没有报告时说明原因。
 * pending 是扫描还在运行（结束后统计），missing 是旧扫描或报告没能生成（没有统计），loading 是报告正在加载或加载失败（失败由新增专辑一节说明）。
 */
export type FlowCounts = { kind: "report"; report: ScanReportDTO } | { kind: "pending" } | { kind: "missing" } | { kind: "loading" };

function Step({ label, value, unit, dim = false, children }: { label: string; value: string; unit?: string | undefined; dim?: boolean; children?: ReactNode }) {
  return (
    <div className={styles.step} data-dim={dim ? "" : undefined}>
      <span className={styles.label}>{label}</span>
      <span className={styles.value}>
        {value}
        {unit === undefined ? null : <span className={styles.unit}>{unit}</span>}
      </span>
      {children === undefined ? null : <span className={styles.sub}>{children}</span>}
    </div>
  );
}

function Arrow({ dim }: { dim: boolean }) {
  return <span className={styles.arrow} data-dim={dim ? "" : undefined} aria-hidden="true" />;
}

/** 文件段：报告的处理数优先（结束时冻结），没有报告时取进度快照；没有成功结束的写“已处理 / 总数”。 */
function FilesStep({ scan, report, onShowDiagnostics }: { scan: ScanDTO; report: ScanReportDTO | null; onShowDiagnostics: () => void }) {
  const m = useMessages(libraryMessages);
  const skipped = skippedFileCount(scan);
  const notes: ReactNode[] = [];
  let value = "—";
  let unit: string | undefined;
  if (report !== null) {
    const { files } = report;
    value = formatCount(files.processed);
    if (report.status === "partial" && files.total !== null) unit = `/ ${formatCount(files.total)}`;
    else if (files.changed && files.total !== null) notes.push(m.countedTotal(files.total));
    if (files.waiting_for_write) notes.push(m.waitingShort(files.waiting_for_write));
  } else if (scan.progress != null) {
    const progress = scan.progress;
    if (progress.phase === "counting") {
      value = formatCount(progress.files_counted);
    } else {
      value = formatCount(progress.files_processed);
      if (progress.files_total !== null && progress.files_processed <= progress.files_total && scan.status !== "succeeded") unit = `/ ${formatCount(progress.files_total)}`;
    }
  }
  return (
    <Step label={m.files} value={value} unit={unit} dim={value === "—"}>
      {skipped === null && notes.length === 0 ? undefined : (
        <>
          {skipped === null ? null : (
            <button type="button" className={styles.skipped} onClick={onShowDiagnostics}>
              {m.skippedShort(skipped)}
            </button>
          )}
          {notes.map((note, index) => (
            <span key={index}>{note}</span>
          ))}
        </>
      )}
    </Step>
  );
}

function ChangeStep({ label, counts }: { label: string; counts: ChangeCountsDTO }) {
  const m = useMessages(libraryMessages);
  return (
    <Step label={label} value={formatCount(counts.added)} unit={m.flowAdded}>
      <span>
        <span className={styles.count}>{formatCount(counts.updated)}</span> {m.flowUpdated}
      </span>
      <span>
        <span className={styles.count}>{formatCount(counts.missing)}</span> {m.flowMissing}
      </span>
    </Step>
  );
}

function PendingStep({ label, counts }: { label: string; counts: Exclude<FlowCounts, { kind: "report" }> }) {
  const m = useMessages(libraryMessages);
  const note = counts.kind === "pending" ? m.countedWhenFinished : counts.kind === "missing" ? m.notCounted : undefined;
  return (
    <Step label={label} value="—" dim>
      {note}
    </Step>
  );
}

/**
 * 运行中与没有成功结束的扫描：整体进度条、当前阶段（停下的写“停止于…”）、当前目录与它的局部计数。成功的扫描不显示，不留 100% 的进度条。
 * 数值全部来自服务端，不推算、不补满。读屏只在阶段或目录变化时播报一次；终态由页头的阶段标签播报。
 */
function ScanProgressLine({ scan, partial }: { scan: ScanDTO; partial: boolean }) {
  const m = useMessages(libraryMessages);
  const running = scan.status === "running";
  if (scan.status === "succeeded") return null;
  const percent = progressPercent(scan);
  if (percent === null && !running) return partial ? <p className={styles.note}>{m.partialReport}</p> : null;
  const stage = progressStageText(scan);
  const folder = running ? progressCurrentFolderText(scan) : null;
  return (
    <div className={styles.progress}>
      <Meter label={m.scanProgress} value={percent} max={100} valueText={progressValueText(scan)} tone={running ? "accent" : "muted"} />
      <p className={styles.progressLine} aria-hidden="true">
        {percent === null ? <span>{m.preparingEllipsis}</span> : <span className={styles.percent}>{formatScanPercent(percent)}</span>}
        {stage === null ? null : <span>{running ? stage : m.stoppedAt(stage)}</span>}
        {folder === null ? null : <span>{folder}</span>}
        {partial ? <span>{m.partialReport}</span> : null}
      </p>
      {running ? (
        <VisuallyHidden>
          <span aria-live="polite">{stage ?? ""}</span>
        </VisuallyHidden>
      ) : null}
    </div>
  );
}

/**
 * 扫描详情的主体：文件 → 曲目 → 专辑三段。曲目、专辑写新增（大字）与更新、消失；文件段在成功且有跳过时给出“跳过 N 个”，点了把焦点带到诊断。
 * 运行中与没有报告时曲目、专辑两段变灰，写明原因。下面是运行中与没有成功结束时的进度条。
 */
export function ScanFlow({ scan, counts, onShowDiagnostics }: { scan: ScanDTO; counts: FlowCounts; onShowDiagnostics: () => void }) {
  const m = useMessages(libraryMessages);
  const report = counts.kind === "report" ? counts.report : null;
  const dim = report === null;
  return (
    <section className={styles.flowSection} aria-label={m.scanResults}>
      <div className={styles.flow}>
        <FilesStep scan={scan} report={report} onShowDiagnostics={onShowDiagnostics} />
        <Arrow dim={dim} />
        {counts.kind === "report" ? <ChangeStep label={m.tracks} counts={counts.report.tracks} /> : <PendingStep label={m.tracks} counts={counts} />}
        <Arrow dim={dim} />
        {counts.kind === "report" ? <ChangeStep label={m.albums} counts={counts.report.albums} /> : <PendingStep label={m.albums} counts={counts} />}
      </div>
      <ScanProgressLine scan={scan} partial={report?.status === "partial"} />
    </section>
  );
}
