import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { decodeCurationSource } from "../features/curation/api/decoders";
import { decodeInstalledPlugin, decodePluginPreview } from "../features/curation/api/plugins";
import { loadApiSample, sampleBody } from "../test/api-samples";
import { albumGroup, failure, type ApiResult } from "../test/catalog-data";
import { deferred } from "../test/deferred";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { installCatalogApi } from "../test/fake-catalog";
import { installCurationApi } from "../test/fake-curation";
import { installGovernanceApi } from "../test/fake-governance";
import { seedAutoOperation } from "../test/governance-data";
import { jsonResponse, sampleResponse } from "../test/http";
import { renderApp } from "../test/render-app";

const base = "/api/v1/admin/plugins";
const installed = decodeInstalledPlugin(sampleBody("plugins/install"));
const source = decodeCurationSource(sampleBody("plugins/enable-source"));
const preview = decodePluginPreview(sampleBody("plugins/preview"));
const trackSearch: typeof installed.capabilities = ["track_search"];
const path = "/settings/plugins";
const name = installed.manifest.name;
const upstream = "https://lyrics.example.org/api";
const installTitle = `安装插件“${name}”？`;
const deleteTitle = `删除插件“${name}”？`;
const revertAction = `撤销来自 ${name} 的全部自动修改`;
const viewAction = `查看来自 ${name} 的修改`;
const deletePath = `${base}/${installed.manifest.id}`;
const sourcePath = `/api/v1/admin/curation/sources/${encodeURIComponent(source.id)}`;
const empty = "还没有安装插件";
const previewWithKeys = {
  ...preview,
  manifest: {
    ...preview.manifest,
    keys: [
      { name: "api_key", optional: false, upstream: "main", inject: { in: "header", name: "X-Api-Key" } },
      { name: "personal", optional: true, upstream: "main", inject: { in: "header", name: "X-Personal" } },
    ],
  },
};

function setup({ alreadyInstalled = false, enabled = false, capabilities = installed.capabilities, keys = source.keys } = {}) {
  const api = installFakeApi();
  installFakeSession(api, { current: "curator" });
  installOverviewApi(api);
  const album = albumGroup(1, { title: "合成插件测试专辑" });
  const governance = installGovernanceApi(api, installCatalogApi(api, { groups: [album] }));
  const curation = installCurationApi(api, governance);
  const plugin = { ...installed, capabilities };
  let items = alreadyInstalled ? [plugin] : [];
  const addSource = (enabled: boolean) => curation.sources.push({
    ...source,
    capabilities,
    active: false,
    enabled,
    inactive_reason: "curation_disabled",
    ...(keys === undefined ? {} : { keys }),
  });
  if (alreadyInstalled) addSource(enabled);
  api.on("GET", base, () => jsonResponse(200, { items: items.map((item) => ({
    ...item, enabled: curation.sources.find(({ id }) => id === source.id)?.enabled === true,
  })) }));
  api.on("POST", base, () => {
    items = [plugin];
    addSource(false);
    return jsonResponse(loadApiSample("plugins/install").status, plugin);
  });
  api.on("DELETE", deletePath, () => {
    items = [];
    curation.sources = curation.sources.filter(({ id }) => id !== source.id);
    return new Response(null, { status: loadApiSample("plugins/delete").status });
  });
  return { api, governance, album, user: userEvent.setup() };
}

function mockPreview(result: ApiResult) {
  const requests: { method: string; path: string; body: FormData }[] = [];
  // 保留真实上传客户端与解码器，只把 XMLHttpRequest 的网络响应换成受控数据。
  class PreviewRequest extends EventTarget {
    method = "";
    path = "";
    status = result.status;
    responseText = JSON.stringify(result.body);

    open(method: string, path: string) {
      this.method = method;
      this.path = path;
    }

    setRequestHeader() {}

    getResponseHeader() {
      return "application/json";
    }

    send(body: FormData) {
      requests.push({ method: this.method, path: this.path, body });
      queueMicrotask(() => this.dispatchEvent(new Event("load")));
    }
  }
  vi.stubGlobal("XMLHttpRequest", PreviewRequest);
  return requests;
}

const pluginsCard = () => screen.findByRole("region", { name: "已安装" });
const pluginSwitch = async () => within(await pluginsCard()).findByRole("switch", { name });

function descriptionOf(control: HTMLElement) {
  return document.getElementById(control.getAttribute("aria-describedby") ?? "")?.textContent;
}

async function upload(user: ReturnType<typeof userEvent.setup>, card: HTMLElement) {
  const file = new File(["mock zip"], "lyrics-demo.zip", { type: "application/zip" });
  const input = card.querySelector<HTMLInputElement>('input[type="file"]');
  if (input === null) throw new Error("找不到插件文件输入框");
  await user.upload(input, file);
  return file;
}

