import type { ApiPath, ApiResponse } from "../../../shared/api";
import { apiRequest, apiUpload, isApiError } from "../../../shared/api";
import {
  decodeBackupCommand,
  decodeBackupDeletions,
  decodeBackupFile,
  decodeBackupUpload,
  decodeRestorePreview,
  decodeRestoreRequested,
  decodeBackupOverview,
  decodeBuildInfo,
  decodeCurationReport,
  decodeDiagnosticsReport,
  decodeRetentionSave,
  decodeUpdateCheck,
  type BackupCommandDTO,
  type BackupDeletionsDTO,
  type BackupFileDTO,
  type BackupUploadDTO,
  type RestorePreviewDTO,
  type RestoreRequestedDTO,
  type BackupOverviewDTO,
  type BackupRetentionDTO,
  type BuildInfoDTO,
  type DiagnosticsReport,
  type ReportText,
  type RetentionSaveDTO,
  type UpdateCheckDTO,
} from "./decoders";

/** 备份状态与最近的备份文件（仅管理员）。 */
export function fetchBackupOverview(signal?: AbortSignal): Promise<ApiResponse<BackupOverviewDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/system/backups", signal }, decodeBackupOverview);
}

/** 立即备份：202 表示开始了一份，200 表示已有备份在进行。没有请求体与幂等键，重复点击得到同一份进行中的备份。 */
export function startBackup(): Promise<ApiResponse<BackupCommandDTO>> {
  return apiRequest({ method: "POST", path: "/api/v1/system/backups" }, decodeBackupCommand);
}

/** 当前运行的版本（仅管理员）。 */
export function fetchBuildInfo(signal?: AbortSignal): Promise<ApiResponse<BuildInfoDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/system/version", signal }, decodeBuildInfo);
}

/** 检查新版本的开关与上次结果（仅管理员）。 */
export function fetchUpdateCheck(signal?: AbortSignal): Promise<ApiResponse<UpdateCheckDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/admin/update-check", signal }, decodeUpdateCheck);
}

/** 打开或关闭检查新版本；部署配置关闭时 409 update_check_forced_off。 */
export function setUpdateCheckEnabled(enabled: boolean): Promise<ApiResponse<UpdateCheckDTO>> {
  return apiRequest({ method: "PUT", path: "/api/v1/admin/update-check", body: { enabled } }, decodeUpdateCheck);
}

/** 下载一份备份的直链：不经过 apiRequest，它不是 JSON；同源请求带着会话 Cookie。 */
export function backupDownloadPath(name: string): ApiPath {
  return `/api/v1/system/backups/${encodeURIComponent(name)}`;
}

/** 删除一份备份：成功返回删除后的状态与列表（与读取同形）；已经不在是 404 backup_not_found。路径与下载相同。 */
export function deleteBackup(name: string): Promise<ApiResponse<BackupOverviewDTO>> {
  return apiRequest({ method: "DELETE", path: backupDownloadPath(name) }, decodeBackupOverview);
}

/** 一次删除多份：部分失败也是 200，结果按名单分好；响应带删除后的状态与列表。 */
export function deleteBackups(names: readonly string[]): Promise<ApiResponse<BackupDeletionsDTO>> {
  return apiRequest({ method: "POST", path: "/api/v1/system/backups/deletions", body: { names } }, decodeBackupDeletions);
}

/** 保存自动清理的规则。confirm 为 false 时，只要会删除文件，服务器就什么都不改并回答将删除几份；为 true 时保存并立即清理。 */
export function saveRetention(rule: BackupRetentionDTO, confirm: boolean): Promise<ApiResponse<RetentionSaveDTO>> {
  return apiRequest(
    { method: "PUT", path: "/api/v1/system/backups/retention", body: { keep_days: rule.keep_days, keep_count: rule.keep_count, confirm } },
    decodeRetentionSave,
  );
}

