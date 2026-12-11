import type { ApiResponse } from "../../../shared/api";
import { apiRequest } from "../../../shared/api";
import { decodeRecommendationSettings, type RecommendationSettingsDTO } from "./decoders";

const BASE = "/api/v1/admin/recommendations/settings" as const;

export function fetchRecommendationSettings(signal?: AbortSignal): Promise<ApiResponse<RecommendationSettingsDTO>> {
  return apiRequest({ method: "GET", path: BASE, signal }, decodeRecommendationSettings);
}

/** 开关每日推荐；声音分析没有开启或不可用时开启返回 409。返回改后的设置。 */
export function setDailyMixEnabled(enabled: boolean): Promise<ApiResponse<RecommendationSettingsDTO>> {
  return apiRequest({ method: "PUT", path: BASE, body: { daily_mix_enabled: enabled } }, decodeRecommendationSettings);
}
