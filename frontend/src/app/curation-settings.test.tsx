import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { decodeCurationSource, decodeCurationSources, type CorrectionPageDTO, type CurationQueueDTO, type RelaxedMatchDTO } from "../features/curation/api/decoders";
import sourceStyles from "../features/curation/components/curation-sections.module.css";
import type { OperationChangesDTO } from "../features/governance/api/decoders";
import { formatDateTime } from "../shared/lib/time";
import processStyles from "../shared/ui/process-table.module.css";
import { sampleBody } from "../test/api-samples";
import { albumGroup, failure } from "../test/catalog-data";
import { enableCuration, refreshSources, respondToUpdateCurationSettings, seedBatch, seedSuppression, type CurationData } from "../test/curation-data";
import { deferred } from "../test/deferred";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { installCatalogApi } from "../test/fake-catalog";
import { installCurationApi } from "../test/fake-curation";
import { installGovernanceApi } from "../test/fake-governance";
import { installLibraryApi } from "../test/fake-library";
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

describe("自动整理设置：入口与权限", () => {
  it("管理员从曲库进入自动整理，设置栏目只显示曲库", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.releases = { ...curation.releases, total: 3, processed: 3, conflict: 3 };
    const user = userEvent.setup();
    const { history } = renderApp({ path: "/settings/account" });
    const nav = await screen.findByRole("navigation", { name: "设置" });
    expect(within(nav).queryByRole("link", { name: "自动整理" })).toBeNull();
    await user.click(within(nav).getByRole("link", { name: "曲库" }));
    expect(await heading("曲库")).toBeTruthy();
    const tabs = within(await screen.findByRole("navigation", { name: "曲库" }));
    await user.click(tabs.getByRole("link", { name: "自动整理" }));
    expect(history.location.href).toBe("/settings/library?tab=curation");
    expect(tabs.getByRole("link", { name: "自动整理" }).getAttribute("aria-current")).toBe("page");
    for (const name of ["自动整理", "进度", "模型判断"]) expect(await group(name)).toBeTruthy();
    const progress = within(await group("进度"));
    expect((await progress.findByRole("link", { name: "有冲突 3" })).getAttribute("href")).toBe("/matches");
    expect(progress.queryByText("放宽规则匹配")).toBeNull();
  });

  it("成员打开地址看到需要管理员权限，不请求自动整理接口", async () => {
    const { api } = setup({ role: "user" });
    renderApp({ path: "/settings/library?tab=curation" });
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
    renderApp({ path: "/settings/library?tab=curation" });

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
    renderApp({ path: "/settings/library?tab=curation" });
    const toggle = await screen.findByRole("switch", { name: "自动整理" });
    expect(screen.queryByRole("button", { name: "暂停" })).toBeNull();

    await user.click(toggle);
    const dialog = await screen.findByRole("dialog", { name: "启用自动整理？" });
    expect(within(dialog).getByText("MusicBrainz")).toBeTruthy();
    expect(within(dialog).getByText("Cover Art Archive")).toBeTruthy();
    expect(within(dialog).queryByText("LRCLIB")).toBeNull();
    expect(within(dialog).getByText(/不会发送音频、文件路径/)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "取消" }));
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")).toHaveLength(0);
    expect((toggle as HTMLInputElement).checked).toBe(false);

    await user.click(toggle);
    await user.click(within(await screen.findByRole("dialog", { name: "启用自动整理？" })).getByRole("button", { name: "启用" }));
    await waitFor(() => expect((screen.getByRole("switch", { name: "自动整理" }) as HTMLInputElement).checked).toBe(true));
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")[0]?.body).toEqual({ enabled: true });
    expect(await screen.findByRole("button", { name: "暂停" })).toBeTruthy();
    expect(screen.getByText("后台运行中")).toBeTruthy();
    expect(await screen.findByText(/由 curator 于 .* 启用/)).toBeTruthy();
  });

  it("关闭不确认；暂停与继续直接保存", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=curation" });
    await user.click(await screen.findByRole("button", { name: "暂停" }));
    await waitFor(() => expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")[0]?.body).toEqual({ paused: true }));
    await user.click(await screen.findByRole("button", { name: "继续" }));
    await waitFor(() => expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")[1]?.body).toEqual({ paused: false }));
    await user.click(screen.getByRole("switch", { name: "自动整理" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    await waitFor(() => expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")[2]?.body).toEqual({ enabled: false }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "暂停" })).toBeNull());
  });

  it("同时运行：提交时检查范围，合法值可点击保存；状态写出同时在跑的项数", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.model = { ...curation.model, state: "running", items: { ...curation.model.items, in_progress: 3 }, running: 3 };
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=curation" });
    const model = await group("模型判断");
    expect(await within(model).findByText(/同时 3\/4 项/)).toBeTruthy();
    const input = within(model).getByRole("spinbutton", { name: "同时运行" });
    await user.clear(input);
    await user.type(input, "20");
    await user.tab();
    expect(within(model).queryByText("请输入 1 到 16 之间的整数。")).toBeNull();
    const save = within(model).getByRole("button", { name: "保存" });
    await user.click(save);
    expect(within(model).getByText("请输入 1 到 16 之间的整数。")).toBeTruthy();
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")).toHaveLength(0);
    await user.clear(input);
    await user.type(input, "8");
    await user.tab();
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings")).toHaveLength(0);
    await user.click(save);
    expect(await within(model).findByText("已保存")).toBeTruthy();
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings").map(({ body }) => body)).toEqual([{ model_concurrency: 8 }]);
  });

  it("保存失败时回到服务器的值并就近提示", async () => {
    const { api } = setup();
    api.on("PUT", "/api/v1/admin/curation/settings", () => new Response(JSON.stringify({ error: { code: "database_unavailable", message: "数据库暂时不可用" }, request_id: "r" }), { status: 503, headers: { "Content-Type": "application/json" } }));
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=curation" });
    await user.click(await screen.findByRole("switch", { name: "自动整理" }));
    await user.click(within(await screen.findByRole("dialog", { name: "启用自动整理？" })).getByRole("button", { name: "启用" }));
    expect(await screen.findByText("无法更改设置")).toBeTruthy();
    expect((screen.getByRole("switch", { name: "自动整理" }) as HTMLInputElement).checked).toBe(false);
  });
});

describe("进度", () => {
  it("从未打开过时收成一行；打开后写出状态与计数", async () => {
    const { curation } = setup();
    curation.releases = { total: 12, processed: 4, matched: 3, unmatched: 0, conflict: 1, try_later: 0, query_error: 0 };
    renderApp({ path: "/settings/library?tab=curation" });
    const progress = await group("进度");
    expect(await within(progress).findByText("未打开 · 曲库共 12 个发行")).toBeTruthy();
  });

  it("工作中显示已处理比例、结果与当前批次；待定项写在“模型判断”里", async () => {
    const { curation, governance } = setup();
    enableCuration(curation);
    seedBatch(curation, { id: BATCH, openedAt: "2026-01-05T00:00:00Z", closedAt: null });
    seedAutoOperation(governance, { type: "external_link", releaseId: releaseOf(albumA()), changes: linkChanges("Sample Symphonies"), provider: "musicbrainz", batchId: BATCH });
    curation.state = "running";
    curation.releases = { total: 10, processed: 4, matched: 3, unmatched: 0, conflict: 1, try_later: 2, query_error: 0 };
    curation.model.items = { ...curation.model.items, waiting_model: 1 };
    renderApp({ path: "/settings/library?tab=curation" });
    const progress = await group("进度");
    expect(await within(progress).findByText("正在整理")).toBeTruthy();
    expect(within(progress).getByRole("progressbar", { name: "已处理的发行" }).getAttribute("aria-valuenow")).toBe("4");
    expect(within(progress).getByRole("img", { name: "已匹配 3，未匹配 0，有冲突 1" })).toBeTruthy();
    expect(within(progress).getByRole("link", { name: "有冲突 1" }).getAttribute("href")).toBe("/matches");
    expect(within(progress).getByText("等待重试 2")).toBeTruthy();
    const model = within(await group("模型判断"));
    expect(await model.findByRole("img", { name: "等待模型 1 项" })).toBeTruthy();
    expect(model.queryByRole("img", { name: /^(处理中|搁置) \d+ 项$/ })).toBeNull();
    expect(model.queryByText("没有", { exact: true })).toBeNull();
    expect(within(progress).getByRole("link", { name: "查看修改" }).getAttribute("href")).toBe(`/settings/operations?batch=${BATCH}`);
  });
});

describe("全库处理：自动整理", () => {
  it("从未打开时只显示自动整理一行，“去打开”进入自动整理标签", async () => {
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
    expect(history.location.href).toBe("/settings/library?tab=curation");
    expect(await screen.findByRole("switch", { name: "自动整理" })).toHaveProperty("checked", false);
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
    expect(processing.getByText(/^未匹配 1 ·/).textContent).toBe("未匹配 1 · 有冲突 1 · 等待重试 2 · 查询出错 1");
    expect(processing.getByRole("link", { name: "有冲突 1" }).getAttribute("href")).toBe("/matches");
    expect(processing.queryByRole("link", { name: "前往启用" })).toBeNull();
    await user.click(open);
    const dialog = within(await screen.findByRole("dialog", { name: "重新查询？" }));
    expect(dialog.getByText("将重新查询 3 张专辑：未匹配、有冲突和已搁置的专辑，以及只匹配到发行组或发行存疑的专辑。已确定匹配到发行的专辑保持不变。")).toBeTruthy();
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

  it("按程序扫描、模型修正、外部查询、模型判断、全库重扫、每天自动扫描的顺序显示六行", async () => {
    const { curation } = setup();
    enableCuration(curation);
    renderApp({ path: "/settings/library" });
    const processing = within(await screen.findByRole("list", { name: "全库处理" }));
    await processing.findByRole("button", { name: "开始重新判断" });
    const names = ["程序扫描", "模型修正", "外部查询", "模型判断", "全库重扫", "每天自动扫描"];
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

describe("自动整理：进度入口与逐项重试", () => {
  it("进度结果行通过链接进入全库处理的重新查询入口", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.releases = { ...curation.releases, total: 1, processed: 1, unmatched: 1 };
    const user = userEvent.setup();
    const { history } = renderApp({ path: "/settings/library?tab=curation" });
    const progress = within(await group("进度"));
    const link = await progress.findByRole("link", { name: "重新查询位于“目录与扫描 › 全库处理”" });
    expect(progress.queryByRole("button", { name: "全部重新查询" })).toBeNull();
    await user.click(link);
    expect(history.location.href).toBe("/settings/library");
    const retry = await within(await group("全库处理")).findByRole("button", { name: "开始重新查询" });
    expect(retry.getAttribute("aria-disabled")).toBeNull();
  });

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
    renderApp({ path: "/settings/library?tab=curation" });

    const model = within(await group("模型判断"));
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

describe("进度：队列、分类与佐证来源（整理链 G）", () => {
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

  it("六条队列展示进度、限流与恢复时刻，包括插件识别", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.state = "running";
    curation.queues = [
      { ...queue("release"), state: "paused", remaining: 120, eta_seconds: null, pause_reason: "rate_limited", source: "musicbrainz", retry_at: "2026-01-05T08:30:00Z" },
      { ...queue("artwork"), state: "running", remaining: 30, ready: 30, completed_items_per_second: 0.5, eta_seconds: 60 },
      { ...queue("lyrics"), state: "running", remaining: 900, ready: 900, completed_items_per_second: 0.25, eta_seconds: 3600 },
      queue("artist_media"),
      { ...queue("fingerprint"), remaining: 4, eta_seconds: null, pause_reason: "waiting_for_stability" },
      queue("plugin_release"),
    ];
    renderApp({ path: "/settings/library?tab=curation" });
    const grid = within(await screen.findByRole("list", { name: /队列/ }));
    expect(grid.getAllByRole("listitem")).toHaveLength(6);
    const names = [
      /^识别队列：MusicBrainz 限流，约 .+ 恢复 · 剩余 120$/,
      "封面队列：剩余 30 · 每分钟 30 项 · 约 1 分钟",
      "歌词队列：剩余 900 · 每分钟 15 项 · 约 1 小时",
      "艺人信息队列：已完成",
      "声纹队列：等待文件复制完成 · 剩余 4",
      "插件识别队列：已完成",
    ];
    expect(names.map((name) => grid.getByRole("listitem", { name }))).toEqual(grid.getAllByRole("listitem"));
  });

  it("停用来源显示原因，已启用的空队列显示完成", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.queues = [
      queue("release"),
      queue("artwork"),
      { ...queue("lyrics"), state: "disabled", inactive_reason: "source_disabled", pause_reason: "source_disabled", source: "lrclib", eta_seconds: null },
      queue("artist_media"),
      { ...queue("fingerprint"), state: "disabled", inactive_reason: "key_missing", missing_key: "application", pause_reason: "source_disabled", source: "acoustid", eta_seconds: null },
      queue("plugin_release"),
    ];
    renderApp({ path: "/settings/library?tab=curation" });
    const progress = within(await group("进度"));
    expect(await progress.findByLabelText("声纹队列：未启用，缺少应用密钥")).toBeTruthy();
    expect(progress.getByLabelText("歌词队列：未启用，来源开关已关闭")).toBeTruthy();
    expect(progress.queryByLabelText("声纹队列：已完成")).toBeNull();
    expect(progress.getByLabelText("封面队列：已完成")).toBeTruthy();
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
    ];
    renderApp({ path: "/settings/library?tab=curation" });
    const progress = within(await group("进度"));
    expect(await progress.findByLabelText(/^歌词队列：LRCLIB 限流.*剩余 5$/)).toBeTruthy();
    const flow = within(screen.getByRole("list", { name: "曲库的处理流程" }));
    const enrich = flow.getByRole("link", { name: /^补全：/ });
    expect(enrich.getAttribute("aria-label")).toBe("补全：封面等待中，歌词限流");
  });

  it("结果写出已匹配、未匹配与有冲突；本地分类写四类计数", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.releases = { total: 10, processed: 10, matched: 6, unmatched: 4, conflict: 0, try_later: 0, query_error: 0 };
    curation.classifications = { total: 10, tagged_id: 2, has_gaps: 5, local_complete: 2, insufficient: 1 };
    renderApp({ path: "/settings/library?tab=curation" });
    const progress = await group("进度");
    expect(await within(progress).findByRole("img", { name: "已匹配 6，未匹配 4，有冲突 0" })).toBeTruthy();
    expect(within(progress).getByText("有冲突 0")).toBeTruthy();
    expect(within(progress).queryByRole("link", { name: "有冲突 0" })).toBeNull();
    for (const name of ["带外部编号 2", "有缺口 5", "本地完整 2", "信息不足 1"]) {
      expect(await within(progress).findByRole("img", { name })).toBeTruthy();
    }
  });

  it("查询出错有计数时追加结果提示", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.releases = { total: 10, processed: 10, matched: 6, unmatched: 2, conflict: 0, try_later: 0, query_error: 2 };
    renderApp({ path: "/settings/library?tab=curation" });
    const progress = await group("进度");
    expect(await within(progress).findByRole("img", { name: "已匹配 6，未匹配 2，有冲突 0" })).toBeTruthy();
    expect(within(progress).getByText("查询出错 2")).toBeTruthy();
  });

  it("依据库内或网页写入：各写条数，菜单里可以查看与整批撤销", async () => {
    const { curation, governance } = setup();
    enableCuration(curation);
    seedAutoOperation(governance, { type: "external_link", releaseId: releaseOf(albumA()), changes: linkChanges("Sample Symphonies"), provider: "library_evidence" });
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=curation" });
    const progress = await group("进度");
    expect(await within(progress).findByRole("img", { name: "库内佐证 1 条" })).toBeTruthy();
    expect(await within(progress).findByRole("img", { name: "网络搜索 0 条" })).toBeTruthy();
    await user.click(within(progress).getByRole("button", { name: "依据库内或网页写入的更多操作" }));
    expect(screen.getByRole("menuitem", { name: "查看依据库内佐证的修改" })).toBeTruthy();
    await user.click(screen.getByRole("menuitem", { name: "撤销依据库内佐证的全部自动修改" }));
    expect(await screen.findByRole("dialog")).toBeTruthy();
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
    expect(step.getAttribute("href")).toBe("/matches");
  });

  it("分段写全部与版本存疑的张数；表格链到这一版的详情，可以只看版本存疑的", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.relaxed = [
      relaxedOf(1),
      relaxedOf(2, { accepted_differences: ["title_mismatch"], version_uncertain: false, level: "release" }),
      relaxedOf(3, { accepted_differences: [], version_uncertain: true }),
    ];
    const user = userEvent.setup();
    const { history } = renderApp({ path: "/matches?tab=relaxed" });
    const range = within(await screen.findByRole("navigation", { name: "放宽匹配的范围" }));
    expect(await range.findByRole("link", { name: "全部，3 张", current: "page" })).toBeTruthy();
    const uncertain = range.getByRole("link", { name: "发行存疑，2 张" });
    const list = within(await screen.findByRole("table"));
    const first = list.getByRole("link", { name: "合成专辑 1" });
    expect(first.getAttribute("href")).toBe(`/albums/${relaxedOf(1).group_id}?release=${relaxedOf(1).release_id}`);
    expect(list.getAllByText("匹配到发行组")).toHaveLength(2);
    expect(list.getByText("匹配到发行")).toBeTruthy();
    for (const text of ["条码不一致", "时长略有出入", "标题不一致", "同一发行组中多个发行都匹配"]) expect(list.getByText(text)).toBeTruthy();
    expect(list.getAllByText("，发行存疑")).toHaveLength(2);

    await user.click(uncertain);
    await waitFor(() => expect(list.queryByRole("link", { name: "合成专辑 2" })).toBeNull());
    expect(list.getByRole("link", { name: "合成专辑 3" })).toBeTruthy();
    expect(history.location.search).toBe("?tab=relaxed&scope=version_uncertain");
    expect(range.getByRole("link", { name: "发行存疑，2 张", current: "page" })).toBeTruthy();
  });

  it("没有放宽规则匹配时列表说明没有，撤销项停用", async () => {
    const { curation } = setup();
    enableCuration(curation);
    const user = userEvent.setup();
    renderApp({ path: "/matches?tab=relaxed" });
    expect(await screen.findByText("没有按放宽规则匹配的专辑。")).toBeTruthy();
    await screen.findByRole("link", { name: "全部，0 张" });
    await user.click(screen.getByRole("button", { name: "放宽匹配的更多操作" }));
    expect((screen.getByRole("menuitem", { name: /^撤销全部放宽匹配/ }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("menuitem", { name: /^只撤销发行存疑的/ }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("只撤版本存疑的：确认框写明张数与“不再提出”，分段撤销用同一个幂等键，结果写撤了几张", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.revertPageSize = 2;
    curation.relaxed = [relaxedOf(1), relaxedOf(2), relaxedOf(3), relaxedOf(4, { accepted_differences: ["title_mismatch"], version_uncertain: false, level: "release" })];
    const user = userEvent.setup();
    renderApp({ path: "/matches?tab=relaxed" });
    await screen.findByRole("link", { name: "发行存疑，3 张" });
    await user.click(screen.getByRole("button", { name: "放宽匹配的更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: /^只撤销发行存疑的/ }));
    const dialog = within(await screen.findByRole("dialog", { name: "撤销发行存疑的放宽规则匹配？" }));
    expect(dialog.getByText(/撤销 3 张专辑的外部匹配/)).toBeTruthy();
    expect(dialog.getByText("撤销后，这些匹配不会再自动提出；需要时可以在“曲库 › 记录 › 已忽略”中取消忽略。")).toBeTruthy();
    await user.click(dialog.getByRole("button", { name: "撤销" }));
    expect(await screen.findByText("撤销 3 张。")).toBeTruthy();
    const requests = api.requestsTo("POST", "/api/v1/admin/curation/relaxed-matches/revert");
    expect(requests.map((request) => request.body)).toEqual([{ scope: "version_uncertain" }, { scope: "version_uncertain", cursor: relaxedOf(2).release_id }]);
    const keys = new Set(requests.map((request) => request.headers.get("Idempotency-Key")));
    expect(keys.size).toBe(1);
    expect(curation.relaxed.map((item) => item.release_id)).toEqual([relaxedOf(4).release_id]);
    expect(await screen.findByRole("link", { name: "全部，1 张" })).toBeTruthy();
  });
});

describe("模型修正（ADR 0010）", () => {
  const RELEASE = "00000000-0000-4000-a000-0000000000c1";
  const GROUP = "00000000-0000-4000-b000-0000000000c1";
  const OPERATION = "00000000-0000-4000-8000-0000000000c9";
  const corrected = (): CorrectionPageDTO["items"][number] => ({
    release_id: RELEASE,
    group_id: GROUP,
    title: "合成修正专辑",
    artwork: null,
    artist: "合成歌手",
    fields: [
      {
        track_id: null, track_title: null, model: "mock-model", review_basis: null,
        field: "album_artist",
        before: "合成歌手 (Synth Singer)",
        after: "合成歌手",
        directory_key: "dir-1",
        operation_id: OPERATION,
        active: true,
        inactive_reason: null,
        sources: [{ file_id: "f1", path: "合成歌手/合成修正专辑/01.flac", quote: "合成歌手 (Synth Singer)", tag: "ALBUMARTIST" }],
      },
      {
        track_id: null, track_title: null, model: "mock-model", review_basis: null,
        field: "alias",
        before: "",
        after: "Synth Singer",
        directory_key: "dir-1",
        operation_id: OPERATION,
        active: true,
        inactive_reason: null,
        sources: [{ file_id: "f1", path: "合成歌手/合成修正专辑/01.flac", quote: "合成歌手 (Synth Singer)", tag: "ALBUMARTIST" }],
      },
      {
        track_title: "合成曲目", model: "mock-model", review_basis: null,
        track_id: "00000000-0000-4000-a000-0000000000d1",
        field: "artist",
        before: "合成歌手 & 合成和声",
        after: "合成歌手 & 合成和声",
        directory_key: "dir-1",
        operation_id: OPERATION,
        active: true,
        inactive_reason: null,
        sources: [{ file_id: "f1", path: "合成歌手/合成修正专辑/01.flac", quote: "合成歌手 & 合成和声", tag: "ARTIST" }],
      },
      {
        track_id: null, track_title: null, model: "mock-model", review_basis: null,
        field: "medium",
        before: "",
        after: "WEB",
        directory_key: "dir-1",
        operation_id: OPERATION,
        active: false,
        inactive_reason: "superseded",
        sources: [{ directory: "合成歌手/合成修正专辑 {WEB}", quote: "WEB", segment: 1 }],
      },
      {
        track_id: null, track_title: null, model: "mock-model", review_basis: null,
        field: "label",
        before: "",
        after: "合成唱片",
        directory_key: "dir-1",
        operation_id: OPERATION,
        active: false,
        inactive_reason: "manual",
        sources: [{ directory: "合成歌手/合成修正专辑 {WEB}", quote: "合成唱片", segment: 1 }],
      },
    ],
  });
  const progressOf = (overrides: Partial<CurationData["corrections"]["progress"]> = {}) => ({
    corrected_releases: 1,
    written_fields: 2,
    waiting: 4,
    in_progress: 1,
    shelved: 0,
    rejection_rate: 0.04,
    pause_reason: null,
    reason_detail: null,
    redo_waiting: 0,
    ...overrides,
  });

  it("模型判断说明暂停原因，从全库处理继续修正后更新待修正数", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.corrections.progress = progressOf({ shelved: 2, rejection_rate: 0.31, pause_reason: "correction_rejections", reason_detail: "最近完成范围的拒绝率超过 25%" });
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=curation" });
    const model = within(await group("模型判断"));
    const link = await model.findByRole("link", { name: "已修正 1 张，在外部匹配中查看" });
    expect(link.getAttribute("href")).toBe("/matches?tab=corrections");
    expect(model.queryByRole("button", { name: "模型修正的更多操作" })).toBeNull();
    expect(model.getByRole("img", { name: "待修正 5 个目录" })).toBeTruthy();
    expect(model.getByRole("img", { name: "搁置 2 个目录" })).toBeTruthy();
    expect(model.getByText("核对时被拒绝的比例过高（31%），修正已暂停。请更换整理模型，或在“目录与扫描 › 全库处理”中继续修正。")).toBeTruthy();
    expect(model.queryByRole("button", { name: "重试模型修正" })).toBeNull();

    const tabs = within(screen.getByRole("navigation", { name: "曲库" }));
    await user.click(tabs.getByRole("link", { name: "目录与扫描" }));
    const processing = within(await group("全库处理"));
    expect(await processing.findByText("已暂停：核对时被拒绝的比例过高（31%）")).toBeTruthy();
    expect(processing.queryByRole("button", { name: "开始重新修正" })).toBeNull();
    await user.click(processing.getByRole("button", { name: "开始继续修正" }));
    expect(await screen.findByText("已重新加入待修正队列，模型稍后将重新修正这些目录。")).toBeTruthy();
    const retry = await processing.findByRole("button", { name: "开始重新修正" });
    expect(retry.getAttribute("aria-disabled")).toBe("true");
    expect(processing.queryByRole("button", { name: "开始继续修正" })).toBeNull();
    expect(processing.queryByText(/^已暂停/)).toBeNull();
    expect(api.requestsTo("POST", "/api/v1/admin/curation/corrections/retry")).toHaveLength(1);

    await user.click(tabs.getByRole("link", { name: "自动整理" }));
    const refreshed = within(await group("模型判断"));
    expect(await refreshed.findByRole("img", { name: "待修正 7 个目录" })).toBeTruthy();
    expect(refreshed.queryByRole("img", { name: /搁置 \d+ 个目录/ })).toBeNull();
    expect(refreshed.queryByText(/修正已暂停/)).toBeNull();
  });

  it("没有待修正目录时只显示搁置数和已修正张数链接", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.corrections.progress = progressOf({ waiting: 0, in_progress: 0, shelved: 2 });
    renderApp({ path: "/settings/library?tab=curation" });
    const model = within(await group("模型判断"));
    expect(await model.findByRole("img", { name: "搁置 2 个目录" })).toBeTruthy();
    expect(model.queryByRole("img", { name: /^待修正 \d+ 个目录$/ })).toBeNull();
    expect(model.getByRole("link", { name: "已修正 1 张，在外部匹配中查看" }).getAttribute("href")).toBe("/matches?tab=corrections");
  });

  it("修正的专辑默认收起，展开后逐个字段写修正前后与出处；只供识别、已不再生效的有标注；专辑名链到这一版", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.corrections.progress = progressOf();
    curation.corrections.items = [corrected()];
    renderApp({ path: "/matches?tab=corrections" });
    const user = userEvent.setup();
    const link = await screen.findByRole("link", { name: "合成修正专辑" });
    expect(link.getAttribute("href")).toBe(`/albums/${GROUP}?release=${RELEASE}`);
    // 逐项的修正默认收起，展开后才列出。
    const toggle = screen.getByRole("button", { name: /^《合成修正专辑》的 \d+ 项修正$/ });
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByText(/^专辑艺人：/)).toBeNull();
    await user.click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("专辑艺人：合成歌手 (Synth Singer) 改为 合成歌手；出处 合成歌手/合成修正专辑/01.flac · 标签 ALBUMARTIST：「合成歌手 (Synth Singer)」")).toBeTruthy();
    expect(screen.getByText(/^专辑艺人的别名：Synth Singer；仅用于识别，不更改显示；出处/)).toBeTruthy();
    expect(screen.getByText("曲目艺人：合成歌手 & 合成和声（按原文的分隔符拆分为多位艺人，显示不变）；出处 合成歌手/合成修正专辑/01.flac · 标签 ARTIST：「合成歌手 & 合成和声」")).toBeTruthy();
    // 介质的修正已经进入显示，不再标“只供识别”。
    expect(screen.getByText("介质：WEB；已不再生效：此目录之后又进行了修正；出处 目录 合成歌手/合成修正专辑 {WEB} · 第 2 段：“WEB”")).toBeTruthy();
    // 每条只写自己的原因，不再并列几种可能。
    expect(screen.getByText(/^厂牌：合成唱片；已不再生效：已有人工修改；出处/)).toBeTruthy();
    expect(screen.queryByText(/或已撤销/)).toBeNull();
  });

  it("没有修正时列表说明没有，“撤销全部”停用", async () => {
    const { curation } = setup();
    enableCuration(curation);
    const user = userEvent.setup();
    renderApp({ path: "/matches?tab=corrections" });
    expect(await screen.findByText("模型还没有修正过专辑。")).toBeTruthy();
    await screen.findByRole("link", { name: "模型修正，0 张" });
    await user.click(screen.getByRole("button", { name: "模型修正的更多操作" }));
    expect((screen.getByRole("menuitem", { name: "撤销全部模型修正" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("撤销全部：确认框写明会留下“不再提出”，带幂等键；撤销后已修正归零", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.corrections.progress = progressOf();
    curation.corrections.items = [corrected()];
    const user = userEvent.setup();
    renderApp({ path: "/matches?tab=corrections" });
    await screen.findByRole("link", { name: "模型修正，1 张" });
    await screen.findByRole("link", { name: "生效中，1 张" });
    await user.click(screen.getByRole("button", { name: "模型修正的更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "撤销全部模型修正" }));
    const dialog = within(await screen.findByRole("dialog", { name: "撤销全部模型修正？" }));
    expect(dialog.getByText("撤销后，相同的值不会再自动写入；需要时可以在“曲库 › 记录 › 已忽略”中取消忽略。")).toBeTruthy();
    await user.click(dialog.getByRole("button", { name: "撤销" }));
    expect(await screen.findByText("撤销 1 次修正。")).toBeTruthy();
    const requests = api.requestsTo("POST", "/api/v1/admin/curation/corrections/revert");
    expect(requests.map((request) => request.body)).toEqual([{ scope: "all" }]);
    expect(requests[0]?.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f-]{36}$/);
    expect(await screen.findByRole("link", { name: "模型修正，0 张" })).toBeTruthy();
  });

  it("按张撤销只撤这一张；重新修正把这张所在的目录放回待修正", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.corrections.progress = progressOf();
    curation.corrections.items = [corrected()];
    const user = userEvent.setup();
    renderApp({ path: "/matches?tab=corrections" });
    await user.click(await screen.findByRole("button", { name: "重新修正《合成修正专辑》所在的目录" }));
    expect(await screen.findByText("已重新加入待修正队列，模型稍后将重新修正此目录。")).toBeTruthy();
    expect(curation.corrections.refills).toEqual([RELEASE]);

    await user.click(screen.getByRole("button", { name: "撤销《合成修正专辑》的模型修正" }));
    const dialog = within(await screen.findByRole("dialog", { name: "撤销《合成修正专辑》的模型修正？" }));
    expect(dialog.getByText("撤销模型为此专辑写入的值，恢复为扫描结果；同一目录中其他专辑的修正保留。")).toBeTruthy();
    await user.click(dialog.getByRole("button", { name: "撤销" }));
    expect(await screen.findByText("撤销 1 次修正。")).toBeTruthy();
    expect(api.requestsTo("POST", "/api/v1/admin/curation/corrections/revert").map((request) => request.body)).toEqual([{ scope: "release", release_id: RELEASE }]);
    expect(await screen.findByText("模型还没有修正过专辑。")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "合成修正专辑" })).toBeNull();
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
    renderApp({ path: "/settings/library?tab=curation" });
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
});

describe("操作记录的自动整理筛选", () => {
  it("按批次筛选，显示依据；查看全部清掉筛选", async () => {
    const { governance, curation } = setup();
    seedBatchOperations(governance, curation);
    const user = userEvent.setup();
    const { history } = renderApp({ path: `/settings/operations?batch=${BATCH}` });
    expect(await screen.findByText("只显示此批次自动整理的记录。")).toBeTruthy();
    expect(await screen.findByText("依据：MusicBrainz 发行，依据条码")).toBeTruthy();
    expect(screen.getAllByText("自动整理 · MusicBrainz").length).toBe(2);
    await user.click(screen.getByRole("link", { name: "查看全部记录" }));
    await waitFor(() => expect(history.location.search).toBe(""));
  });
});

describe("概览", () => {
  it("曲库里有发行而从未打开过：管理员看到提示，不再提示之后不再出现", async () => {
    const { curation } = setup();
    curation.releases = { total: 3, processed: 0, matched: 0, unmatched: 0, conflict: 0, try_later: 0, query_error: 0 };
    const user = userEvent.setup();
    renderApp({ path: "/" });
    expect(await screen.findByText("曲库扫描完成")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "不再提示" }));
    await waitFor(() => expect(screen.queryByText("曲库扫描完成")).toBeNull());
    expect(window.localStorage.getItem("roomusic.curation.first-scan-hint.00000000-0000-4000-8000-000000000002")).toBe("dismissed");
    window.localStorage.clear();
  });

  it("打开过之后不提示；成员不提示也不请求", async () => {
    const { curation } = setup();
    curation.releases = { total: 3, processed: 0, matched: 0, unmatched: 0, conflict: 0, try_later: 0, query_error: 0 };
    enableCuration(curation);
    renderApp({ path: "/" });
    expect(await screen.findByRole("heading", { level: 1, name: "概览" })).toBeTruthy();
    await waitFor(() => expect(screen.getAllByText("自动整理").length).toBeGreaterThan(0));
    expect(screen.queryByText("曲库扫描完成")).toBeNull();
  });
});

describe("模型判断（E2）", () => {
  it("从未打开过时只有一句说明，不显示控件", async () => {
    setup();
    renderApp({ path: "/settings/library?tab=curation" });
    const model = await group("模型判断");
    expect(await within(model).findByText(/启用总开关并在 Agent 设置中配置模型接口后/)).toBeTruthy();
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
    ];
    renderApp({ path: "/settings/library?tab=curation" });
    const model = await group("模型判断");
    expect(await within(model).findByText(/暂时无法判断：你尚未配置管家的模型接口。/)).toBeTruthy();
    expect(within(model).queryByRole("button", { name: "测试模型连接" })).toBeNull();
    expect(within(model).getByRole("link", { name: "前往 Agent 设置" }).getAttribute("href")).toBe("/settings/agent");
    const meter = within(model).getByRole("progressbar", { name: "今天的用量" });
    expect(meter.getAttribute("aria-valuenow")).toBe("2000000");
    expect(meter.getAttribute("aria-valuemax")).toBe("10000000");
    for (const name of ["等待模型 3 项", "处理中 2 项", "搁置 1 项"]) {
      expect(within(model).getByRole("img", { name })).toBeTruthy();
    }
    expect((await within(model).findByRole("link", { name: "自动整理 01-05 08:00" })).getAttribute("href")).toBe("/steward/00000000-0000-4000-9000-000000000099");
  });

  it("待定项全部为零时显示没有", async () => {
    const { curation } = setup();
    enableCuration(curation);
    renderApp({ path: "/settings/library?tab=curation" });
    const model = within(await group("模型判断"));
    expect(await model.findByText("待定项", { exact: true })).toBeTruthy();
    expect(model.getByText("没有", { exact: true })).toBeTruthy();
    expect(model.queryByRole("img", { name: /^(等待模型|处理中|搁置) \d+ 项$/ })).toBeNull();
  });

  it("今天分别显示未缓存输入、输出、缓存读取和创建，比例条使用全量输入和输出", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.model.today = { input_tokens: 3_200_000, output_tokens: 800_000, cached_input_tokens: 1_617_000, cache_write_tokens: 100_000 };
    renderApp({ path: "/settings/library?tab=curation" });
    const model = within(await group("模型判断"));
    const meter = await model.findByRole("progressbar", { name: "今天的用量" });
    expect(meter.getAttribute("aria-valuenow")).toBe("4000000");
    expect(model.getByTitle("共 4M / 10M token").contains(meter)).toBe(true);
    expect(model.getByText("服务器日期 2026-01-05，整理与艺人联网共用，不含管家对话。")).toBeTruthy();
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
    renderApp({ path: "/settings/library?tab=curation" });
    const model = within(await group("模型判断"));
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
    renderApp({ path: "/settings/library?tab=curation" });
    const model = within(await group("模型判断"));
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
    renderApp({ path: "/settings/library?tab=curation" });
    const model = within(await group("模型判断"));
    expect(await model.findByText(`暂时无法判断：${reason}。`)).toBeTruthy();
    expect(model.queryByText(/模型接口最近出错了/)).toBeNull();
    expect(model.queryByRole("button", { name: "测试模型连接" })).toBeNull();
  });

  it("达到本地日限时在状态行只显示一句用量上限提示", async () => {
    const { curation } = setup();
    enableCuration(curation);
    curation.model.state = "limit_reached";
    curation.model.pause = { kind: "daily_limit", detail: null, retryAt };
    curation.model.today = { input_tokens: 9_000_000, output_tokens: 1_000_000 };
    renderApp({ path: "/settings/library?tab=curation" });
    const model = within(await group("模型判断"));
    expect(await model.findByText("今日用量已达上限，明天继续")).toBeTruthy();
    expect(model.queryByText(/到了每日上限/)).toBeNull();
  });

  it("测试模型连接发出无请求体的 POST，成功后收起按钮和暂停原因", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    curation.model.state = "unavailable";
    curation.model.pause = { kind: "configuration", detail: "合成接口拒绝认证", retryAt: null };
    curation.model.canRetry = true;
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=curation" });
    const model = within(await group("模型判断"));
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

  it("单次最多发送显示默认值和本机提示，拒绝零、超过上限和小数", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=curation" });
    const model = within(await group("模型判断"));
    const input = await model.findByRole("spinbutton", {
      name: "单次最多发送",
      description: /使用本机模型时，请按模型服务实际加载的上下文长度设置单次最多发送。/,
    });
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
    renderApp({ path: "/settings/library?tab=curation" });
    const model = within(await group("模型判断"));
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
    expect(await model.findByText("已保存")).toBeTruthy();
    expect(api.requestsTo("PUT", "/api/v1/admin/curation/settings").map((request) => request.body)).toEqual([{ max_request_tokens: tokens }]);
    expect((input as HTMLInputElement).value).toBe(String(tokens));
  });

  it("一起提交四个字段；上限越界时整份草稿不发送，保存后只提交再次改动的字段", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=curation" });
    const model = within(await group("模型判断"));
    const name = await model.findByRole("textbox", { name: "整理用的模型" });
    const limit = model.getByRole("spinbutton", { name: "每日上限" });
    const save = model.getByRole("button", { name: "保存" });
    const requests = () => api.requestsTo("PUT", "/api/v1/admin/curation/settings").map(({ body }) => body);
    expect(save).toHaveProperty("disabled", true);
    expect(model.getByText("整理和艺人联网每天共用 10M token，达到后当天不再发起新请求。")).toBeTruthy();
    expect(model.queryByText("联网每日上限")).toBeNull();

    await user.type(name, "  curation-model  ");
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
    expect(await model.findByText("已保存")).toBeTruthy();
    expect(requests()).toEqual([{ model: "curation-model", model_concurrency: 8, max_request_tokens: 64_000, daily_token_limit: 5_000_000 }]);
    expect(model.getByText("整理和艺人联网每天共用 5M token，达到后当天不再发起新请求。")).toBeTruthy();

    const unlimited = model.getByRole("checkbox", { name: "不限" });
    await user.click(unlimited);
    expect(limit).toHaveProperty("disabled", true);
    expect(requests()).toHaveLength(1);
    await user.click(save);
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
    renderApp({ path: "/settings/library?tab=curation" });
    const model = within(await group("模型判断"));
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
    expect(await model.findByText("已保存")).toBeTruthy();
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
    renderApp({ path: "/settings/library?tab=curation" });
    const model = within(await group("模型判断"));
    const name = await model.findByRole("textbox", { name: "整理用的模型" });
    const concurrency = model.getByRole("spinbutton", { name: "同时运行" });
    await user.type(name, "curation-model{Enter}");
    try {
      await model.findByRole("button", { name: "正在保存…" });
      await user.clear(concurrency);
      await user.type(concurrency, "8");
      expect(concurrency).toHaveProperty("value", "8");
    } finally {
      pending.resolve();
    }

    await model.findByRole("button", { name: "保存" });
    expect(api.requestsTo("PUT", path).map(({ body }) => body)).toEqual([{ model: "curation-model" }]);
    expect(concurrency).toHaveProperty("value", "8");
    expect(model.getByText("有未保存的更改")).toBeTruthy();
  });

  it("保存失败保留草稿并就近提示，放弃改动恢复服务器值", async () => {
    const { api, curation } = setup();
    enableCuration(curation);
    api.on("PUT", "/api/v1/admin/curation/settings", () => httpFailure(503, "database_unavailable", "数据库不可用"));
    const user = userEvent.setup();
    renderApp({ path: "/settings/library?tab=curation" });
    const model = within(await group("模型判断"));
    const name = await model.findByRole("textbox", { name: "整理用的模型" });
    await user.type(name, "x{Enter}");
    expect(await model.findByRole("alert")).toBeTruthy();
    expect(name).toHaveProperty("value", "x");
    expect(model.getByText("有未保存的更改")).toBeTruthy();
    expect(model.getByRole("button", { name: "保存" })).toHaveProperty("disabled", false);
    await user.click(model.getByRole("button", { name: "放弃更改" }));
    expect(name).toHaveProperty("value", "");
    expect(model.queryByRole("alert")).toBeNull();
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
      ["Wikipedia", /^艺人简介$/],
      ["Fanart.tv", /^艺人图片$/],
      ["TheAudioDB", /^艺人图片、艺人简介$/],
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
    renderApp({ path: "/settings/library?tab=curation" });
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