/** 恢复前的检查：读备份文件里的创建时间与迁移版本，并说明网页上能不能恢复。不改动任何东西。 */
export function fetchRestorePreview(name: string, signal?: AbortSignal): Promise<ApiResponse<RestorePreviewDTO>> {
  return apiRequest({ method: "GET", path: `${backupDownloadPath(name)}/restore`, signal }, decodeRestorePreview);
}

/** 发起恢复：202 后应用停止服务、恢复数据库并重新启动。已有一次等待中的恢复是 409 restore_pending。 */
export function requestRestore(name: string): Promise<ApiResponse<RestoreRequestedDTO>> {
  return apiRequest({ method: "POST", path: `${backupDownloadPath(name)}/restore` }, decodeRestoreRequested);
}

const uploadsPath = "/api/v1/system/backups/uploads";

/** 开始上传一份备份：先声明大小，服务器检查剩余空间，返回会话与每块上限。同一时间只有一个上传，已有时 409 backup_upload_busy。 */
export function createBackupUpload(sizeBytes: number): Promise<ApiResponse<BackupUploadDTO>> {
  return apiRequest({ method: "POST", path: uploadsPath, body: { size_bytes: sizeBytes } }, decodeBackupUpload);
}

/** 上传一块：offset 必须等于服务器已收到的字节数。onProgress 是这一块已发出的比例。 */
export function putBackupUploadChunk(id: string, offset: number, chunk: Blob, signal: AbortSignal, onProgress: (fraction: number) => void): Promise<ApiResponse<null>> {
  return apiUpload({ method: "PUT", path: `${uploadsPath}/${encodeURIComponent(id)}?offset=${offset}`, form: chunk, signal, onProgress }, () => null);
}

/** 收全后校验并放进备份列表；不是可用的备份时 422 invalid_backup，服务器已删掉临时文件。 */
export function completeBackupUpload(id: string): Promise<ApiResponse<BackupFileDTO>> {
  return apiRequest({ method: "POST", path: `${uploadsPath}/${encodeURIComponent(id)}/complete` }, decodeBackupFile);
}

/**
 * 恢复等待页在应用就绪后用：概览里这次恢复已有结果，或者会话已不在（数据库换成了备份里的样子），都说明重启已经完成。
 * 不触发登出；其他失败按未完成处理，下一轮再问。
 */
export async function restoreSettled(requestedAt: string, signal: AbortSignal): Promise<boolean> {
  try {
    const { data } = await apiRequest({ method: "GET", path: "/api/v1/system/backups", signal, session: "none" }, decodeBackupOverview);
    const last = data.last_restore;
    return last !== null && last.finished_at !== null && Date.parse(last.requested_at) === Date.parse(requestedAt);
  } catch (error) {
    return isApiError(error) && error.failure.kind === "http" && error.failure.status === 401;
  }
}

/** 取消上传，服务器删掉已收到的部分。 */
export function cancelBackupUpload(id: string): Promise<ApiResponse<null>> {
  return apiRequest({ method: "DELETE", path: `${uploadsPath}/${encodeURIComponent(id)}` }, () => null);
}

/** 诊断报告（仅管理员）：系统状态、磁盘与最近的脱敏日志，供反馈问题时附上。 */
export function fetchDiagnostics(signal?: AbortSignal): Promise<ApiResponse<DiagnosticsReport>> {
  return apiRequest({ method: "GET", path: "/api/v1/admin/diagnostics", signal }, decodeDiagnosticsReport);
}

/** 专辑整理报告（仅管理员）：组内各版本的整理依据、外部对应与每个文件的原始标签，供反馈整理问题时附上。 */
export function fetchCurationReport(groupId: string, signal?: AbortSignal): Promise<ApiResponse<ReportText>> {
  return apiRequest({ method: "GET", path: `/api/v1/admin/diagnostics/release-groups/${encodeURIComponent(groupId)}`, signal }, decodeCurationReport);
}
