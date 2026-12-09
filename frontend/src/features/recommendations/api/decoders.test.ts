import { describe, expect, it } from "vitest";
import { decodeRecommendationSettings, type RecommendationSettingsDTO } from "./decoders";

const settings: RecommendationSettingsDTO = {
  daily_mix_enabled: false,
  sonic_available: true,
  generated_today: 0,
  timezone: "Asia/Shanghai",
};

describe("推荐设置接口解码", () => {
  it("保留有效的开关、声音分析状态、今日生成数和时区", () => {
    const enabled = { ...settings, daily_mix_enabled: true, generated_today: 3 };
    const unavailable = { ...settings, sonic_available: false };
    for (const body of [settings, enabled, unavailable]) {
      expect(decodeRecommendationSettings(body)).toEqual(body);
    }
  });

  it.each([
    { field: "daily_mix_enabled", value: "false" },
    { field: "sonic_available", value: 1 },
    { field: "generated_today", value: -1 },
    { field: "generated_today", value: 1.5 },
    { field: "generated_today", value: "3" },
    { field: "timezone", value: 480 },
    { field: "timezone", value: "" },
    { field: "timezone", value: "X".repeat(65) },
  ])("拒绝字段 $field 的无效值 $value", ({ field, value }) => {
    expect(() => decodeRecommendationSettings({ ...settings, [field]: value })).toThrow(`$.${field}`);
  });

  it.each(["daily_mix_enabled", "sonic_available", "generated_today", "timezone"] as const)("拒绝缺少字段 %s", (field) => {
    const { [field]: _, ...incomplete } = settings;
    expect(() => decodeRecommendationSettings(incomplete)).toThrow(`$.${field}`);
  });
});
