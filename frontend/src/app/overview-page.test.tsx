import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { AnalysisProgressDTO } from "../features/library/api/decoders";
import { sampleBody } from "../test/api-samples";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { jsonResponse, sampleResponse } from "../test/http";
import { renderApp } from "../test/render-app";

/** 进度里的 sonic 只决定相似入口，概览只读顶层合并计数。 */
const sonicIdle: AnalysisProgressDTO["sonic"] = { total: 10, analyzed: 10, failed: 0, state: "idle", remaining_seconds: null };

function setup(role: "admin" | "user" = "admin") {
  const api = installFakeApi();
  installFakeSession(api, { current: role === "admin" ? "curator" : "listener" });
  installOverviewApi(api);
  return api;
}

const overview = async () => {
  await screen.findByRole("heading", { level: 1, name: "概览" });
  return screen.findByRole("region", { name: "曲库" });
};

const statusTable = () => screen.findByRole("region", { name: "资料库状态" });

/** 状态表里的一行（按名称找）；名称是行里单独的一段文字，说明文字里出现同样的词不算。 */
function statusRow(table: HTMLElement, label: string): HTMLElement {
  const row = within(table).getAllByRole("listitem").find((item) => item.querySelector("span span")?.textContent === label);
  if (row === undefined) throw new Error(`状态表里没有“${label}”`);
  return row;
}

/** 状态表各行的名称，按显示顺序。 */
function statusLabels(table: HTMLElement): string[] {
  return within(table).getAllByRole("listitem").map((item) => item.querySelector("span span")?.textContent ?? "");
}

describe("概览资料库卡片", () => {
  it("四行统计：专辑、艺人、作曲家链接到对应列表，曲目不链接", async () => {
    setup();
    renderApp();
    const stats = await overview();
    expect(within(stats).getByRole("heading", { level: 2, name: "曲库" })).toBeTruthy();
    expect((await within(stats).findByRole("link", { name: /张专辑/ })).getAttribute("href")).toBe("/albums");
    expect(within(stats).getByRole("link", { name: /张专辑/ }).textContent).toBe("12张专辑");
    expect(within(stats).getByText("首曲目").closest("a")).toBeNull();
    expect(within(stats).getByText("首曲目").previousElementSibling?.textContent).toBe("5");
    expect(within(stats).getByRole("link", { name: /位艺人/ }).getAttribute("href")).toBe("/artists");
    expect(within(stats).getByRole("link", { name: /位作曲家/ }).getAttribute("href")).toBe("/artists?role=composer");
    expect(within(stats).getAllByRole("link")).toHaveLength(3);
    expect(within(stats).getAllByRole("listitem").map((row) => row.textContent)).toEqual(["12张专辑", "5首曲目", "7位艺人", "1位作曲家"]);
  });

  it("艺人目录整理时用破折号显示艺人与作曲家且不链接", async () => {
    const api = setup();
    api.on("GET", "/api/v1/catalog/stats", () => jsonResponse(200, sampleBody("catalog/stats-artists-preparing")));
    renderApp();
    const stats = await overview();
    expect(await within(stats).findAllByText("—")).toHaveLength(2);
    expect(within(stats).getByText("位艺人").closest("a")).toBeNull();
    expect(within(stats).getByText("位作曲家").closest("a")).toBeNull();
    expect(within(stats).getByRole("link", { name: /张专辑/ }).getAttribute("href")).toBe("/albums");
  });

  it("空资料库（管理员）：没有空曲库说明，由“开始使用”清单带去添加目录；右栏不出现统计卡片", async () => {
    const api = setup();
    gettingStartedApi(api);
    api.on("GET", "/api/v1/catalog/stats", () => jsonResponse(200, { albums: 0, tracks: 0, artists: 0, composers: 0 }));
    renderApp();
    const list = await gettingStarted();
    expect(within(list).getByRole("link", { name: "添加目录" }).getAttribute("href")).toBe("/settings/library");
    expect(screen.queryByText("曲库中还没有音乐")).toBeNull();
    expect(screen.queryByRole("region", { name: "曲库" })).toBeNull();
  });

  it("空资料库（成员）：只说明要等管理员添加，没有管理入口", async () => {
    const api = setup("user");
    api.on("GET", "/api/v1/catalog/stats", () => jsonResponse(200, { albums: 0, tracks: 0, artists: 0, composers: 0 }));
    renderApp();
    expect(await screen.findByText("曲库中还没有音乐")).toBeTruthy();
    expect(screen.getByText(/管理员添加音乐并扫描后/)).toBeTruthy();
    expect(screen.queryByRole("region", { name: "开始使用" })).toBeNull();
    expect(api.requestsTo("GET", "/api/v1/admin/curation/settings")).toHaveLength(0);
    expect(api.requestsTo("GET", "/api/v1/library-roots")).toHaveLength(0);
  });
});

