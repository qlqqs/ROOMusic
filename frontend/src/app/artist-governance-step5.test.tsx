import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { artistMetaText } from "../features/catalog";
import { decodeArtistSplitPreview, decodeOperationPage } from "../features/governance/api/decoders";
import { artistDataOf, artistError, artistTestId, primaryArtistId, respondToArtists, seedArtist, seedArtistCandidates, seedArtistIntegration } from "../test/artist-data";
import { sampleBody } from "../test/api-samples";
import { installArtistsApi, installFakeApi, installFakeSession } from "../test/fake-api";
import { jsonResponse, type RecordedRequest } from "../test/http";
import { renderApp } from "../test/render-app";
import { FakeAudio } from "../test/fake-audio";
import { deferred } from "../test/deferred";
import { catalogStateKeys } from "../features/catalog/query-keys";

beforeEach(() => { vi.stubGlobal("Audio", class { constructor() { return new FakeAudio(); } }); });

const primary = primaryArtistId();
const otherId = artistTestId(700);
const keyA = artistTestId(701);
const keyB = artistTestId(702);
const keyC = artistTestId(703);
const endpoint = (action: string) => `/api/v1/artists/${primary}/${action}`;
const checked = (element: HTMLElement) => {
  if (!(element instanceof HTMLInputElement)) throw new Error("预期为表单输入");
  return element.checked;
};

function setup(member = false) {
  const api = installFakeApi();
  const session = installFakeSession(api, { current: member ? "listener" : "curator" });
  const data = installArtistsApi(api, artistDataOf(), session);
  const detail = data.details.get(primary);
  if (detail === undefined) throw new Error("缺少艺人详情夹具");
  const source = seedArtist(data, { ...detail.artist, id: otherId, name: "待合并艺人", track_count: 2 });
  const reply = (request: RecordedRequest) => {
    const result = respondToArtists(data, request.method, new URL(request.path, "http://localhost"), request.body, request.headers.get("Idempotency-Key"));
    return jsonResponse(result.status, result.body);
  };
  return { api, data, detail, source, reply, user: userEvent.setup() };
}

type Setup = ReturnType<typeof setup>;

function seedSplit(context: Setup, options: { sources?: boolean; emptyKeys?: boolean } = {}) {
  const { data, source } = context;
  data.names.set(primary, [
    { id: artistTestId(710), key_id: keyA, name: "旧艺人甲", is_display_name: false, origin: "scan" },
    { id: artistTestId(711), key_id: keyA, name: "舊藝人甲", is_display_name: false, origin: "scan" },
    { id: artistTestId(712), key_id: keyB, name: "旧艺人乙", is_display_name: false, origin: "scan" },
    { id: artistTestId(713), key_id: keyC, name: "本来就在这里", is_display_name: true, origin: "scan" },
  ]);
  source.artist.name = "旧身份";
  source.redirect_artist_id = primary;
  source.revision = 4;
  seedArtistIntegration(data, primary, { mergedSources: options.sources === false ? [] : [{ artist_id: otherId, name: "旧身份", revision: 4, name_key_ids: options.emptyKeys ? [] : [keyA, keyB], operation_id: artistTestId(720), merged_at: "2026-11-04T12:00:00Z", judged_by_model: false }] });
}

/** 页头的“更多操作”（曲目行也各有一个“更多操作”）。 */
async function headerMore() {
  return waitFor(() => {
    const header = screen.getByRole("heading", { level: 1 }).closest("header");
    if (header === null) throw new Error("缺少页头");
    return within(header).getByRole("button", { name: "更多操作" });
  });
}

/** 管理员的操作在页头“更多”的“管理”分组里：打开菜单，选一项。 */
async function chooseAdmin(context: Pick<Setup, "user">, label: string) {
  await context.user.click(await headerMore());
  const group = within(await screen.findByRole("group", { name: "管理" }));
  await context.user.click(group.getByRole("menuitem", { name: label }));
}

async function openDialog(context: Setup, name: "拆分" | "合并艺人" | "修改主名") {
  renderApp({ path: `/artists/${primary}` });
  await chooseAdmin(context, `${name}…`);
  return within(await screen.findByRole("dialog", { name: name === "拆分" ? "拆分艺人" : name }));
}

async function prepareMerge(context: Setup) {
  const dialog = await openDialog(context, "合并艺人");
  await context.user.type(dialog.getByRole("textbox", { name: "查找艺人" }), "待合并艺人{Enter}");
  await context.user.click(await dialog.findByRole("radio", { name: /待合并艺人/ }));
  await waitFor(() => expect(dialog.getByRole<HTMLButtonElement>("button", { name: "合并" }).disabled).toBe(false));
  return dialog;
}

async function previewSplit(context: Setup, dialog: ReturnType<typeof within>) {
  await context.user.click(dialog.getByRole("button", { name: "预览" }));
  await dialog.findByRole("button", { name: "拆分" });
}

function seedAlbums(context: Setup, count = 21) {
  const original = context.data.albums.get(primary)?.[0];
  if (original === undefined) throw new Error("缺少专辑夹具");
  const albums = Array.from({ length: count }, (_, index) => ({
    ...structuredClone(original),
    group: { ...structuredClone(original.group), id: artistTestId(1000 + index), representative: { ...structuredClone(original.group.representative), title: `参与专辑 ${String(index + 1).padStart(2, "0")}` } },
    roles: ["composer", "performer"] as const,
  })).map((album) => ({ ...album, roles: [...album.roles] }));
  seedArtistIntegration(context.data, primary, { participationAlbums: albums });
  return albums;
}

