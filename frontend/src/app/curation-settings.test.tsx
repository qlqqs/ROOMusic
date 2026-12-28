import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { decodeCurationSource, decodeCurationSources, type CurationQueueDTO, type RelaxedMatchDTO } from "../features/curation/api/decoders";
import sourceStyles from "../features/curation/components/curation-sections.module.css";
import type { OperationChangesDTO } from "../features/governance/api/decoders";
import { formatDateTime } from "../shared/lib/time";
import processStyles from "../shared/ui/process-table.module.css";
import { sampleBody } from "../test/api-samples";
import { albumGroup, failure } from "../test/catalog-data";
import { enableCuration, refreshSources, respondToUpdateCurationSettings, seedBatch, seedSuppression, type CurationData } from "../test/curation-data";
import { deferred } from "../test/deferred";
import { type FakeApi, installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { installCatalogApi } from "../test/fake-catalog";
import { installCurationApi } from "../test/fake-curation";
import { installGovernanceApi } from "../test/fake-governance";
import { installLibraryApi } from "../test/fake-library";
import { installStewardApi, settingsOf } from "../test/fake-steward";
import { jsonResponse, sampleResponse } from "../test/http";
import { seedAutoOperation, type GovernanceData } from "../test/governance-data";
import { renderApp } from "../test/render-app";

const albumA = () => albumGroup(1, { title: "Sample Symphonies", album_artist: "Sample Orchestra", artist: "Sample Orchestra", year: 1998, artwork: true });
const albumB = () => albumGroup(2, { title: "Beta Quartets", artist: "Beta Quartet", year: 1990 });
const releaseOf = (group: ReturnType<typeof albumA>) => group.representative.id;
const BATCH = "00000000-0000-4000-8000-0000000000b1";
const pluginSource = {
  ...decodeCurationSource(sampleBody("plugins/enable-source")),
  active: false,
  inactive_reason: "curation_disabled",
} as const;

function setup(options: { role?: "admin" | "user" } = {}) {
  const api = installFakeApi();
  installFakeSession(api, { current: options.role === "user" ? "listener" : "curator" });
  installOverviewApi(api);
  installLibraryApi(api);
  const catalog = installCatalogApi(api, { groups: [albumA(), albumB()] });
  const governance = installGovernanceApi(api, catalog);
  const curation = installCurationApi(api, governance);
  return { api, catalog, governance, curation };
}

const linkChanges = (title: string): OperationChangesDTO => ({
  kind: "external_link",
  source: "musicbrainz",
  method: "barcode",
  confidence: "certain",
  external: { title, artist: "Sample Artist", date: "2015", country: "JP" },
  links: [{ object_type: "release", object_id: releaseOf(albumA()), external_id: "11111111-1111-4111-8111-111111111111" }],
});

/** 一批两条：A 的外部对应与 B 的外部对应，都来自 MusicBrainz。 */
function seedBatchOperations(governance: GovernanceData, curation: CurationData) {
  seedBatch(curation, { id: BATCH, openedAt: "2026-01-05T00:00:00Z" });
  seedAutoOperation(governance, { type: "external_link", releaseId: releaseOf(albumA()), changes: linkChanges("Sample Symphonies"), provider: "musicbrainz", basis: "MusicBrainz 发行，依据条码", batchId: BATCH });
  seedAutoOperation(governance, { type: "external_link", releaseId: releaseOf(albumB()), changes: linkChanges("Beta Quartets"), provider: "musicbrainz", batchId: BATCH });
}

const httpFailure = (status: number, code: string, message: string) => {
  const result = failure(status, code, message);
  return jsonResponse(result.status, result.body);
};

const heading = (name: string) => screen.findByRole("heading", { level: 1, name });
const group = (name: string) => screen.findByRole("region", { name });

/**
 * 设置 › Agent › 模型用途里管理员的整理行（管理员）：整理模型选中即保存，整理限额折叠，expand 时先展开。steward 是当前管理员的管家设置。
 */
async function openCurationModel(api: FakeApi, steward: Record<string, unknown> = settingsOf(), { expand = true }: { expand?: boolean } = {}) {
  api.on("GET", "/api/v1/me/steward/tokens", () => sampleResponse("steward/tokens/list"));
  installStewardApi(api, { settings: steward });
  renderApp({ path: "/settings/agent" });
  const uses = within(await group("模型用途"));
  const toggle = await uses.findByRole("button", { name: "整理限额" });
  if (expand) await userEvent.click(toggle);
  return uses;
}

/** 保存成功的顶部提示（同一句可能叠着几条）。 */
const savedToast = () => within(screen.getByRole("region", { name: "提示" })).findAllByText("已保存");

describe("自动整理设置：入口与权限", () => {
  it("管理员从曲库通过设置导航进入后台处理", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    api.on("GET", "/api/v1/admin/audio-analysis/settings", () => sampleResponse("audio-analysis/settings-disabled"));
    api.on("GET", "/api/v1/admin/recommendations/settings", () => sampleResponse("recommendations/settings-disabled"));
    const user = userEvent.setup();
    const { history } = renderApp({ path: "/settings/account" });
    const nav = await screen.findByRole("navigation", { name: "设置" });
    expect(within(nav).queryByRole("link", { name: "自动整理" })).toBeNull();
    await user.click(within(nav).getByRole("link", { name: "曲库" }));
    expect(await heading("曲库")).toBeTruthy();
    const tabs = within(await screen.findByRole("navigation", { name: "曲库" }));
    expect(tabs.queryByRole("link", { name: "自动整理" })).toBeNull();
    await user.click(within(nav).getByRole("link", { name: "后台处理" }));
    expect(await heading("后台处理")).toBeTruthy();
    expect(history.location.href).toBe("/settings/background");
    for (const name of ["自动整理", "模型整理", "音频分析", "每日推荐", "队列"]) expect(await group(name)).toBeTruthy();
    const sources = within(await group("自动整理"));
    expect(await sources.findByText("4 个来源已开启")).toBeTruthy();
    expect((await sources.findByRole("link", { name: "管理外部来源" })).getAttribute("href")).toBe("/settings/library?tab=sources");
  });

  it("成员打开地址看到需要管理员权限，不请求自动整理接口", async () => {
    const { api } = setup({ role: "user" });
    renderApp({ path: "/settings/background" });
    expect(await screen.findByRole("heading", { level: 1, name: "需要管理员权限" })).toBeTruthy();
    expect(api.requests.filter((request) => request.path.startsWith("/api/v1/admin/curation"))).toHaveLength(0);
  });
});

