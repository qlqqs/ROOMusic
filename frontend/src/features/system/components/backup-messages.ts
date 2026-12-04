import { messagesFor } from "../../../shared/i18n";
import { systemMessages } from "../messages";

// 备份页共用的文字（中英词条见 ../messages.ts）。立即备份时另一个进程正在备份（409 backup_busy）不是错误，界面用普通提示说这一句，不带重试。
const t = () => messagesFor(systemMessages);

export const backupDeleteMessages = (): Readonly<Record<string, string>> => ({ backup_directory_not_writable: t().dirNotWritableDelete });
export const backupRetentionMessages = (): Readonly<Record<string, string>> => ({ backup_directory_not_writable: t().dirNotWritableSave });
export const selectedCountText = (count: number) => t().selectedCount(count);
export const deleteManyTitle = (count: number) => t().deleteManyTitle(count);
export const deleteManyFailedTitle = (count: number) => t().deleteManyFailedTitle(count);
export const deletedManyAnnouncement = (count: number) => t().deletedMany(count);
export const retentionConfirmText = (count: number) => t().retentionConfirm(count, t().deleteWarning);
export const retentionSavedText = (deleted: number) => t().retentionSaved(deleted);
export const retentionFailedText = (failed: number) => t().retentionFailed(failed);
