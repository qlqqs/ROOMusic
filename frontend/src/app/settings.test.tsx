import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { renderApp } from "../test/render-app";

const scanId = "00000000-0000-4000-8000-000000000001";
// 重复键会被路由合并为数组，不在保证范围内。
const legacyAddresses = [
  ["/library?scan_page=2&extra=a%20b#history", "/settings/library?scan_page=2&extra=a%20b#history"],
  [`/library/scans/${scanId}?tab=report&extra=a%2Fb#report`, `/settings/library/scans/${scanId}?tab=report&extra=a%2Fb#report`],
  ["/members?tab=1&extra=a%20b#listener", "/settings/members?tab=1&extra=a%20b#listener"],
  [`/operations?page=2&release=${scanId}&group=${scanId}&artist=${scanId}&extra=a%2Fb#records`, `/settings/operations?page=2&release=${scanId}&group=${scanId}&artist=${scanId}&extra=a%2Fb#records`],
  ["/system/backups?tab=files&extra=a%20b#files", "/settings/backups?tab=files&extra=a%20b#files"],
] as const;

const managementPaths = ["/settings/library", `/settings/library/scans/${scanId}`, "/settings/plugins", "/settings/members", "/settings/background", "/settings/library?tab=sources", "/settings/library?tab=records", "/settings/operations", "/settings/backups", "/settings/network", "/settings/clients", "/settings/insights"];
const managementApis = ["/api/v1/users", "/api/v1/library-roots", "/api/v1/library-root-operations", "/api/v1/scans", "/api/v1/scans/active", `/api/v1/scans/${scanId}`, `/api/v1/scans/${scanId}/report`, "/api/v1/operations", "/api/v1/system/version", "/api/v1/system/backups", "/api/v1/admin/plugins", "/api/v1/admin/curation/settings", "/api/v1/admin/curation/progress", "/api/v1/admin/curation/sources", "/api/v1/admin/curation/batches", "/api/v1/admin/curation/suppressions", "/api/v1/admin/insights", "/api/v1/admin/network/proxy", "/api/v1/admin/subsonic"];

function setup(current: string | null = "curator") {
  const api = installFakeApi();
  installFakeSession(api, { current });
  return api;
}

const accountHeading = () => screen.findByRole("heading", { level: 1, name: "账号" });

/** 路由可规范化查询编码，但路径、hash 与单值参数顺序不能改变。 */
function expectAddress(actual: string, expected: string) {
  const actualUrl = new URL(actual, "http://localhost");
  const expectedUrl = new URL(expected, "http://localhost");
  expect(actualUrl.pathname).toBe(expectedUrl.pathname);
  expect(actualUrl.hash).toBe(expectedUrl.hash);
  expect(Array.from(actualUrl.searchParams.entries())).toEqual(Array.from(expectedUrl.searchParams.entries()));
}

