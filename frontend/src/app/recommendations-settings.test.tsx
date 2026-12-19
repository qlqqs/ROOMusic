import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { decodeBackgroundQueues, type BackgroundQueueDTO } from "../features/background/api/decoders";
import queueStyles from "../features/background/components/background-queues-section.module.css";
import { enableCuration } from "../test/curation-data";
import { installCurationApi } from "../test/fake-curation";
import type { RecommendationSettingsDTO } from "../features/recommendations/api/decoders";
import { decode as d } from "../shared/api";
import { sampleBody } from "../test/api-samples";
import { deferred } from "../test/deferred";
import { installFakeApi, installFakeSession } from "../test/fake-api";
import { jsonResponse, sampleResponse } from "../test/http";
import { withValue } from "../test/mutate";
import { renderApp } from "../test/render-app";

const path = "/settings/background";
const apiPath = "/api/v1/admin/recommendations/settings";
const analysisPath = "/api/v1/admin/audio-analysis/settings";
const progressPath = "/api/v1/audio-analysis/progress";
const analysisEnabled = "audio-analysis/settings-enabled";
const analysisDisabled = "audio-analysis/settings-disabled";
const analysisPaused = "audio-analysis/settings-enabled-paused";
const queuesPath = "/api/v1/admin/background/queues";
const curationPath = "/api/v1/admin/curation/settings";
const defaults: RecommendationSettingsDTO = {
  daily_mix_enabled: false,
  sonic_available: true,
  generated_today: 0,
  timezone: "Asia/Shanghai",
};
const decodeToggle = d.defineDecoder(d.object({ daily_mix_enabled: d.boolean() }));
const decodeSonicToggle = d.defineDecoder(d.object({ sonic_enabled: d.boolean() }));
const decodeSonicPause = d.defineDecoder(d.object({ sonic_paused: d.boolean() }));

