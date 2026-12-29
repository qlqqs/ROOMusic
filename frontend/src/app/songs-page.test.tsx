import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { SongPageDTO } from "../features/catalog/api/songs/decoders";
import { deferred } from "../test/deferred";
import { installFakeApi, installFakeSession } from "../test/fake-api";
import { jsonResponse } from "../test/http";
import { renderApp } from "../test/render-app";
import { songVersionsPage } from "../test/song-data";

const tracksPath = "/api/v1/tracks";
const songTable = () => screen.findByRole("table", { name: "歌曲" });
const lastRequest = (api: ReturnType<typeof installFakeApi>) =>
  new URL(api.requestsTo("GET", tracksPath).at(-1)?.path ?? "", "http://test").searchParams;

function setup(current: "curator" | "listener" = "listener") {
  const api = installFakeApi();
  installFakeSession(api, { current });
  api.on("GET", tracksPath, () => jsonResponse(200, songVersionsPage()));
  return api;
}

function songPage(page: number, total: number, items: SongPageDTO["items"] = []): Response {
  return jsonResponse(200, { items, pagination: { page, page_size: 50, total, total_relation: "eq", has_more: page * 50 < total } });
}

/** 命中超过 1,000 首：总数只是下界，实际有 1,060 首，末页是第 22 页。 */
function cappedSongPage(page: number, items: SongPageDTO["items"]): Response {
  return jsonResponse(200, { items: page <= 22 ? items : [], pagination: { page, page_size: 50, total: 1000, total_relation: "gte", has_more: page < 22 } });
}

