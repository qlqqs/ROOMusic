import { apiRequest, type ApiResponse } from "../../../shared/api";
import { decodeTagLatest, decodeTagReleasePreview, decodeTagReleaseState, decodeTagRun, decodeTagSummary, type TagLatestDTO, type TagReleasePreviewDTO, type TagReleaseStateDTO, type TagSummaryDTO } from "./decoders";

const base = "/api/v1/admin/tag-writeback";

/** 写入请求的范围：单张、多张、全库、目录、专辑列表的筛选；按一次写入恢复用 run。 */
export type TagScope =
  | { type: "release"; release_id: string }
  | { type: "library" }
  | { type: "root"; root_id: string }
  | { type: "filter"; q?: string; attention?: "required" }
  | { type: "run"; run_id: string };

export function fetchTagReleasePreview(releaseId: string, signal?: AbortSignal): Promise<ApiResponse<TagReleasePreviewDTO>> {
  return apiRequest({ method: "GET", path: `${base}/releases/${encodeURIComponent(releaseId)}`, signal }, decodeTagReleasePreview);
}

export function fetchTagReleaseState(releaseId: string, signal?: AbortSignal): Promise<ApiResponse<TagReleaseStateDTO>> {
  return apiRequest({ method: "GET", path: `${base}/releases/${encodeURIComponent(releaseId)}/state`, signal }, decodeTagReleaseState);
}

/** 范围汇总只读数据库，不读文件；整库也在两秒内返回。 */
export function fetchTagSummary(scope: TagScope, signal?: AbortSignal): Promise<ApiResponse<TagSummaryDTO>> {
  return apiRequest({ method: "POST", path: `${base}/summary`, body: { scope }, signal }, decodeTagSummary);
}

/** 开始一次写入或恢复；同一个 requestKey 重发得到同一次运行。已有一次在跑时返回 409 tag_writeback_running。 */
export function startTagRun(kind: "write" | "restore", scope: TagScope, requestKey: string) {
  return apiRequest({ method: "POST", path: `${base}/runs`, body: { kind, scope, request_key: requestKey } }, decodeTagRun);
}

export function fetchTagRun(runId: string, signal?: AbortSignal) {
  return apiRequest({ method: "GET", path: `${base}/runs/${encodeURIComponent(runId)}`, signal }, decodeTagRun);
}

export function fetchTagLatest(signal?: AbortSignal): Promise<ApiResponse<TagLatestDTO>> {
  return apiRequest({ method: "GET", path: `${base}/runs/latest`, signal }, decodeTagLatest);
}

/** 停止：已经写入的文件保留，可以整批恢复。 */
export function cancelTagRun(runId: string) {
  return apiRequest({ method: "POST", path: `${base}/runs/${encodeURIComponent(runId)}/cancel` }, decodeTagRun);
}