describe("总开关与暂停", () => {
  it("打开自动整理前说明混合插件和纯查歌插件访问的地址，可选密钥不是使用条件", async () => {
    const { curation } = setup();
    const user = userEvent.setup();
    const trackSearchName = "示例查歌源";
    const trackSearchUpstream = "https://catalog.example.org/api";
    curation.sources.push(
      {
        ...pluginSource,
        capabilities: ["lyrics", "track_search"],
        keys: [{ name: "personal", optional: true, configured: false, last_four: "", status: "unchecked" }],
      },
      {
        ...pluginSource,
        id: "plugin:track-search-demo",
        name: trackSearchName,
        capabilities: ["track_search"],
        upstreams: [trackSearchUpstream],
      },
    );
    renderApp({ path: "/settings/background" });

    await user.click(await screen.findByRole("switch", { name: "自动整理" }));
    const dialog = within(await screen.findByRole("dialog", { name: "启用自动整理？" }));
    const mixedPlugin = dialog.getByText(pluginSource.name, { exact: true }).closest("li")?.textContent;
    expect(mixedPlugin).toContain("由插件决定的查询内容，仅发送到 https://lyrics.example.org/api");
    expect(mixedPlugin).not.toContain("填入密钥后");
    expect(dialog.getByText(trackSearchName, { exact: true }).closest("li")?.textContent).toContain(trackSearchUpstream);
  });

  it("从关到开先确认，确认框列出开着的源会收到什么；取消不发请求，确认后暂停按钮出现", async () => {
    const { api, curation } = setup();
    curation.sources = curation.sources.map((source) => (source.id === "lrclib" ? { ...source, enabled: false } : source));
    const user = userEvent.setup();
    renderApp({ path: "/settings/background" });
    const toggle = await screen.findByRole("switch", { name: "自动整理" });
    expect(screen.queryByRole("button", { name: "暂停自动整理" })).toBeNull();

    await user.click(toggle);
    const dialog = await screen.findByRole("dialog", { name: "启用自动整理？" });
    expect(within(dialog).getByText("MusicBrainz")).toBeTruthy();
    expect(within(dialog).getByText("Cover Art Archive")).toBeTruthy();
    expect(within(dialog).queryByText("LRCLIB")).toBeNull();
    expect(within(dialog).getByText(/不会发送音频、文件路径/)).toBeTruthy();
    expect(within(dialog).getByText(/尚未配置整理模型，模型修正、模型判断和模型补全暂不可用/)).toBeTruthy();
    expect(within(dialog).queryByRole("checkbox")).toBeNull();
    await user.click(within(dialog).getByRole("button", { name: "取消" }));
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")).toHaveLength(0);
    expect((toggle as HTMLInputElement).checked).toBe(false);

    await user.click(toggle);
    await user.click(within(await screen.findByRole("dialog", { name: "启用自动整理？" })).getByRole("button", { name: "启用" }));
    await waitFor(() => expect((screen.getByRole("switch", { name: "自动整理" }) as HTMLInputElement).checked).toBe(true));
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")[0]?.body).toEqual({ enabled: true });
    expect(await screen.findByRole("button", { name: "暂停自动整理" })).toBeTruthy();
    expect(await screen.findByText(/由 curator 于 .* 启用/)).toBeTruthy();
  });

  it("关闭不确认；暂停与继续直接保存", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    const user = userEvent.setup();
    renderApp({ path: "/settings/background" });
    await user.click(await screen.findByRole("button", { name: "暂停自动整理" }));
    await waitFor(() => expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")[0]?.body).toEqual({ paused: true }));
    expect(within(await group("自动整理")).getByText("已暂停")).toBeTruthy();
    await user.click(await screen.findByRole("button", { name: "继续自动整理" }));
    await waitFor(() => expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")[1]?.body).toEqual({ paused: false }));
    await user.click(screen.getByRole("switch", { name: "自动整理" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    await waitFor(() => expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")[2]?.body).toEqual({ enabled: false }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "暂停自动整理" })).toBeNull());
  });

  it("整理限额默认折叠，标题旁是摘要；展开后同时运行仅保存合法值", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    const user = userEvent.setup();
    const model = await openCurationModel(api, settingsOf(), { expand: false });
    const toggle = model.getByRole("button", { name: "整理限额" });
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(model.getByText("同时 4 项，每天 10M token")).toBeTruthy();
    expect(model.queryByRole("spinbutton", { name: "同时运行" })).toBeNull();
    await user.click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(model.getByRole("group", { name: "整理限额" })).toBeTruthy();
    const input = await model.findByRole("spinbutton", { name: "同时运行" });
    await user.clear(input);
    await user.type(input, "20");
    await user.tab();
    expect(model.queryByText("请输入 1 到 16 之间的整数。")).toBeNull();
    const save = model.getByRole("button", { name: "保存" });
    await user.click(save);
    expect(model.getByText("请输入 1 到 16 之间的整数。")).toBeTruthy();
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")).toHaveLength(0);
    await user.clear(input);
    await user.type(input, "8");
    await user.tab();
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")).toHaveLength(0);
    await user.click(save);
    expect(await savedToast()).not.toHaveLength(0);
    expect(input).toHaveProperty("value", "8");
    expect(save).toHaveProperty("disabled", true);
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings").map(({ body }) => body)).toEqual([{ model_concurrency: 8 }]);
  });

  it("收起再展开时草稿还在，收起时标题旁写有未保存的更改；统一保存", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    const user = userEvent.setup();
    const model = await openCurationModel(api);
    const toggle = model.getByRole("button", { name: "整理限额" });
    const concurrency = await model.findByRole("spinbutton", { name: "同时运行" });
    await user.clear(concurrency);
    await user.type(concurrency, "6");
    const requestSize = model.getByRole("spinbutton", { name: "单次最多发送" });
    await user.clear(requestSize);
    await user.type(requestSize, "64000");
    await user.click(toggle);
    expect(model.queryByRole("spinbutton", { name: "同时运行" })).toBeNull();
    expect(model.getByText("有未保存的更改")).toBeTruthy();
    expect(model.queryByText("同时 4 项，每天 10M token")).toBeNull();
    await user.click(toggle);
    expect(model.getByRole("spinbutton", { name: "同时运行" })).toHaveProperty("value", "6");
    expect(model.getByRole("spinbutton", { name: "单次最多发送" })).toHaveProperty("value", "64000");
    await user.click(model.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings").map(({ body }) => body)).toEqual([{ model_concurrency: 6, max_request_tokens: 64_000 }]));
    await user.click(toggle);
    expect(await model.findByText("同时 6 项，每天 10M token")).toBeTruthy();
  });

  it("整理模型选中即保存，只提交 model；候选来自当前管理员检测到的模型，也可以手填", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    const user = userEvent.setup();
    const model = await openCurationModel(api, settingsOf({ probe_result: { models: [{ id: "synthetic-model" }, { id: "bigger-model", display_name: "Bigger" }], protocol: "openai", tool_support: "supported" } }), { expand: false });
    const requests = () => api.requestsTo("PUT", "/api/v1/admin/curation/settings").map(({ body }) => body);
    const trigger = model.getByRole("button", { name: "整理模型：与对话相同", description: "整理曲库时使用，对所有用户生效。" });
    await user.click(trigger);
    const list = within(screen.getByRole("listbox", { name: "整理模型" }));
    expect(list.getAllByRole("option").map((option) => option.textContent)).toEqual(["与对话相同", "synthetic-model", "bigger-modelBigger"]);
    await user.click(list.getByRole("option", { name: /^bigger-model/ }));
    await waitFor(() => expect(requests()).toEqual([{ model: "bigger-model" }]));
    expect(await model.findByRole("button", { name: "整理模型：bigger-model" })).toBeTruthy();
    expect(document.activeElement).toBe(model.getByRole("button", { name: "整理模型：bigger-model" }));

    await user.click(model.getByRole("button", { name: "整理模型：bigger-model" }));
    await user.type(screen.getByRole("combobox", { name: "整理模型" }), "typed-model{Enter}");
    await waitFor(() => expect(requests()).toEqual([{ model: "bigger-model" }, { model: "typed-model" }]));
    // 不在列表里的模型在这一行说明。
    expect(await model.findByRole("button", { name: "整理模型：typed-model", description: "当前服务的模型列表中没有此模型，请确认名称或重新选择。" })).toBeTruthy();
  });

  it("启用者是别的管理员时整理模型不列候选，只能手填", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.settings = { ...curation.settings, enabled_by: { id: "00000000-0000-4000-8000-0000000000e9", username: "other-admin" } };
    const user = userEvent.setup();
    const model = await openCurationModel(api, settingsOf({ probe_result: { models: [{ id: "synthetic-model" }, { id: "bigger-model" }], protocol: "openai", tool_support: "supported" } }), { expand: false });
    await user.click(model.getByRole("button", { name: "整理模型：与对话相同" }));
    const input = screen.getByRole("combobox", { name: "整理模型" });
    expect(input.getAttribute("placeholder")).toBe("输入模型名称");
    expect(within(screen.getByRole("listbox", { name: "整理模型" })).getAllByRole("option").map((option) => option.textContent)).toEqual(["与对话相同"]);
    await user.type(input, "their-model{Enter}");
    await waitFor(() => expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings").map(({ body }) => body)).toEqual([{ model: "their-model" }]));
    // 没有候选时不提示“不在列表里”。
    expect(await model.findByRole("button", { name: "整理模型：their-model", description: "整理曲库时使用，对所有用户生效。" })).toBeTruthy();
  });

  it("保存失败时回到服务器的值并就近提示", async () => {
    const { api } = setup();
    api.on("PUT", "/api/v1/admin/curation/settings", () => new Response(JSON.stringify({ error: { code: "database_unavailable", message: "数据库暂时不可用" }, request_id: "r" }), { status: 503, headers: { "Content-Type": "application/json" } }));
    const user = userEvent.setup();
    renderApp({ path: "/settings/background" });
    await user.click(await screen.findByRole("switch", { name: "自动整理" }));
    await user.click(within(await screen.findByRole("dialog", { name: "启用自动整理？" })).getByRole("button", { name: "启用" }));
    expect(await screen.findByText("无法更改设置")).toBeTruthy();
    expect((screen.getByRole("switch", { name: "自动整理" }) as HTMLInputElement).checked).toBe(false);
  });
});

describe("模型分层开关", () => {
  it("启用确认可勾选两层，并与总开关一起提交", async () => {
    const { api } = setup();
    api.on("GET", "/api/v1/me/steward/settings", () => sampleResponse("steward/settings-saved"));
    const user = userEvent.setup();
    renderApp({ path: "/settings/background" });
    await user.click(await screen.findByRole("switch", { name: "自动整理" }));
    const dialog = within(await screen.findByRole("dialog", { name: "启用自动整理？" }));
    for (const name of ["模型修正", "模型判断", "模型补全"]) {
      const choice = await dialog.findByRole("checkbox", { name: new RegExp("^" + name) });
      expect(choice).toHaveProperty("checked", false);
      await user.click(choice);
    }
    await user.click(dialog.getByRole("button", { name: "启用" }));
    await waitFor(() => expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings").map(({ body }) => body)).toEqual([
      { enabled: true, correction_enabled: true, judgement_enabled: true, description_enabled: true },
    ]));
  });

  it.each([
    ["模型修正", "correction_enabled", "correction_paused"],
    ["模型判断", "judgement_enabled", "judgement_paused"],
    ["模型补全", "description_enabled", "description_paused"],
  ] as const)("%s 单独开启、暂停、继续与关闭", async (name, enabledKey, pausedKey) => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.settings[enabledKey] = false;
    const user = userEvent.setup();
    renderApp({ path: "/settings/background" });
    const model = within(await group("模型整理"));
    const toggle = await model.findByRole("switch", { name });
    expect(toggle).toHaveProperty("checked", false);
    await user.click(toggle);
    const pause = await model.findByRole("button", { name: "暂停" + name });
    await waitFor(() => expect(pause).toHaveProperty("disabled", false));
    await user.click(pause);
    const resume = await model.findByRole("button", { name: "继续" + name });
    expect(model.getByText("已暂停")).toBeTruthy();
    await waitFor(() => expect(resume).toHaveProperty("disabled", false));
    await user.click(resume);
    await waitFor(() => expect(toggle).toHaveProperty("disabled", false));
    expect(model.queryByText("已暂停")).toBeNull();
    await user.click(toggle);
    await waitFor(() => expect(toggle).toHaveProperty("checked", false));
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings").map(({ body }) => body)).toEqual([
      { [enabledKey]: true }, { [pausedKey]: true }, { [pausedKey]: false }, { [enabledKey]: false },
    ]);
  });

  it.each([
    [false, "需要先在外部来源里开启网络搜索。"],
    [true, /为开放资料库和插件都没有介绍的艺人和专辑联网写一段介绍/],
  ] as const)("网络搜索的搜索来源就绪为 %s 时，模型补全一行的说明", async (ready, description) => {
    const { curation } = setup();
    enableCuration(curation);
    curation.sources = [
      ...curation.sources,
      { active: true, capabilities: ["artist_image", "artist_bio"], enabled: true, id: "web_search", inactive_reason: null, name: "网络搜索", requirements: [{ kind: "model", ready: true }, { kind: "search", ready }] },
    ];
    renderApp({ path: "/settings/background" });
    const model = within(await group("模型整理"));
    expect(await model.findByRole("switch", { name: "模型补全", description })).toBeTruthy();
  });

  it("自动整理暂停时，各层的暂停按钮停用", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.settings.paused = true;
    curation.settings.description_enabled = true;
    renderApp({ path: "/settings/background" });
    const model = within(await group("模型整理"));
    for (const name of ["模型修正", "模型判断", "模型补全"]) {
      expect(await model.findByRole("button", { name: "暂停" + name })).toHaveProperty("disabled", true);
    }
  });

  it("自动整理开启者不可用时，两层开关停用并说明原因", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.settings = { ...curation.settings, active: false, inactive_reason: "enabler_unavailable" };
    renderApp({ path: "/settings/background" });
    const model = within(await group("模型整理"));
    for (const name of ["模型修正", "模型判断"]) {
      expect(await model.findByRole("switch", { name, description: "自动整理已停止。" })).toHaveProperty("disabled", true);
    }
  });
});