/** “开始使用”清单要读的接口：新装状态（没有目录、没接模型、没开过自动整理），专辑数由各用例给。 */
function gettingStartedApi(api: ReturnType<typeof setup>) {
  api.on("GET", "/api/v1/library-roots", () => sampleResponse("library-roots/list-empty"));
  api.on("GET", "/api/v1/me/steward/settings", () => sampleResponse("steward/settings-empty"));
  api.on("GET", "/api/v1/admin/curation/settings", () => sampleResponse("curation/settings-disabled"));
}

const gettingStarted = () => screen.findByRole("region", { name: "开始使用" });

/** 清单里各步的名称与现状，按显示顺序。 */
async function stepTexts(list: HTMLElement): Promise<string[]> {
  const table = await within(list).findByRole("list", { name: "开始使用的步骤" });
  return within(table).getAllByRole("listitem").map((row) => row.textContent ?? "");
}

describe("概览“开始使用”清单", () => {
  it("新装：三步依次是音乐目录、管家模型、自动整理，各自去对应的设置", async () => {
    const api = setup();
    installOverviewApi(api, { albums: 0 });
    gettingStartedApi(api);
    renderApp();
    const list = await gettingStarted();
    expect(within(list).getByText("还差 3 步")).toBeTruthy();
    expect(await stepTexts(list)).toEqual([
      "音乐目录还没有音乐目录添加目录",
      "管家模型接上你自己的模型后，可以对话、查询和整理曲库去设置",
      "自动整理自动补全封面、歌词和缺失的信息，每一项都可以撤销去设置",
    ]);
    expect(within(list).getAllByRole("link", { name: "去设置" }).map((link) => link.getAttribute("href"))).toEqual(["/settings/agent", "/settings/background"]);
  });

  it("有目录、正在扫描：第一步写扫描进度、没有去处；扫出专辑后打勾并写目录数与专辑数", async () => {
    const api = setup();
    installOverviewApi(api, { albums: 0 });
    gettingStartedApi(api);
    api.on("GET", "/api/v1/library-roots", () => sampleResponse("library-roots/list"));
    api.on("GET", "/api/v1/scans/active", () => sampleResponse("scans/active-running"));
    renderApp();
    const list = await gettingStarted();
    await waitFor(async () => expect((await stepTexts(list))[0]).toMatch(/^音乐目录正在(准备)?扫描( \d+%)?$/));
    expect(within(list).queryByRole("link", { name: "添加目录" })).toBeNull();
  });

  it("目录完成、管家接上后只差自动整理；完成的步骤留在原位打勾", async () => {
    const api = setup();
    gettingStartedApi(api);
    api.on("GET", "/api/v1/library-roots", () => sampleResponse("library-roots/list"));
    api.on("GET", "/api/v1/me/steward/settings", () => sampleResponse("steward/settings-saved"));
    renderApp();
    const list = await gettingStarted();
    expect(within(list).getByText("还差 1 步")).toBeTruthy();
    const texts = await stepTexts(list);
    expect(texts[0]).toMatch(/^音乐目录\d+ 个目录，12 张专辑，已完成$/);
    expect(texts[1]).toBe("管家模型已接上，已完成");
    expect(within(list).getAllByRole("link")).toHaveLength(1);
  });

  it("三步都完成：清单不出现", async () => {
    const api = setup();
    gettingStartedApi(api);
    api.on("GET", "/api/v1/library-roots", () => sampleResponse("library-roots/list"));
    api.on("GET", "/api/v1/me/steward/settings", () => sampleResponse("steward/settings-saved"));
    api.on("GET", "/api/v1/admin/curation/settings", () => sampleResponse("curation/settings-enabled"));
    renderApp();
    await statusTable();
    await waitFor(() => expect(api.requestsTo("GET", "/api/v1/admin/curation/settings").length).toBeGreaterThan(0));
    await waitFor(() => expect(api.requestsTo("GET", "/api/v1/me/steward/settings").length).toBeGreaterThan(0));
    await waitFor(() => expect(screen.getByRole("region", { name: "资料库状态" }).textContent).not.toContain("正在加载"));
    expect(screen.queryByRole("region", { name: "开始使用" })).toBeNull();
  });

  it("读取失败时不出现", async () => {
    const api = setup();
    gettingStartedApi(api);
    api.on("GET", "/api/v1/admin/curation/settings", () => sampleResponse("errors/not-found-api"));
    renderApp();
    await statusTable();
    await waitFor(() => expect(api.requestsTo("GET", "/api/v1/admin/curation/settings").length).toBeGreaterThan(0));
    await waitFor(() => expect(api.requestsTo("GET", "/api/v1/me/steward/settings").length).toBeGreaterThan(0));
    expect(screen.queryByRole("region", { name: "开始使用" })).toBeNull();
  });

  it("收起后只剩标题行与剩余步数，记在这个浏览器上，展开后恢复", async () => {
    const api = setup();
    gettingStartedApi(api);
    const user = userEvent.setup();
    renderApp();
    const list = await gettingStarted();
    await user.click(within(list).getByRole("button", { name: "收起开始使用" }));
    expect(within(list).queryByRole("list", { name: "开始使用的步骤" })).toBeNull();
    expect(within(list).getByText("还差 3 步")).toBeTruthy();
    expect(within(list).getByRole("button", { name: "展开开始使用" }).getAttribute("aria-expanded")).toBe("false");
    expect(window.localStorage.getItem("roomusic.overview.getting-started.00000000-0000-4000-8000-000000000002")).toBe("collapsed");
    await user.click(within(list).getByRole("button", { name: "展开开始使用" }));
    expect(await within(list).findByRole("list", { name: "开始使用的步骤" })).toBeTruthy();
    expect(window.localStorage.getItem("roomusic.overview.getting-started.00000000-0000-4000-8000-000000000002")).toBeNull();
  });

  it("进入页面时沿用之前的收起状态", async () => {
    const api = setup();
    gettingStartedApi(api);
    window.localStorage.setItem("roomusic.overview.getting-started.00000000-0000-4000-8000-000000000002", "collapsed");
    try {
      renderApp();
      const list = await gettingStarted();
      expect(within(list).getByRole("button", { name: "展开开始使用" })).toBeTruthy();
      expect(within(list).queryByRole("list", { name: "开始使用的步骤" })).toBeNull();
    } finally {
      window.localStorage.clear();
    }
  });
});