async function openMenu(user: ReturnType<typeof userEvent.setup>) {
  const label = `${name} 的更多操作`;
  await user.click(within(await pluginsCard()).getByRole("button", { name: label }));
  return within(await screen.findByRole("menu", { name: label }));
}

async function openDelete(user: ReturnType<typeof userEvent.setup>) {
  await user.click((await openMenu(user)).getByRole("menuitem", { name: `删除 ${name}` }));
  return within(await screen.findByRole("dialog", { name: deleteTitle }));
}

it("加载插件时隐藏上传入口，空列表只在紧凑空状态里显示入口", async () => {
  const { api } = setup();
  const pending = deferred<Response>();
  api.on("GET", base, () => pending.promise);
  renderApp({ path });

  const card = within(await pluginsCard());
  expect(await card.findByText("正在加载插件…")).toBeTruthy();
  expect(card.queryByRole("button", { name: "上传插件" })).toBeNull();

  pending.resolve(jsonResponse(200, { items: [] }));
  const emptyState = (await card.findByText(empty)).closest("[data-compact]");
  if (!(emptyState instanceof HTMLElement)) throw new Error("缺少插件空状态");
  expect(within(emptyState).getByText("数据来源插件可提供曲目搜索、封面、歌词和艺人信息。插件在沙箱中运行，只能访问其声明的地址。")).toBeTruthy();
  expect(card.getAllByRole("button", { name: "上传插件" })).toEqual([within(emptyState).getByRole("button", { name: "上传插件" })]);
});

it("预检和安装都显示曲目搜索，纯查歌源默认关闭且可按来源撤销", async () => {
  const { api, user } = setup({ capabilities: trackSearch });
  const requests = mockPreview({ status: 200, body: { ...previewWithKeys, capabilities: trackSearch } });
  renderApp({ path });

  expect(await screen.findByRole("heading", { name: "插件", level: 1 })).toBeTruthy();
  const card = within(await pluginsCard());
  expect(await card.findByText(empty)).toBeTruthy();
  expect(card.getByRole("button", { name: "上传插件" })).toBeTruthy();
  expect(card.queryByRole("switch")).toBeNull();

  const file = await upload(user, await pluginsCard());
  const dialog = within(await screen.findByRole("dialog", { name: installTitle }));
  expect(requests).toMatchObject([{ method: "POST", path: `${base}/preview` }]);
  const form = requests[0]?.body;
  expect(form).toBeInstanceOf(FormData);
  expect(Array.from(form?.entries() ?? [])).toEqual([["file", file]]);
  expect(api.requestsTo("POST", base)).toHaveLength(0);

  for (const text of ["ROOMusic · 1.0.0", "曲目搜索", upstream, "api_key、personal（可选）", "cf813b55b3a5"]) {
    expect(dialog.getByText(text, { exact: true })).toBeTruthy();
  }
  expect(dialog.queryByText(preview.sha256, { exact: true })).toBeNull();

  await user.click(dialog.getByRole("button", { name: "安装" }));
  const toggle = await pluginSwitch();
  expect(toggle).toHaveProperty("checked", false);
  expect(descriptionOf(toggle)).toContain("1.0.0 · ROOMusic · 曲目搜索");
  expect(descriptionOf(toggle)).toContain(`访问 ${upstream}`);
  expect((await openMenu(user)).getByRole("menuitem", { name: revertAction })).toBeTruthy();
  await waitFor(() => expect(screen.queryByRole("dialog", { name: installTitle })).toBeNull());
  expect(api.requestsTo("POST", base).map(({ body }) => body)).toEqual([{ preview_token: preview.preview_token }]);
});

