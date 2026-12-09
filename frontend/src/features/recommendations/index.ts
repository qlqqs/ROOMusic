// recommendations 的公开入口：管理员的推荐设置页（每日推荐开关）。每日推荐本身的展示属于 personal。
export { RecommendationSettings } from "./components/recommendation-settings";
export { decodeRecommendationSettings, type RecommendationSettingsDTO } from "./api/decoders";