describe("概览资料库状态表", () => {
  it("管理员看到六行：扫描、音频分析、需要关注、自动整理、音乐目录、成员；除音频分析外整行是链接", async () => {
    setup("admin");
    renderApp();
    const table = await statusTable();
    await waitFor(() => expect(within(table).queryByText("正在加载…")).toBeNull());
    expect(statusLabels(table)).toEqual(["扫描", "音频分析", "需要关注", "自动整理", "音乐目录", "成员"]);
    const hrefOf = (label: string) => within(statusRow(table, label)).queryByRole("link")?.getAttribute("href") ?? null;
    expect(hrefOf("扫描")).toBe("/settings/library");
    expect(hrefOf("音频分析")).toBeNull();
    expect(hrefOf("需要关注")).toBe("/albums?attention=required");
    expect(hrefOf("自动整理")).toBe("/settings/background");
    expect(statusRow(table, "自动整理").textContent).toContain("未启用");
    expect(hrefOf("音乐目录")).toBe("/settings/library");
    expect(hrefOf("成员")).toBe("/settings/members");
    expect(statusRow(table, "扫描").textContent).toContain("没有正在运行的扫描");
    expect(statusRow(table, "需要关注").textContent).toContain("3 张专辑有待核对的问题");
    // 样本：一个启用、一个停用的目录；两位启用、一位停用的成员。
    expect(statusRow(table, "音乐目录").textContent).toBe("音乐目录1 个已停用1");
    expect(statusRow(table, "成员").textContent).toBe("成员1 位已停用2");
  });

  it("普通成员只看到前三行，扫描不是链接，也不请求目录与成员", async () => {
    const api = setup("user");
    renderApp();
    const table = await statusTable();
    await waitFor(() => expect(within(table).queryByText("正在加载…")).toBeNull());
    expect(statusLabels(table)).toEqual(["扫描", "音频分析", "需要关注"]);
    expect(within(statusRow(table, "扫描")).queryByRole("link")).toBeNull();
    expect(within(statusRow(table, "需要关注")).getByRole("link").getAttribute("href")).toBe("/albums?attention=required");
    expect(api.requestsTo("GET", "/api/v1/library-roots")).toHaveLength(0);
    expect(api.requestsTo("GET", "/api/v1/users")).toHaveLength(0);
  });

  it("没有需要关注的专辑时右侧写 0，不另写一句同样意思的说明，这一行不是链接", async () => {
    const api = installFakeApi();
    installFakeSession(api, { current: "listener" });
    installOverviewApi(api, { attention: 0 });
    renderApp();
    const table = await statusTable();
    await waitFor(() => expect(statusRow(table, "需要关注").textContent).toBe("需要关注0"));
    expect(within(statusRow(table, "需要关注")).queryByRole("link")).toBeNull();
  });

  it.each(["admin", "user"] as const)("%s：扫描进行中写阶段与百分比，进度条带读屏文字", async (role) => {
    const api = setup(role);
    api.on("GET", "/api/v1/scans/active", () => sampleResponse("scan-feedback/active-member"));
    renderApp();
    const table = await statusTable();
    const bar = await within(table).findByRole("progressbar", { name: "扫描进度" });
    const row = statusRow(table, "扫描");
    expect(row.contains(bar)).toBe(true);
    expect(bar.getAttribute("aria-valuenow")).toBe("49");
    expect(bar.getAttribute("aria-valuetext")).toContain("整体进度 49%");
    expect(within(row).getByText("49%")).toBeTruthy();
    expect(within(row).getByText(/^正在扫描 · 第 2 \/ 共 2 个目录/)).toBeTruthy();
    const link = within(row).queryByRole("link");
    if (role === "admin") expect(link?.getAttribute("href")).toBe("/settings/library/scans/00000000-0000-4000-8000-000000000001");
    else expect(link).toBeNull();
  });

  it("第一次读取失败时这一行写“无法加载”并可重试，其余行照常", async () => {
    const api = setup("user");
    api.on("GET", "/api/v1/audio-analysis/progress", () => jsonResponse(500, { error: { code: "internal_error", message: "服务器内部错误" }, request_id: "req-1" }));
    renderApp();
    const table = await statusTable();
    await waitFor(() => expect(statusRow(table, "音频分析").textContent).toContain("无法加载"));
    expect(statusRow(table, "扫描").textContent).toContain("没有正在运行的扫描");
    api.on("GET", "/api/v1/audio-analysis/progress", () => jsonResponse(200, { total: 10, analyzed: 3, failed: 0, state: "running", sonic: sonicIdle }));
    await userEvent.click(within(statusRow(table, "音频分析")).getByRole("button", { name: "重新加载音频分析" }));
    await waitFor(() => expect(statusRow(table, "音频分析").textContent).toContain("已分析 3 / 10 首"));
  });
});

