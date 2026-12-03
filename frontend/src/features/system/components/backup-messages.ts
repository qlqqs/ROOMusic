// 立即备份时另一个进程正在备份（409 backup_busy）：这不是错误，界面用普通提示说这一句，不带重试。

export const BACKUP_BUSY_MESSAGE = "另一个备份正在进行，请稍后重试。";

/** 删除确认框的正文：单份与多份共用这一句。 */
export const BACKUP_DELETE_WARNING = "删除后无法恢复。";

export const BACKUP_DELETE_MESSAGES: Readonly<Record<string, string>> = { backup_directory_not_writable: "无法写入备份目录，未删除。" };
export const BACKUP_RETENTION_MESSAGES: Readonly<Record<string, string>> = { backup_directory_not_writable: "无法写入备份目录，未保存。" };

export const retentionDaysError = "请输入 1 到 3650 之间的整数。";
export const retentionCountError = "请输入 1 到 1000 之间的整数。";
export const RETENTION_UNREADABLE_MESSAGE = "无法加载当前设置。";

export const selectedCountText = (count: number) => `已选 ${count} 个`;
export const deleteManyTitle = (count: number) => `删除 ${count} 份备份？`;
export const deleteManyFailedTitle = (count: number) => `有 ${count} 份无法删除`;
export const deletedManyAnnouncement = (count: number) => `已删除 ${count} 份`;
export const retentionConfirmText = (count: number) => `将删除 ${count} 份旧备份。${BACKUP_DELETE_WARNING}`;
export const retentionSavedText = (deleted: number) => (deleted > 0 ? `已保存，并删除了 ${deleted} 份旧备份` : "已保存");
export const retentionFailedText = (failed: number) => `有 ${failed} 份旧备份无法删除。`;