describe("艺人治理：预览、确认与恢复", () => {
  it("合并先说明方向，确认携带双方版本号，成功提示弹在顶部并带撤销", async () => {
    const context = setup();
    const dialog = await prepareMerge(context);
    expect(dialog.getByRole("status").textContent).toContain(`“待合并艺人”将并入“${context.detail.artist.name}”`);
    expect(dialog.getByRole("status").textContent).toContain("合并后可以在操作记录中撤销。");
    expect(context.api.requestsTo("POST", endpoint("merge"))).toHaveLength(0);
    await context.user.click(dialog.getByRole("button", { name: "合并" }));
    const merged = await screen.findByText(/已将“待合并艺人”并入/);
    expect(context.api.requestsTo("POST", endpoint("merge"))[0]?.body).toEqual({ expected_revision: 1, source_artist_id: otherId, source_expected_revision: 1 });
    const toast = within(merged.closest('[role="status"]') as HTMLElement);
    expect(toast.getByRole("button", { name: "撤销" })).toBeTruthy();
    expect(within(screen.getByRole("region", { name: "提示" })).getByText(/已将“待合并艺人”并入/)).toBeTruthy();
  });

  it.each(["aliases", "albums"] as const)("%s 方式预览后拆给新艺人，确认提交同一个范围与 basis", async (mode) => {
    const context = setup();
    seedSplit(context, { sources: false });
    const albums = seedAlbums(context, 1);
    const dialog = await openDialog(context, "拆分");
    if (mode === "albums") {
      await context.user.click(dialog.getByRole("radio", { name: "按专辑分配给另一位同名艺人" }));
      await context.user.click(await dialog.findByRole("checkbox", { name: /参与专辑 01/ }));
    } else {
      await context.user.click(await dialog.findByRole("checkbox", { name: "旧艺人甲 / 舊藝人甲" }));
    }
    await context.user.type(dialog.getByRole("textbox", { name: "新艺人的主名（可不填）" }), "新身份");
    await previewSplit(context, dialog);
    expect(dialog.getByRole("status").textContent).toMatch(/个发行、.+首曲目上的署名分配给“新身份”/);
    expect(dialog.getByRole("status").textContent).toContain("拆分后无法撤销，需要时可以重新合并。");
    expect(context.api.requestsTo("POST", endpoint("split"))).toHaveLength(0);
    const scope = { mode, name_key_ids: mode === "aliases" ? [keyA] : [keyA, keyB, keyC], ...(mode === "albums" ? { group_ids: albums.map((item) => item.group.id) } : {}) };
    expect(context.api.requestsTo("POST", endpoint("split-preview"))[0]?.body).toEqual(scope);
    await context.user.click(dialog.getByRole("button", { name: "拆分" }));
    await screen.findByText("已拆分出“新身份”");
    expect(context.api.requestsTo("POST", endpoint("split"))[0]?.body).toEqual({ ...scope, expected_revision: 1, basis: "scope-1-1", target: { kind: "new", display_name: "新身份" } });
    expect(screen.getByRole("link", { name: "打开“新身份”" }).getAttribute("href")).toMatch(/^\/artists\//);
    expect(screen.queryByRole("button", { name: /撤销/ })).toBeNull();
  });

  it("改名确认提示不可撤销；保存后可改回最常见写法，auto 不带旧 name", async () => {
    const context = setup();
    let dialog = await openDialog(context, "修改主名");
    expect(dialog.getByText("改名后可以在操作记录中撤销。")).toBeTruthy();
    const name = dialog.getByRole("textbox", { name: "主名" });
    await context.user.clear(name);
    await context.user.type(name, "新的主名");
    expect(context.api.requestsTo("PATCH", endpoint("name"))).toHaveLength(0);
    await context.user.click(dialog.getByRole("button", { name: "保存" }));
    await screen.findByText("主名已改为“新的主名”");
    expect(context.api.requestsTo("PATCH", endpoint("name"))[0]?.body).toEqual({ expected_revision: 1, mode: "set", name: "新的主名" });
    await chooseAdmin(context, "修改主名…");
    dialog = within(await screen.findByRole("dialog", { name: "修改主名" }));
    await context.user.click(dialog.getByRole("radio", { name: "恢复为最常见的写法" }));
    await context.user.click(dialog.getByRole("button", { name: "保存" }));
    await screen.findByText(/主名已恢复为最常见的写法/);
    expect(context.api.requestsTo("PATCH", endpoint("name"))[1]?.body).toEqual({ expected_revision: 2, mode: "auto" });
  });
});

describe("页头“又名”：手动别名与主名", () => {
  /** 页头“又名”列表；没有别名时不存在。 */
  const aliasList = () => screen.findByRole("list", { name: "又名" });

  it("管理员原处添加别名，点别名设为主名或删除；正在用作主名的名字不在又名里", async () => {
    const context = setup();
    renderApp({ path: `/artists/${primary}` });
    const original = context.detail.artist.name;
    await screen.findByRole("heading", { level: 1, name: original });
    // 还没有别名时管理员也有这一行，用来添加。
    expect(screen.queryByRole("list", { name: "又名" })).toBeNull();
    await context.user.click(screen.getByRole("button", { name: "添加别名" }));
    await context.user.type(screen.getByRole("textbox", { name: "添加别名" }), "  短名  {Enter}");
    const added = await screen.findByText("已添加别名“短名”，可以用它搜索此艺人");
    expect(within(added.closest('[role="status"]') as HTMLElement).getByRole("button", { name: "撤销" })).toBeTruthy();
    expect(context.api.requestsTo("POST", endpoint("aliases"))[0]?.body).toEqual({ expected_revision: 1, name: "短名" });
    expect(context.api.requestsTo("POST", endpoint("aliases"))[0]?.headers.get("Idempotency-Key")).toBeTruthy();
    // 添加后输入框收起，手动别名的读屏名带“手动添加”。
    await waitFor(() => expect(screen.queryByRole("textbox", { name: "添加别名" })).toBeNull());
    const alias = await within(await aliasList()).findByRole("button", { name: "短名（手动添加）" });

    await context.user.click(alias);
    await context.user.click(await screen.findByRole("menuitem", { name: "设为主名" }));
    await screen.findByText("主名已改为“短名”");
    expect(context.api.requestsTo("PATCH", endpoint("name"))[0]?.body).toEqual({ expected_revision: 2, mode: "set", name: "短名" });
    await screen.findByRole("heading", { level: 1, name: "短名" });
    // 原来的主名回到又名里；来自文件的写法只有“设为主名”，不能删除。
    const previous = await within(await aliasList()).findByRole("button", { name: original });
    await context.user.click(previous);
    expect(screen.queryByRole("menuitem", { name: "删除别名" })).toBeNull();
    await context.user.click(screen.getByRole("menuitem", { name: "设为主名" }));
    await screen.findByText(`主名已改为“${original}”`);
    expect(context.api.requestsTo("PATCH", endpoint("name"))[1]?.body).toEqual({ expected_revision: 3, mode: "set", name: original });

    await context.user.click(await within(await aliasList()).findByRole("button", { name: "短名（手动添加）" }));
    await context.user.click(await screen.findByRole("menuitem", { name: "删除别名" }));
    await screen.findByText("已删除别名“短名”");
    expect(context.api.requestsTo("DELETE", new RegExp(`^/api/v1/artists/${primary}/aliases/[^/]+$`))[0]?.body).toEqual({ expected_revision: 4 });
    await waitFor(() => expect(screen.queryByRole("list", { name: "又名" })).toBeNull());
  });

  it("与已有名字重复时说明原因，输入保留；Esc 收起", async () => {
    const context = setup();
    renderApp({ path: `/artists/${primary}` });
    const existing = context.detail.artist.name;
    await context.user.click(await screen.findByRole("button", { name: "添加别名" }));
    await context.user.type(screen.getByRole("textbox", { name: "添加别名" }), `${existing}{Enter}`);
    expect(await screen.findByText("此艺人已有该名称。")).toBeTruthy();
    expect(screen.getByRole("textbox", { name: "添加别名" })).toHaveProperty("value", existing);
    await context.user.keyboard("{Escape}");
    expect(screen.queryByRole("textbox", { name: "添加别名" })).toBeNull();
    expect(document.activeElement?.textContent).toContain("添加别名");
  });

  it("成员只看到名字文字，没有添加与菜单", async () => {
    const context = setup(true);
    context.detail.names.push({ id: "50000000-0000-4000-8000-0000000000f1", key_id: null, name: "成员可见别名", is_display_name: false, origin: "manual" });
    context.detail.names_pagination.total += 1;
    renderApp({ path: `/artists/${primary}` });
    const list = await aliasList();
    expect(within(list).getByText("成员可见别名")).toBeTruthy();
    expect(within(list).queryByRole("button")).toBeNull();
    expect(screen.queryByRole("button", { name: "添加别名" })).toBeNull();
  });
});

describe("I1：恢复合并前的身份", () => {
  it("拆回自动选择别名方式、同键的全部写法及 restore 目标，提交旧身份版本号", async () => {
    const context = setup();
    seedSplit(context);
    const dialog = await openDialog(context, "拆分");
    await context.user.click(dialog.getByRole("radio", { name: "按专辑分配给另一位同名艺人" }));
    await context.user.click(await dialog.findByRole("button", { name: "拆分回 旧身份" }));
    expect(checked(dialog.getByRole("radio", { name: "将部分名称拆分为另一位艺人" }))).toBe(true);
    expect(checked(dialog.getByRole("checkbox", { name: "旧艺人甲 / 舊藝人甲" }))).toBe(true);
    expect(checked(dialog.getByRole("checkbox", { name: "旧艺人乙" }))).toBe(true);
    expect(checked(dialog.getByRole("checkbox", { name: /本来就在这里/ }))).toBe(false);
    expect(checked(dialog.getByRole("radio", { name: /恢复为“旧身份”/ }))).toBe(true);
    await previewSplit(context, dialog);
    await context.user.click(dialog.getByRole("button", { name: "拆分" }));
    await screen.findByText("已拆分出“旧身份”");
    expect(context.api.requestsTo("POST", endpoint("split"))[0]?.body).toEqual({ mode: "aliases", name_key_ids: [keyA, keyB], expected_revision: 1, basis: "scope-1-1", target: { kind: "restore", artist_id: otherId, expected_revision: 4 } });
  });

  it("手动同源 keys 自动恢复；混入其他 keys 自动新建，去掉后重新恢复", async () => {
    const context = setup();
    seedSplit(context);
    const dialog = await openDialog(context, "拆分");
    await dialog.findByRole("button", { name: "拆分回 旧身份" });
    await context.user.click(await dialog.findByRole("checkbox", { name: "旧艺人甲 / 舊藝人甲" }));
    await context.user.click(dialog.getByRole("checkbox", { name: "旧艺人乙" }));
    expect(checked(dialog.getByRole("radio", { name: /恢复为“旧身份”/ }))).toBe(true);
    await context.user.click(dialog.getByRole("checkbox", { name: /本来就在这里/ }));
    expect(checked(dialog.getByRole("radio", { name: "新艺人" }))).toBe(true);
    await context.user.click(dialog.getByRole("checkbox", { name: /本来就在这里/ }));
    expect(checked(dialog.getByRole("radio", { name: /恢复为“旧身份”/ }))).toBe(true);
  });

  it.each(["new", "restore"] as const)("明确选择 %s 后，改变 keys 不覆盖管理员目标", async (target) => {
    const context = setup();
    seedSplit(context);
    const dialog = await openDialog(context, "拆分");
    await dialog.findByRole("button", { name: "拆分回 旧身份" });
    await context.user.click(await dialog.findByRole("checkbox", { name: "旧艺人甲 / 舊藝人甲" }));
    if (target === "restore") await context.user.click(dialog.getByRole("checkbox", { name: /本来就在这里/ }));
    const targetName = target === "new" ? "新艺人" : /恢复为“旧身份”/;
    await context.user.click(dialog.getByRole("radio", { name: targetName }));
    await context.user.click(dialog.getByRole("checkbox", { name: "旧艺人乙" }));
    expect(checked(dialog.getByRole("radio", { name: targetName }))).toBe(true);
  });

  it("没有可恢复来源时整段入口不出现", async () => {
    const context = setup();
    seedSplit(context, { sources: false });
    const dialog = await openDialog(context, "拆分");
    await dialog.findByRole("checkbox", { name: "旧艺人乙" });
    await waitFor(() => expect(context.api.requestsTo("GET", endpoint("merged-sources"))).toHaveLength(1));
    expect(dialog.queryByRole("heading", { name: "之前并入此艺人的艺人" })).toBeNull();
    expect(dialog.queryByRole("button", { name: /拆回/ })).toBeNull();
    expect(dialog.queryByRole("radio", { name: /恢复为/ })).toBeNull();
  });

  it("来源已无 keys 时拆回只恢复目标，不误勾其他名字或提交空范围", async () => {
    const context = setup();
    seedSplit(context, { emptyKeys: true });
    const dialog = await openDialog(context, "拆分");
    await context.user.click(await dialog.findByRole("button", { name: "拆分回 旧身份" }));
    expect(dialog.getAllByRole("checkbox").every((input) => !checked(input))).toBe(true);
    expect(checked(dialog.getByRole("radio", { name: /恢复为“旧身份”/ }))).toBe(true);
    expect(dialog.getByRole<HTMLButtonElement>("button", { name: "预览" }).disabled).toBe(true);
    expect(context.api.requestsTo("POST", endpoint("split-preview"))).toHaveLength(0);
    await context.user.click(dialog.getByRole("checkbox", { name: /本来就在这里/ }));
    expect(checked(dialog.getByRole("radio", { name: /恢复为“旧身份”/ }))).toBe(true);
  });
});

describe("I2：任何身份参与的专辑", () => {
  it("显示角色，按名称筛选，跨页和筛选保留选择与已选 N，预览提交所有已选组", async () => {
    const context = setup();
    seedSplit(context);
    const albums = seedAlbums(context);
    const dialog = await openDialog(context, "拆分");
    await context.user.click(dialog.getByRole("radio", { name: "按专辑分配给另一位同名艺人" }));
    const first = await dialog.findByRole("checkbox", { name: /参与专辑 01.*作曲.*演奏/ });
    await context.user.click(first);
    await context.user.click(dialog.getByRole("button", { name: "下一页" }));
    await context.user.click(await dialog.findByRole("checkbox", { name: /参与专辑 21/ }));
    expect(dialog.getByRole("group", { name: "分出去的专辑（已选 2 张）" })).toBeTruthy();
    await context.user.type(dialog.getByRole("textbox", { name: "按专辑名筛选" }), "参与专辑 01{Enter}");
    await waitFor(() => expect(dialog.queryByRole("checkbox", { name: /参与专辑 21/ })).toBeNull());
    expect(checked(await dialog.findByRole("checkbox", { name: /参与专辑 01/ }))).toBe(true);
    expect(dialog.getByRole("group", { name: "分出去的专辑（已选 2 张）" })).toBeTruthy();
    const request = context.api.requestsTo("GET", endpoint("albums")).at(-1);
    const query = new URL(request?.path ?? "", "http://localhost").searchParams;
    expect(query.get("participation")).toBe("any");
    expect(query.get("q")).toBe("参与专辑 01");
    expect(query.get("page")).toBe("1");
    await previewSplit(context, dialog);
    expect(context.api.requestsTo("POST", endpoint("split-preview")).at(-1)?.body).toEqual({ mode: "albums", name_key_ids: [keyA, keyB, keyC], group_ids: [albums[0]?.group.id, albums[20]?.group.id] });
  });
});

describe("艺人治理：冲突和不确定结果", () => {
  it.each(["revision_conflict", "artist_scope_changed"])("拆开遇到 %s 自动重新预览，再确认使用新依据而不是自动重提", async (code) => {
    const context = setup();
    seedSplit(context, { sources: false });
    const dialog = await openDialog(context, "拆分");
    await context.user.click(await dialog.findByRole("checkbox", { name: "旧艺人乙" }));
    await previewSplit(context, dialog);
    if (code === "revision_conflict") context.detail.revision += 1;
    else context.data.scopeVersion += 1;
    await context.user.click(dialog.getByRole("button", { name: "拆分" }));
    await dialog.findByText(code === "revision_conflict" ? "艺人已被修改" : "预览已过期");
    await waitFor(() => expect(context.api.requestsTo("POST", endpoint("split-preview")).length).toBeGreaterThan(1));
    expect(context.api.requestsTo("POST", endpoint("split"))).toHaveLength(1);
    await context.user.click(dialog.getByRole("button", { name: "拆分" }));
    await screen.findByText("已拆分出“旧艺人乙”");
    expect(context.api.requestsTo("POST", endpoint("split"))[1]?.body).toMatchObject({ expected_revision: context.detail.revision - 1, basis: code === "revision_conflict" ? "scope-2-1" : "scope-1-2" });
  });

  it("改名遇到 revision_conflict 保留草稿，刷新版本后由用户重新确认", async () => {
    const context = setup();
    const dialog = await openDialog(context, "修改主名");
    const name = dialog.getByRole("textbox", { name: "主名" });
    await context.user.clear(name);
    await context.user.type(name, "保留的草稿");
    context.detail.revision = 9;
    await context.user.click(dialog.getByRole("button", { name: "保存" }));
    await dialog.findByText("艺人已被修改");
    expect(dialog.getByRole<HTMLInputElement>("textbox", { name: "主名" }).value).toBe("保留的草稿");
    await context.user.click(dialog.getByRole("button", { name: "保存" }));
    await screen.findByText("主名已改为“保留的草稿”");
    expect(context.api.requestsTo("PATCH", endpoint("name"))[1]?.body).toEqual({ expected_revision: 9, mode: "set", name: "保留的草稿" });
  });

  it("artist_catalog_not_ready 是明确整理提示而非数据库故障或不确定重试", async () => {
    const context = setup();
    const dialog = await prepareMerge(context);
    context.api.on("POST", endpoint("merge"), () => {
      const result = artistError("artist_catalog_not_ready");
      return jsonResponse(result.status, result.body);
    });
    await context.user.click(dialog.getByRole("button", { name: "合并" }));
    await dialog.findByText("艺人信息正在整理，请稍后重试。");
    expect(dialog.queryByText("无法确认结果")).toBeNull();
    expect(dialog.queryByRole("button", { name: "重试合并" })).toBeNull();
    expect(context.api.requestsTo("POST", endpoint("merge"))).toHaveLength(1);
  });

  it.each(["合并艺人", "拆分", "修改主名"] as const)("%s 响应丢失后沿用原请求体和幂等键重试，不执行第二次", async (kind) => {
    const context = setup();
    seedSplit(context, { sources: false });
    // 合并的另一方必须仍是活动身份。
    context.source.redirect_artist_id = null;
    context.source.artist.name = "待合并艺人";
    let dialog: ReturnType<typeof within>;
    if (kind === "合并艺人") dialog = await prepareMerge(context);
    else {
      dialog = await openDialog(context, kind);
      if (kind === "拆分") {
        await context.user.click(await dialog.findByRole("checkbox", { name: "旧艺人乙" }));
        await previewSplit(context, dialog);
      } else {
        await context.user.clear(dialog.getByRole("textbox", { name: "主名" }));
        await context.user.type(dialog.getByRole("textbox", { name: "主名" }), "改名结果");
      }
    }
    const action = kind === "合并艺人" ? "merge" : kind === "拆分" ? "split" : "name";
    const method = kind === "修改主名" ? "PATCH" : "POST";
    let first = true;
    context.api.on(method, endpoint(action), (request) => {
      const response = context.reply(request);
      if (first) { first = false; throw new TypeError("模拟响应丢失"); }
      return response;
    });
    const button = kind === "合并艺人" ? "合并" : kind === "拆分" ? "拆分" : "保存";
    await context.user.click(dialog.getByRole("button", { name: button }));
    await dialog.findByText("无法确认结果");
    const revision = context.detail.revision;
    await context.user.click(await dialog.findByRole("button", { name: `重试${button}` }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const requests = context.api.requestsTo(method, endpoint(action));
    expect(requests).toHaveLength(2);
    expect(requests[0]?.headers.get("Idempotency-Key")).toMatch(/^[\da-f-]{36}$/);
    expect(requests[1]?.headers.get("Idempotency-Key")).toBe(requests[0]?.headers.get("Idempotency-Key"));
    expect(requests[1]?.body).toEqual(requests[0]?.body);
    expect(context.detail.revision).toBe(revision);
  });
});

describe("候选和操作记录", () => {
  it("候选合并默认保留参与更多者，可改另一方并携带双方版本号", async () => {
    const context = setup();
    const pair = seedArtistCandidates(context.data)[0];
    if (pair === undefined) throw new Error("缺少候选夹具");
    pair.left.track_count = 1;
    pair.right.track_count = 10;
    renderApp({ path: "/artist-candidates" });
    await context.user.click(await screen.findByRole("button", { name: `合并“${pair.left.name}”和“${pair.right.name}”…` }));
    const dialog = within(await screen.findByRole("dialog", { name: "合并为同一位艺人" }));
    expect(checked(dialog.getByRole("radio", { name: `保留${pair.right.name}${artistMetaText(pair.right)}` }))).toBe(true);
    expect(dialog.getByRole("button", { name: `合并到 ${pair.right.name}` })).toBeTruthy();
    expect(dialog.getByRole("status").textContent).toContain("合并后可以在操作记录中撤销。");
    await context.user.click(dialog.getByRole("radio", { name: `${pair.left.name}${artistMetaText(pair.left)}` }));
    await waitFor(() => expect(dialog.getByRole<HTMLButtonElement>("button", { name: `合并到 ${pair.left.name}` }).disabled).toBe(false));
    await context.user.click(dialog.getByRole("button", { name: `合并到 ${pair.left.name}` }));
    const success = await screen.findByText(`已将“${pair.right.name}”并入“${pair.left.name}”，“${pair.right.name}”已成为别名`);
    const notice = within(success.closest('[role="status"]') as HTMLElement);
    expect(notice.getByRole("link", { name: `打开“${pair.left.name}”` }).getAttribute("href")).toBe(`/artists/${pair.left.id}`);
    expect(context.api.requestsTo("POST", `/api/v1/artists/${pair.left.id}/merge`)[0]?.body).toEqual({ expected_revision: 1, source_artist_id: pair.right.id, source_expected_revision: 1 });
  });

  it("候选显示具体理由，忽略后在同一卡片内显示结果，可用新意图恢复同一组 key_pairs", async () => {
    const context = setup();
    const pair = seedArtistCandidates(context.data)[0];
    if (pair === undefined) throw new Error("缺少候选夹具");
    renderApp({ path: "/artist-candidates" });
    const ignoreName = `忽略“${pair.left.name}”和“${pair.right.name}”`;
    const ignore = await screen.findByRole("button", { name: ignoreName });
    expect(screen.getAllByText(/括号中写有|去掉括号后为|同一张专辑的专辑艺人写/).length).toBeGreaterThan(0);
    const card = within(ignore.closest("li") as HTMLElement);
    await context.user.click(ignore);
    expect(await card.findByRole("status")).toHaveProperty("textContent", "已忽略，这两个名称不再提示恢复提示");
    expect(screen.queryByText(`不再提示“${pair.left.name}”和“${pair.right.name}”重复`)).toBeNull();
    expect(card.queryByRole("button", { name: ignoreName })).toBeNull();
    const restore = card.getByRole("button", { name: `恢复提示：“${pair.left.name}”和“${pair.right.name}”` });
    await context.user.click(restore);
    expect(await screen.findByRole("button", { name: ignoreName })).toBeTruthy();
    const writes = context.api.requestsTo("POST", `/api/v1/artists/${pair.left.id}/candidate-ignore`);
    expect(writes).toHaveLength(2);
    expect(writes[0]?.body).toEqual({ expected_revision: 1, other_artist_id: pair.right.id, other_expected_revision: 1, key_pairs: pair.key_pairs, ignored: true });
    expect(writes[1]?.body).toEqual({ expected_revision: 2, other_artist_id: pair.right.id, other_expected_revision: 2, key_pairs: pair.key_pairs, ignored: false });
    expect(writes[1]?.headers.get("Idempotency-Key")).not.toBe(writes[0]?.headers.get("Idempotency-Key"));
    expect(screen.queryByRole("button", { name: /撤销/ })).toBeNull();
  });

  it("管理员：合并、拆开、修改主名与操作记录在页头“更多”的“管理”分组里；对话框关闭后焦点回到“更多”，操作记录带着这位艺人", async () => {
    const context = setup();
    const { history } = renderApp({ path: `/artists/${primary}` });
    const more = await headerMore();
    // 页头只有一行操作：播放全部、随机播放、心形与“更多”，没有平铺的管理按钮。
    for (const name of ["合并艺人…", "拆分…", "修改主名…"]) expect(screen.queryByRole("button", { name })).toBeNull();
    await context.user.click(more);
    const group = within(await screen.findByRole("group", { name: "管理" }));
    const items = group.getAllByRole("menuitem");
    expect(items.map((item) => item.textContent)).toEqual(["合并艺人…", "拆分…", "修改主名…", "操作记录"]);
    for (const item of items) expect(item.querySelector("svg")).not.toBeNull();
    await context.user.click(group.getByRole("menuitem", { name: "修改主名…" }));
    const dialog = within(await screen.findByRole("dialog", { name: "修改主名" }));
    await context.user.click(dialog.getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "修改主名" })).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(more));
    await chooseAdmin(context, "操作记录");
    await waitFor(() => expect(history.location.pathname).toBe("/settings/operations"));
    expect(new URLSearchParams(history.location.search).get("artist")).toBe(primary);
  });

  it("成员艺人页没有治理按钮、操作记录与候选入口，也不读管理员来源接口", async () => {
    const context = setup(true);
    renderApp({ path: `/artists/${primary}` });
    await screen.findByRole("heading", { name: context.detail.artist.name, level: 1 });
    for (const name of ["合并艺人…", "拆分…", "修改主名…"]) expect(screen.queryByRole("button", { name })).toBeNull();
    expect(screen.queryByRole("link", { name: "操作记录" })).toBeNull();
    // 普通成员的页头没有“更多”（里面不会有别的项）：只有播放全部、随机播放与心形。
    const header = screen.getByRole("heading", { level: 1 }).closest("header");
    if (header === null) throw new Error("缺少页头");
    expect(within(header).queryByRole("button", { name: "更多操作" })).toBeNull();
    expect(within(header).getByRole("button", { name: "播放全部" })).toBeTruthy();
    expect(within(header).getByRole("button", { name: "随机播放" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "重复艺人" })).toBeNull();
    expect(context.api.requestsTo("GET", endpoint("merged-sources"))).toHaveLength(0);
  });

  it("操作记录的 artist 筛选传到服务端，对象链接到艺人，类型和反向办法不落入专辑默认文案", async () => {
    const context = setup();
    const page = decodeOperationPage(sampleBody("operations/artists"));
    context.api.on("GET", "/api/v1/operations", () => jsonResponse(200, page));
    renderApp({ path: `/settings/operations?artist=${primary}` });
    const table = await screen.findByRole("table", { name: "操作记录" });
    expect(within(table).getByRole("columnheader", { name: "对象" })).toBeTruthy();
    expect(await screen.findByRole("heading", { name: "此艺人的记录" })).toBeTruthy();
    expect(new URL(context.api.requestsTo("GET", "/api/v1/operations")[0]?.path ?? "", "http://localhost").searchParams.get("artist_id")).toBe(primary);
    for (const item of page.items) {
      if (item.artist === null) continue;
      expect(within(table).getAllByRole("link", { name: item.artist.name }).some((link) => link.getAttribute("href") === `/artists/${item.artist?.id}`)).toBe(true);
    }
    expect(within(table).getAllByText("拆分艺人").length).toBeGreaterThan(0);
    expect(within(table).getAllByText("合并艺人").length).toBeGreaterThan(0);
    expect(within(table).getAllByText("修改艺人主名").length).toBeGreaterThan(0);
    // M7 G：样本里的合并、改名后面都有更晚的操作，所以不能撤销、写“之后又有修改”；拆分写“需要时可以再合并”。不会落入专辑的默认文案。
    expect(within(table).queryByText("专辑已不可见")).toBeNull();
    for (const item of page.items) if (!item.revertible && item.type === "artist_split") expect(within(table).getAllByText("需要时可以重新合并").length).toBeGreaterThan(0);
  });
});