describe("概览音频分析状态", () => {
  it.each([
    { label: "running 显示已分析数与百分比", progress: { total: 10, analyzed: 3, failed: 0, state: "running", sonic: sonicIdle } satisfies AnalysisProgressDTO, contains: ["已分析 3 / 10 首", "30%"], missing: ["扫描结束后继续", "已完成"] },
    { label: "等待扫描时说明扫描结束后继续", progress: { total: 10, analyzed: 3, failed: 0, state: "waiting_for_scan", sonic: sonicIdle } satisfies AnalysisProgressDTO, contains: ["已分析 3 / 10 首，扫描结束后继续"], missing: ["已完成"] },
    { label: "全部完成显示已完成", progress: { total: 10, analyzed: 10, failed: 0, state: "idle", sonic: sonicIdle } satisfies AnalysisProgressDTO, contains: ["已完成", "已分析 10 首"], missing: ["10 / 10"] },
    { label: "失败曲目显示无法分析数量", progress: { total: 10, analyzed: 7, failed: 2, state: "idle", sonic: sonicIdle } satisfies AnalysisProgressDTO, contains: ["已分析 7 / 10 首，2 首无法分析", "70%"], missing: ["已完成"] },
    { label: "暂停显示已暂停和已分析数", progress: sampleBody("audio-analysis/progress-paused"), contains: ["已暂停", "已分析 1 / 2 首"], missing: ["50%", "已完成"] },
    { label: "unavailable 显示未运行", progress: sampleBody("audio-analysis/progress"), contains: ["未运行"], missing: ["1 / 10", "2 首无法分析"] },
    { label: "两项都不做全库分析时显示已关闭", progress: sampleBody("audio-analysis/progress-off"), contains: ["已关闭"], missing: ["已分析", "已完成", "未运行"] },
  ])("$label", async ({ progress, contains, missing }) => {
    const api = setup("user");
    api.on("GET", "/api/v1/audio-analysis/progress", () => jsonResponse(200, progress));
    renderApp();
    const table = await statusTable();
    await waitFor(() => expect(statusRow(table, "音频分析").textContent).not.toContain("正在加载…"));
    const row = statusRow(table, "音频分析");
    for (const text of contains) expect(within(row).getByText(text)).toBeTruthy();
    for (const text of missing) expect(row.textContent).not.toContain(text);
    expect(within(row).queryByRole("link")).toBeNull();
    expect(within(row).queryByRole("progressbar")).toBeNull();
  });
});
