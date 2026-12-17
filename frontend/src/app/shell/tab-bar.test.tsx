import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { installFakeApi, installFakeSession, installOverviewApi } from "../../test/fake-api";
import { conversationOf, installStewardApi, planOf, settingsOf } from "../../test/fake-steward";
import { jsonResponse, sampleResponse } from "../../test/http";
import { readyCatalogState } from "../../test/search-data";
import { renderApp } from "../../test/render-app";
import { songVersionsPage } from "../../test/song-data";
import { tabAt } from "./tab-bar";

describe("地址属于哪个标签", () => {
  it.each([
    ["/", "overview"],
    ["/albums", "albums"],
    ["/songs", "albums"],
    ["/albums/00000000-0000-4000-8000-000000000001", "albums"],
    ["/artists", "artists"],
    ["/artists/00000000-0000-4000-8000-000000000002", "artists"],
    ["/steward", "steward"],
    ["/steward/00000000-0000-4000-8000-000000000004", "steward"],
    ["/me", "me"],
    ["/me/liked", "me"],
    ["/me/playlists/00000000-0000-4000-8000-000000000003", "me"],
    ["/settings/account", "me"],
    ["/inbox", "me"],
    ["/search", null],
    // 前缀相同但不是子路径的地址不算。
    ["/albumsx", null],
    ["/meow", null],
  ] as const)("%s → %s", (pathname, tab) => {
    expect(tabAt(pathname)).toBe(tab);
  });
});

// jsdom 没有排版：用 matchMedia 替身表示窄屏，外壳据此渲染标签栏。
const originalMatchMedia = window.matchMedia;
let narrow = true;
beforeEach(() => {
  narrow = true;
  window.matchMedia = (query: string) => ({ ...originalMatchMedia(query), matches: narrow && query === "(max-width: 767px)" });
});
afterEach(() => {
  window.matchMedia = originalMatchMedia;
});

function setup(options: { artists?: boolean; steward?: "on" | "disabled" | "unconfigured" | "unconfigured-unread" | "active" } = {}) {
  const api = installFakeApi();
  // 已有会话：标签栏进入时仍是空白新对话，不转到最近的会话。
  if (options.steward !== undefined) {
    const unconfigured = options.steward === "unconfigured" || options.steward === "unconfigured-unread";
    const settings = settingsOf({ display_name: "小蓝", ...(unconfigured ? { endpoint: "", model: "" } : {}) });
    const conversation = conversationOf("00000000-0000-4000-8000-000000000005", { unread: options.steward === "unconfigured-unread" || options.steward === "active" });
    const awaiting = conversationOf("00000000-0000-4000-8000-000000000007");
    const conversations = options.steward === "active" ? [
      conversation,
      conversationOf("00000000-0000-4000-8000-000000000006", { status: "running" }),
      awaiting,
    ] : [conversation];
    const plans = options.steward !== "active" ? [] : [
      planOf("00000000-0000-4000-8000-000000000010", awaiting.id, [1, 2].map((index) => ({
        id: `00000000-0000-4000-8000-00000000002${index}`,
        call_id: `call-${index}`,
        tool: "correct_release",
        target: `合成专辑 ${index}`,
        changes: [{ field: "year", before: 1955, after: 1951 }],
        revertible: true,
      }))),
    ];
    installStewardApi(api, { settings, disabled: options.steward === "disabled", conversations, plans });
  }
  installFakeSession(api, { current: "curator" });
  installOverviewApi(api);
  api.on("GET", "/api/v1/tracks", () => jsonResponse(200, songVersionsPage()));
  api.on("GET", "/api/v1/catalog/status", () => jsonResponse(200, options.artists === false ? { ...readyCatalogState(), artists_state: "unavailable" } : readyCatalogState()));
  api.on("GET", "/api/v1/me/playlists", () => sampleResponse("playlists/list"));
  return api;
}