it("从插件菜单撤销该插件的自动修改，再查看按插件来源筛选的操作记录", async () => {
  const { api, album, governance, user } = setup({ alreadyInstalled: true, enabled: true, capabilities: ["lyrics", "track_search"] });
  for (const provider of [source.id, "lrclib"]) {
    seedAutoOperation(governance, {
      type: "track_external_lyrics",
      releaseId: album.representative.id,
      provider,
      changes: {
        kind: "track_external_lyrics",
        source: provider,
        external_id: "7",
        track: { id: "00000000-0000-4000-8000-0000000000c1", title: "合成曲目" },
        lyrics_kind: "plain",
        lines: 3,
      },
    });
  }
  const { history } = renderApp({ path });

  expect(descriptionOf(await pluginSwitch())).toContain("歌词、曲目搜索");
  await user.click((await openMenu(user)).getByRole("menuitem", { name: revertAction }));
  const dialog = within(await screen.findByRole("dialog", { name: `${revertAction}？` }));
  expect(await dialog.findByText(`撤销来自 ${name} 的 1 条自动修改`, { exact: false })).toBeTruthy();
  expect(dialog.getByText(/此来源仍处于启用状态/)).toBeTruthy();
  await user.click(dialog.getByRole("button", { name: "撤销" }));
  expect(await screen.findByText("撤销 1 条。")).toBeTruthy();
  expect(api.requestsTo("POST", "/api/v1/admin/curation/reverts").map(({ body }) => body)).toEqual([
    { scope: { kind: "provider", provider: source.id } },
  ]);

  await user.click((await openMenu(user)).getByRole("menuitem", { name: viewAction }));
  expect(await screen.findByRole("heading", { name: "操作记录", level: 1 })).toBeTruthy();
  expect(history.location.pathname).toBe("/settings/operations");
  expect(new URLSearchParams(history.location.search).get("provider")).toBe(source.id);
  expect(await screen.findByText(`只显示来自 ${installed.manifest.id} 的自动整理的记录。`)).toBeTruthy();
  expect(await screen.findByText("共 1 条记录")).toBeTruthy();
  expect(screen.getByRole("img", { name: `自动整理 · ${installed.manifest.id}` })).toBeTruthy();
  expect(screen.queryByRole("img", { name: "自动整理 · LRCLIB" })).toBeNull();
});

it("取消预检确认后不安装，同一个 ZIP 可以再次预检", async () => {
  const { api, user } = setup();
  const requests = mockPreview(loadApiSample("plugins/preview"));
  renderApp({ path });

  const card = await pluginsCard();
  const file = await upload(user, card);
  const dialog = await screen.findByRole("dialog", { name: installTitle });
  expect(within(dialog).queryByText("读取的文件标签")).toBeNull();
  await user.click(within(dialog).getByRole("button", { name: "取消" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: installTitle })).toBeNull());
  expect(within(card).getByText(empty)).toBeTruthy();
  expect(api.requestsTo("POST", base)).toHaveLength(0);

  const input = card.querySelector<HTMLInputElement>('input[type="file"]');
  if (input === null) throw new Error("找不到插件文件输入框");
  await user.upload(input, file);
  expect(await screen.findByRole("dialog", { name: installTitle })).toBeTruthy();
  expect(requests).toHaveLength(2);
});

it("预检显示宿主返回的能力不兼容原因且不打开确认框", async () => {
  const { api, user } = setup();
  const reason = '插件声明了功能 "track_search"，但未提供相应实现。';
  mockPreview(failure(400, "invalid_plugin", `插件包或预检信息无效：${reason}`));
  renderApp({ path });

  const card = await pluginsCard();
  await upload(user, card);
  const error = await screen.findByRole("alert");
  expect(error.textContent).toContain("插件未通过检查");
  expect(error.textContent).toContain(`${reason}插件包应为只包含 manifest.json 和 plugin.wasm 的 zip 文件。`);
  expect(screen.queryByRole("dialog", { name: installTitle })).toBeNull();
  expect(api.requestsTo("POST", base)).toHaveLength(0);
});

it("插件行和预检确认显示清单声明的文件标签", async () => {
  const { api, user } = setup();
  api.on("GET", base, () => sampleResponse("plugins/file-id/list"));
  mockPreview(loadApiSample("plugins/file-id/preview"));
  renderApp({ path });

  const card = await pluginsCard();
  const label = await within(card).findByText("文件编号：", { exact: true });
  expect(label.parentElement?.textContent).toContain("文件编号：plID");
  await user.hover(label);
  expect(await screen.findByText("读取文件中的 plID（m4a），并优先按此编号匹配专辑。")).toBeTruthy();
  await upload(user, card);
  const dialog = within(await screen.findByRole("dialog", { name: "安装插件“iTunes 示例音乐源”？" }));
  expect(dialog.getByText("读取的文件标签")).toBeTruthy();
  expect(dialog.getByText("plID（m4a）。安装后，会在后台重新读取这些格式的文件。")).toBeTruthy();
  expect(dialog.getByText(/按文件编号查找专辑/)).toBeTruthy();
});

it("预检返回 invalid_manifest 时显示清单错误并提示联系插件作者", async () => {
  const { api, user } = setup();
  mockPreview(loadApiSample("plugins/file-id/invalid-manifest"));
  renderApp({ path });

  await upload(user, await pluginsCard());
  const alert = within(await screen.findByRole("alert"));
  expect(alert.getByText("插件未通过检查")).toBeTruthy();
  expect(alert.getByText("插件清单无效：文件编号的名称、适用范围或格式无效。请联系插件作者更新插件。")).toBeTruthy();
  expect(screen.queryByText("读取的文件标签")).toBeNull();
  expect(api.requestsTo("POST", base)).toHaveLength(0);
});

