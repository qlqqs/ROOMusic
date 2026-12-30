import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ReleaseSummaryDTO } from "../features/catalog/api/decoders";
import { albumGroup, groupDetailOf, mediaOf, releaseDetailOf, releaseVersions } from "../test/catalog-data";
import hiddenStyles from "../shared/ui/visually-hidden.module.css";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { installCatalogApi } from "../test/fake-catalog";
import { jsonResponse } from "../test/http";
import { renderApp } from "../test/render-app";

const comparisonRequests = (api: ReturnType<typeof setup>["api"]) => api.requestsTo("GET", /^\/api\/v1\/release-groups\/[^/]+\/comparison$/);

/**
 * 一张三个版本的专辑：版本 1（1998 Remastered，2 张介质 3 首曲目，FLAC 16 bit / 44.1 kHz）、版本 2（2005 Hi-Res，24 bit / 96 kHz 的 ALAC，4 首）、
 * 版本 3（没有年份，只有版本说明 Remastered，1 张介质 2 首，厂牌不同，有一首曲目时长未知）。defaultFirst 为真时第一个版本就是生效中的默认发行。
 */
function setup(options: { role?: "admin" | "user"; defaultFirst?: boolean } = {}) {
  const api = installFakeApi();
  installFakeSession(api, { current: options.role === "user" ? "listener" : "curator" });
  installOverviewApi(api);
  const album = albumGroup(1, { title: "Sample Symphonies", album_artist: "Sample Orchestra", artist: "Sample Orchestra", year: 1998, medium_count: 2, track_count: 3, release_count: 3, artwork: true });
  const catalog = installCatalogApi(api, { groups: [album] });
  // 组详情的成员摘要与接口一致，带版本说明；对比数据（取自版本详情）里是同样的值。
  const [first, second, third] = releaseVersions(album, 3, (version) => (version === 2 ? { year: 2005, track_count: 4 } : { year: null, track_count: 2, medium_count: 1 })).map((release, index) => ({
    ...release,
    edition: index === 1 ? "Hi-Res" : "Remastered",
  })) as [ReleaseSummaryDTO & { edition: string }, ReleaseSummaryDTO & { edition: string }, ReleaseSummaryDTO & { edition: string }];
  catalog.groupDetails.set(album.id, { ...groupDetailOf(album, [first, second, third]), default_release_id: options.defaultFirst === true ? first.id : null });
  catalog.releases.set(second.id, releaseDetailOf(second, { edition: "Hi-Res", label: "Sample Label", media: mediaOf(second, () => ({ codec: "alac", bit_depth: 24, sample_rate: 96000 })) }));
  catalog.releases.set(
    third.id,
    releaseDetailOf(third, {
      label: "Corrected Label",
      media: mediaOf(third, (_medium, track) => (track === 1 ? { duration_seconds: null } : {})),
    }),
  );
  return { api, catalog, album, versions: [first, second, third] as const };
}

const heading = (name: string) => screen.findByRole("heading", { level: 1, name });
const openDialog = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.click(await screen.findByRole("button", { name: "对比发行" }));
  return screen.findByRole("dialog", { name: "对比发行" });
};
/** 对比表里一行的各格（不含行标题）。 */
const cellsOf = (dialog: HTMLElement, label: string) => {
  const rowHeader = within(dialog).getByRole("rowheader", { name: label });
  return Array.from(rowHeader.parentElement?.querySelectorAll("td") ?? []);
};
/** 读屏读到的文字：去掉 aria-hidden 的部分（大号数字、长度条等看得见的短写法）。 */
const spokenOf = (element: Element | undefined) => {
  const copy = element?.cloneNode(true) as Element | undefined;
  copy?.querySelectorAll('[aria-hidden="true"]').forEach((hidden) => hidden.remove());
  return copy?.textContent ?? "";
};
/** 看得见的短写法：aria-hidden 的部分。 */
const shownOf = (element: Element | undefined) => Array.from(element?.querySelectorAll('span[aria-hidden="true"]') ?? []).filter((hidden) => hidden.parentElement?.closest('[aria-hidden="true"]') === null).map((hidden) => hidden.textContent).join("");
/** 屏幕上看得见的文字：去掉只给读屏的部分。 */
const visibleOf = (element: Element | undefined) => {
  const copy = element?.cloneNode(true) as Element | undefined;
  copy?.querySelectorAll(`.${hiddenStyles.hidden}`).forEach((hidden) => hidden.remove());
  return copy?.textContent ?? "";
};
const tableOf = (dialog: HTMLElement) => within(dialog).findByRole("table", { name: "各个发行的对比" });
/** 列头下面一行：“正在查看”或“查看此发行”，默认发行另有标签。 */
const actionsOf = (table: HTMLElement) => Array.from(within(table).getAllByRole("row")[1]?.querySelectorAll("td") ?? []).slice(1);
const DIFFERS = "（与正在查看的发行不同）";

