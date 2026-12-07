import type { ApiResponse } from "../../../shared/api";
import { apiRequest } from "../../../shared/api";
import { decodeReport, type ReportDTO } from "./decoders";

const reportsPath = "/api/v1/admin/steward/reports";

/** 读取报告（管理员）：卡片据此刷新状态。 */
export function fetchReport(id: string, signal?: AbortSignal): Promise<ApiResponse<ReportDTO>> {
  return apiRequest({ method: "GET", path: `${reportsPath}/${id}`, signal }, decodeReport);
}

/** 记下已在 GitHub 打开（只对程序 bug 报告），重复调用保留第一次的时间。 */
export function markReportOpened(id: string): Promise<ApiResponse<ReportDTO>> {
  return apiRequest({ method: "POST", path: `${reportsPath}/${id}/opened` }, decodeReport);
}

/** 关闭报告（不提交、已处理），重复调用保留第一次的时间。 */
export function closeReport(id: string): Promise<ApiResponse<ReportDTO>> {
  return apiRequest({ method: "POST", path: `${reportsPath}/${id}/close` }, decodeReport);
}
