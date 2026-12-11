import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { AnalysisProgressDTO } from "../features/library/api/decoders";
import type { RecommendationSettingsDTO } from "../features/recommendations/api/decoders";
import { decode as d } from "../shared/api";
import { sampleBody } from "../test/api-samples";
import { deferred } from "../test/deferred";
import { installFakeApi, installFakeSession } from "../test/fake-api";
import { jsonResponse, sampleResponse } from "../test/http";
import { withValue } from "../test/mutate";
import { renderApp } from "../test/render-app";

const path = "/settings/recommendations";
const apiPath = "/api/v1/admin/recommendations/settings";
const analysisPath = "/api/v1/admin/audio-analysis/settings";
const progressPath = "/api/v1/audio-analysis/progress";
const analysisEnabled = "audio-analysis/settings-enabled";
const analysisDisabled = "audio-analysis/settings-disabled";
const analysisPaused = "audio-analysis/settings-enabled-paused";
const runningProgress = "audio-analysis/progress-running-eta";
const pausedProgress = "audio-analysis/progress-paused";
const defaults: RecommendationSettingsDTO = {
  daily_mix_enabled: false,
  sonic_available: true,
  generated_today: 0,
  timezone: "Asia/Shanghai",
};
const decodeToggle = d.defineDecoder(d.object({ daily_mix_enabled: d.boolean() }));
const decodeSonicToggle = d.defineDecoder(d.object({ sonic_enabled: d.boolean() }));

function setup({
  current = "curator",
  overrides = {},
  analysis = analysisEnabled,
}: { current?: "curator" | "listener"; overrides?: Partial<RecommendationSettingsDTO>; analysis?: string } = {}) {
  const api = installFakeApi();
  installFakeSession(api, { current });
  api.on("GET", analysisPath, () => sampleResponse(analysis));
  api.on("GET", progressPath, () => sampleResponse(runningProgress));
  let settings = { ...defaults, ...overrides };
  api.on("GET", apiPath, () => jsonResponse(200, settings));
  api.on("PUT", apiPath, ({ body }) => {
    const request = decodeToggle(body);
    settings = { ...settings, ...request, generated_today: request.daily_mix_enabled ? 3 : 0 };
    return jsonResponse(200, settings);
  });
  return api;
}

const dailyMixSwitch = () => screen.findByRole<HTMLInputElement>("switch", { name: "每日推荐" });
const sonicSwitch = () => screen.findByRole<HTMLInputElement>("switch", { name: "声音分析" });

