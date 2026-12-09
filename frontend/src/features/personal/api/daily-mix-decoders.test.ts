import { describe, expect, it } from "vitest";
import { dailyMixOf, dailyMixTracks } from "../../../test/daily-mix-data";
import { decodeDailyMix } from "./decoders";

const tracks = dailyMixTracks(1, 12);
const mix = dailyMixOf(tracks);

describe("每日推荐接口解码", () => {
  it("接受日期 YYYY-MM-DD、完整预览和缺省推荐", () => {
    expect(decodeDailyMix({ daily_mix: mix })).toEqual({ daily_mix: mix });
    expect(decodeDailyMix({ daily_mix: null })).toEqual({ daily_mix: null });
  });

  it.each(["2026-12-9", "2026/12/09", "2026-12-09T00:00:00Z"])("拒绝日期格式 %s", (date) => {
    expect(() => decodeDailyMix({ daily_mix: { ...mix, date } })).toThrow("$.daily_mix.date");
  });

  it.each(["2026-02-30", "2026-13-01"])("拒绝不存在的日历日期 %s", (date) => {
    expect(() => decodeDailyMix({ daily_mix: { ...mix, date } })).toThrow("date 不是存在的日期");
  });

  it("接受闰年的 2 月 29 日", () => {
    const body = { daily_mix: { ...mix, date: "2028-02-29" } };
    expect(decodeDailyMix(body)).toEqual(body);
  });

  it("预览长于曲目总数时拒绝整个响应", () => {
    expect(() => decodeDailyMix({ daily_mix: { ...mix, track_count: 9 } })).toThrow("preview 多于 track_count");
  });

  it("预览曲目 ID 重复时拒绝整个响应", () => {
    const [first, ...rest] = mix.preview;
    if (first === undefined) throw new Error("缺少预览曲目");
    const preview = [first, { ...first, track_id: first.track_id.toUpperCase() }, ...rest.slice(1)];
    expect(() => decodeDailyMix({ daily_mix: { ...mix, preview } })).toThrow("preview 有重复的 ID");
  });

  it("少听曲目 ID 重复时拒绝整个响应", () => {
    const [first, ...rest] = mix.fresh_track_ids;
    if (first === undefined) throw new Error("缺少少听曲目");
    const fresh_track_ids = [first, first.toUpperCase(), ...rest];
    expect(() => decodeDailyMix({ daily_mix: { ...mix, fresh_track_ids } })).toThrow("fresh_track_ids 有重复的 ID");
  });
});