describe("全库处理：自动整理", () => {
  it("从未打开时只显示自动整理一行，“去打开”进入后台处理", async () => {
    setup();
    const user = userEvent.setup();
    const { history } = renderApp({ path: "/settings/library" });
    const processing = within(await screen.findByRole("list", { name: "全库处理" }));
    const link = await processing.findByRole("link", { name: "前往启用" });
    const row = link.closest("li");
    if (row === null) throw new Error("缺少自动整理行");
    expect(within(row).getByText("自动整理")).toBeTruthy();
    expect(within(row).getByText("未启用")).toBeTruthy();
    for (const label of ["外部查询", "模型判断", "模型修正", "全库重扫"]) expect(processing.queryByText(label)).toBeNull();
    await user.click(link);
    expect(history.location.href).toBe("/settings/background");
    expect(await screen.findByRole("switch", { name: "自动整理" })).toHaveProperty("checked", false);
  });

  it.each([
    ["模型修正", "correction_enabled", "judgement_paused", "模型判断", "无结论的 3 项"],
    ["模型判断", "judgement_enabled", "correction_paused", "模型修正", "2 个目录"],
  ] as const)("全库处理与重扫说明%s关闭及另一层暂停", async (off, offKey, pauseKey, paused, scope) => {
    const { curation } = setup();
    enableCuration(curation);
    curation.settings[offKey] = false;
    curation.settings[pauseKey] = true;
    curation.redo.corrections.scopes = 2;
    curation.redo.judgement.unsettled = 3;
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });

    const processing = within(await group("全库处理"));
    for (const [name, state, linkText] of [[off, "关闭", "前往开启"], [paused, "暂停", "前往继续"]] as const) {
      const label = await processing.findByText(name + "已" + state, { exact: false });
      const row = label.closest("li");
      if (row === null) throw new Error("缺少全库处理行");
      expect(within(row).getByRole("link", { name: linkText }).getAttribute("href")).toBe("/settings/background");
      const methods = within(row).getByRole("combobox");
      for (const option of within(methods).getAllByRole<HTMLOptionElement>("option")) {
        await user.selectOptions(methods, option.value);
        expect(within(row).getByRole("button", { name: /^开始/ }).getAttribute("aria-disabled")).toBe("true");
      }
    }
    await user.click(processing.getByRole("button", { name: "开始保留已确定的结果" }));
    const stages = within(await screen.findByRole("list", { name: "依次执行" }));
    expect(stages.getByText("跳过：" + off + "已关闭").closest("li")?.hasAttribute("data-skipped")).toBe(true);
    expect(stages.getByText(scope + "（" + paused + "已暂停，继续后进行）").closest("li")?.hasAttribute("data-skipped")).toBe(false);
  });

  it("全库重扫完成后列出被跳过的模型阶段及原因", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    api.on("GET", "/api/v1/admin/curation/progress", () => sampleResponse("curation/redo-run-layer-skipped"));
    renderApp({ path: "/settings/library" });

    const processing = within(await group("全库处理"));
    expect(await processing.findByText(/完成 · 模型修正已关闭，已跳过；模型判断已关闭，已跳过$/)).toBeTruthy();
  });

  it("显示外部查询的状态；按可重查发行数确认后提交一次并显示结果", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.releases = { total: 10, processed: 6, matched: 4, unmatched: 1, conflict: 1, try_later: 2, query_error: 1, recheckable: 3 };
    const path = "/api/v1/admin/curation/recheck";
    api.on("POST", path, () => jsonResponse(200, { count: 3 }));
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });

    const processing = within(await group("全库处理"));
    const open = await processing.findByRole("button", { name: "开始重新查询" });
    expect(processing.getByText("外部查询")).toBeTruthy();
    expect(processing.getByText(/^未匹配 1 ·/).textContent).toBe("未匹配 1 · 有冲突 1 · 查询出错 1 · 等待重试 2");
    for (const name of ["有冲突 1", "查询出错 1"]) expect(processing.getByRole("link", { name }).getAttribute("href")).toBe("/inbox?category=source");
    expect(processing.queryByRole("link", { name: "前往启用" })).toBeNull();
    await user.click(open);
    const dialog = within(await screen.findByRole("dialog", { name: "重新查询？" }));
    expect(dialog.getByText("将重新查询 3 张专辑：未匹配、有冲突、查询出错和已搁置的专辑，以及只匹配到发行组或发行存疑的专辑。已确定匹配到发行的专辑保持不变。")).toBeTruthy();
    expect(api.requestsTo("POST", path)).toHaveLength(0);
    await user.click(dialog.getByRole("button", { name: "取消" }));
    expect(api.requestsTo("POST", path)).toHaveLength(0);

    await user.click(open);
    const confirmed = within(await screen.findByRole("dialog", { name: "重新查询？" }));
    await user.click(confirmed.getByRole("button", { name: "重新查询" }));
    expect(await screen.findByText("已将 3 张专辑加入重新查询队列，结果将由后台写入")).toBeTruthy();
    const requests = api.requestsTo("POST", path);
    expect(requests).toHaveLength(1);
    expect(requests[0]?.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/);
  });

  it("按程序扫描、模型修正、外部查询、模型判断、全库重扫、写入文件标签、每天自动扫描的顺序显示七行", async () => {
    const { curation } = setup();
    enableCuration(curation);
    renderApp({ path: "/settings/library" });
    const processing = within(await screen.findByRole("list", { name: "全库处理" }));
    await processing.findByRole("button", { name: "开始重新判断" });
    const names = ["程序扫描", "模型修正", "外部查询", "模型判断", "全库重扫", "写入文件标签", "每天自动扫描"];
    expect(processing.getAllByRole("listitem")).toEqual(
      names.map((name) => processing.getByText(name, { exact: true }).closest("li")),
    );
  });

  it("没有可重查或搁置项时，三行现状为空，停用按钮点击不发请求", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.releases = { ...curation.releases, recheckable: 0 };
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });
    const processing = within(await screen.findByRole("list", { name: "全库处理" }));
    for (const [name, action, path] of [
      ["外部查询", "重新查询", "/api/v1/admin/curation/recheck"],
      ["模型判断", "重新判断", "/api/v1/admin/curation/shelved/retry"],
      ["模型修正", "重新修正", "/api/v1/admin/curation/corrections/retry"],
    ] as const) {
      const button = await processing.findByRole("button", { name: `开始${action}` });
      const row = button.closest("li");
      if (row === null) throw new Error(`缺少${name}行`);
      expect(within(row).getByText(name, { exact: true })).toBeTruthy();
      expect(row.querySelector(`.${processStyles.status}`)?.textContent ?? "").toBe("");
      expect(button.getAttribute("aria-disabled")).toBe("true");
      expect(button.hasAttribute("disabled")).toBe(false);
      await user.click(button);
      expect(api.requestsTo("POST", path)).toHaveLength(0);
    }
    expect(screen.queryByRole("dialog", { name: "重新查询？" })).toBeNull();
  });

  it("重新判断把全部搁置项放回待判断，并显示重新判断的数量", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.model.items = { ...curation.model.items, shelved: 2 };
    const path = "/api/v1/admin/curation/shelved/retry";
    api.on("POST", path, () => {
      const { shelved, waiting_model } = curation.model.items;
      curation.model.items = { ...curation.model.items, shelved: 0, waiting_model: waiting_model + shelved };
      return jsonResponse(200, { count: shelved });
    });
    renderApp({ path: "/settings/library" });
    const processing = within(await group("全库处理"));
    expect(await processing.findByText("搁置 2 项")).toBeTruthy();
    expect(processing.getByText("模型判断")).toBeTruthy();
    await userEvent.click(processing.getByRole("button", { name: "开始重新判断" }));
    expect(await screen.findByText("已将 2 项重新加入队列，模型稍后将重新判断")).toBeTruthy();
    await waitFor(() => {
      expect(processing.queryByText("搁置 2 项")).toBeNull();
      expect(processing.getByRole("button", { name: "开始重新判断" }).getAttribute("aria-disabled")).toBe("true");
    });
    expect(api.requestsTo("POST", path)).toHaveLength(1);
  });

  it("重新修正放回搁置的目录并显示成功提示", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.corrections.progress = { ...curation.corrections.progress, waiting: 3, shelved: 2 };
    renderApp({ path: "/settings/library" });
    const processing = within(await group("全库处理"));
    expect(await processing.findByText("搁置 2 个目录")).toBeTruthy();
    expect(processing.getByText("模型修正")).toBeTruthy();
    await userEvent.click(processing.getByRole("button", { name: "开始重新修正" }));
    expect(await screen.findByText("已重新加入待修正队列，模型稍后将重新修正这些目录。")).toBeTruthy();
    await waitFor(() => {
      expect(processing.queryByText("搁置 2 个目录")).toBeNull();
      expect(processing.getByRole("button", { name: "开始重新修正" }).getAttribute("aria-disabled")).toBe("true");
    });
    expect(api.requestsTo("POST", "/api/v1/admin/curation/corrections/retry")).toHaveLength(1);
  });
});

describe("自动整理：搁置项逐项重试", () => {

  it("搁置项展开后显示中文原因和时间，保留逐项重试入口", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.model.items = { ...curation.model.items, shelved: 2 };
    const shelved_at = "2026-01-05T08:30:00Z";
    let items = [
      { id: "00000000-0000-4000-8000-0000000000a1", release_id: releaseOf(albumA()), title: "合成专辑甲", artist: "合成乐团", reason: "no_result", detail: "", shelved_at },
      { id: "00000000-0000-4000-8000-0000000000a2", release_id: releaseOf(albumB()), title: "合成专辑乙", artist: "合成乐团", reason: "content_too_long", detail: "", shelved_at },
    ];
    const single = `/api/v1/admin/curation/shelved/${items[0]?.id}/retry`;
    api.on("GET", "/api/v1/admin/curation/shelved?page=1&page_size=20", () => jsonResponse(200, { items, pagination: { page: 1, page_size: 20, total: items.length } }));
    api.on("POST", single, () => {
      items = items.slice(1);
      return jsonResponse(200, { count: 1 });
    });
    const user = userEvent.setup();
    renderApp({ path: "/settings/background" });

    const model = within(await group("模型整理"));
    await user.click(await model.findByText("搁置项"));
    const title = await model.findByText("合成专辑甲");
    expect(model.queryByRole("button", { name: "重试全部搁置项" })).toBeNull();
    const row = title.closest("li");
    if (row === null) throw new Error("缺少搁置项");
    expect(row.textContent).toContain("合成乐团 · 模型未提交结果");
    expect(within(row).getByText(formatDateTime(shelved_at)).getAttribute("datetime")).toBe(shelved_at);

    await user.click(model.getByRole("button", { name: "重试：合成专辑甲" }));
    await waitFor(() => expect(model.queryByText("合成专辑甲")).toBeNull());
    expect(model.getByText("合成专辑乙")).toBeTruthy();
    expect(api.requestsTo("POST", single)).toHaveLength(1);
    expect(api.requestsTo("POST", "/api/v1/admin/curation/shelved/retry")).toHaveLength(0);
  });
});

