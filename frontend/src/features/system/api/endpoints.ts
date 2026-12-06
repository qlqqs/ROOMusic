import type { ApiPath, ApiResponse } from "../../../shared/api";
import { apiRequest } from "../../../shared/api";
import {
  decodeBackupCommand,
  decodeBackupDeletions,
  decodeBackupOverview,
  decodeBuildInfo,
  decodeCurationReport,
  decodeDiagnosticsReport,
  decodeNoContent,
  decodeRetentionSave,
  decodeUpdateCheck,
  type BackupCommandDTO,
  type BackupDeletionsDTO,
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

/** 诊断报告（仅管理员）：系统状态、磁盘与最近的脱敏日志，供反馈问题时附上。 */
export function fetchDiagnostics(signal?: AbortSignal): Promise<ApiResponse<DiagnosticsReport>> {
  return apiRequest({ method: "GET", path: "/api/v1/admin/diagnostics", signal }, decodeDiagnosticsReport);
}

/** 专辑整理报告（仅管理员）：组内各版本的整理依据、外部对应与每个文件的原始标签，供反馈整理问题时附上。 */
export function fetchCurationReport(groupId: string, signal?: AbortSignal): Promise<ApiResponse<ReportText>> {
  return apiRequest({ method: "GET", path: `/api/v1/admin/diagnostics/release-groups/${encodeURIComponent(groupId)}`, signal }, decodeCurationReport);
}

export type ClientErrorKind = "error" | "unhandledrejection" | "render";
export type ClientErrorReport = { kind: ClientErrorKind; name: string; message: string; route: string };

/** 上报一次页面报错（任何已登录用户）。页面卸载前也要发出，所以 keepalive。 */
export function postClientError(report: ClientErrorReport): Promise<ApiResponse<null>> {
  return apiRequest({ method: "POST", path: "/api/v1/diagnostics/client-errors", body: report, keepalive: true }, decodeNoContent);
}