describe("设置 › 推荐", () => {
  it("管理员的设置导航显示推荐入口，打开后能读到开关", async () => {
    const api = setup();
    renderApp({ path: "/settings/account" });
    const settings = within(await screen.findByRole("navigation", { name: "设置" }));
    const link = settings.getByRole("link", { name: "推荐" });
    expect(link.getAttribute("href")).toBe(path);
    await userEvent.click(link);
    expect(await screen.findByRole("heading", { level: 1, name: "推荐" })).toBeTruthy();
    expect((await sonicSwitch()).checked).toBe(true);
    expect((await dailyMixSwitch()).checked).toBe(false);
    expect(api.requestsTo("GET", analysisPath)).toHaveLength(1);
    expect(api.requestsTo("GET", apiPath)).toHaveLength(1);
  });

  it("成员没有推荐入口，直接访问时提示权限且不发出管理请求", async () => {
    const api = setup({ current: "listener" });
    renderApp({ path });
    expect(await screen.findByRole("heading", { name: "需要管理员权限" })).toBeTruthy();
    const settings = within(screen.getByRole("navigation", { name: "设置" }));
    expect(settings.queryByRole("link", { name: "推荐" })).toBeNull();
    expect(screen.queryByRole("switch", { name: "每日推荐" })).toBeNull();
    expect(screen.queryByRole("switch", { name: "声音分析" })).toBeNull();
    expect(api.requestsTo("GET", analysisPath)).toHaveLength(0);
    expect(api.requestsTo("PUT", analysisPath)).toHaveLength(0);
    expect(api.requestsTo("GET", apiPath)).toHaveLength(0);
    expect(api.requestsTo("PUT", apiPath)).toHaveLength(0);
  });

  it("开启与关闭各提交布尔值，开启后显示今日生成账号数和时区", async () => {
    const api = setup();
    renderApp({ path });
    const toggle = await dailyMixSwitch();
    expect(toggle.checked).toBe(false);
    expect(screen.queryByText("今天已生成")).toBeNull();
    expect(screen.queryByText("更新时间")).toBeNull();

    await userEvent.click(toggle);
    expect(await screen.findByText("3 个账号")).toBeTruthy();
    expect(screen.getByText("今天已生成")).toBeTruthy();
    expect(screen.getByText("更新时间")).toBeTruthy();
    expect(screen.getByText("每天 0 点（Asia/Shanghai）")).toBeTruthy();
    expect(toggle.checked).toBe(true);
    expect(toggle.disabled).toBe(false);

    await userEvent.click(toggle);
    await waitFor(() => {
      expect(toggle.checked).toBe(false);
      expect(toggle.disabled).toBe(false);
      expect(screen.queryByText("今天已生成")).toBeNull();
      expect(screen.queryByText("更新时间")).toBeNull();
    });
    expect(api.requestsTo("PUT", apiPath).map(({ body }) => body)).toEqual([{ daily_mix_enabled: true }, { daily_mix_enabled: false }]);
  });

  it("声音分析不可用时停用开关并用原因替代常规说明", async () => {
    const api = setup({ analysis: analysisDisabled, overrides: { daily_mix_enabled: true, sonic_available: false, generated_today: 3 } });
    renderApp({ path });
    const toggle = await dailyMixSwitch();
    expect(toggle.disabled).toBe(true);
    expect(toggle.checked).toBe(false);
    const description = document.getElementById(toggle.getAttribute("aria-describedby") ?? "");
    expect(description?.textContent).toBe("需要先开启上方的声音分析。");
    expect(screen.queryByText(/对所有账号生效/)).toBeNull();
    expect(screen.queryByText("今天已生成")).toBeNull();
    await userEvent.click(toggle);
    expect(api.requestsTo("PUT", apiPath)).toHaveLength(0);
  });

  it("切换失败时弹出错误并恢复服务器原来的设置", async () => {
    const api = setup();
    api.on("PUT", apiPath, () => jsonResponse(500, { error: { code: "internal_error", message: "保存失败" }, request_id: "recommendation-settings-failed" }));
    renderApp({ path });
    const toggle = await dailyMixSwitch();
    await userEvent.click(toggle);
    const alert = within(await screen.findByRole("alert"));
    expect(alert.getByText("无法更改每日推荐")).toBeTruthy();
    expect(toggle.checked).toBe(false);
    expect(toggle.disabled).toBe(false);
    expect(screen.queryByText("今天已生成")).toBeNull();
    expect(api.requestsTo("PUT", apiPath).map(({ body }) => body)).toEqual([{ daily_mix_enabled: true }]);
  });
});