describe("设置页与权限", () => {
  it("管理员看到完整的设置导航，账号展示用户名、角色与修改密码", async () => {
    setup();
    renderApp({ path: "/settings/account" });
    await accountHeading();
    const links = within(screen.getByRole("navigation", { name: "设置" })).getAllByRole("link");
    expect(links.map((link) => [link.textContent, link.getAttribute("href")])).toEqual([
      ["账号", "/settings/account"], ["播放", "/settings/playback"], ["Agent", "/settings/agent"], ["关于", "/settings/about"], ["曲库", "/settings/library"], ["后台处理", "/settings/background"], ["插件", "/settings/plugins"], ["成员", "/settings/members"], ["局域网设备", "/settings/devices"], ["网络", "/settings/network"], ["第三方客户端", "/settings/clients"], ["操作记录", "/settings/operations"], ["备份", "/settings/backups"], ["匿名统计", "/settings/insights"],
    ]);
    expect(links[0]?.getAttribute("aria-current")).toBe("page");
    const main = within(screen.getByRole("main"));
    expect(main.getByText("curator")).toBeTruthy();
    expect(main.getByText("管理员")).toBeTruthy();
    expect(main.getByRole("button", { name: "修改密码" })).toBeTruthy();
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(document.title).toBe("账号 · ROOMusic");
    const nav = within(screen.getByRole("navigation", { name: "主导航" }));
    for (const name of ["曲库", "成员", "操作记录", "备份"]) expect(nav.queryByRole("link", { name })).toBeNull();
    expect(nav.queryByText("系统")).toBeNull();
    for (const name of ["待处理"]) expect(await nav.findByRole("link", { name })).toBeTruthy();
  });

  it("成员只看到账号、播放、Agent 与关于栏，仍能修改自己的密码，不请求管理接口", async () => {
    const api = setup("listener");
    renderApp({ path: "/settings/account" });
    await accountHeading();
    const nav = within(screen.getByRole("navigation", { name: "设置" }));
    expect(nav.getAllByRole("link").map((link) => link.textContent)).toEqual(["账号", "播放", "Agent", "关于"]);
    expect(within(screen.getByRole("main")).getByText("listener")).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "修改密码" }));
    expect(await screen.findByRole("dialog", { name: "修改密码" })).toBeTruthy();
    for (const path of managementApis) expect(api.requestsTo("GET", path)).toHaveLength(0);
  });

  it.each(managementPaths)("成员直接访问 %s 被拦截，所有管理接口均未发请求", async (path) => {
    const api = setup("listener");
    renderApp({ path });
    expect(await screen.findByRole("heading", { level: 1, name: "需要管理员权限" })).toBeTruthy();
    expect(within(screen.getByRole("navigation", { name: "设置" })).getAllByRole("link").map((link) => link.textContent)).toEqual(["账号", "播放", "Agent", "关于"]);
    for (const apiPath of managementApis) expect(api.requestsTo("GET", apiPath)).toHaveLength(0);
  });

  it("成员直接访问待处理页被拦截，不读取汇总接口", async () => {
    const api = setup("listener");
    renderApp({ path: "/inbox" });
    expect(await screen.findByRole("heading", { level: 1, name: "需要管理员权限" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "待处理" })).toBeNull();
    expect(api.requestsTo("GET", "/api/v1/admin/inbox")).toHaveLength(0);
  });

  it.each([
    { viewer: "curator", albums: 0, heading: "曲库", path: "/settings/library" },
    { viewer: "curator", albums: 12, heading: "账号", path: "/settings/account" },
    { viewer: "listener", albums: 0, heading: "账号", path: "/settings/account" },
  ])("/settings 进入 $heading 并替换历史项（$viewer，$albums 张专辑）", async ({ viewer, albums, heading, path }) => {
    const api = setup(viewer);
    installOverviewApi(api, { albums });
    const { history } = renderApp({ path: "/settings" });
    await screen.findByRole("heading", { level: 1, name: heading });
    expect(history.location.pathname).toBe(path);
    expect(history.length).toBe(1);
  });

  it("管理员读取专辑统计失败时进入账号栏", async () => {
    const api = setup();
    const { history } = renderApp({ path: "/settings" });
    await accountHeading();
    expect(api.requestsTo("GET", "/api/v1/catalog/stats")).not.toHaveLength(0);
    expect(history.location.pathname).toBe("/settings/account");
    expect(history.length).toBe(1);
  });
});