/** 把视口当作 width 宽：带 max-width、min-width 的媒体查询按它判断，其余照旧。 */
function stubViewport(width: number) {
  const matchMedia = window.matchMedia;
  vi.spyOn(window, "matchMedia").mockImplementation((query) => {
    const max = /max-width:\s*(\d+)px/.exec(query)?.[1];
    const min = /min-width:\s*(\d+)px/.exec(query)?.[1];
    if (max === undefined && min === undefined) return matchMedia(query);
    return { ...matchMedia(query), matches: (max === undefined || width <= Number(max)) && (min === undefined || width >= Number(min)) };
  });
}
afterEach(() => {
  vi.restoreAllMocks();
});

describe("版本导航：发行标签", () => {
  const navLinks = async () => within(await screen.findByRole("navigation", { name: "发行" })).getAllByRole("link");
  const bookmarked = (links: readonly HTMLElement[]) => links.map((link) => link.querySelector("svg.lucide-bookmark") !== null);

  it("看得见的是年份与区分项，读屏名以它开头、另有介质数与曲目数；当前发行带 aria-current；没有设定默认发行时都没有书签", async () => {
    const { album } = setup();
    renderApp({ path: `/albums/${album.id}` });
    await heading("Sample Symphonies");
    const links = await navLinks();
    expect(links.map((link) => link.textContent)).toEqual(["1998 Remastered", "2005 Hi-Res", "Remastered"]);
    expect(links.map((link) => link.getAttribute("aria-label"))).toEqual(["1998 Remastered · 2 张介质 · 3 首曲目", "2005 Hi-Res · 2 张介质 · 4 首曲目", "Remastered · 2 首曲目"]);
    expect(links.map((link) => link.getAttribute("aria-current"))).toEqual(["page", null, null]);
    expect(bookmarked(links)).toEqual([false, false, false]);
  });

  it.each(["admin", "user"] as const)("生效中的默认发行带书签、读屏名写“默认发行”，只有它带（%s 都看得到）", async (role) => {
    const { album } = setup({ role, defaultFirst: true });
    renderApp({ path: `/albums/${album.id}` });
    await heading("Sample Symphonies");
    const links = await navLinks();
    expect(bookmarked(links)).toEqual([true, false, false]);
    expect(links.map((link) => link.getAttribute("aria-label"))).toEqual(["1998 Remastered · 2 张介质 · 3 首曲目 · 默认发行", "2005 Hi-Res · 2 张介质 · 4 首曲目", "Remastered · 2 首曲目"]);
    // 书签只是图标：看得见的文字不变。
    expect(links[0]?.textContent).toBe("1998 Remastered");
  });

  /** 一张 1998 年、两个双碟发行（3 首与 4 首）的专辑，打开后各标签的读屏名；overrides 按发行的次序改摘要。 */
  async function namesWith(overrides: readonly (Partial<ReleaseSummaryDTO> & { edition?: string })[]) {
    const { album, catalog } = setup();
    const releases = releaseVersions(album, 2, () => ({ year: 1998 })).map((release, index) => ({ ...release, ...overrides[index] }));
    catalog.groupDetails.set(album.id, { ...groupDetailOf(album, releases), release_count: 2 });
    renderApp({ path: `/albums/${album.id}` });
    await heading("Sample Symphonies");
    return (await navLinks()).map((link) => link.getAttribute("aria-label"));
  }

  it("碟曲数当了区分项：读屏名不再重复碟数与曲目数", async () => {
    expect(await namesWith([])).toEqual(["1998 2 张碟 · 3 首", "1998 2 张碟 · 4 首"]);
  });

  it("碟曲数当了区分项、有介质：介质仍写在后面", async () => {
    expect(await namesWith([{ media_type: "cd" }, { media_type: "cd" }])).toEqual(["1998 2 张碟 · 3 首 · CD", "1998 2 张碟 · 4 首 · CD"]);
  });

  it("介质当了区分项：不再重复介质，碟数与曲目数照写", async () => {
    expect(await namesWith([{ media_type: "cd" }, { media_type: "vinyl" }])).toEqual(["1998 CD · 2 张介质 · 3 首曲目", "1998 Vinyl · 2 张介质 · 4 首曲目"]);
  });

  it("版本说明里含“SACD”、介质是 CD：读屏名里仍写 CD", async () => {
    expect(await namesWith([{ edition: "SACD", media_type: "cd" }, { edition: "Remastered", media_type: "cd" }])).toEqual(["1998 SACD · CD · 2 张介质 · 3 首曲目", "1998 Remastered · CD · 2 张介质 · 4 首曲目"]);
  });

  it("标签行末尾的按钮写“对比”，读屏名是“对比发行”", async () => {
    const { album } = setup();
    renderApp({ path: `/albums/${album.id}` });
    await heading("Sample Symphonies");
    const nav = await screen.findByRole("navigation", { name: "发行" });
    const button = within(nav).getByRole("button", { name: "对比发行" });
    expect(button.textContent).toBe("对比");
    const last = within(nav).getAllByRole("link").at(-1) as HTMLElement;
    expect(last.compareDocumentPosition(button) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});

describe("版本对比：入口", () => {
  it.each(["admin", "user"] as const)("多个发行的专辑：%s 都有“对比发行”，打开前不请求对比数据", async (role) => {
    const { api, album } = setup({ role });
    renderApp({ path: `/albums/${album.id}` });
    await heading("Sample Symphonies");
    const button = await screen.findByRole("button", { name: "对比发行" });
    expect(button.closest("nav")?.getAttribute("aria-label")).toBe("发行");
    expect(comparisonRequests(api)).toHaveLength(0);
    await userEvent.setup().click(button);
    await screen.findByRole("dialog", { name: "对比发行" });
    expect(comparisonRequests(api)).toHaveLength(1);
  });

  it("只有一个发行的专辑没有“对比发行”，也没有发行标签", async () => {
    const api = installFakeApi();
    installFakeSession(api, { current: "curator" });
    installOverviewApi(api);
    const album = albumGroup(1, { title: "Single", artist: "Solo" });
    installCatalogApi(api, { groups: [album] });
    renderApp({ path: `/albums/${album.id}` });
    await heading("Single");
    await screen.findByText("Track 01");
    expect(screen.queryByRole("button", { name: "对比发行" })).toBeNull();
    expect(comparisonRequests(api)).toHaveLength(0);
  });
});

describe("版本对比：对话框", () => {
  it("每个发行一列，以正在查看的发行为基准：不同的格有读屏说明，没有值写“—”，音频与时长另有完整写法", async () => {
    const { album } = setup({ defaultFirst: true });
    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await heading("Sample Symphonies");
    const dialog = await openDialog(user);
    const table = await tableOf(dialog);

    // 列头只有发行名，与发行标签同一写法；下面一行：正在查看的写“正在查看”，其余是链接；默认发行带标签。
    expect(within(table).getAllByRole("columnheader").map((header) => header.textContent)).toEqual(["项目", "1998 Remastered", "2005 Hi-Res", "Remastered"]);
    const actions = actionsOf(table);
    expect(actions.map(visibleOf)).toEqual(["正在查看默认发行", "查看此发行", "查看此发行"]);
    expect(actions.map((cell) => within(cell).queryByRole("link")?.getAttribute("aria-label") ?? null)).toEqual([null, "查看此发行（2005 Hi-Res）", "查看此发行（Remastered）"]);

    // 行：标题与专辑艺人各发行相同，介质都没有值，都不出现；流派相同，收进“相同”。
    expect(within(table).getAllByRole("rowheader").map((row) => row.textContent)).toEqual(["音频", "时长与曲目", "厂牌", "编号与条码"]);

    // 音频：大号数字写参数，下面是编码（三个发行的编码不全相同）；读屏是完整写法。
    const audio = cellsOf(dialog, "音频");
    expect(audio.map(shownOf)).toEqual(["16/44.1FLAC", "24/96ALAC", "16/44.1FLAC"]);
    expect(audio.map(spokenOf)).toEqual(["FLAC · 16 bit / 44.1 kHz", `ALAC · 24 bit / 96 kHz${DIFFERS}`, "FLAC · 16 bit / 44.1 kHz"]);

    // 时长与曲目：曲目数差相对正在查看的发行；版本 3 有一首曲目时长未知，写“—”而不是已知部分之和。
    const content = cellsOf(dialog, "时长与曲目");
    expect(content.map(shownOf)).toEqual(["5:442 张碟 · 3 首", "7:462 张碟 · 4 首+1", "—2 首−1"]);
    expect(content.map(spokenOf)).toEqual(["5:44 · 2 张碟 · 3 首", `7:46 · 2 张碟 · 4 首${DIFFERS}`, `时长未知 · 2 首${DIFFERS}`]);

    expect(cellsOf(dialog, "厂牌").map(spokenOf)).toEqual(["Sample Label", "Sample Label", `Corrected Label${DIFFERS}`]);
    // 编号与条码不比较。
    for (const cell of cellsOf(dialog, "编号与条码")) expect(cell.textContent).not.toContain("不同");

    // 不做任何质量结论。
    expect(dialog.textContent).not.toMatch(/最高|更好|最佳|高解析|音质/);
  });

  it("从别的发行打开：它那一列标“正在查看”，差异与曲目数差按它算", async () => {
    const { album, versions } = setup({ defaultFirst: true });
    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}?release=${versions[1].id}` });
    await heading("Sample Symphonies");
    const dialog = await openDialog(user);
    const table = await tableOf(dialog);
    expect(actionsOf(table).map((cell) => cell.textContent)).toEqual(["查看此发行默认发行", "正在查看", "查看此发行"]);
    expect(cellsOf(dialog, "音频").map((cell) => spokenOf(cell).includes(DIFFERS))).toEqual([true, false, true]);
    expect(cellsOf(dialog, "厂牌").map((cell) => spokenOf(cell).includes(DIFFERS))).toEqual([false, false, true]);
    expect(cellsOf(dialog, "时长与曲目").map(shownOf)).toEqual(["5:442 张碟 · 3 首−1", "7:462 张碟 · 4 首", "—2 首−2"]);
  });

  it("各发行相同的项列在顶部“各发行相同的项”里，带项名", async () => {
    const { album, catalog, versions } = setup();
    // 三个发行都是 CD；编码都是 FLAC，参数不同。
    for (const [index, version] of versions.entries()) {
      catalog.releases.set(version.id, releaseDetailOf(version, { edition: version.edition, media_type: "cd", source_type: "cd", genres: ["Classical"], media: mediaOf(version, () => ({ codec: "flac", bit_depth: index === 1 ? 24 : 16, sample_rate: 44100 })) }));
    }
    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await heading("Sample Symphonies");
    const dialog = await openDialog(user);
    const table = await tableOf(dialog);
    const shared = within(dialog).getByRole("list", { name: "各发行相同的项" });
    expect(within(shared).getAllByRole("listitem").map((item) => item.textContent)).toEqual(["介质：CD", "编码：FLAC", "厂牌：Sample Label", "流派：Classical"]);
    // 收进“相同”的项不再成行；编码已在上面，格里只写参数。
    expect(within(table).getAllByRole("rowheader").map((row) => row.textContent)).toEqual(["音频", "时长与曲目", "编号与条码"]);
    expect(cellsOf(dialog, "音频").map(shownOf)).toEqual(["16/44.1", "24/44.1", "16/44.1"]);
  });

  it("正在查看的发行不在对比数据里（刚被重新扫描）：没有“正在查看”，以第一列为基准并说出它的名字", async () => {
    const { album, catalog, versions } = setup();
    catalog.hiddenReleases.add(versions[1].id);
    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}?release=${versions[1].id}` });
    await heading("Sample Symphonies");
    const dialog = await openDialog(user);
    const table = await tableOf(dialog);
    expect(actionsOf(table).map((cell) => cell.textContent)).toEqual(["查看此发行", "查看此发行"]);
    expect(cellsOf(dialog, "厂牌").map(spokenOf)).toEqual(["Sample Label", "Corrected Label（与“1998 Remastered”不同）"]);
  });

  it("自动选择时对话框里没有“默认发行”标签", async () => {
    const { album } = setup();
    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await heading("Sample Symphonies");
    const dialog = await openDialog(user);
    await tableOf(dialog);
    expect(within(dialog).queryByText("默认发行")).toBeNull();
  });

  it("各版本的标题或专辑艺人不同时才出现这两行", async () => {
    const { album, catalog, versions } = setup();
    catalog.groupDetails.set(album.id, groupDetailOf(album, [versions[0], { ...versions[1], title: "Sample Symphonies (Remastered)" }, versions[2]]));
    catalog.releases.set(versions[1].id, { ...releaseDetailOf({ ...versions[1], title: "Sample Symphonies (Remastered)" }), title: "Sample Symphonies (Remastered)" });
    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await heading("Sample Symphonies");
    const dialog = await openDialog(user);
    await within(dialog).findByRole("table", { name: "各个发行的对比" });
    expect(cellsOf(dialog, "标题").map(spokenOf)).toEqual(["Sample Symphonies", `Sample Symphonies (Remastered)${DIFFERS}`, "Sample Symphonies"]);
    expect(within(dialog).queryByRole("rowheader", { name: "专辑艺人" })).toBeNull();
  });

  it("“查看此发行”：关闭对话框并切换到该版本，焦点回到“对比”；第一个版本的链接不带 release", async () => {
    const { album, versions } = setup();
    const user = userEvent.setup();
    const { history } = renderApp({ path: `/albums/${album.id}` });
    await heading("Sample Symphonies");
    const dialog = await openDialog(user);
    await tableOf(dialog);
    expect(within(dialog).getAllByRole("link").map((link) => link.getAttribute("href"))).toEqual([`/albums/${album.id}?release=${versions[1].id}`, `/albums/${album.id}?release=${versions[2].id}`]);

    await user.click(within(dialog).getByRole("link", { name: "查看此发行（2005 Hi-Res）" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "对比发行" })).toBeNull());
    await waitFor(() => expect(new URLSearchParams(history.location.search).get("release")).toBe(versions[1].id));
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "对比发行" }));
    await waitFor(() => expect(screen.getByRole("link", { name: /^2005 Hi-Res/ }).getAttribute("aria-current")).toBe("page"));

    // 再从这个发行打开：基准换成它，回到第一个版本的链接不带 release。
    const again = await openDialog(user);
    await user.click(await within(again).findByRole("link", { name: "查看此发行（1998 Remastered）" }));
    await waitFor(() => expect(history.location.search).toBe(""));
    expect(screen.queryByRole("dialog", { name: "对比发行" })).toBeNull();
  });

  it("“关闭”关闭对话框，焦点回到“对比发行”；再打开仍是同一份内容", async () => {
    const { album } = setup();
    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await heading("Sample Symphonies");
    const dialog = await openDialog(user);
    await within(dialog).findByRole("table", { name: "各个发行的对比" });
    // 打开后焦点在对话框标题上（稳定的落点）。
    expect(document.activeElement).toBe(within(dialog).getByRole("heading", { level: 2, name: "对比发行" }));
    await user.click(within(dialog).getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "对比发行" })).toBeNull());
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "对比发行" }));
    const again = await openDialog(user);
    expect(await within(again).findByRole("table", { name: "各个发行的对比" })).toBeTruthy();
  });

  it("读取失败：显示错误（不显示请求 ID）和重试，重试后显示对比", async () => {
    const { catalog, album } = setup();
    // 500 不会被查询自动重试，错误立刻显示。
    catalog.comparisonFailure = jsonResponse(500, { error: { code: "internal_error", message: "服务器内部错误" }, request_id: "req-compare" });
    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await heading("Sample Symphonies");
    const dialog = await openDialog(user);
    const alert = await within(dialog).findByRole("alert");
    expect(alert.textContent).not.toContain("req-compare");
    catalog.comparisonFailure = null;
    await user.click(within(dialog).getByRole("button", { name: "重试" }));
    expect(await within(dialog).findByRole("table", { name: "各个发行的对比" })).toBeTruthy();
    expect(within(dialog).queryByRole("alert")).toBeNull();
  });

  it("打开时专辑只剩一个可见版本（刚被重新扫描）：如实说明，没有表格", async () => {
    const { catalog, album, versions } = setup();
    catalog.hiddenReleases.add(versions[1].id);
    catalog.hiddenReleases.add(versions[2].id);
    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await heading("Sample Symphonies");
    const dialog = await openDialog(user);
    expect(await within(dialog).findByText("目前只有一个发行")).toBeTruthy();
    expect(within(dialog).queryByRole("table")).toBeNull();
  });

  it("版本超过 100 个时说明只比较前 100 个", async () => {
    const api = installFakeApi();
    installFakeSession(api, { current: "curator" });
    installOverviewApi(api);
    const album = albumGroup(1, { title: "Many Versions", artist: "Collector", release_count: 120 });
    const catalog = installCatalogApi(api, { groups: [album] });
    catalog.groupDetails.set(album.id, groupDetailOf(album, releaseVersions(album, 100)));
    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await heading("Many Versions");
    const dialog = await openDialog(user);
    expect(await within(dialog).findByText("共 120 个发行，此处只比较前 100 个。")).toBeTruthy();
    expect(within(dialog).getAllByRole("columnheader")).toHaveLength(101);
  });
});

