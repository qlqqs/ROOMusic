// 网页恢复要重启应用：发起时在本标签页的 sessionStorage 记下这一次，页面刷新后据此等待与报告结果。
// 读写都包在 try 里：隐私模式或禁用存储时退化为不报告（状态区仍显示最近一次恢复）。

const KEY = "roomusic:backup-restore";

export type RestoreRequest = { name: string; backupTime: string; requestedAt: string };

function storage(): Storage | null {
  try {
    return window.sessionStorage;
  } catch {
    return null;
  }
}

export function rememberRestoreRequest(request: RestoreRequest): void {
  try {
    storage()?.setItem(KEY, JSON.stringify(request));
  } catch {
    // 存不下就不报告结果。
  }
}

export function pendingRestoreRequest(): RestoreRequest | null {
  try {
    const raw = storage()?.getItem(KEY);
    if (raw == null) return null;
    const value: unknown = JSON.parse(raw);
    if (typeof value !== "object" || value === null) return null;
    const { name, backupTime, requestedAt } = value as Record<string, unknown>;
    return typeof name === "string" && typeof backupTime === "string" && typeof requestedAt === "string" ? { name, backupTime, requestedAt } : null;
  } catch {
    return null;
  }
}

export function forgetRestoreRequest(): void {
  try {
    storage()?.removeItem(KEY);
  } catch {
    // 忽略。
  }
}