describe("艺人操作的撤销（M7 G）", () => {
  it("操作记录里可以撤销的合并给出“撤销”，确认框写明谁分回，确认后调用撤销接口", async () => {
    const context = setup();
    const page = decodeOperationPage(sampleBody("operations/artist-merge-revertible"));
    context.api.on("GET", "/api/v1/operations", () => jsonResponse(200, page));
    context.api.on("POST", /^\/api\/v1\/operations\/[^/]+\/revert$/, () => jsonResponse(200, sampleBody("operations/artist-merge-reverted")));
    renderApp({ path: "/settings/operations" });
    const table = await screen.findByRole("table", { name: "操作记录" });
    await userEvent.click(within(table).getByRole("button", { name: /撤销/ }));
    const dialog = within(await screen.findByRole("dialog", { name: "撤销此次艺人合并？" }));
    expect(dialog.getByText("“Teresa Teng”从“邓丽君”中拆分出来")).toBeTruthy();
    await userEvent.click(dialog.getByRole("button", { name: "撤销" }));
    const item = page.items[0];
    await waitFor(() => expect(context.api.requestsTo("POST", `/api/v1/operations/${item?.id ?? ""}/revert`)).toHaveLength(1));
  });
});

describe("艺人治理：边界补充", () => {
  it("拆开预览明确列出已分给别人而不会移动的处数", async () => {
    const context = setup();
    seedSplit(context, { sources: false });
    const preview = decodeArtistSplitPreview(sampleBody("governance/artist-split-preview-aliases"));
    context.api.on("POST", endpoint("split-preview"), () => jsonResponse(200, {
      ...preview, artist_id: primary, revision: 1,
      scope: { ...preview.scope, name_key_ids: [keyB], release_count: 3, track_count: 8, excluded_scope_count: 2, excluded_scopes: [{ release_id: artistTestId(3000) }, { release_id: artistTestId(3001) }] },
    }));
    const dialog = await openDialog(context, "拆分");
    await context.user.click(await dialog.findByRole("checkbox", { name: "旧艺人乙" }));
    await previewSplit(context, dialog);
    expect(dialog.getByRole("status").textContent).toContain("3 个发行、8 首曲目");
    expect(dialog.getByRole("status").textContent).toContain("已分配给其他艺人的 2 处保持不变。");
    expect(context.api.requestsTo("POST", endpoint("split"))).toHaveLength(0);
  });

  it("按专辑也可以恢复旧身份，提交明确所选专辑和旧身份版本号", async () => {
    const context = setup();
    seedSplit(context);
    const albums = seedAlbums(context, 1);
    const dialog = await openDialog(context, "拆分");
    await context.user.click(await dialog.findByRole("button", { name: "拆分回 旧身份" }));
    await context.user.click(dialog.getByRole("radio", { name: "按专辑分配给另一位同名艺人" }));
    await context.user.click(await dialog.findByRole("checkbox", { name: /参与专辑 01/ }));
    await previewSplit(context, dialog);
    await context.user.click(dialog.getByRole("button", { name: "拆分" }));
    await screen.findByText("已拆分出“旧身份”");
    expect(context.api.requestsTo("POST", endpoint("split"))[0]?.body).toEqual({ mode: "albums", name_key_ids: [keyA, keyB], group_ids: albums.map((item) => item.group.id), expected_revision: 1, basis: "scope-1-1", target: { kind: "restore", artist_id: otherId, expected_revision: 4 } });
  });

  it("合并 revision_conflict 后保留选择，重新读取双方版本再确认", async () => {
    const context = setup();
    const dialog = await prepareMerge(context);
    context.detail.revision = 5;
    context.source.revision = 7;
    await context.user.click(dialog.getByRole("button", { name: "合并" }));
    await dialog.findByText("艺人已被修改");
    expect(checked(dialog.getByRole("radio", { name: /待合并艺人/ }))).toBe(true);
    expect(context.api.requestsTo("POST", endpoint("merge"))).toHaveLength(1);
    await context.user.click(dialog.getByRole("button", { name: "合并" }));
    await screen.findByText(/已将“待合并艺人”并入/);
    expect(context.api.requestsTo("POST", endpoint("merge"))[1]?.body).toEqual({ expected_revision: 5, source_artist_id: otherId, source_expected_revision: 7 });
  });

  it("忽略请求未到达时明确结果未确认，重试保持同一个幂等键", async () => {
    const context = setup();
    const pair = seedArtistCandidates(context.data)[0];
    if (pair === undefined) throw new Error("缺少候选夹具");
    const path = `/api/v1/artists/${pair.left.id}/candidate-ignore`;
    let first = true;
    context.api.on("POST", path, (request) => {
      if (first) { first = false; throw new TypeError("模拟请求未到达"); }
      return context.reply(request);
    });
    renderApp({ path: "/artist-candidates" });
    await context.user.click(await screen.findByRole("button", { name: `忽略“${pair.left.name}”和“${pair.right.name}”` }));
    await screen.findByText("无法确认结果");
    await context.user.click(screen.getByRole("button", { name: "重试" }));
    const requests = context.api.requestsTo("POST", path);
    expect(requests).toHaveLength(2);
    expect(requests[0]?.headers.get("Idempotency-Key")).toMatch(/^[\da-f-]{36}$/);
    expect(requests[1]?.headers.get("Idempotency-Key")).toBe(requests[0]?.headers.get("Idempotency-Key"));
    expect(requests[1]?.body).toEqual(requests[0]?.body);
    await screen.findByRole("button", { name: `恢复提示：“${pair.left.name}”和“${pair.right.name}”` });
  });

  it.each(["/artist-candidates", "/settings/operations"])("成员直接访问 %s 也不能加载治理列表", async (path) => {
    const context = setup(true);
    renderApp({ path });
    await screen.findByRole("heading", { name: "需要管理员权限" });
    expect(context.api.requestsTo("GET", path === "/settings/operations" ? "/api/v1/operations" : "/api/v1/artist-candidates")).toHaveLength(0);
  });

  it("操作记录中不可见艺人只显示名称，已合并艺人仍保留旧身份链接", async () => {
    const context = setup();
    const original = decodeOperationPage(sampleBody("operations/artists")).items[0];
    if (original === undefined || original.artist === null) throw new Error("缺少艺人操作记录");
    const items = [
      { ...original, id: artistTestId(2000), artist: { ...original.artist, id: artistTestId(2001), name: "已不可见的艺人", visible: false, redirect_artist_id: null } },
      { ...original, id: artistTestId(2002), artist: { ...original.artist, id: artistTestId(2003), name: "已经合并的艺人", visible: false, redirect_artist_id: primary } },
    ];
    context.api.on("GET", "/api/v1/operations", () => jsonResponse(200, { items, pagination: { page: 1, page_size: 50, total: 2 } }));
    renderApp({ path: "/settings/operations" });
    const table = within(await screen.findByRole("table", { name: "操作记录" }));
    expect(table.getByText("已不可见的艺人")).toBeTruthy();
    expect(table.queryByRole("link", { name: "已不可见的艺人" })).toBeNull();
    expect(table.getByRole("link", { name: "已经合并的艺人" }).getAttribute("href")).toBe(`/artists/${artistTestId(2003)}`);
  });
});