describe("歌曲页", () => {
  it("加载后显示两行同名不同版本的歌曲、专辑版本链接和曲目数", async () => {
    const api = setup();
    const pending = deferred<Response>();
    api.on("GET", tracksPath, () => pending.promise);
    renderApp({ path: "/songs" });
    expect(await screen.findByText("正在加载歌曲…")).toBeTruthy();
    expect(screen.queryByRole("table", { name: "歌曲" })).toBeNull();
    pending.resolve(jsonResponse(200, songVersionsPage()));

    const table = within(await songTable());
    expect(table.getAllByRole("rowheader", { name: "First Light" })).toHaveLength(2);
    const version = table.getByText("2026 Remaster", { exact: true });
    const versionRow = version.closest("tr");
    if (versionRow === null) throw new Error("缺少重制版所在行");
    expect(within(versionRow).getByRole("link", { name: "Harbor at Dawn" }).getAttribute("href")).toBe(
      "/albums/00000000-0000-4000-8000-000000000005?release=00000000-0000-4000-8000-000000000004",
    );
    expect(screen.getByText("共 2 首歌曲")).toBeTruthy();
    expect(Object.fromEntries(lastRequest(api))).toEqual({ page: "1", page_size: "50" });
  });

  it("改排序保留当前筛选并回到第一页，按标题时省略 sort", async () => {
    const api = setup();
    const { items } = songVersionsPage();
    api.on("GET", tracksPath, ({ path }) => songPage(Number(new URL(path, "http://test").searchParams.get("page")), 51, items.slice(0, 1)));
    const { history } = renderApp({ path: "/songs?q=Light&page=2" });
    await songTable();
    await userEvent.click(screen.getByRole("button", { name: "排序：按标题" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "按艺人" }));
    await waitFor(() => expect(Object.fromEntries(lastRequest(api))).toEqual({ q: "Light", sort: "artist", page: "1", page_size: "50" }));
    expect(Object.fromEntries(new URLSearchParams(history.location.search))).toEqual({ q: "Light", sort: "artist" });

    await userEvent.click(screen.getByRole("button", { name: "排序：按艺人" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "按标题" }));
    await waitFor(() => expect(Object.fromEntries(new URLSearchParams(history.location.search))).toEqual({ q: "Light" }));
  });

  it("输入筛选词写进地址，保留排序并回到第一页", async () => {
    const api = setup();
    const { items } = songVersionsPage();
    api.on("GET", tracksPath, ({ path }) => {
      const query = new URL(path, "http://test").searchParams;
      return songPage(Number(query.get("page")), query.has("q") ? 1 : 51, items.slice(0, 1));
    });
    const { history } = renderApp({ path: "/songs?sort=added_at_desc&page=2" });
    await songTable();
    await userEvent.type(screen.getByRole("textbox", { name: "筛选歌曲" }), "Light{Enter}");
    expect(await screen.findByText("找到 1 首歌曲")).toBeTruthy();
    expect(Object.fromEntries(new URLSearchParams(history.location.search))).toEqual({ q: "Light", sort: "added_at_desc" });
    expect(Object.fromEntries(lastRequest(api))).toEqual({ q: "Light", sort: "added_at_desc", page: "1", page_size: "50" });
  });

  it("越界页码替换为末页并保留搜索条件", async () => {
    const api = setup();
    const { items } = songVersionsPage();
    api.on("GET", tracksPath, ({ path }) => {
      const page = Number(new URL(path, "http://test").searchParams.get("page"));
      return songPage(page, 51, page === 2 ? items.slice(0, 1) : []);
    });
    const { history } = renderApp({ path: "/songs?q=Light&sort=artist&page=99" });
    await songTable();
    expect(history.length).toBe(1);
    expect(Object.fromEntries(new URLSearchParams(history.location.search))).toEqual({ q: "Light", sort: "artist", page: "2" });
    expect(api.requestsTo("GET", tracksPath).map(({ path }) => new URL(path, "http://test").searchParams.get("page"))).toEqual(["99", "2"]);
    expect(screen.getByText("找到 51 首歌曲")).toBeTruthy();
  });

  it("筛选命中超过 1,000 首：数量写成下界，按有没有下一页翻页，不受下界推算的 20 页限制", async () => {
    const api = setup();
    const items = songVersionsPage().items.slice(0, 1);
    api.on("GET", tracksPath, ({ path }) => cappedSongPage(Number(new URL(path, "http://test").searchParams.get("page")), items));
    const { history } = renderApp({ path: "/songs?q=Light&page=20" });
    await songTable();
    expect(screen.getByText("找到 1,000+ 首歌曲")).toBeTruthy();
    const nav = () => within(screen.getByRole("navigation", { name: "歌曲分页" }));
    expect(nav().queryByText(/第 \d+ \/ \d+ 页/)).toBeNull();
    for (const page of ["21", "22"]) {
      await userEvent.click(nav().getByRole("link", { name: "下一页" }));
      await waitFor(() => expect(nav().getByText(`第 ${page} 页`).parentElement?.getAttribute("aria-current")).toBe("page"));
      expect(Object.fromEntries(new URLSearchParams(history.location.search))).toEqual({ q: "Light", page });
    }
    await waitFor(() => expect(nav().queryByRole("link", { name: "下一页" })).toBeNull());
    expect(await songTable()).toBeTruthy();
  });

  it("筛选命中超过 1,000 首时越过末页：地址不改，提示此页没有结果，并能回到第一页", async () => {
    const api = setup();
    const items = songVersionsPage().items.slice(0, 1);
    api.on("GET", tracksPath, ({ path }) => cappedSongPage(Number(new URL(path, "http://test").searchParams.get("page")), items));
    const { history } = renderApp({ path: "/songs?q=Light&sort=artist&page=99" });
    expect(await screen.findByText(/此页没有结果/)).toBeTruthy();
    expect(screen.queryByRole("table", { name: "歌曲" })).toBeNull();
    expect(screen.queryByText("没有符合条件的歌曲")).toBeNull();
    expect(Object.fromEntries(new URLSearchParams(history.location.search))).toEqual({ q: "Light", sort: "artist", page: "99" });
    await userEvent.click(screen.getByRole("link", { name: "返回第一页" }));
    await songTable();
    expect(Object.fromEntries(new URLSearchParams(history.location.search))).toEqual({ q: "Light", sort: "artist" });
    expect(api.requestsTo("GET", tracksPath).map(({ path }) => new URL(path, "http://test").searchParams.get("page"))).toEqual(["99", "1"]);
  });

  it.each(["curator", "listener"] as const)("空曲库按 %s 的角色提供操作", async (current) => {
    const api = setup(current);
    api.on("GET", tracksPath, () => songPage(1, 0));
    renderApp({ path: "/songs" });
    expect(await screen.findByText("曲库中还没有歌曲")).toBeTruthy();
    expect(screen.getByText("共 0 首歌曲")).toBeTruthy();
    const add = screen.queryByRole("link", { name: "添加音乐目录" });
    expect(add?.getAttribute("href")).toBe(current === "curator" ? "/settings/library" : undefined);
  });

  it("筛选无结果时可以清除筛选并保留排序", async () => {
    const api = setup();
    api.on("GET", `${tracksPath}?q=Missing&sort=artist&page=1&page_size=50`, () => songPage(1, 0));
    const { history } = renderApp({ path: "/songs?q=Missing&sort=artist" });
    expect(await screen.findByText("没有符合条件的歌曲")).toBeTruthy();
    expect(screen.getByText("找到 0 首歌曲")).toBeTruthy();
    const clear = screen.getByRole("link", { name: "清除筛选" });
    expect(clear.getAttribute("href")).toBe("/songs?sort=artist");
    await userEvent.click(clear);
    await songTable();
    expect(history.location.search).toBe("?sort=artist");
  });

  it("列表读取失败后可重试并恢复表格", async () => {
    const api = setup();
    api.on("GET", tracksPath, () => jsonResponse(500, { error: { code: "internal_error", message: "读取失败" }, request_id: "song-list-error" }));
    renderApp({ path: "/songs" });
    const results = within(await screen.findByRole("region", { name: "全部歌曲" }));
    const alert = await results.findByRole("alert");
    expect(results.queryByText("曲库中还没有歌曲")).toBeNull();
    api.on("GET", tracksPath, () => jsonResponse(200, songVersionsPage()));
    await userEvent.click(within(alert).getByRole("button", { name: "重试" }));
    await songTable();
    expect(results.queryByRole("alert")).toBeNull();
    expect(api.requestsTo("GET", tracksPath)).toHaveLength(2);
  });
});