function setup({
  current = "curator",
  overrides = {},
  analysis = analysisEnabled,
}: { current?: "curator" | "listener"; overrides?: Partial<RecommendationSettingsDTO>; analysis?: string } = {}) {
  const api = installFakeApi();
  installFakeSession(api, { current });
  api.on("GET", analysisPath, () => sampleResponse(analysis));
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

describe("设置 › 后台处理", () => {
  it("管理员的设置导航显示后台处理入口，打开后能读到开关", async () => {
    const api = setup();
    renderApp({ path: "/settings/account" });
    const settings = within(await screen.findByRole("navigation", { name: "设置" }));
    const link = settings.getByRole("link", { name: "后台处理" });
    expect(link.getAttribute("href")).toBe(path);
    await userEvent.click(link);
    expect(await screen.findByRole("heading", { level: 1, name: "后台处理" })).toBeTruthy();
    expect((await sonicSwitch()).checked).toBe(true);
    expect((await dailyMixSwitch()).checked).toBe(false);
    expect(api.requestsTo("GET", analysisPath)).toHaveLength(1);
    expect(api.requestsTo("GET", apiPath)).toHaveLength(1);
  });

  it("成员没有后台处理入口，直接访问时提示权限且不发出管理请求", async () => {
    const api = setup({ current: "listener" });
    renderApp({ path });
    expect(await screen.findByRole("heading", { name: "需要管理员权限" })).toBeTruthy();
    const settings = within(screen.getByRole("navigation", { name: "设置" }));
    expect(settings.queryByRole("link", { name: "后台处理" })).toBeNull();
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
    expect(screen.getByText(/关闭后会删除所有人的每日推荐歌单/)).toBeTruthy();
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

const audioGroup = async () => within(await screen.findByRole("region", { name: "音频分析" }));
const queueTable = async () => within(await screen.findByRole("table", { name: "后台队列的状态、剩余与预计时间" }));
const sonicRow = async () => within(await (await queueTable()).findByRole("row", { name: /^声音分析 / }));

function setQueue(api: ReturnType<typeof setup>, patch: Partial<BackgroundQueueDTO>) {
  const queues = decodeBackgroundQueues(sampleBody("background/queues-running"));
  api.on("GET", queuesPath, () => jsonResponse(200, {
    items: queues.items.map((item) => item.id === "sonic" ? { ...item, ...patch } : item),
  }));
}

describe("设置 › 后台处理的音频分析", () => {
  it.each([
    [analysisEnabled, "全库", /分析曲库中的所有曲目/],
    ["audio-analysis/settings-loudness-off", "关闭", /已有的分析结果继续使用/],
  ] as const)("从 %s 显示当前响度分析挡位和说明", async (analysis, selected, description) => {
    setup({ analysis });
    renderApp({ path });

    const audio = await audioGroup();
    const modes = within(audio.getByRole("radiogroup", { name: "响度分析", description }));
    expect(modes.getAllByRole("radio")).toHaveLength(3);
    for (const name of ["全库", "播放时", "关闭"]) {
      expect(modes.getByRole("radio", { name, checked: name === selected })).toBeTruthy();
    }
  });

  it("选择播放时只提交响度挡位，并更新所选项和说明", async () => {
    const api = setup();
    const settings = withValue(sampleBody(analysisEnabled), ["loudness_mode"], "playback");
    api.on("PUT", analysisPath, () => jsonResponse(200, settings));
    renderApp({ path });

    const audio = await audioGroup();
    const modes = within(audio.getByRole("radiogroup", { name: "响度分析", description: /分析曲库中的所有曲目/ }));
    await userEvent.click(modes.getByRole("radio", { name: "播放时" }));

    const saved = await audio.findByRole("radiogroup", { name: "响度分析", description: /只分析即将播放的曲目.*Subsonic/ });
    await waitFor(() => {
      expect(within(saved).getByRole("radio", { name: "播放时", checked: true })).toHaveProperty("disabled", false);
    });
    expect(api.requestsTo("PUT", analysisPath).map(({ body }) => body)).toEqual([{ loudness_mode: "playback" }]);
  });

  it("响度分析不可用时停用三个挡位并显示原因", async () => {
    const api = setup();
    const settings = withValue(sampleBody(analysisEnabled), ["loudness_available"], false);
    api.on("GET", analysisPath, () => jsonResponse(200, settings));
    renderApp({ path });

    const audio = await audioGroup();
    const modes = within(audio.getByRole("radiogroup", { name: "响度分析", description: "音频分析不可用，无法调整。" }));
    for (const name of ["全库", "播放时", "关闭"]) {
      expect(modes.getByRole("radio", { name })).toHaveProperty("disabled", true);
    }
    await userEvent.click(modes.getByRole("radio", { name: "播放时" }));
    expect(modes.getByRole("radio", { name: "全库", checked: true })).toBeTruthy();
    expect(api.requestsTo("PUT", analysisPath)).toHaveLength(0);
  });

  it("开关声音分析会重读队列及每日推荐的可用状态", async () => {
    const api = setup({ analysis: analysisDisabled });
    let sonicEnabled = false;
    api.on("GET", apiPath, () => jsonResponse(200, { ...defaults, sonic_available: sonicEnabled }));
    setQueue(api, { state: "disabled", reason: "sonic_off" });
    api.on("PUT", analysisPath, ({ body }) => {
      sonicEnabled = decodeSonicToggle(body).sonic_enabled;
      setQueue(api, sonicEnabled ? { state: "running", reason: null, remaining: 3, eta_seconds: 240 } : { state: "disabled", reason: "sonic_off" });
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
    expect(await (await sonicRow()).findByRole("cell", { name: "3 首" })).toBeTruthy();
    expect((await audioGroup()).queryByText("进度", { exact: true })).toBeNull();
    await waitFor(() => expect(dailyMix.disabled).toBe(false));
    expect(sonic.checked).toBe(true);
    expect(api.requestsTo("GET", apiPath)).toHaveLength(2);

    await userEvent.click(sonic);
    await waitFor(() => {
      expect(sonic.checked).toBe(false);
      expect(dailyMix.disabled).toBe(true);
    });
    expect(screen.queryByText("进度", { exact: true })).toBeNull();
    expect(await (await sonicRow()).findByRole("cell", { name: "已关闭" })).toBeTruthy();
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
    [59, "不到 1 分钟"],
    [59 * 60, "约 59 分钟"],
    [60 * 60, "约 1 小时"],
    [47 * 3600, "约 47 小时"],
    [48 * 3600, "约 2 天"],
    [60 * 3600, "约 3 天"],
    [null, ""],
  ] as const)("声音分析剩余 %s 秒时，队列表的预计显示 %s", async (seconds, expected) => {
    const api = setup();
    setQueue(api, { state: "running", reason: null, remaining: 3, eta_seconds: seconds });
    renderApp({ path });
    expect((await sonicRow()).getAllByRole("cell").map((cell) => cell.textContent)).toEqual(["进行中", "3 首", expected]);
  });

  it.each([
    [analysisEnabled, "暂停声音分析", "继续声音分析", true, "已暂停"],
    [analysisPaused, "继续声音分析", "暂停声音分析", false, "进行中"],
  ] as const)("声音分析开关旁的按钮发出暂停或继续请求（%s）", async (analysis, before, after, paused, stateText) => {
    const api = setup({ analysis });
    api.on("PUT", analysisPath, () => {
      setQueue(api, paused ? { state: "paused", reason: "sonic_paused", remaining: 1 } : { state: "running", reason: null, remaining: 1 });
      return sampleResponse(paused ? analysisPaused : analysisEnabled);
    });
    renderApp({ path });

    const toggle = await sonicSwitch();
    const button = (await audioGroup()).getByRole("button", { name: before });
    expect(button.parentElement).toBe(toggle.parentElement);
    expect(button.compareDocumentPosition(toggle) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await userEvent.click(button);
    expect(await (await audioGroup()).findByRole("button", { name: after })).toBeTruthy();
    expect(await (await sonicRow()).findByRole("cell", { name: stateText })).toBeTruthy();
    expect((await audioGroup()).queryByText("进度", { exact: true })).toBeNull();
    expect(api.requestsTo("GET", progressPath)).toHaveLength(0);
    expect(api.requestsTo("PUT", analysisPath).map(({ body }) => body)).toEqual([{ sonic_paused: paused }]);
  });

  it("声音分析关闭时仍可选择 1–16 个线程，改为 4 时只提交 workers", async () => {
    const api = setup({ analysis: analysisDisabled, overrides: { sonic_available: false } });
    api.on("PUT", analysisPath, () => sampleResponse("audio-analysis/settings-from-env"));
    renderApp({ path });

    const threads = await screen.findByRole<HTMLSelectElement>("combobox", { name: "线程数", description: /响度和声音分析共用/ });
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


describe("后台处理总控与队列表", () => {
  it.each([
    ["background/queues-loudness-off", "已关闭"],
    ["background/queues-loudness-playback", "只分析要播放的曲目"],
  ])("%s 的响度分析队列显示%s", async (sample, stateText) => {
    const api = setup();
    api.on("GET", queuesPath, () => sampleResponse(sample));
    renderApp({ path });

    const table = await queueTable();
    const loudness = within(table.getByRole("row", { name: /^响度分析 / }));
    expect(loudness.getByRole("cell", { name: stateText })).toBeTruthy();
  });

  it.each([
    "/settings/library?tab=curation",
    "/settings/recommendations",
  ])("旧地址 %s 替换当前历史项", async (legacy) => {
    setup();
    const { history } = renderApp({ path: legacy });
    await screen.findByRole("heading", { name: "后台处理", level: 1 });
    expect(history.location.href).toBe(path);
    expect(history.length).toBe(1);
  });

  it("两项都关闭时隐藏总控", async () => {
    setup({ analysis: analysisDisabled });
    renderApp({ path });
    expect((await sonicSwitch()).checked).toBe(false);
    expect(await screen.findByRole("switch", { name: "自动整理" })).toHaveProperty("checked", false);
    expect(screen.queryByRole("button", { name: /^全部(暂停|继续)$/ })).toBeNull();
  });

  it("有运行项时可全部暂停，两项暂停后可以全部继续", async () => {
    const api = setup();
    const curation = installCurationApi(api);
    enableCuration(curation);
    api.on("PUT", analysisPath, ({ body }) => {
      const { sonic_paused } = decodeSonicPause(body);
      return sampleResponse(sonic_paused ? analysisPaused : analysisEnabled);
    });
    renderApp({ path });
    await userEvent.click(await screen.findByRole("button", { name: "全部暂停" }));
    await waitFor(() => expect(api.requestsTo("PUT", analysisPath).map(({ body }) => body)).toEqual([{ sonic_paused: true }]));
    expect(api.requestsTo("PUT", curationPath).map(({ body }) => body)).toEqual([{ paused: true }]);
    const resume = await screen.findByRole("button", { name: "全部继续" });
    await waitFor(() => expect(resume).toHaveProperty("disabled", false));
    await userEvent.click(resume);
    await waitFor(() => expect(api.requestsTo("PUT", analysisPath).map(({ body }) => body)).toEqual([{ sonic_paused: true }, { sonic_paused: false }]));
    expect(api.requestsTo("PUT", curationPath).map(({ body }) => body)).toEqual([{ paused: true }, { paused: false }]);
    expect(await screen.findByRole("button", { name: "全部暂停" })).toBeTruthy();
  });

  it("暂停只处理正在运行的开关", async () => {
    const api = setup({ analysis: analysisPaused });
    enableCuration(installCurationApi(api));
    renderApp({ path });
    await sonicSwitch();
    await userEvent.click(await screen.findByRole("button", { name: "全部暂停" }));
    expect(await screen.findByRole("button", { name: "全部继续" })).toBeTruthy();
    expect(api.requestsTo("PUT", curationPath).map(({ body }) => body)).toEqual([{ paused: true }]);
    expect(api.requestsTo("PUT", analysisPath)).toHaveLength(0);
  });

  it("三段按合同顺序展示，自动暂停有警示样式，剩余依对象加单位", async () => {
    const api = setup();
    const queues = decodeBackgroundQueues(sampleBody("background/queues-correction-auto-paused"));
    api.on("GET", queuesPath, () => jsonResponse(200, {
      items: queues.items.map((item) => ({ ...item, remaining: 2 })),
    }));
    renderApp({ path });
    const table = await queueTable();
    const order = ["自动整理", "识别", "封面", "歌词", "艺人信息", "声纹", "插件识别", "专辑介绍", "模型", "本地归组", "模型修正", "模型判断", "整理艺人", "模型补全", "音频分析", "声音分析", "响度分析"];
    expect(table.getAllByRole("row").slice(1).map((row) => row.firstElementChild?.textContent)).toEqual(order);
    const correction = within(table.getByRole("row", { name: /^模型修正 / }));
    expect(correction.getByText("已自动暂停").classList.contains(queueStyles.warning ?? "")).toBe(true);
    for (const [name, unit] of [["识别", "张"], ["本地归组", "项"], ["模型判断", "项"], ["模型修正", "个目录"], ["整理艺人", "位"], ["声音分析", "首"], ["响度分析", "首"]] as const) {
      expect(within(table.getByRole("row", { name: new RegExp("^" + name + " ") })).getByRole("cell", { name: "2 " + unit })).toBeTruthy();
    }
  });
});