describe("窄屏的胶囊标签行", () => {
  /** 标签行（设置导航里的第二个子元素）；jsdom 没有布局，宽度与滚动位置由测试给出。 */
  function tabsRow(): HTMLElement {
    const row = screen.getByRole("navigation", { name: "设置" }).children[1];
    if (!(row instanceof HTMLElement)) throw new Error("缺少标签行");
    return row;
  }
  function layout(row: HTMLElement, sizes: { scrollWidth: number; clientWidth: number; scrollLeft: number }) {
    for (const [key, value] of Object.entries(sizes)) Object.defineProperty(row, key, { configurable: true, value });
  }

  it("按滚动位置标出哪一端还有被遮住的标签（样式据此渐隐），不溢出时两端都不标", async () => {
    setup();
    renderApp({ path: "/settings/account" });
    await accountHeading();
    const row = tabsRow();
    expect(row.hasAttribute("data-fade-start")).toBe(false);
    expect(row.hasAttribute("data-fade-end")).toBe(false);
    const scrollTo = (left: number) => {
      layout(row, { scrollWidth: 600, clientWidth: 300, scrollLeft: left });
      act(() => { row.dispatchEvent(new Event("scroll")); });
    };
    scrollTo(0);
    expect(row.hasAttribute("data-fade-start")).toBe(false);
    expect(row.hasAttribute("data-fade-end")).toBe(true);
    scrollTo(150);
    expect(row.hasAttribute("data-fade-start")).toBe(true);
    expect(row.hasAttribute("data-fade-end")).toBe(true);
    scrollTo(300);
    expect(row.hasAttribute("data-fade-start")).toBe(true);
    expect(row.hasAttribute("data-fade-end")).toBe(false);
  });

  it("换栏目时只在标签行里横向滚动，把当前标签放到中间", async () => {
    setup();
    renderApp({ path: "/settings/account" });
    await accountHeading();
    const row = tabsRow();
    layout(row, { scrollWidth: 600, clientWidth: 300, scrollLeft: 0 });
    const scroll = vi.fn();
    row.scrollTo = scroll as typeof row.scrollTo;
    const nav = screen.getByRole("navigation", { name: "设置" });
    const backups = within(nav).getByRole("link", { name: "备份" });
    Object.defineProperty(backups, "offsetWidth", { configurable: true, value: 60 });
    backups.getBoundingClientRect = () => ({ left: 500, right: 560, top: 0, bottom: 30, width: 60, height: 30, x: 500, y: 0, toJSON: () => ({}) });
    await userEvent.click(backups);
    await screen.findByRole("heading", { level: 1, name: "备份" });
    // 标签左端 500，行宽 300：(500 - (300 - 60) / 2) = 380，超过可滚的 300，取 300。
    await waitFor(() => expect(scroll).toHaveBeenCalledWith({ left: 300 }));
  });
});

describe("旧书签迁移", () => {
  it.each(legacyAddresses)("%s 保留查询参数顺序和 hash，替换旧历史项", async (oldAddress, newAddress) => {
    // 成员也要先迁移地址再做权限检查，避免页面自身的分页修正干扰路由合同。
    setup("listener");
    const { history } = renderApp({ path: "/settings/account" });
    await accountHeading();
    await act(async () => { history.push(oldAddress); });
    await screen.findByRole("heading", { level: 1, name: "需要管理员权限" });
    await waitFor(() => expectAddress(history.location.href, newAddress));
    expect(history.length).toBe(2);
    await act(async () => { history.back(); });
    await accountHeading();
    expect(history.location.href).toBe("/settings/account");
    await act(async () => { history.forward(); });
    await screen.findByRole("heading", { level: 1, name: "需要管理员权限" });
    expectAddress(history.location.href, newAddress);
    expect(history.length).toBe(2);
  });

  it.each(legacyAddresses)("匿名访问 %s：登录页记住新地址，登录后仍保留查询串和 hash", async (oldAddress, newAddress) => {
    const api = setup(null);
    const { history } = renderApp({ path: oldAddress });
    await screen.findByRole("heading", { level: 1, name: "登录" });
    expect(history.location.pathname).toBe("/login");
    const redirect = new URLSearchParams(history.location.search).get("redirect");
    expect(redirect).not.toBeNull();
    expectAddress(redirect ?? "", newAddress);
    for (const path of managementApis) expect(api.requestsTo("GET", path)).toHaveLength(0);
    await userEvent.type(screen.getByLabelText("用户名"), "listener");
    await userEvent.type(screen.getByLabelText("密码"), "listener-password");
    await userEvent.click(screen.getByRole("button", { name: "登录" }));
    await screen.findByRole("heading", { level: 1, name: "需要管理员权限" });
    expectAddress(history.location.href, newAddress);
    for (const path of managementApis) expect(api.requestsTo("GET", path)).toHaveLength(0);
  });
});
