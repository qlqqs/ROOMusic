import { messagesFor } from "../../../shared/i18n";
import { formatDateTime } from "../../../shared/lib/time";
import type { TagRunDTO } from "../api/decoders";
import { tagWritebackMessages } from "../messages";

/** 运行在等什么：等扫描、等全库重扫、等备份结束，或文件刚被改过。 */
export function waitingText(waiting: string): string {
  const m = messagesFor(tagWritebackMessages);
  switch (waiting) {
    case "scan_running":
      return m.waitingScan;
    case "redo_running":
      return m.waitingRedo;
    case "backup_running":
      return m.waitingBackup;
    default:
      return m.waitingSource;
  }
}

/** 开始写入失败时按错误码给的说明。 */
export function startFailureMessages(): Readonly<Record<string, string>> {
  const m = messagesFor(tagWritebackMessages);
  return { tag_writeback_running: m.reasonRunning, no_authorized_root: m.reasonNoAuthorizedRoot, invalid_scope: m.reasonInvalidScope };
}

/** 跳过的文件数（各原因合计）。 */
export function skippedTotal(run: Pick<TagRunDTO, "skipped">): number {
  return Object.values(run.skipped).reduce((total, count) => total + count, 0);
}

/** 写入出错、没写成的文件数。 */
export function failedTotal(run: Pick<TagRunDTO, "skipped">): number {
  return (run.skipped["write_failed"] ?? 0) + (run.skipped["write_pending"] ?? 0);
}

/** 一次结束了的运行的一句话（全库处理那一行用）：什么时候、写入或恢复了多少、跳过多少。 */
export function finishedText(run: TagRunDTO): string {
  const m = messagesFor(tagWritebackMessages);
  const when = formatDateTime(run.finished_at ?? run.started_at);
  if (run.kind === "restore") {
    return run.state === "canceled" ? m.lastRestoreStopped(when, run.changed_files) : m.lastRestore(when, run.changed_files, run.skipped["superseded"] ?? 0);
  }
  if (run.state === "canceled") return m.lastStopped(when, run.changed_files);
  if (run.state === "failed") return m.lastFailed(when, run.changed_files);
  return m.lastWrite(when, run.changed_files, skippedTotal(run));
}

/** 运行的范围怎么称呼：目录名、筛选词；整库不加前缀。 */
export function scopeText(run: TagRunDTO): string | null {
  const m = messagesFor(tagWritebackMessages);
  const name = run.scope.name ?? "";
  switch (run.scope.type) {
    case "root":
      return m.rootScope(name);
    case "filter":
      return filterScopeText(run.scope.q, run.scope.attention);
    default:
      return null;
  }
}

export function filterScopeText(q: string | undefined, attention: "required" | undefined): string {
  const m = messagesFor(tagWritebackMessages);
  const text = q === undefined || q === "" ? null : q;
  if (attention === "required") return text === null ? m.attentionScope : m.attentionFilterScope(text);
  return text === null ? m.listScope : m.filterScope(text);
}