describe("设置 › 推荐的音频分析", () => {
  it("开启后显示声音分析进度，每次切换都重读每日推荐的可用状态", async () => {
    const api = setup({ analysis: analysisDisabled });
    let sonicEnabled = false;
    api.on("GET", apiPath, () => jsonResponse(200, { ...defaults, sonic_available: sonicEnabled }));
    api.on("GET", progressPath, () => sampleResponse(sonicEnabled ? runningProgress : "audio-analysis/progress"));
    api.on("PUT", analysisPath, ({ body }) => {
      sonicEnabled = decodeSonicToggle(body).sonic_enabled;
      return sampleResponse(sonicEnabled ? analysisEnabled : analysisDisabled);
    });
    renderApp({ path });

    const sonic = await sonicSwitch();
    const dailyMix = await dailyMixSwitch();
    expect(sonic.checked).toBe(false);
    expect(sonic.disabled).toBe(false);
    expect(dailyMix.disabled).toBe(true);
    expect(screen.queryByText("进度", { exact: true })).toBeNull();

    await userEvent.click(sonic);
    expect(await screen.findByText("进度", { exact: true })).toBeTruthy();
    expect(await screen.findByText(/^已分析 9 \/ 12 首，75%/)).toBeTruthy();
    await waitFor(() => expect(dailyMix.disabled).toBe(false));
    expect(sonic.checked).toBe(true);
    expect(api.requestsTo("GET", apiPath)).toHaveLength(2);

    await userEvent.click(sonic);
    await waitFor(() => {
      expect(sonic.checked).toBe(false);
      expect(dailyMix.disabled).toBe(true);
    });
    expect(screen.queryByText("进度", { exact: true })).toBeNull();
    expect(api.requestsTo("GET", apiPath)).toHaveLength(3);
    expect(api.requestsTo("PUT", analysisPath).map(({ body }) => body)).toEqual([{ sonic_enabled: true }, { sonic_enabled: false }]);
  });

  it.each([
    ["deployment_off", "当前实例设置了 ROOMUSIC_SONIC_ANALYSIS=off，无法开启。"],
    ["unavailable", "声音分析组件不可用，无法开启。"],
  ])("%s 时停用声音分析开关并显示原因", async (status, description) => {
    const api = setup({ analysis: `audio-analysis/settings-${status}`, overrides: { sonic_available: false } });
    renderApp({ path });
    const sonic = await screen.findByRole<HTMLInputElement>("switch", { name: "声音分析", description });
    expect(sonic.checked).toBe(false);
    expect(sonic.disabled).toBe(true);
    expect(screen.queryByText("进度", { exact: true })).toBeNull();
    await userEvent.click(sonic);
    expect(api.requestsTo("PUT", analysisPath)).toHaveLength(0);
  });

  it("声音分析设置保存失败时弹出提示并恢复服务器上的关闭状态", async () => {
    const api = setup({ analysis: analysisDisabled, overrides: { sonic_available: false } });
    const save = deferred<Response>();
    api.on("GET", progressPath, () => sampleResponse("audio-analysis/progress"));
    api.on("PUT", analysisPath, () => save.promise);
    renderApp({ path });

    const sonic = await sonicSwitch();
    await userEvent.click(sonic);
    await waitFor(() => {
      expect(sonic.checked).toBe(true);
      expect(sonic.disabled).toBe(true);
    });
    save.resolve(jsonResponse(500, { error: { code: "internal_error", message: "保存失败" }, request_id: "analysis-settings-failed" }));

    const alert = within(await screen.findByRole("alert"));
    expect(alert.getByText("无法更改音频分析设置")).toBeTruthy();
    expect(sonic.checked).toBe(false);
    expect(sonic.disabled).toBe(false);
    expect(screen.queryByText("进度", { exact: true })).toBeNull();
    expect(api.requestsTo("PUT", analysisPath).map(({ body }) => body)).toEqual([{ sonic_enabled: true }]);
  });

  it.each([
    [59 * 60, "59 分钟"],
    [60 * 60, "1 小时"],
    [47 * 3600, "47 小时"],
    [48 * 3600, "2 天"],
    [60 * 3600, "3 天"],
  ])("剩余 %i 秒时显示预计还需约 %s", async (seconds, duration) => {
    const api = setup();
    const progress = withValue(sampleBody(runningProgress), ["sonic", "remaining_seconds"], seconds);
    api.on("GET", progressPath, () => jsonResponse(200, progress));
    renderApp({ path });

    const value = await screen.findByText(/^已分析 9 \/ 12 首，75%/);
    expect(value.textContent).toContain(`预计还需约 ${duration}`);
  });

  it("剩余时间为空时只显示分析计数、百分比和失败首数", async () => {
    const api = setup();
    const progress = withValue(sampleBody(runningProgress), ["sonic", "remaining_seconds"], null);
    api.on("GET", progressPath, () => jsonResponse(200, progress));
    renderApp({ path });

    const value = await screen.findByText(/^已分析 9 \/ 12 首，75%/);
    expect(value.textContent).toBe("已分析 9 / 12 首，75%，1 首无法分析");
  });

  it("进行中点击暂停发送 sonic_paused:true，进度显示已暂停", async () => {
    const api = setup();
    api.on("PUT", analysisPath, () => {
      api.on("GET", progressPath, () => sampleResponse(pausedProgress));
      return sampleResponse(analysisPaused);
    });
    renderApp({ path });

    await userEvent.click(await screen.findByRole("button", { name: "暂停声音分析" }));
    expect(await screen.findByText("已暂停，已分析 1 / 2 首")).toBeTruthy();
    expect(await screen.findByRole("button", { name: "继续声音分析" })).toBeTruthy();
    expect(api.requestsTo("PUT", analysisPath).map(({ body }) => body)).toEqual([{ sonic_paused: true }]);
  });

  it("暂停时点击继续发送 sonic_paused:false，恢复进度和预计剩余时间", async () => {
    const api = setup({ analysis: analysisPaused });
    api.on("GET", progressPath, () => sampleResponse(pausedProgress));
    api.on("PUT", analysisPath, () => {
      api.on("GET", progressPath, () => sampleResponse(runningProgress));
      return sampleResponse(analysisEnabled);
    });
    renderApp({ path });

    expect(await screen.findByText("已暂停，已分析 1 / 2 首")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "继续声音分析" }));
    expect(await screen.findByText(/^已分析 9 \/ 12 首，75%，预计还需约 4 分钟/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "暂停声音分析" })).toBeTruthy();
    expect(api.requestsTo("PUT", analysisPath).map(({ body }) => body)).toEqual([{ sonic_paused: false }]);
  });

  it.each([
    { label: "未暂停", analysis: analysisEnabled, sonicState: "idle" },
    { label: "已暂停", analysis: analysisPaused, sonicState: "paused" },
  ] as const)("全部完成只显示已完成并隐藏操作（$label）", async ({ analysis, sonicState }) => {
    const api = setup({ analysis });
    const progress: AnalysisProgressDTO = {
      total: 12,
      analyzed: 12,
      failed: 0,
      state: "idle",
      sonic: { total: 12, analyzed: 12, failed: 0, state: sonicState, remaining_seconds: null },
    };
    api.on("GET", progressPath, () => jsonResponse(200, progress));
    renderApp({ path });

    expect(await screen.findByText("已完成", { exact: true })).toBeTruthy();
    expect(screen.queryByText(/已暂停/)).toBeNull();
    expect(screen.queryByRole("button", { name: /^(暂停|继续)声音分析$/ })).toBeNull();
  });

  it("声音分析关闭时仍可选择 1–16 个线程，改为 4 时只提交 workers", async () => {
    const api = setup({ analysis: analysisDisabled, overrides: { sonic_available: false } });
    api.on("PUT", analysisPath, () => sampleResponse("audio-analysis/settings-from-env"));
    renderApp({ path });

    const threads = await screen.findByRole<HTMLSelectElement>("combobox", { name: "线程数", description: /响度分析也使用这个线程数/ });
    expect(threads.value).toBe("3");
    expect(threads.disabled).toBe(false);
    expect(within(threads).getAllByRole("option").map((option) => option.textContent)).toEqual(
      Array.from({ length: 16 }, (_, index) => String(index + 1)),
    );
    await userEvent.selectOptions(threads, "4");
    expect(api.requestsTo("PUT", analysisPath).map(({ body }) => body)).toEqual([{ workers: 4 }]);
    expect(threads.value).toBe("4");
  });

  it("响度分析不可用时停用线程数并显示原因", async () => {
    const api = setup({ analysis: analysisDisabled, overrides: { sonic_available: false } });
    const settings = withValue(sampleBody(analysisDisabled), ["loudness_available"], false);
    api.on("GET", analysisPath, () => jsonResponse(200, settings));
    renderApp({ path });

    const threads = await screen.findByRole<HTMLSelectElement>("combobox", { name: "线程数", description: "音频分析不可用，无法调整。" });
    expect(threads.disabled).toBe(true);
    await userEvent.selectOptions(threads, "4");
    expect(threads.value).toBe("3");
    expect(api.requestsTo("PUT", analysisPath)).toHaveLength(0);
  });
});
