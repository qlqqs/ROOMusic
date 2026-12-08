import { formatCount } from "../../shared/lib/number";
import type { ScanDTO, ScanProgressPhase } from "./api/decoders";
import { messagesFor } from "../../shared/i18n";
import { libraryMessages } from "./messages";

/** 四个工作阶段的中文名：阶段说的是当前目录在做什么，不是整次扫描。 */
export const progressPhaseLabels: Record<ScanProgressPhase, string> = {
  get counting() { return messagesFor(libraryMessages).phaseCounting; },
  get reading_tags() { return messagesFor(libraryMessages).phaseReadingTags; },
  get organizing() { return messagesFor(libraryMessages).phaseOrganizing; },
  get saving() { return messagesFor(libraryMessages).phaseSaving; },
};

type ProgressSource = Pick<ScanDTO, "status" | "progress" | "root_progress">;

/**
 * 进度条显示的百分比：服务端基点向下取整，不在前端推算或补动画。没有成功结束的扫描最多显示 99%，
 * 100% 只属于成功的扫描。没有进度数据（旧服务、旧扫描、刚开始还没有快照）时为 null，进度条不给数值。
 */
export function progressPercent(scan: ProgressSource): number | null {
  const progress = scan.progress ?? null;
  if (progress === null) return null;
  const percent = Math.floor(progress.percent_bp / 100);
  return scan.status === "succeeded" ? percent : Math.min(percent, 99);
}

/** 多个目录时的“第 i / 共 R 个目录”；只有一个目录、或全部目录已处理完（没有当前目录）时为 null。 */
function rootPosition(scan: ProgressSource): string | null {
  const m = messagesFor(libraryMessages);
  const root = scan.root_progress ?? null;
  if (root === null || root.index === null || root.total <= 1) return null;
  return m.rootPosition(root.index, root.total);
}

/**
 * 当前在做什么：计数时是“正在数文件”（多个目录时加上已检查几个目录），之后是当前目录与它的阶段；
 * 全部目录处理完、只剩保存扫描结果时没有当前目录。读屏只在这句话变化时播报（换阶段、换目录），不逐个文件播报。
 * 成功的扫描没有“当前”可说，为 null；失败、取消、不完整的扫描说的是停下的位置。
 */
export function progressStageText(scan: ProgressSource): string | null {
  const m = messagesFor(libraryMessages);
  const progress = scan.progress ?? null;
  if (progress === null || scan.status === "succeeded") return null;
  if (progress.phase === "counting") {
    const counting = scan.status === "running" ? m.countingNow : m.phaseCounting;
    return progress.total > 1 ? m.countingFolders(counting, progress.completed, progress.total) : counting;
  }
  const root = scan.root_progress ?? null;
  if (root !== null && root.index === null) return m.savingResults;
  const position = rootPosition(scan);
  const phase = progressPhaseLabels[progress.phase];
  return position === null ? phase : `${position}${m.progressJoin}${phase}`;
}

/**
 * 累计的文件数（全部目录合计，不是当前目录）。计数时说数到了多少；之后是“已处理 A / T 个文件”。
 * 计数之后目录里多了文件时不写成 A / T（会像是超过了 100%），改说“已处理 A 个文件（计数时 T 个）”；
 * 计数没有完成（取消在计数阶段）时没有总数，只说已处理多少。
 */
export function progressFilesText(scan: ProgressSource): string | null {
  const m = messagesFor(libraryMessages);
  const progress = scan.progress ?? null;
  if (progress === null) return null;
  if (progress.phase === "counting") return m.filesCounted(progress.files_counted);
  const processed = formatCount(progress.files_processed);
  if (progress.files_total === null) return m.filesProcessed(processed);
  if (progress.files_processed > progress.files_total) return m.filesProcessedOver(processed, progress.files_total);
  return m.filesProcessedOf(processed, progress.files_total);
}

/**
 * 管理员详情里的当前目录：名称（只在管理员的响应里有），正在读取标签时加上这个目录的局部计数，明确是“这个目录”的数，不和全局累计混淆。
 * 没有当前目录或没有名称时为 null。
 */
export function progressCurrentFolderText(scan: ProgressSource): string | null {
  const m = messagesFor(libraryMessages);
  const name = scan.root_progress?.name ?? null;
  if (name === null) return null;
  const progress = scan.progress ?? null;
  if (progress === null || progress.phase !== "reading_tags" || progress.total === 0) return m.currentFolder(name);
  return m.currentFolderFiles(name, progress.completed, progress.total);
}

/** 进度条的 aria-valuetext：当前目录与阶段、全局文件累计与整体百分比，读屏不必再拼可见文字。 */
export function progressValueText(scan: ProgressSource): string {
  const m = messagesFor(libraryMessages);
  const percent = progressPercent(scan);
  if (percent === null) return scan.status === "running" ? m.preparing : m.noProgress;
  const stage = progressStageText(scan);
  const stopped = scan.status !== "running" && scan.status !== "succeeded";
  const parts = [stage === null ? null : stopped ? m.stoppedAt(stage) : stage, progressFilesText(scan), m.overall(percent)];
  return parts.filter((part): part is string => part !== null).join(m.progressJoin);
}