/** 窄屏的“主导航”是标签栏（侧栏在 jsdom 里也渲染，取标签栏所在的那个）。 */
function bar(): HTMLElement {
  const navs = screen.getAllByRole("navigation", { name: "主导航" });
  const found = navs.find((nav) => nav.querySelector("a[href='/me']") !== null);
  if (found === undefined) throw new Error("没有标签栏");
  return found;
}

describe("窄屏底部标签栏", () => {
  it("专辑与歌曲可在页头双向切换，歌曲页仍选中五格标签栏的专辑", async () => {
    setup({ steward: "on" });
    const { history } = renderApp({ path: "/albums" });
    const switcher = () => within(screen.getByRole("navigation", { name: "专辑与歌曲" }));
    await screen.findByRole("heading", { level: 1, name: "专辑" });
    expect(switcher().getByRole("link", { name: "专辑" }).getAttribute("aria-current")).toBe("page");
    await userEvent.click(switcher().getByRole("link", { name: "歌曲" }));
    await screen.findByRole("table", { name: "歌曲" });
    expect(history.location.pathname).toBe("/songs");
    expect(switcher().getByRole("link", { name: "歌曲" }).getAttribute("aria-current")).toBe("page");
    await waitFor(() => expect(within(bar()).getAllByRole("link").map((link) => link.textContent)).toEqual(["概览", "专辑", "艺人", "小蓝", "我的"]));
    expect(within(bar()).getAllByRole("link", { current: "page" }).map((link) => link.textContent)).toEqual(["专辑"]);
    await userEvent.click(switcher().getByRole("link", { name: "专辑" }));
    await screen.findByRole("heading", { level: 1, name: "专辑" });
    expect(history.location.pathname).toBe("/albums");
  });

  it("概览、专辑、艺人、我的四项，当前标签 aria-current=page；切换后随之变化", async () => {
    setup();
    const { history } = renderApp({ path: "/" });
    await screen.findByRole("heading", { level: 1, name: "概览" });
    await waitFor(() => expect(within(bar()).getAllByRole("link").map((link) => link.textContent)).toEqual(["概览", "专辑", "艺人", "我的"]));
    const links = () => within(bar()).getAllByRole("link");
    // 当前标签由 aria-current 表达，不只靠颜色。
    expect(links().filter((link) => link.getAttribute("aria-current") === "page").map((link) => link.textContent)).toEqual(["概览"]);
    await userEvent.click(within(bar()).getByRole("link", { name: "我的" }));
    await screen.findByRole("heading", { level: 1, name: "我的" });
    expect(history.location.pathname).toBe("/me");
    expect(links().filter((link) => link.getAttribute("aria-current") === "page").map((link) => link.textContent)).toEqual(["我的"]);
  });

  it.each([
    ["/settings/account", "账号", "我的"],
    ["/me/history", "播放历史", "我的"],
  ])("%s 归在“%s”所在的标签“%s”下", async (path, heading, tab) => {
    setup();
    renderApp({ path });
    await screen.findByRole("heading", { level: 1, name: heading });
    await waitFor(() => expect(within(bar()).getAllByRole("link").filter((link) => link.getAttribute("aria-current") === "page").map((link) => link.textContent)).toEqual([tab]));
  });

  it("后端没有艺人能力时没有“艺人”标签", async () => {
    setup({ artists: false });
    renderApp({ path: "/" });
    await screen.findByRole("heading", { level: 1, name: "概览" });
    await waitFor(() => expect(within(bar()).getAllByRole("link").map((link) => link.textContent)).toEqual(["概览", "专辑", "我的"]));
  });

  it("宽屏不渲染标签栏", async () => {
    narrow = false;
    setup();
    renderApp({ path: "/" });
    await screen.findByRole("heading", { level: 1, name: "概览" });
    expect(screen.getAllByRole("navigation", { name: "主导航" })).toHaveLength(1);
    expect(screen.getByRole("navigation", { name: "主导航" }).querySelector("a[href='/me']")).toBeNull();
  });
  it("宽屏通过侧栏进入歌曲，两个页面均无页头切换", async () => {
    narrow = false;
    setup();
    const { history } = renderApp({ path: "/albums" });
    await screen.findByRole("heading", { level: 1, name: "专辑" });
    expect(screen.queryByRole("navigation", { name: "专辑与歌曲" })).toBeNull();
    const sidebar = within(screen.getByRole("navigation", { name: "主导航" }));
    await userEvent.click(sidebar.getByRole("link", { name: "歌曲" }));
    await screen.findByRole("table", { name: "歌曲" });
    expect(history.location.pathname).toBe("/songs");
    expect(sidebar.getByRole("link", { name: "歌曲" }).getAttribute("aria-current")).toBe("page");
    expect(screen.queryByRole("navigation", { name: "专辑与歌曲" })).toBeNull();
  });
  it("读到管家设置时第五项是管家（显示起的名字），在艺人与我的之间，进空白的新对话", async () => {
    setup({ steward: "on" });
    const { history } = renderApp({ path: "/" });
    await screen.findByRole("heading", { level: 1, name: "概览" });
    await waitFor(() => expect(within(bar()).getAllByRole("link").map((link) => link.textContent)).toEqual(["概览", "专辑", "艺人", "小蓝", "我的"]));
    await userEvent.click(within(bar()).getByRole("link", { name: "小蓝" }));
    await waitFor(() => expect(history.location.pathname).toBe("/steward"));
    await waitFor(() => expect(within(bar()).getByRole("link", { name: "小蓝" }).getAttribute("aria-current")).toBe("page"));
    expect(await screen.findByRole("textbox", { name: "询问小蓝" })).toBeTruthy();
    expect(history.location.pathname).toBe("/steward");
  });

  it("还没接上模型时不占一格", async () => {
    const api = setup({ steward: "unconfigured" });
    renderApp({ path: "/" });
    await screen.findByRole("heading", { level: 1, name: "概览" });
    // 设置读到之后标签栏仍是四项。
    await waitFor(() => expect(api.requestsTo("GET", "/api/v1/me/steward/settings").length).toBeGreaterThan(0));
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(within(bar()).getAllByRole("link").map((link) => link.textContent)).toEqual(["概览", "专辑", "艺人", "我的"]);
  });

  it("没接上模型但有未读会话时仍有这一项", async () => {
    setup({ steward: "unconfigured-unread" });
    renderApp({ path: "/" });
    await screen.findByRole("heading", { level: 1, name: "概览" });
    await waitFor(() => expect(within(bar()).getAllByRole("link").map((link) => link.textContent)).toEqual(["概览", "专辑", "艺人", "小蓝", "我的"]));
    const link = within(bar()).getByRole("link", { name: "小蓝", description: "1 个对话有新回答" });
    expect(link.querySelector("span[data-variant='tabbar']")).toHaveProperty("textContent", "");
  });

  it("管家标签说明三种状态，待确认数字优先于未读圆点", async () => {
    setup({ steward: "active" });
    renderApp({ path: "/" });
    await screen.findByRole("heading", { name: "概览" });
    const link = await within(bar()).findByRole("link", { name: "小蓝", description: "正在回答；2 项修改等待你确认；1 个对话有新回答" });
    expect(link.querySelector("svg[data-variant='tabbar'] circle")).toBeTruthy();
    const badges = link.querySelectorAll("span[data-variant='tabbar']");
    expect(Array.from(badges, (badge) => badge.textContent)).toEqual(["2"]);
  });

  it("管理员关闭了成员使用管家时没有这一项", async () => {
    setup({ steward: "disabled" });
    renderApp({ path: "/" });
    await screen.findByRole("heading", { level: 1, name: "概览" });
    await waitFor(() => expect(within(bar()).getAllByRole("link").map((link) => link.textContent)).toEqual(["概览", "专辑", "艺人", "我的"]));
  });
});