describe("浏览器已确认的艺人治理回归", () => {
  it("合并后缓存过 redirect 的旧身份拆回后，打开成功链接必须留在恢复的艺人页", async () => {
    const context = setup();
    const { runtime, history } = renderApp({ path: `/artists/${primary}` });
    await chooseAdmin(context, "合并艺人…");
    const merge = within(await screen.findByRole("dialog", { name: "合并艺人" }));
    await context.user.type(merge.getByRole("textbox", { name: "查找艺人" }), "待合并艺人{Enter}");
    await context.user.click(await merge.findByRole("radio", { name: /待合并艺人/ }));
    await waitFor(() => expect(merge.getByRole<HTMLButtonElement>("button", { name: "合并" }).disabled).toBe(false));
    await context.user.click(merge.getByRole("button", { name: "合并" }));
    await screen.findByText(/已将“待合并艺人”并入/);

    // 经真实详情请求缓存旧身份的 redirect，再回到主艺人；不手写 Query 缓存形状。
    await act(async () => { await runtime.router.navigate({ to: "/artists/$artistId", params: { artistId: otherId } }); });
    await waitFor(() => expect(history.location.pathname).toBe(`/artists/${primary}`));
    await chooseAdmin(context, "拆分…");
    const split = within(await screen.findByRole("dialog", { name: "拆分艺人" }));
    await context.user.click(await split.findByRole("button", { name: "拆分回 待合并艺人" }));
    await previewSplit(context, split);
    await context.user.click(split.getByRole("button", { name: "拆分" }));
    const openRestored = await screen.findByRole("link", { name: "打开“待合并艺人”" });
    expect(context.source.redirect_artist_id).toBeNull();

    // 挂起恢复身份的重读，让“缓存先渲染，网络随后返回”的次序确定，不靠 sleep 或设备速度。
    const gate = deferred<void>();
    const sourcePath = `/api/v1/artists/${otherId}`;
    const beforeReads = context.api.requestsTo("GET", sourcePath).length;
    let delivered: Response | null = null;
    context.api.on("GET", sourcePath, async (request) => {
      await gate.promise;
      delivered = context.reply(request);
      return delivered;
    });
    await context.user.click(openRestored);
    await waitFor(() => expect(context.api.requestsTo("GET", sourcePath).length).toBeGreaterThan(beforeReads));
    await act(async () => { gate.resolve(); await gate.promise; });
    await waitFor(() => expect(delivered?.status).toBe(200));
    await waitFor(() => expect(history.location.pathname).toBe(`/artists/${otherId}`));
    expect(await screen.findByRole("heading", { name: "待合并艺人", level: 1 })).toBeTruthy();
  });

  it("候选从 preparing 发布为 ready 且 epoch 增大时，同页自动重读并恢复候选", async () => {
    const context = setup();
    const pair = seedArtistCandidates(context.data)[0];
    if (pair === undefined) throw new Error("缺少候选夹具");
    context.data.state = "preparing";
    context.api.on("GET", "/api/v1/catalog/status", () => jsonResponse(200, {
      artists_state: context.data.state, epoch: context.data.epoch, search_mode: "normalized",
    }));
    const { runtime, history } = renderApp({ path: "/artist-candidates" });
    // 保留 503 重试次数，只将默认退避缩为零，先让整理态稳定，再验证 epoch 发布。
    runtime.queryClient.setDefaultOptions({ queries: { ...runtime.queryClient.getDefaultOptions().queries, retryDelay: 0 } });
    await screen.findByText("艺人信息正在整理，请稍后重试。");
    const beforeReads = context.api.requestsTo("GET", "/api/v1/artist-candidates").length;
    const statusReads = context.api.requestsTo("GET", "/api/v1/catalog/status").length;
    context.data.state = "ready";
    context.data.epoch += 1;
    // 驱动下一次目录状态请求（同轮询返回），只刷新状态，不替产品刷新 governance 查询。
    await act(async () => {
      await runtime.queryClient.invalidateQueries({ queryKey: catalogStateKeys.current(runtime.session.currentGeneration()) });
    });
    expect(context.api.requestsTo("GET", "/api/v1/catalog/status").length).toBeGreaterThan(statusReads);
    expect(history.location.pathname).toBe("/artist-candidates");
    await waitFor(() => expect(context.api.requestsTo("GET", "/api/v1/artist-candidates").length).toBeGreaterThan(beforeReads));
    expect(screen.queryByText("艺人信息正在整理，请稍后重试。")).toBeNull();
    expect(await screen.findByRole("button", { name: `忽略“${pair.left.name}”和“${pair.right.name}”` })).toBeTruthy();
  });
});