describe("曲库流程的队列状态", () => {
  const queue = (id: CurationQueueDTO["id"]) => ({
    id,
    state: "idle" as const,
    remaining: 0,
    ready: 0,
    successful_requests_per_second: null,
    completed_items_per_second: null,
    eta_seconds: 0,
    pause_reason: null,
    source: null,
    retry_at: null,
  });

  it("曲库流程的补全步骤在还有待做的队列时说明实际状态", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.queues = [
      queue("release"),
      { ...queue("artwork"), remaining: 2, eta_seconds: null, pause_reason: "waiting_for_stability" },
      { ...queue("lyrics"), state: "paused", remaining: 5, eta_seconds: null, pause_reason: "rate_limited", source: "lrclib" },
      queue("artist_media"),
      queue("fingerprint"),
      queue("plugin_release"),
      queue("album_description"),
    ];
    renderApp({ path: "/settings/library" });
    const flow = within(await screen.findByRole("list", { name: "曲库的处理流程" }));
    const enrich = await flow.findByRole("link", { name: "补全：封面等待中，歌词限流" });
    expect(enrich.getAttribute("aria-label")).toBe("补全：封面等待中，歌词限流");
  });
});

describe("放宽规则匹配", () => {
  const relaxedOf = (index: number, overrides: Partial<RelaxedMatchDTO> = {}): RelaxedMatchDTO => ({
    source: "musicbrainz", method: "search", relaxed: true, object_type: "release_group_match",
    operation_id: `00000000-0000-4000-9000-${String(index).padStart(12, "0")}`,
    external_id: `00000000-0000-4000-8000-${String(index).padStart(12, "0")}`,
    local: { fields: { title: `合成专辑 ${index}` }, tracks: [] },
    external: null, external_edition: null, basis: null, verification: null, rule: null,
    release_id: `00000000-0000-4000-a000-${String(index).padStart(12, "0")}`,
    group_id: `00000000-0000-4000-b000-${String(index).padStart(12, "0")}`,
    title: `合成专辑 ${index}`,
    artwork: null,
    artist: "合成乐队",
    accepted_differences: ["barcode_mismatch", "duration_soft"],
    version_uncertain: true,
    level: "release_group",
    checked_at: `2026-01-0${(index % 9) + 1}T08:00:00Z`,
    ...overrides,
  });

  it("流程条将待你决定的现状分成两段，链接仍读出完整现状", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.releases = { ...curation.releases, total: 5, processed: 5, matched: 2, conflict: 3 };
    curation.relaxed = [relaxedOf(1), relaxedOf(2)];
    renderApp({ path: "/settings/library" });

    const flow = within(await screen.findByRole("list", { name: "曲库的处理流程" }));
    const step = await flow.findByRole("link", { name: "待你决定：3 张有冲突，2 张放宽匹配" });
    const conflicts = within(step).getByText("3 张有冲突", { selector: "span" });
    const relaxed = within(step).getByText("2 张放宽匹配", { selector: "span" });
    expect(conflicts.nextElementSibling).toBe(relaxed);
    expect(step.getAttribute("href")).toBe("/inbox?category=source");
  });
});

describe("模型修正（ADR 0010）", () => {
  const progressOf = (overrides: Partial<CurationData["corrections"]["progress"]> = {}) => ({
    waiting: 4,
    in_progress: 1,
    shelved: 0,
    rejection_rate: 0.04,
    pause_reason: null,
    reason_detail: null,
    redo_waiting: 0,
    ...overrides,
  });

  it("模型修正显示自动暂停原因，继续修正发送重试请求", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.corrections.progress = progressOf({ shelved: 2, rejection_rate: 0.31, pause_reason: "correction_rejections", reason_detail: "最近完成范围的拒绝率超过 25%" });
    curation.corrections.summary = { corrected_releases: 1, written_fields: 2 };
    const user = userEvent.setup();
    renderApp({ path: "/settings/background" });
    const model = within(await group("模型整理"));
    const link = await model.findByRole("link", { name: "已修正 1 张，在已处理中查看" });
    expect(link.getAttribute("href")).toBe("/inbox?view=done&category=corrected");
    expect(model.getByText(/核对时被拒绝的比例过高（31%），已自动暂停/)).toBeTruthy();
    await user.click(model.getByRole("button", { name: "继续修正" }));
    await waitFor(() => expect(model.queryByRole("button", { name: "继续修正" })).toBeNull());
    expect(api.requestsTo("POST", "/api/v1/admin/curation/corrections/retry")).toHaveLength(1);
  });

  it("没有待修正目录时仍保留已修正张数链接", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.corrections.progress = progressOf({ waiting: 0, in_progress: 0, shelved: 2 });
    curation.corrections.summary = { corrected_releases: 1, written_fields: 2 };
    renderApp({ path: "/settings/background" });
    const model = within(await group("模型整理"));
    expect((await model.findByRole("link", { name: "已修正 1 张，在已处理中查看" })).getAttribute("href")).toBe("/inbox?view=done&category=corrected");
  });
});

describe("外部源", () => {
  it("外部源只列内置来源，插件仍出现在来源先后", async () => {
    const { api, curation } = setup();
    curation.sources.push(pluginSource);
    api.on("GET", "/api/v1/admin/curation/source-order", () => sampleResponse("curation/source-order/default"));
    renderApp({ path: "/settings/library?tab=sources" });

    const sources = within(await group("外部来源"));
    expect(await sources.findByRole("switch", { name: "MusicBrainz" })).toBeTruthy();
    expect(sources.queryByText(/示例歌词源/)).toBeNull();
    expect(sources.queryByRole("switch", { name: /示例歌词源/ })).toBeNull();
    const order = within(await group("来源顺序"));
    const lyrics = within(await order.findByRole("list", { name: "歌词的来源顺序" }));
    expect(lyrics.getByText("示例歌词源（插件）")).toBeTruthy();
    expect(screen.queryByRole("region", { name: /^(插件|已安装)$/ })).toBeNull();
    expect(screen.queryByRole("button", { name: "上传插件" })).toBeNull();
    expect(api.requestsTo("GET", "/api/v1/admin/plugins")).toHaveLength(0);
  });

  it("总开关关着时在分组层面说明；开关即改即存，关着的源不另写原因", async () => {
    const { api, curation } = setup();
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=sources" });
    const sources = await group("外部来源");
    expect(await within(sources).findByText("自动整理未启用，后台不会使用任何外部来源。")).toBeTruthy();
    enableCuration(curation);
    await user.click(await within(sources).findByRole("switch", { name: "LRCLIB" }));
    await waitFor(() => expect(api.requestsTo("PUT", "/api/v1/admin/curation/sources/lrclib")[0]?.body).toEqual({ enabled: false }));
    const lrclib = within(sources).getByRole<HTMLInputElement>("switch", { name: "LRCLIB" });
    await waitFor(() => expect(lrclib.checked).toBe(false));
    expect(document.getElementById(lrclib.getAttribute("aria-describedby") ?? "")?.textContent).toBe("歌词");
  });

  it("按来源撤销：确认后分段撤销直到做完，结果写出撤了多少；查看改动进入按来源筛选的操作记录", async () => {
    const { api, governance, curation } = setup();
    seedBatchOperations(governance, curation);
    curation.revertPageSize = 1;
    const user = userEvent.setup();
    const { history } = renderApp({ path: "/settings/library?tab=sources" });
    const sources = await group("外部来源");
    await user.click(await within(sources).findByRole("button", { name: "MusicBrainz 的更多操作" }));
    await user.click(await screen.findByRole("menuitem", { name: "撤销来自 MusicBrainz 的全部自动修改" }));
    const dialog = await screen.findByRole("dialog", { name: "撤销来自 MusicBrainz 的全部自动修改？" });
    expect(await within(dialog).findByText(/撤销来自 MusicBrainz 的 2 条自动修改/)).toBeTruthy();
    expect(within(dialog).getByText(/此来源仍处于启用状态/)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "撤销" }));
    expect(await screen.findByText(/撤销 2 条。/)).toBeTruthy();
    const calls = api.requestsTo("POST", "/api/v1/admin/curation/reverts");
    expect(calls).toHaveLength(2);
    expect(calls[0]?.body).toEqual({ scope: { kind: "provider", provider: "musicbrainz" } });
    expect((calls[1]?.body as { cursor?: string }).cursor).toBeTypeOf("string");
    expect(calls[0]?.headers.get("Idempotency-Key")).toBe(calls[1]?.headers.get("Idempotency-Key"));

    await user.click(within(sources).getByRole("button", { name: "MusicBrainz 的更多操作" }));
    await user.click(await screen.findByRole("menuitem", { name: "查看来自 MusicBrainz 的修改" }));
    await waitFor(() => expect(history.location.pathname).toBe("/settings/operations"));
    expect(history.location.search).toContain("provider=musicbrainz");
    expect(await screen.findByText("只显示来自 MusicBrainz 的自动整理的记录。")).toBeTruthy();
  });
});

