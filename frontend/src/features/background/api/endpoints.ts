import type { ApiResponse } from "../../../shared/api";
import { apiRequest } from "../../../shared/api";
import { type BackgroundQueuesDTO, decodeBackgroundQueues } from "./decoders";

/** 所有后台队列的状态、剩余与预计时间（管理员）。 */
export function fetchBackgroundQueues(signal?: AbortSignal): Promise<ApiResponse<BackgroundQueuesDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/admin/background/queues", signal }, decodeBackgroundQueues);
}
