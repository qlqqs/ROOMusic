import { describe, expect, it } from "vitest";
import { formatUpcomingTime } from "../../../shared/lib/time";
import type { BackgroundQueueDTO } from "../api/decoders";
import { queueStateText } from "./background-queues-section";

const cases = [
  ["release", "running", null, "进行中"],
  ["release", "done", null, "已完成"],
  ["artist_web", "idle", null, "未运行"],
  ["release", "disabled", "curation_off", "自动整理未开启"],
  ["correction", "disabled", "layer_off", "已关闭"],
  ["sonic", "disabled", "sonic_off", "已关闭"],
  ["loudness", "disabled", "loudness_off", "已关闭"],
  ["loudness", "disabled", "loudness_playback", "只分析要播放的曲目"],
  ["lyrics", "disabled", "source_off", "来源未开启"],
  ["sonic", "disabled", "source_off", "不可用"],
  ["loudness", "disabled", "source_off", "不可用"],
  ["fingerprint", "disabled", "key_missing", "缺少密钥"],
  ["local", "stopped", "enabler_unavailable", "已停止"],
  ["local", "unconfigured", "model_missing", "未配置模型"],
  ["release", "paused", "curation_paused", "随自动整理暂停"],
  ["judgement", "paused", "layer_paused", "已暂停"],
  ["sonic", "paused", "sonic_paused", "已暂停"],
  ["local", "paused", "model_paused", "模型已暂停"],
  ["correction", "paused", "daily_limit", "已到每日上限"],
  ["lyrics", "paused", "rate_limited", "来源限流"],
  ["artwork", "paused", "source_unavailable", "无法连接来源"],
  ["lyrics", "paused", "other", "已暂停"],
  ["correction", "auto_paused", "correction_rejections", "已自动暂停"],
  ["release", "waiting", "waiting_for_scan", "等扫描结束"],
  ["fingerprint", "waiting", "waiting_for_identification", "等识别完成"],
  ["release", "waiting", "waiting_for_retry", "等待重试"],
  ["release", "waiting", "other", "等待中"],
] as const satisfies readonly (readonly [BackgroundQueueDTO["id"], BackgroundQueueDTO["state"], BackgroundQueueDTO["reason"], string])[];

describe("队列状态", () => {
  it.each(cases)("%s 的 %s / %s 显示 %s", (id, state, reason, expected) => {
    expect(queueStateText({ id, state, reason, source_name: null, remaining: 1, eta_seconds: null, retry_at: null })).toBe(expected);
  });

  it.each([
    ["rate_limited", "MusicBrainz", "MusicBrainz 限流"],
    ["source_unavailable", "合成唱片档案", "无法连接 合成唱片档案"],
  ] as const)("%s 时写出是哪个来源：%s", (reason, name, expected) => {
    expect(queueStateText({ id: "release", state: "waiting", reason, source_name: name, remaining: 1, eta_seconds: null, retry_at: null })).toBe(expected);
  });

  it("恢复时间附在具体原因后", () => {
    const retryAt = "2026-01-05T08:30:00Z";
    const text = queueStateText({ id: "lyrics", state: "paused", reason: "rate_limited", source_name: "LRCLIB", remaining: 1, eta_seconds: null, retry_at: retryAt });
    expect(text).toBe(`LRCLIB 限流 · ${formatUpcomingTime(retryAt)} 继续`);
  });
});