describe("AcoustID 与两把密钥", () => {
  const acoustid = (curation: CurationData) => curation.sources.find((source) => source.id === "acoustid");

  it("确认框写明 AcoustID 收到什么，密钥没填全时注明“填入密钥后”", async () => {
    setup();
    const user = userEvent.setup();
    renderApp({ path: "/settings/background" });
    await user.click(await screen.findByRole("switch", { name: "自动整理" }));
    const dialog = await screen.findByRole("dialog", { name: "启用自动整理？" });
    const item = within(dialog).getByText("AcoustID").closest("li");
    expect(item?.textContent).toBe("AcoustID（填入密钥后）：由音频计算出的声学指纹（无法还原为音频）和时长，以及应用密钥和你填写的用户密钥");
  });

  it("两把密钥分别填写、更换与清除：只显示末四位；都填了才可用；AcoustID 没有“来自它的改动”的菜单", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=sources" });
    const sources = await group("外部来源");
    expect(await within(sources).findByText("填写下方密钥后才能使用。")).toBeTruthy();
    expect(within(sources).queryByRole("button", { name: "AcoustID 的更多操作" })).toBeNull();
    // 没填的密钥直接是输入框（占位“未填写”），说明写去哪里申请；输入了内容才出现 ✓。
    expect(within(sources).getAllByPlaceholderText("未填写")).toHaveLength(2);
    expect(within(sources).getByRole("link", { name: "注册一个应用" }).getAttribute("href")).toBe("https://acoustid.org/new-application");
    expect(within(sources).getByRole("link", { name: "此页面" }).getAttribute("href")).toBe("https://acoustid.org/api-key");

    const application = within(sources).getByLabelText("应用密钥", { selector: "input" });
    const sourceCell = within(sources).getByRole("switch", { name: "AcoustID" }).closest(`.${sourceStyles.sourceCell}`);
    const keyBlock = application.closest(`.${sourceStyles.sourceKeys}`);
    if (!(keyBlock instanceof HTMLElement)) throw new Error("找不到 AcoustID 的密钥区");
    expect(sourceCell?.nextElementSibling).toBe(keyBlock);
    expect(within(keyBlock).getByLabelText("用户密钥", { selector: "input" })).toBeTruthy();
    expect(within(sources).queryByRole("button", { name: "保存 AcoustID 的应用密钥" })).toBeNull();
    await user.type(application, "  abcdEFGH1234  ");
    await user.click(within(sources).getByRole("button", { name: "保存 AcoustID 的应用密钥" }));
    await waitFor(() => expect(api.requestsTo("PUT", "/api/v1/admin/curation/sources/acoustid/keys/application")[0]?.body).toEqual({ key: "abcdEFGH1234" }));
    expect(await within(sources).findByText("已保存，末四位 1234")).toBeTruthy();
    // 保存后焦点回到框上（整个框是“更换”按钮）。
    await waitFor(() => expect(document.activeElement).toBe(within(sources).getByRole("button", { name: "更换 AcoustID 的应用密钥" })));
    // 只填了一把仍不可用；填好的那把不再显示去哪里申请。
    expect(within(sources).getByText("填写下方密钥后才能使用。")).toBeTruthy();
    expect(within(sources).queryByRole("link", { name: "注册一个应用" })).toBeNull();

    // Enter 也保存。
    await user.type(within(sources).getByLabelText("用户密钥", { selector: "input" }), "userKEY9876{Enter}");
    expect(await within(sources).findByText("已保存，末四位 9876")).toBeTruthy();
    expect(within(sources).queryByText("填写下方密钥后才能使用。")).toBeNull();
    expect(within(sources).queryByPlaceholderText("未填写")).toBeNull();

    // 点框就地更换，焦点进输入框；✕ 或 Esc 取消，焦点回到框上。
    await user.click(within(sources).getByRole("button", { name: "更换 AcoustID 的应用密钥" }));
    expect(document.activeElement).toBe(within(sources).getByLabelText("应用密钥", { selector: "input" }));
    await user.click(within(sources).getByRole("button", { name: "取消更换" }));
    expect(within(sources).getByText("已保存，末四位 1234")).toBeTruthy();
    await waitFor(() => expect(document.activeElement).toBe(within(sources).getByRole("button", { name: "更换 AcoustID 的应用密钥" })));
    await user.click(within(sources).getByRole("button", { name: "更换 AcoustID 的应用密钥" }));
    await user.keyboard("{Escape}");
    expect(within(sources).getByText("已保存，末四位 1234")).toBeTruthy();

    await user.click(within(sources).getByRole("button", { name: "清除 AcoustID 的用户密钥" }));
    await waitFor(() => expect(api.requestsTo("DELETE", "/api/v1/admin/curation/sources/acoustid/keys/user")).toHaveLength(1));
    expect((await within(sources).findByLabelText<HTMLInputElement>("用户密钥", { selector: "input" })).placeholder).toBe("未填写");
    expect(within(sources).getByText("已保存，末四位 1234")).toBeTruthy();
    expect(within(sources).getByText("填写下方密钥后才能使用。")).toBeTruthy();
  });

  it("镜像内置应用密钥时只有用户密钥一行，填上就可用", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    const source = acoustid(curation);
    if (source?.keys === undefined) throw new Error("缺少 AcoustID 的密钥");
    source.keys = source.keys.filter((key) => key.name === "user");
    refreshSources(curation);
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=sources" });
    const sources = await group("外部来源");
    expect(await within(sources).findByText("填写下方密钥后才能使用。")).toBeTruthy();
    expect(within(sources).queryByLabelText("应用密钥", { selector: "input" })).toBeNull();
    expect(within(sources).queryByRole("link", { name: "注册一个应用" })).toBeNull();

    await user.type(within(sources).getByLabelText("用户密钥", { selector: "input" }), "userKEY9876");
    await user.click(within(sources).getByRole("button", { name: "保存 AcoustID 的用户密钥" }));
    await waitFor(() => expect(api.requestsTo("PUT", "/api/v1/admin/curation/sources/acoustid/keys/user")[0]?.body).toEqual({ key: "userKEY9876" }));
    expect(await within(sources).findByText("已保存，末四位 9876")).toBeTruthy();
    expect(within(sources).queryByText("填写下方密钥后才能使用。")).toBeNull();
  });

  it("某一把无效、指纹工具不可用时写出原因；关掉 AcoustID 后密钥的行不出现", async () => {
    const { curation } = setup();
    enableCuration(curation);
    const source = acoustid(curation);
    if (source === undefined) throw new Error("缺少 AcoustID");
    source.keys = [
      { configured: true, last_four: "wxyz", name: "application", status: "valid" },
      { configured: true, last_four: "u123", name: "user", status: "invalid" },
    ];
    refreshSources(curation);
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=sources" });
    const sources = await group("外部来源");
    expect(await within(sources).findByText("密钥无效，请重新填写。")).toBeTruthy();
    expect(within(sources).getAllByText(/AcoustID 拒绝了此密钥/)).toHaveLength(1);
    expect(within(sources).getByText("已保存，末四位 u123")).toBeTruthy();

    await user.click(within(sources).getByRole("switch", { name: "AcoustID" }));
    await waitFor(() => expect(within(sources).queryByText("已保存，末四位 wxyz")).toBeNull());
    await waitFor(() => expect(within(sources).queryByText("密钥无效，请重新填写。")).toBeNull());
    expect(document.getElementById(within(sources).getByRole("switch", { name: "AcoustID" }).getAttribute("aria-describedby") ?? "")?.textContent).toBe("声学指纹");
  });

  it("服务器缺少指纹工具时说明不能使用", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.fingerprintAvailable = false;
    refreshSources(curation);
    renderApp({ path: "/settings/library?tab=sources" });
    const sources = await group("外部来源");
    expect(await within(sources).findByText("此服务器缺少指纹工具（fpcalc），暂时无法使用。")).toBeTruthy();
  });

  it("内置的应用密钥被拒时说明升级后恢复", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.bundledKeyRejected = true;
    refreshSources(curation);
    renderApp({ path: "/settings/library?tab=sources" });
    const sources = await group("外部来源");
    expect(await within(sources).findByText("AcoustID 拒绝了 ROOMusic 内置的应用密钥，升级到新版本后即可恢复。")).toBeTruthy();
  });

  it("保存失败时就近提示是哪一把，输入框保留", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    api.on("PUT", "/api/v1/admin/curation/sources/acoustid/keys/user", () => jsonResponse(400, { error: { code: "invalid_input", message: "密钥无效" }, request_id: "r1" }));
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=sources" });
    const sources = await group("外部来源");
    await user.type(await within(sources).findByLabelText("用户密钥", { selector: "input" }), "bad key");
    await user.click(within(sources).getByRole("button", { name: "保存 AcoustID 的用户密钥" }));
    expect(await within(sources).findByText("无法保存用户密钥")).toBeTruthy();
    expect((within(sources).getByLabelText("用户密钥") as HTMLInputElement).value).toBe("bad key");
  });
});

describe("批次", () => {
  it("列出批次；撤销这一批后读到权威总数", async () => {
    const { api, governance, curation } = setup();
    seedBatchOperations(governance, curation);
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=records&log=batches" });
    const batches = await group("批次");
    const table = await within(batches).findByRole("table", { name: "自动整理的批次" });
    expect(within(table).getAllByRole("row")).toHaveLength(2);
    await user.click(within(table).getByRole("button", { name: /开始的批次的操作/ }));
    await user.click(await screen.findByRole("menuitem", { name: "撤销此批次" }));
    const dialog = await screen.findByRole("dialog", { name: "撤销此批次？" });
    expect(within(dialog).getByText(/可撤销的 2 条自动修改/)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "撤销" }));
    expect(await screen.findByText(/此批次共 2 条，已撤销 2 条/)).toBeTruthy();
    expect(api.requestsTo("GET", `/api/v1/admin/curation/batches/${BATCH}`)).toHaveLength(1);
    expect(within(batches).getByRole("link", { name: "查看全部自动修改" }).getAttribute("href")).toBe("/settings/operations?source=curation");
  });

  it("没有批次时写空态", async () => {
    setup();
    renderApp({ path: "/settings/library?tab=records&log=batches" });
    expect(await within(await group("批次")).findByText("还没有自动整理的记录。")).toBeTruthy();
  });
});

