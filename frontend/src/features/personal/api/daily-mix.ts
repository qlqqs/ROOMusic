import type { ApiResponse } from "../../../shared/api";
import { apiRequest } from "../../../shared/api";
import { decodeDailyMix, type DailyMixResponseDTO } from "./decoders";

const dailyMixPath = "/api/v1/me/daily-mix";

/** 本人当天的每日推荐；当天还没生成时服务端当场生成。没开或不够时 daily_mix 为 null。 */
export function fetchDailyMix(signal?: AbortSignal): Promise<ApiResponse<DailyMixResponseDTO>> {
  return apiRequest({ method: "GET", path: dailyMixPath, signal }, decodeDailyMix);
}

/** 换一批：当天重新生成一份，之前出现过的歌不再选。管理员已关闭时是 409。 */
export function refreshDailyMix(): Promise<ApiResponse<DailyMixResponseDTO>> {
  return apiRequest({ method: "POST", path: `${dailyMixPath}/refresh` }, decodeDailyMix);
}