describe("版本对比：窄屏", () => {
  /** 390px 打开对比，返回堆叠的各项（顺序同发行）；releaseId 是正在查看的发行，省略时是第一个。 */
  async function openStack(album: ReturnType<typeof setup>["album"], releaseId?: string) {
    stubViewport(390);
    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}${releaseId === undefined ? "" : `?release=${releaseId}`}` });
    await heading("Sample Symphonies");
    const dialog = await openDialog(user);
    const stack = await within(dialog).findByRole("list", { name: "各个发行的对比" });
    return { user, dialog, items: Array.from(stack.children) as HTMLElement[] };
  }
  /** 一项里某个项名的值；没有写这一项时为 undefined。 */
  const tokenOf = (item: HTMLElement, label: string) => Array.from(item.querySelectorAll("[data-row]")).find((token) => token.textContent.startsWith(`${label}：`));

  it("只有编码不同：短写法带编码，看得出差在哪；读屏是完整写法", async () => {
    const { album, catalog, versions } = setup();
    for (const [index, version] of versions.entries()) {
      catalog.releases.set(version.id, releaseDetailOf(version, { media: mediaOf(version, () => ({ codec: index === 1 ? "alac" : "flac", bit_depth: 16, sample_rate: 44100 })) }));
    }
    const { items } = await openStack(album);
    const audio = items.map((item) => tokenOf(item, "音频"));
    expect(audio.map(shownOf)).toEqual(["16/44.1 FLAC", "16/44.1 ALAC", "16/44.1 FLAC"]);
    expect(audio.map(spokenOf)).toEqual(["音频：FLAC · 16 bit / 44.1 kHz", `音频：ALAC · 16 bit / 44.1 kHz${DIFFERS}`, "音频：FLAC · 16 bit / 44.1 kHz"]);
  });

  it("一个发行有多种格式：短写法带各自的曲目数；编码都相同时不写编码，只有一种格式时不写曲目数", async () => {
    const { album, catalog, versions } = setup();
    const hiRes = { codec: "flac", bit_depth: 24, sample_rate: 96000 };
    const cd = { codec: "flac", bit_depth: 16, sample_rate: 44100 };
    const [first, second, third] = versions;
    // 第一个发行 24/96 两首、16/44.1 一首；第二个 16/44.1 三首、24/96 一首；第三个全是 24/96。
    catalog.releases.set(first.id, releaseDetailOf(first, { media: mediaOf(first, (medium, track) => (medium === 1 && track === 1 ? cd : hiRes)) }));
    catalog.releases.set(second.id, releaseDetailOf(second, { media: mediaOf(second, (medium, track) => (medium === 1 && track === 1 ? hiRes : cd)) }));
    catalog.releases.set(third.id, releaseDetailOf(third, { media: mediaOf(third, () => hiRes) }));
    const { items } = await openStack(album);
    const audio = items.map((item) => tokenOf(item, "音频"));
    expect(audio.map(shownOf)).toEqual(["24/96（2 首）；16/44.1（1 首）", "16/44.1（3 首）；24/96（1 首）", "24/96"]);
    expect(spokenOf(audio[0])).toBe("音频：FLAC · 24 bit / 96 kHz（2 首）；FLAC · 16 bit / 44.1 kHz（1 首）");
  });

  it("默认发行只放书签图标：看得见的只有“正在查看”，“默认发行”给读屏与悬停提示", async () => {
    const { album } = setup({ defaultFirst: true });
    const { user, dialog, items } = await openStack(album);
    const [first] = items as [HTMLElement];
    expect(items.map((item) => item.querySelector("svg.lucide-bookmark") !== null)).toEqual([true, false, false]);
    expect(within(first).getAllByText("默认发行")).toHaveLength(1);
    expect(visibleOf(first)).toContain("正在查看");
    expect(visibleOf(first)).not.toContain("默认发行");
    // 悬停提示挂在对话框上，不在这一项里。
    expect(visibleOf(dialog)).not.toContain("默认发行");
    await user.hover(first.querySelector("svg.lucide-bookmark") as Element);
    await waitFor(() => expect(visibleOf(dialog)).toContain("默认发行"));
  });

  it("正在查看的发行有值、这一个没有：写“—”，读“没有记录”并说明不同", async () => {
    const { album, catalog, versions } = setup();
    catalog.releases.set(versions[1].id, releaseDetailOf(versions[1], { label: null }));
    const { items } = await openStack(album);
    const label = tokenOf(items[1] as HTMLElement, "厂牌");
    expect(shownOf(label)).toBe("—");
    expect(spokenOf(label)).toBe(`厂牌：没有记录${DIFFERS}`);
  });

  it("正在查看的发行没有值：它自己与同样没有的都不写，有值的标不同", async () => {
    const { album, catalog, versions } = setup();
    for (const version of [versions[1], versions[2]]) catalog.releases.set(version.id, releaseDetailOf(version, { label: null }));
    const { items } = await openStack(album, versions[1].id);
    expect(items.map((item) => spokenOf(tokenOf(item, "厂牌")))).toEqual([`厂牌：Sample Label${DIFFERS}`, "", ""]);
  });

  it.each([
    { tracks: 4, secondContent: "7:46 · 2 张碟 · 4 首 +1" },
    { tracks: 3, secondContent: "5:44 · 2 张碟 · 3 首" },
  ])("曲目数差相对正在查看的发行（另一发行 $tracks 首）：正负差可见，基准与零差不标；时长未知仍读出说明", async ({ tracks, secondContent }) => {
    const { album, catalog, versions } = setup();
    catalog.releases.set(versions[1].id, releaseDetailOf({ ...versions[1], track_count: tracks }));
    const { items } = await openStack(album);
    const content = items.map((item) => tokenOf(item, "时长与曲目"));
    expect(content.map(shownOf)).toEqual(["5:44 · 2 张碟 · 3 首", secondContent, "— · 2 首 −1"]);
    expect(spokenOf(content[2])).toBe(`时长与曲目：时长未知 · 2 首${DIFFERS}`);
  });

  it("视口窄于 640px：没有表格，逐个发行堆叠；正在查看的写“正在查看”，其余是短写法的“查看”，不同的值有读屏说明", async () => {
    stubViewport(390);
    const { album, versions } = setup({ defaultFirst: true });
    const user = userEvent.setup();
    const { history } = renderApp({ path: `/albums/${album.id}?release=${versions[1].id}` });
    await heading("Sample Symphonies");
    const dialog = await openDialog(user);
    const stack = await within(dialog).findByRole("list", { name: "各个发行的对比" });
    expect(within(dialog).queryByRole("table")).toBeNull();
    const items = Array.from(stack.children) as HTMLElement[];
    expect(items).toHaveLength(3);
    expect(items.map((item) => within(item).queryByText("正在查看") !== null)).toEqual([false, true, false]);
    expect(items.map((item) => within(item).queryByText("默认发行") !== null)).toEqual([true, false, false]);
    expect(items.map((item) => within(item).queryByRole("link")?.textContent ?? null)).toEqual(["查看", null, "查看"]);

    // 每项带项名；与正在查看的发行不同的另有说明，相同的（厂牌）与编号没有。
    const [first, second] = items;
    expect(spokenOf(first)).toContain(`音频：FLAC · 16 bit / 44.1 kHz${DIFFERS}`);
    expect(spokenOf(first)).toContain(`时长与曲目：5:44 · 2 张碟 · 3 首${DIFFERS}`);
    expect(spokenOf(first)).toContain("厂牌：Sample Label编号与条码：");
    expect(spokenOf(second)).not.toContain(DIFFERS);

    await user.click(within(dialog).getByRole("link", { name: "查看此发行（1998 Remastered）" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "对比发行" })).toBeNull());
    await waitFor(() => expect(history.location.search).toBe(""));
  });

  it("视口 640px 起是并排的表格", async () => {
    stubViewport(640);
    const { album } = setup();
    const user = userEvent.setup();
    renderApp({ path: `/albums/${album.id}` });
    await heading("Sample Symphonies");
    const dialog = await openDialog(user);
    expect(await tableOf(dialog)).toBeTruthy();
    expect(within(dialog).queryByRole("list", { name: "各个发行的对比" })).toBeNull();
  });
});