describe("不再提出", () => {
  it("列出标记（封面的一对只显示一行），清除前确认，清除后列表刷新", async () => {
    const { api, curation } = setup();
    const operation = "00000000-0000-4000-8000-0000000000c9";
    seedSuppression(curation, { id: "00000000-0000-4000-8000-0000000000d1", target_type: "release", target_id: releaseOf(albumA()), subject: "year", value: { mode: "set", value: 1999 }, operation_id: operation, created_at: "2026-01-05T00:00:00Z" });
    seedSuppression(curation, { id: "00000000-0000-4000-8000-0000000000d2", target_type: "release", target_id: releaseOf(albumB()), subject: "artwork", value: { source: "coverartarchive", external_id: "42" }, operation_id: operation, created_at: "2026-01-05T00:00:01Z" });
    seedSuppression(curation, { id: "00000000-0000-4000-8000-0000000000d3", target_type: "release", target_id: releaseOf(albumB()), subject: "artwork_source", value: { source: "coverartarchive", external_id: "42" }, operation_id: operation, created_at: "2026-01-05T00:00:01Z" });
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=records&log=markers" });
    const markers = await group("已忽略");
    const table = await within(markers).findByRole("table", { name: "已忽略的修改" });
    expect(within(table).getAllByRole("row")).toHaveLength(3);
    expect(within(table).getByText("1999")).toBeTruthy();
    expect(within(table).getByText("Cover Art Archive · 42")).toBeTruthy();
    await user.click(within(table).getByRole("button", { name: /的封面标记/ }));
    await user.click(within(await screen.findByRole("dialog", { name: "取消忽略此项？" })).getByRole("button", { name: "取消忽略" }));
    await waitFor(() => expect(within(markers).getAllByRole("row")).toHaveLength(2));
    expect(api.requestsTo("DELETE", /\/suppressions\//)).toHaveLength(1);
    expect(curation.suppressions.map((item) => item.subject)).toEqual(["year"]);
  });

  it("撤销模型修正、模型归组和只认到专辑的匹配留下的标记都能列出", async () => {
    const { curation } = setup();
    const seed = (last: string, item: Pick<Parameters<typeof seedSuppression>[1], "target_type" | "target_id" | "subject" | "value">) =>
      seedSuppression(curation, { ...item, id: `00000000-0000-4000-8000-0000000000${last}`, operation_id: null, created_at: "2026-01-05T00:00:00Z" });
    const root = "00000000-0000-4000-8000-0000000000e0";
    seed("e1", { target_type: "release", target_id: releaseOf(albumA()), subject: "correction_alias", value: "Sample Alias" });
    seed("e2", { target_type: "release_group_match", target_id: releaseOf(albumB()), subject: "external_link", value: { source: "musicbrainz", external_id: "group-1" } });
    const files = Array.from({ length: 120 }, (_, index) => ({ path: `甲/专辑/${index}.flac`, file: `甲/专辑/${index}.flac`, album: "1", disc: 1, track: index + 1, size: 1, modified: 1, root_id: root }));
    seed("e3", { target_type: "library_root", target_id: root, subject: "local_model_grouping", value: files });
    renderApp({ path: "/settings/library?tab=records&log=markers" });
    const table = await within(await group("已忽略")).findByRole("table", { name: "已忽略的修改" });
    const cells = within(table).getAllByRole("row").slice(1).map((row) => within(row).getAllByRole("cell").slice(0, 3).map((cell) => cell.textContent));
    expect(cells).toEqual([
      ["音乐目录", "模型归组", "甲/专辑 · 按模型判断将 120 个文件归为一张专辑"],
      [expect.stringContaining("发行"), "外部匹配", "MusicBrainz · group-1"],
      [expect.stringContaining("发行"), "模型修正的别名", "Sample Alias"],
    ]);
    expect(within(table).getAllByRole("link").map((link) => link.getAttribute("href"))).toEqual([albumB(), albumA()].map((album) => `/settings/operations?release=${releaseOf(album)}`));
  });
});

describe("操作记录的自动整理筛选", () => {
  it("按批次筛选，显示依据；查看全部清掉筛选", async () => {
    const { governance, curation } = setup();
    seedBatchOperations(governance, curation);
    const user = userEvent.setup();
    const { history } = renderApp({ path: `/settings/operations?batch=${BATCH}` });
    expect(await screen.findByText("只显示此批次自动整理的记录。")).toBeTruthy();
    expect(await screen.findByText("依据：MusicBrainz 发行，依据条码")).toBeTruthy();
    expect(screen.getAllByRole("img", { name: "自动整理 · MusicBrainz" })).toHaveLength(2);
    await user.click(screen.getByRole("link", { name: "查看全部记录" }));
    await waitFor(() => expect(history.location.search).toBe(""));
  });
});

describe("概览", () => {
  /** “开始使用”清单里可选的自动整理；清单要读管家设置，这里给接上模型的样本。 */
  async function curationStep(api: ReturnType<typeof setup>["api"]) {
    api.on("GET", "/api/v1/me/steward/settings", () => sampleResponse("steward/settings-saved"));
    renderApp({ path: "/" });
    const list = await screen.findByRole("region", { name: "开始使用" });
    const optional = within(list).getByRole("list", { name: "可选的设置" });
    const row = within(optional).getByText("自动整理", { exact: true }).closest("li");
    if (row === null) throw new Error("清单里没有自动整理");
    return row;
  }

  it("从未打开过：管理员的“开始使用”清单里自动整理一步未完成，去设置到后台处理", async () => {
    const { api } = setup();
    const row = await curationStep(api);
    expect(row.textContent).toBe("自动整理自动补全封面、歌词和缺失的信息，每一项都可以撤销去设置");
    expect(within(row).getByRole("link", { name: "去设置" }).getAttribute("href")).toBe("/settings/background");
  });

  it("打开过之后这一步打勾（目录还没加时清单仍在）", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    api.on("GET", "/api/v1/library-roots", () => sampleResponse("library-roots/list-empty"));
    const row = await curationStep(api);
    expect(row.textContent).toBe("自动整理已打开，已完成");
  });

  it("成员看不到清单，也不请求自动整理设置", async () => {
    const { api } = setup({ role: "user" });
    renderApp({ path: "/" });
    expect(await screen.findByRole("heading", { level: 1, name: "概览" })).toBeTruthy();
    await screen.findByRole("region", { name: "资料库状态" });
    expect(screen.queryByRole("region", { name: "开始使用" })).toBeNull();
    expect(api.requestsTo("GET", "/api/v1/admin/curation/settings")).toHaveLength(0);
  });
});

describe("模型判断（E2）", () => {
  it("从未打开过时模型两层开关停用并说明原因", async () => {
    setup();
    renderApp({ path: "/settings/background" });
    const model = await group("模型整理");
    for (const name of ["模型修正", "模型判断"]) {
      expect(await within(model).findByRole("switch", { name, description: "需要先开启自动整理。" })).toHaveProperty("disabled", true);
    }
    expect(within(model).queryByRole("textbox")).toBeNull();
  });

  it("状态与原因：开启者是自己时链接 Agent 设置；用量条按上限；最近的会话", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.model.state = "unavailable";
    curation.model.unavailableReason = "not_configured";
    curation.model.today = { input_tokens: 1_500_000, output_tokens: 500_000 };
    curation.model.items = { in_progress: 2, shelved: 1, waiting_human: 0, waiting_model: 3 };
    curation.conversations = [
      {
        created_at: "2026-01-05T08:00:00Z",
        id: "00000000-0000-4000-9000-000000000099",
        item_counts: { in_progress: 2 },
        kind: "curation",
        last_read_at: null,
        last_run_finished_at: null,
        mode: "steward",
        model: "",
        pending_item_count: 0,
        run_status: "idle",
        status: "idle",
        title: "自动整理 01-05 08:00",
        unread: false,
        updated_at: "2026-01-05T08:10:00Z",
      },
      {
        created_at: "2026-01-05T07:00:00Z",
        id: "00000000-0000-4000-9000-000000000098",
        item_counts: {},
        kind: "diagnosis",
        last_read_at: null,
        last_run_finished_at: null,
        mode: "assistant",
        model: "",
        pending_item_count: 0,
        run_status: "idle",
        status: "idle",
        title: "问题调查",
        unread: false,
        updated_at: "2026-01-05T07:10:00Z",
      },
    ];
    renderApp({ path: "/settings/background" });
    const model = await group("模型整理");
    for (const name of ["模型修正", "模型判断", "模型补全"]) {
      expect(await within(model).findByRole("switch", { name, description: /尚未配置整理模型/ })).toHaveProperty("disabled", true);
    }
    expect(within(model).queryByRole("button", { name: "测试模型连接" })).toBeNull();
    expect(within(model).getAllByRole("link", { name: "前往 Agent 设置" }).map((link) => link.getAttribute("href"))).toEqual(["/settings/agent", "/settings/agent", "/settings/agent"]);
    const meter = within(model).getByRole("progressbar", { name: "今天的用量" });
    expect(meter.getAttribute("aria-valuenow")).toBe("2000000");
    expect(meter.getAttribute("aria-valuemax")).toBe("10000000");
    expect(within(model).getByText("搁置项")).toBeTruthy();
    expect((await within(model).findByRole("link", { name: "自动整理 01-05 08:00" })).getAttribute("href")).toBe("/steward/00000000-0000-4000-9000-000000000099");
    expect(within(model).getByRole("link", { name: "问题调查" }).getAttribute("href")).toBe("/steward/00000000-0000-4000-9000-000000000098");
  });

  it("今天分别显示未缓存输入、输出、缓存读取和创建，比例条使用全量输入和输出", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.model.today = { input_tokens: 3_200_000, output_tokens: 800_000, cached_input_tokens: 1_617_000, cache_write_tokens: 100_000 };
    renderApp({ path: "/settings/background" });
    const model = within(await group("模型整理"));
    const meter = await model.findByRole("progressbar", { name: "今天的用量" });
    expect(meter.getAttribute("aria-valuenow")).toBe("4000000");
    expect(model.getByTitle("共 4M / 10M token").contains(meter)).toBe(true);
    expect(model.getByText(/服务器日期 2026-01-05，不含管家对话。/)).toBeTruthy();
    for (const [name, display] of [
      ["输入（不含缓存） 1,483,000 token", "1.5M"],
      ["输出 800,000 token", "800K"],
      ["缓存读取 1,617,000 token，命中 51%", "1.6M"],
      ["缓存创建 100,000 token", "100K"],
    ] as const) {
      const cell = model.getByRole("img", { name });
      expect(within(cell).getByText(display, { exact: true })).toBeTruthy();
      expect(cell.hasAttribute("data-zero")).toBe(false);
    }
    expect(model.getByText("命中 51%", { exact: true })).toBeTruthy();
  });

  it("今天用量全为零时四格均转灰，输入为零时省略命中率", async () => {
    const { curation } = setup();
    enableCuration(curation);
    renderApp({ path: "/settings/background" });
    const model = within(await group("模型整理"));
    for (const label of ["输入（不含缓存）", "输出", "缓存读取", "缓存创建"]) {
      const cell = await model.findByRole("img", { name: `${label} 0 token` });
      expect(within(cell).getByText("0", { exact: true })).toBeTruthy();
      expect(cell.hasAttribute("data-zero")).toBe(true);
    }
    expect(model.queryByText(/^命中 \d+%$/)).toBeNull();
  });

  it("缓存读写的和超过总输入时，未缓存输入仍显示零", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.model.today = { input_tokens: 100, output_tokens: 10, cached_input_tokens: 80, cache_write_tokens: 30 };
    renderApp({ path: "/settings/background" });
    const model = within(await group("模型整理"));
    const input = await model.findByRole("img", { name: "输入（不含缓存） 0 token" });
    expect(input.hasAttribute("data-zero")).toBe(true);
    expect(model.getByRole("img", { name: "缓存读取 80 token，命中 80%" })).toBeTruthy();
  });

  const retryAt = new Date(2026, 0, 5, 8, 30).toISOString();

  it.each([
    {
      kind: "configuration",
      detail: "合成密钥已失效",
      retryAt: null,
      reason: "模型接口拒绝了请求（合成密钥已失效），修正配置或测试连接成功后继续",
    },
    {
      kind: "provider_quota",
      detail: null,
      retryAt,
      reason: "服务商额度或余额不足，2026-01-05 08:30 自动再试一次",
    },
    {
      kind: "temporary",
      detail: null,
      retryAt,
      reason: "服务商暂时出错，2026-01-05 08:30 再试",
    },
    {
      kind: "empty_replies",
      detail: "模型没有按要求的格式提交结果",
      retryAt: null,
      reason: "模型没有按要求的格式提交结果，测试连接成功后继续",
    },
  ] as const)("按 $kind 显示模型暂停的原因与恢复方式", async ({ reason, ...pause }) => {
    const { curation } = setup();
    enableCuration(curation);
    curation.model.state = "unavailable";
    curation.model.unavailableReason = "provider_error";
    curation.model.pause = pause;
    curation.model.canRetry = false;
    renderApp({ path: "/settings/background" });
    const model = within(await group("模型整理"));
    expect(await model.findByText(reason)).toBeTruthy();
    expect(model.queryByText(/模型接口最近出错了/)).toBeNull();
    expect(model.queryByRole("button", { name: "测试模型连接" })).toBeNull();
  });

  it("达到本地日限时在状态行只显示一句用量上限提示", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.model.state = "limit_reached";
    curation.model.pause = { kind: "daily_limit", detail: null, retryAt };
    curation.model.today = { input_tokens: 9_000_000, output_tokens: 1_000_000 };
    renderApp({ path: "/settings/background" });
    const model = within(await group("模型整理"));
    expect(await model.findByText(/已达上限，将于 2026-01-05 08:30 继续/)).toBeTruthy();
    expect(model.queryByText(/到了每日上限/)).toBeNull();
  });

  it("测试模型连接发出无请求体的 POST，成功后收起按钮和暂停原因", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.model.state = "unavailable";
    curation.model.pause = { kind: "configuration", detail: "合成接口拒绝认证", retryAt: null };
    curation.model.canRetry = true;
    const user = userEvent.setup();
    renderApp({ path: "/settings/background" });
    const model = within(await group("模型整理"));
    const pause = /合成接口拒绝认证/;
    expect(await model.findByText(pause)).toBeTruthy();
    await user.click(model.getByRole("button", { name: "测试模型连接" }));
    await waitFor(() => expect(model.queryByRole("button", { name: "测试模型连接" })).toBeNull());
    expect(model.queryByText(pause)).toBeNull();
    const requests = api.requestsTo("POST", "/api/v1/admin/curation/model/retry");
    expect(requests).toHaveLength(1);
    expect(requests[0]?.init.body).toBeUndefined();
    expect(curation.model.retries).toBe(1);
  });

  it("管理员自己没配模型、自动整理已由别人启用时，模型页在首次配置下仍有整理模型与限额；没启用时没有", async () => {
    const unconfigured = settingsOf({ endpoint: "", key_last_four: "", key_saved: false, model: "", protocol: "", probe_result: null, probed_at: null });
    const { api } = setup();
    api.on("GET", "/api/v1/me/steward/tokens", () => sampleResponse("steward/tokens/list"));
    installStewardApi(api, { settings: unconfigured });
    renderApp({ path: "/settings/agent" });
    expect(await group("设置模型")).toBeTruthy();
    await waitFor(() => expect(api.requestsTo("GET", "/api/v1/admin/curation/settings").length).toBeGreaterThan(0));
    expect(screen.queryByRole("region", { name: "模型用途" })).toBeNull();
  });

  it("自动整理已由别的管理员启用、当前管理员还没配模型：整理的几行单独成一组，可以手填与改限额", async () => {
    const unconfigured = settingsOf({ endpoint: "", key_last_four: "", key_saved: false, model: "", protocol: "", probe_result: null, probed_at: null });
    const { api, curation } = setup();
    enableCuration(curation);
    curation.settings = { ...curation.settings, enabled_by: { id: "00000000-0000-4000-8000-0000000000e9", username: "other-admin" } };
    const user = userEvent.setup();
    api.on("GET", "/api/v1/me/steward/tokens", () => sampleResponse("steward/tokens/list"));
    installStewardApi(api, { settings: unconfigured });
    renderApp({ path: "/settings/agent" });
    expect(await group("设置模型")).toBeTruthy();
    const uses = within(await group("模型用途"));
    expect(uses.queryByRole("button", { name: /^对话模型：/ })).toBeNull();
    await user.click(await uses.findByRole("button", { name: "整理模型：与对话相同" }));
    await user.type(screen.getByRole("combobox", { name: "整理模型" }), "their-model{Enter}");
    await waitFor(() => expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings").map(({ body }) => body)).toEqual([{ model: "their-model" }]));
    await user.click(uses.getByRole("button", { name: "整理限额" }));
    expect(uses.getByRole("spinbutton", { name: "同时运行" })).toBeTruthy();
  });

  it("开启者的审查模型与实际整理模型相同时，提示在“审查”中另选（U11）", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    const model = await openCurationModel(api, settingsOf({ review_model: "" }), { expand: false });
    expect(await model.findByRole("button", { name: "整理模型：与对话相同", description: "与审查模型相同，审查的独立性有限。建议在“审查”中选择其他模型。" })).toBeTruthy();
  });

  it("模型上下文封顶时，上下文长度一行写模型上下文与实际单次最多发送", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.model.contextWindow = 32768;
    const model = await openCurationModel(api);
    expect(await model.findByText("模型上下文 32768 token，单次实际最多发送 28672 token。")).toBeTruthy();
  });

  it("上下文长度显示本机提示，单次最多发送显示默认值，拒绝零、超过上限和小数", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    const user = userEvent.setup();
    const model = await openCurationModel(api);
    expect(await model.findByText("使用本机模型时，发送与回复之和不要超过模型服务实际加载的上下文长度。")).toBeTruthy();
    const input = model.getByRole("spinbutton", { name: "单次最多发送", description: "超出时分批发送。" });
    expect((input as HTMLInputElement).value).toBe("128000");
    for (const invalid of ["0", "1000000000001", "1.5"]) {
      await user.clear(input);
      await user.type(input, invalid);
      expect((input as HTMLInputElement).value).toBe(invalid);
      await user.keyboard("{Enter}");
      expect(model.getByText("请输入 1 到 1,000,000,000,000 之间的整数。")).toBeTruthy();
      expect(input.getAttribute("aria-invalid")).toBe("true");
    }
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")).toHaveLength(0);
  });

  it.each([
    { action: "点击保存", tokens: 1 },
    { action: "回车", tokens: 1_000_000_000_000 },
  ])("单次最多发送用$action提交合法值 $tokens", async ({ tokens, action }) => {
    const { api, curation } = setup();
    enableCuration(curation);
    const user = userEvent.setup();
    const model = await openCurationModel(api);
    const input = await model.findByRole("spinbutton", { name: "单次最多发送" });
    await user.clear(input);
    await user.type(input, String(tokens));
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")).toHaveLength(0);
    if (action === "回车") {
      await user.keyboard("{Enter}");
    } else {
      await user.tab();
      expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")).toHaveLength(0);
      await user.click(model.getByRole("button", { name: "保存" }));
    }
    expect(await savedToast()).not.toHaveLength(0);
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings").map((request) => request.body)).toEqual([{ max_request_tokens: tokens }]);
    expect(input).toHaveProperty("value", String(tokens));
  });

  it("单次最多回复默认不限，设置和清除时只提交回复上限", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    const user = userEvent.setup();
    const model = await openCurationModel(api);
    const field = within(await model.findByRole("group", { name: "单次最多回复" }));
    const unlimited = field.getByRole("checkbox", { name: "不限" });
    const input = field.getByRole("spinbutton", { name: "单次最多回复" });
    const save = model.getByRole("button", { name: "保存" });
    const requests = () => api.requestsTo("PUT", "/api/v1/admin/curation/settings").map(({ body }) => body);

    expect(unlimited).toHaveProperty("checked", true);
    expect(input).toHaveProperty("disabled", true);
    await user.click(unlimited);
    expect(input).toHaveProperty("disabled", false);
    await user.clear(input);
    await user.type(input, "4096");
    expect(requests()).toEqual([]);
    await user.click(save);
    await savedToast();
    expect(requests()).toEqual([{ max_output_tokens: 4096 }]);

    await user.click(unlimited);
    expect(input).toHaveProperty("disabled", true);
    await user.click(save);
    await savedToast();
    expect(requests()).toEqual([{ max_output_tokens: 4096 }, { max_output_tokens: null }]);
  });

  it("单次最多回复越界或为小数时显示错误，且不提交", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    const user = userEvent.setup();
    const model = await openCurationModel(api);
    const field = within(await model.findByRole("group", { name: "单次最多回复" }));
    const input = field.getByRole("spinbutton", { name: "单次最多回复" });
    await user.click(field.getByRole("checkbox", { name: "不限" }));
    for (const invalid of ["0", "1000000000001", "1.5"]) {
      await user.clear(input);
      await user.type(input, invalid);
      expect(input).toHaveProperty("value", invalid);
      await user.keyboard("{Enter}");
      expect(field.getByText("请输入 1 到 1,000,000,000,000 之间的整数。")).toBeTruthy();
      expect(input.getAttribute("aria-invalid")).toBe("true");
    }
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")).toHaveLength(0);
  });

  it("上下文长度显示有效的发送与回复合计，回复不限时隐藏合计", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.settings.max_request_tokens = 28_672;
    curation.settings.max_output_tokens = 4096;
    const user = userEvent.setup();
    const model = await openCurationModel(api);
    expect(await model.findByText("上下文长度")).toBeTruthy();
    expect(model.getByText("合计 32,768 token")).toBeTruthy();
    const field = within(model.getByRole("group", { name: "单次最多回复" }));
    await user.click(field.getByRole("checkbox", { name: "不限" }));
    expect(model.queryByText(/^合计 /)).toBeNull();
  });

  it("一起提交三个限额；上限越界时整份草稿不发送，保存后只提交再次改动的字段", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    const user = userEvent.setup();
    const model = await openCurationModel(api);
    const limit = await model.findByRole("spinbutton", { name: "每日上限" });
    const save = model.getByRole("button", { name: "保存" });
    const requests = () => api.requestsTo("PUT", "/api/v1/admin/curation/settings").map(({ body }) => body);
    expect(save).toHaveProperty("disabled", true);
    expect(model.getByText("整理和艺人联网每天共用 10M token，达到后当天不再发起新请求。")).toBeTruthy();
    expect(model.queryByText("联网每日上限")).toBeNull();

    const concurrency = model.getByRole("spinbutton", { name: "同时运行" });
    await user.clear(concurrency);
    await user.type(concurrency, "8");
    const requestSize = model.getByRole("spinbutton", { name: "单次最多发送" });
    await user.clear(requestSize);
    await user.type(requestSize, "64000");
    await user.clear(limit);
    await user.type(limit, "0");
    await user.tab();
    expect(model.getByText("有未保存的更改")).toBeTruthy();
    expect(requests()).toEqual([]);
    await user.click(save);
    expect(model.getByText("请输入 1 到 1,000,000 之间的整数。")).toBeTruthy();
    expect(requests()).toEqual([]);
    await user.clear(limit);
    await user.type(limit, "5{Enter}");
    expect(await savedToast()).not.toHaveLength(0);
    expect(requests()).toEqual([{ model_concurrency: 8, max_request_tokens: 64_000, daily_token_limit: 5_000_000 }]);
    expect(concurrency).toHaveProperty("value", "8");
    expect(model.getByText("整理和艺人联网每天共用 5M token，达到后当天不再发起新请求。")).toBeTruthy();

    const unlimited = within(model.getByRole("group", { name: "每日上限" })).getByRole("checkbox", { name: "不限" });
    await user.click(unlimited);
    expect(model.getByRole("spinbutton", { name: "每日上限" })).toHaveProperty("disabled", true);
    expect(requests()).toHaveLength(1);
    await user.click(model.getByRole("button", { name: "保存" }));
    expect(await model.findByText("不限：整理和艺人联网不受每日用量限制。")).toBeTruthy();
    expect(requests().slice(1)).toEqual([{ daily_token_limit: null }]);
    expect(model.queryByRole("progressbar", { name: "今天的用量" })).toBeNull();
    expect(save).toHaveProperty("disabled", true);
    expect(model.queryByText("有未保存的更改")).toBeNull();
    await user.click(unlimited);
    expect(document.activeElement).toBe(limit);
    await user.click(model.getByRole("button", { name: "放弃更改" }));
    expect(unlimited).toHaveProperty("checked", true);
    expect(requests()).toHaveLength(2);
  });

  it.each([
    { current: 10_000_000, unit: "M token", draft: "10", edit: "12", saved: 12_000_000 },
    { current: 1_500_000, unit: "K token", draft: "1500", edit: "1600", saved: 1_600_000 },
    { current: 1_555, unit: "token", draft: "1555", edit: "1863", saved: 1_863 },
    { current: null, unit: "M token", draft: "10", edit: "10", saved: 10_000_000 },
  ])("每日上限 $current 用 $unit 编辑并换算为 $saved", async ({ current, unit, draft, edit, saved }) => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.settings.daily_token_limit = current;
    const user = userEvent.setup();
    const model = await openCurationModel(api);
    const field = within(await model.findByRole("group", { name: "每日上限" }));
    const limit = field.getByRole("spinbutton", { name: "每日上限" });
    expect(limit).toHaveProperty("value", draft);
    expect(field.getByText(unit, { exact: true })).toBeTruthy();
    if (current === null) {
      expect(limit).toHaveProperty("disabled", true);
      await user.click(field.getByRole("checkbox", { name: "不限" }));
    } else {
      await user.clear(limit);
      await user.type(limit, edit);
    }
    await user.click(model.getByRole("button", { name: "保存" }));
    expect(await savedToast()).not.toHaveLength(0);
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings").map(({ body }) => body)).toEqual([{ daily_token_limit: saved }]);
  });

  it("保存尚未返回时编辑的字段在请求成功后继续保留为草稿", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    const pending = deferred<void>();
    const path = "/api/v1/admin/curation/settings";
    api.on("PUT", path, async ({ body }) => {
      await pending.promise;
      const result = respondToUpdateCurationSettings(curation, body);
      return jsonResponse(result.status, result.body);
    });
    const user = userEvent.setup();
    const model = await openCurationModel(api);
    const requestSize = await model.findByRole("spinbutton", { name: "单次最多发送" });
    const concurrency = model.getByRole("spinbutton", { name: "同时运行" });
    await user.clear(requestSize);
    await user.type(requestSize, "64000{Enter}");
    try {
      await model.findByRole("button", { name: "正在保存…" });
      await user.clear(concurrency);
      await user.type(concurrency, "8");
      expect(concurrency).toHaveProperty("value", "8");
    } finally {
      pending.resolve();
    }

    await model.findByRole("button", { name: "保存" });
    expect(api.requestsTo("PUT", path).map(({ body }) => body)).toEqual([{ max_request_tokens: 64_000 }]);
    expect(concurrency).toHaveProperty("value", "8");
    expect(model.getByText("有未保存的更改")).toBeTruthy();
  });

  it("保存失败保留草稿并在顶部提示，放弃改动恢复服务器值", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    api.on("PUT", "/api/v1/admin/curation/settings", () => httpFailure(503, "database_unavailable", "数据库不可用"));
    const user = userEvent.setup();
    const model = await openCurationModel(api);
    const concurrency = await model.findByRole("spinbutton", { name: "同时运行" });
    await user.clear(concurrency);
    await user.type(concurrency, "6{Enter}");
    expect(within(await screen.findByRole("alert")).getByText("无法更改设置")).toBeTruthy();
    expect(concurrency).toHaveProperty("value", "6");
    expect(model.getByText("有未保存的更改")).toBeTruthy();
    expect(model.getByRole("button", { name: "保存" })).toHaveProperty("disabled", false);
    await user.click(model.getByRole("button", { name: "放弃更改" }));
    expect(concurrency).toHaveProperty("value", "4");
    expect(model.queryByText("有未保存的更改")).toBeNull();
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")).toHaveLength(1);
  });
});