it("hash_changed 的插件显示需要重新确认，开关不可打开", async () => {
  const { api, user } = setup({ alreadyInstalled: true });
  api.on("GET", base, () => sampleResponse("plugins/hash-changed"));
  renderApp({ path });

  const card = within(await pluginsCard());
  expect(await card.findByText("需要重新确认")).toBeTruthy();
  expect(card.getByText(/插件文件已被修改，已停用。请重新上传并确认后再使用/)).toBeTruthy();
  const toggle = await pluginSwitch();
  expect(toggle).toHaveProperty("disabled", true);
  await user.click(toggle);
  expect(toggle).toHaveProperty("checked", false);
  expect(api.requestsTo("PUT", sourcePath)).toHaveLength(0);
});

it("插件描述显示专辑能力与最近一次搜索丢弃的结果", async () => {
  const { api } = setup();
  api.on("GET", base, () => sampleResponse("plugins/album/dropped-items"));
  renderApp({ path });

  const card = within(await pluginsCard());
  expect(await card.findByText("示例专辑源", { exact: true })).toBeTruthy();
  expect(card.getByText("1.0.0 · ROOMusic · 专辑搜索、专辑曲表")).toBeTruthy();
  expect(card.queryByText("文件编号：", { exact: true })).toBeNull();
  expect(card.getByText("最近一次搜索丢弃 1 条格式无效的结果（/items/1/release_date 字段无效）")).toBeTruthy();
});

it("清单无效的插件提示重新上传并隐藏占位版本与作者", async () => {
  const { api } = setup();
  api.on("GET", base, () => sampleResponse("plugins/invalid-manifest"));
  renderApp({ path });

  const card = within(await pluginsCard());
  expect(await card.findByText("清单无效，已停用。请重新上传。")).toBeTruthy();
  expect(card.getByText("需要重新确认")).toBeTruthy();
  expect(card.getByText("track-flat-demo", { exact: true })).toBeTruthy();
  expect(card.queryByText(/未知/)).toBeNull();
});

it("取消删除保留插件，确认删除后插件行消失", async () => {
  const { api, user } = setup({ alreadyInstalled: true });
  renderApp({ path });

  expect(await pluginSwitch()).toBeTruthy();
  const dialog = await openDelete(user);
  expect(dialog.getByText(/已补全的信息不会自动移除/)).toBeTruthy();
  await user.click(dialog.getByRole("button", { name: "取消" }));
  expect(api.requestsTo("DELETE", deletePath)).toHaveLength(0);
  expect(await pluginSwitch()).toBeTruthy();

  const confirming = await openDelete(user);
  await user.click(confirming.getByRole("button", { name: "删除" }));
  expect(await within(await pluginsCard()).findByText(empty)).toBeTruthy();
  expect(within(await pluginsCard()).queryByRole("switch", { name })).toBeNull();
  expect(api.requestsTo("DELETE", deletePath)).toHaveLength(1);
});

it("自动整理关着时显示分组说明，插件开关和密钥仍可保存", async () => {
  const { api, user } = setup({
    alreadyInstalled: true,
    keys: [{ name: "personal", optional: true, configured: false, last_four: "", status: "unchecked" }],
  });
  renderApp({ path });

  const card = within(await pluginsCard());
  expect(await card.findByText("自动整理未启用，后台不会使用任何插件。")).toBeTruthy();
  const toggle = await pluginSwitch();
  expect(toggle).toHaveProperty("checked", false);
  expect(card.queryByLabelText("personal", { selector: "input" })).toBeNull();

  await user.click(toggle);
  await waitFor(() => {
    expect(toggle).toHaveProperty("checked", true);
    expect(toggle).toHaveProperty("disabled", false);
  });
  expect(api.requestsTo("PUT", sourcePath).map(({ body }) => body)).toEqual([{ enabled: true }]);
  const key = await card.findByLabelText("personal", { selector: "input" });
  expect(descriptionOf(key) ?? "", "可选插件密钥由管理员自行配置").not.toContain("ROOMusic 已内置");
  await user.type(key, "demo-key-1234{Enter}");
  expect(await card.findByText("已保存，末四位 1234")).toBeTruthy();
  expect(api.requestsTo("PUT", `${sourcePath}/keys/personal`).map(({ body }) => body)).toEqual([{ key: "demo-key-1234" }]);

  await user.click(toggle);
  await waitFor(() => {
    expect(toggle).toHaveProperty("checked", false);
    expect(toggle).toHaveProperty("disabled", false);
  });
  expect(card.queryByText("已保存，末四位 1234")).toBeNull();
  expect(api.requestsTo("PUT", sourcePath).map(({ body }) => body)).toEqual([{ enabled: true }, { enabled: false }]);
});
