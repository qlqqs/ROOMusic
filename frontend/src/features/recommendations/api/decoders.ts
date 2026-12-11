import { decode as d } from "../../../shared/api";

// 推荐的管理员设置（GET/PUT /api/v1/admin/recommendations/settings）。纯类型与解码器，接口样本测试可以直接导入。
// sonic_available 为 false 时（声音分析没有开启或不可用）不能开启；generated_today 是今天已生成每日推荐的账号数；timezone 是每天 0 点所按的实例时区。
const recommendationSettingsDecoder = d.object({
  daily_mix_enabled: d.boolean(),
  sonic_available: d.boolean(),
  generated_today: d.integer({ min: 0 }),
  timezone: d.string({ min: 1, max: 64 }),
});

export const decodeRecommendationSettings = d.defineDecoder(recommendationSettingsDecoder);
export type RecommendationSettingsDTO = d.Infer<typeof recommendationSettingsDecoder>;