describe("M8 艺人资料外部源", () => {
  function setupArtistSources() {
    const { curation } = setup();
    curation.sources = decodeCurationSources(sampleBody("curation/sources")).items;
    return curation;
  }

  it("显示五个来源的能力、三把密钥的标签和说明，Wikidata 没有改动菜单", async () => {
    setupArtistSources();
    renderApp({ path: "/settings/library?tab=sources" });
    const sources = within(await group("外部来源"));
    for (const [name, capability] of [
      ["Wikidata", /艺人/],
      ["Wikimedia Commons", /^艺人图片$/],
      ["Wikipedia", /^艺人简介、专辑介绍$/],
      ["Fanart.tv", /^艺人图片$/],
      ["TheAudioDB", /^艺人图片、艺人简介、专辑介绍$/],
    ] as const) {
      expect(await sources.findByRole("switch", { name, description: capability })).toBeTruthy();
    }
    expect(sources.queryByRole("button", { name: "Wikidata 的更多操作" })).toBeNull();
    await userEvent.click(sources.getByRole("button", { name: "Wikimedia Commons 的更多操作" }));
    expect(await screen.findByRole("menuitem", { name: "查看来自 Wikimedia Commons 的修改" })).toBeTruthy();

    for (const [name, guide, link, address] of [
      ["项目密钥", "在 Fanart.tv 的申请页面免费申请。", "申请页面", "https://fanart.tv/get-an-api-key/"],
      ["个人密钥（可选）", "登录 Fanart.tv 后在此页面获取。填写后可以更早使用新上传的图片。", "此页面", "https://fanart.tv/get-an-api-key/"],
      ["API 密钥", "在此页面查看。免费测试密钥为 123，订阅后可以更换为自己的密钥。", "此页面", "https://www.theaudiodb.com/free_music_api"],
    ] as const) {
      // 没填时直接是输入框，说明（去哪里申请）挂在它上面。
      const input = sources.getByLabelText(name, { selector: "input" });
      const descriptionId = input.getAttribute("aria-describedby");
      const description = descriptionId === null ? null : document.getElementById(descriptionId);
      if (description === null) throw new Error(`找不到${name}的说明`);
      expect(description.textContent).toBe(guide);
      expect(within(description).getByRole("link", { name: link }).getAttribute("href")).toBe(address);
    }
  });

  it("打开整理前说明五个艺人资料源会收到哪些数据", async () => {
    setupArtistSources();
    renderApp({ path: "/settings/background" });
    await userEvent.click(await screen.findByRole("switch", { name: "自动整理" }));
    const dialog = within(await screen.findByRole("dialog", { name: "启用自动整理？" }));
    for (const [name, data] of [
      ["Wikidata", "MusicBrainz 编号与 Wikidata 条目编号"],
      ["Wikimedia Commons", "图片文件名"],
      ["Wikipedia", "条目名"],
      ["Fanart.tv", "项目密钥和你填写的个人密钥"],
      ["TheAudioDB", "MusicBrainz 编号和你填写的密钥"],
    ] as const) {
      expect(dialog.getByText(name, { exact: true }).closest("li")?.textContent).toContain(data);
    }
  });

  it("Wikidata 的来源说明不把查得的结果归入 MusicBrainz", async () => {
    setupArtistSources();
    renderApp({ path: "/settings/library?tab=sources" });
    const sources = within(await group("外部来源"));
    const wikidata = await sources.findByRole("switch", { name: "Wikidata", description: /艺人/ });
    const descriptionId = wikidata.getAttribute("aria-describedby");
    expect(document.getElementById(descriptionId ?? "")?.textContent).not.toContain("记在 MusicBrainz 名下");
  });

  it("内置 Fanart.tv 项目密钥可用时，设置页标明项目密钥可选", async () => {
    const curation = setupArtistSources();
    const fanart = curation.sources.find(({ id }) => id === "fanarttv");
    const project = fanart?.keys?.find(({ name }) => name === "project");
    if (fanart === undefined || project === undefined) throw new Error("找不到 Fanart.tv 项目密钥样本");
    project.optional = true;
    enableCuration(curation);
    curation.sources = curation.sources.map((source) => source.id === fanart.id ? { ...source, active: true, inactive_reason: null } : source);
    renderApp({ path: "/settings/library?tab=sources" });
    const sources = within(await group("外部来源"));
    const input = await sources.findByLabelText<HTMLInputElement>(/^项目密钥/, { selector: "input" });
    const label = input.labels?.[0]?.textContent;
    const description = document.getElementById(input.getAttribute("aria-describedby") ?? "")?.textContent;
    expect(`${label} ${description}`).toMatch(/可选|内置|不填/);
  });
});
