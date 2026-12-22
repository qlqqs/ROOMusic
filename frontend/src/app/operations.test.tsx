import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { decodeOperationGroupPage, decodeOperationPage, type OperationGroupDTO } from "../features/governance/api/decoders";
import { sampleBody } from "../test/api-samples";
import { artistEditOperations, artistMediaOperations } from "../test/artist-media-operations";
import { albumGroup } from "../test/catalog-data";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { installCatalogApi } from "../test/fake-catalog";
import { installCurationApi } from "../test/fake-curation";
import { installGovernanceApi } from "../test/fake-governance";
import { respondToCorrect, respondToGroupChange, respondToRevert, seedAutoOperation, type GovernanceData } from "../test/governance-data";
import { jsonResponse } from "../test/http";
import { albumMoreButton } from "../test/album-actions";
import { renderApp } from "../test/render-app";

// A（1998）、B（1990）、C（2005）三张单版本专辑。
const albumA = () => albumGroup(1, { title: "Sample Symphonies", album_artist: "Sample Orchestra", artist: "Sample Orchestra", year: 1998, artwork: true });
const albumB = () => albumGroup(2, { title: "Beta Quartets", artist: "Beta Quartet", year: 1990, artwork: true });
const albumC = () => albumGroup(3, { title: "Gamma Sonatas", artist: "Gamma Duo", year: 2005 });
const releaseOf = (group: ReturnType<typeof albumA>) => group.representative.id;

function setup(options: { role?: "admin" | "user" } = {}) {
  const api = installFakeApi();
  installFakeSession(api, { current: options.role === "user" ? "listener" : "curator" });
  installOverviewApi(api);
  const catalog = installCatalogApi(api, { groups: [albumA(), albumB(), albumC()] });
  const governance = installGovernanceApi(api, catalog);
  return { api, catalog, governance };
}

// 种子操作直接走替身的接口函数：幂等键只需要互不相同。
let keyCounter = 0;
const nextKey = () => `10000000-0000-4000-8000-${String((keyCounter += 1)).padStart(12, "0")}`;

function correct(governance: GovernanceData, releaseId: string, revision: number, field: "title" | "genre" | "label", value: string) {
  const result = respondToCorrect(governance, releaseId, nextKey(), { expected_revision: revision, changes: { [field]: { mode: "set", value } } });
  if (result.status !== 200) throw new Error(`种子修正失败：${JSON.stringify(result.body)}`);
}

function join(governance: GovernanceData, releaseId: string, revision: number, groupId: string) {
  const result = respondToGroupChange(governance, releaseId, nextKey(), { expected_revision: revision, action: "join", group_id: groupId });
  if (result.status !== 200) throw new Error(`种子归组失败：${JSON.stringify(result.body)}`);
}

function revertFirst(governance: GovernanceData, operationIndex: number) {
  const operation = governance.operations[operationIndex];
  if (operation === undefined) throw new Error("没有这条种子操作");
  const result = respondToRevert(governance, operation.id, nextKey());
  if (result.status !== 200) throw new Error(`种子撤销失败：${JSON.stringify(result.body)}`);
}

const heading = (name: string) => screen.findByRole("heading", { level: 1, name });
/** “修改记录”折叠面板的标题行。 */
const historySummary = () => screen.getByText("修改记录", { selector: "summary span" });
const operationItems = (ledger: HTMLElement) => Array.from(ledger.querySelectorAll<HTMLLIElement>(":scope > section > ul > li"));
afterEach(() => vi.useRealTimers());

const revertPath = (operationId: string) => `/api/v1/operations/${operationId}/revert`;

/** 种子：A 改标题（op0）、A 归入 B（op1）、撤销 op1（op2）；C 改流派（op3，现在唯一可以撤销的）。 */
function seedMixed(governance: GovernanceData) {
  correct(governance, releaseOf(albumA()), 1, "title", "Sample Symphonies (corrected)");
  join(governance, releaseOf(albumA()), 2, albumB().id);
  revertFirst(governance, 1);
  correct(governance, releaseOf(albumC()), 1, "genre", "Sonata");
}

describe("操作记录页：入口与权限", () => {
  it("管理员在设置分栏看到“操作记录”，点进去是操作记录页", async () => {
    setup();
    const user = userEvent.setup();
    const { history } = renderApp({ path: "/settings/account" });
    const nav = await screen.findByRole("navigation", { name: "设置" });
    await user.click(within(nav).getByRole("link", { name: "操作记录" }));
    expect(await heading("操作记录")).toBeTruthy();
    expect(history.location.pathname).toBe("/settings/operations");
    expect(within(nav).getByRole("link", { name: "操作记录" }).getAttribute("aria-current")).toBe("page");
  });

  it("成员直接访问：显示“需要管理员权限”，不请求操作记录接口，导航里也没有这一项", async () => {
    const { api } = setup({ role: "user" });
    renderApp({ path: "/settings/operations" });
    expect(await heading("需要管理员权限")).toBeTruthy();
    expect(within(screen.getByRole("navigation", { name: "主导航" })).queryByRole("link", { name: "操作记录" })).toBeNull();
    expect(api.requestsTo("GET", "/api/v1/operations")).toHaveLength(0);
  });
});

describe("操作记录页：列表", () => {
  it("没有记录时说明记录什么时候出现，没有记录列表与分页", async () => {
    setup();
    renderApp({ path: "/settings/operations" });
    expect(await screen.findByText("还没有操作记录")).toBeTruthy();
    expect(screen.getByText("修改发行信息、调整归组或自动整理后，记录会显示在这里。")).toBeTruthy();
    expect(screen.queryByRole("group", { name: "操作记录" })).toBeNull();
    expect(screen.queryByRole("navigation", { name: "操作记录分页" })).toBeNull();
  });

  it("最新的在前，写明时间、操作者、专辑与改动；只有可以撤销的记录有“撤销”，其余在同一位置写出原因", async () => {
    const { governance } = setup();
    seedMixed(governance);
    renderApp({ path: "/settings/operations" });
    const list = await screen.findByRole("group", { name: "操作记录" });
    const rows = operationItems(list);
    expect(rows).toHaveLength(3);

    // 最新的在前：C 的流派修改（可撤销）、归组及其撤销说明、A 的标题修改（之后又有修改）。
    const [genre, joined, title] = rows;
    if (genre === undefined || joined === undefined || title === undefined) throw new Error("缺少操作记录");
    expect(within(genre).getByText("修改发行信息")).toBeTruthy();
    expect(within(genre).getByText("curator")).toBeTruthy();
    expect(within(genre).getByText(/^\d{2}:\d{2}$/, { selector: "time" }).getAttribute("datetime")).toBe(governance.operations[3]?.createdAt);
    expect(within(genre).getByRole("link", { name: "Gamma Sonatas" }).getAttribute("href")).toBe(`/albums/${albumC().id}?release=${releaseOf(albumC())}`);
    expect(within(genre).getByText(/^流派：/)).toBeTruthy();
    expect(within(genre).getByRole("button", { name: /^撤销/ })).toBeTruthy();

    expect(within(joined).getByText("调整归组")).toBeTruthy();
    expect(within(joined).getByText(/^\d{2}:\d{2} curator 撤销了这次修改$/)).toBeTruthy();
    expect(within(list).queryByText("撤销归组调整")).toBeNull();
    expect(within(joined).queryByText("已撤销")).toBeNull();
    expect(within(joined).getByText("从《Sample Symphonies (corrected)》移到《Beta Quartets》")).toBeTruthy();
    expect(within(title).getByText("标题：Sample Symphonies → Sample Symphonies (corrected)")).toBeTruthy();
    expect(within(title).getAllByText("之后已有修改")).not.toHaveLength(0);

    // 整个列表只有一个“撤销”按钮，它的可访问名称带上时间与类型，读屏的按钮列表里能分辨。
    expect(screen.getAllByRole("button", { name: /^撤销/ })).toHaveLength(1);
    expect(within(genre).getByRole("button", { name: /^撤销（\d{4}-\d{2}-\d{2} \d{2}:\d{2} 的修改发行信息）$/ })).toBeTruthy();
  });

  it("来源圆标的读屏名区分管家确认、直接执行和 MCP", async () => {
    const { governance } = setup();
    seedMixed(governance);
    const [title, joined, , genre] = governance.operations;
    if (title === undefined || joined === undefined || genre === undefined) throw new Error("种子操作不全");
    genre.origin = { source: "chat", plan_id: "00000000-0000-4000-8000-0000000000c1", mode: "assistant" };
    joined.origin = { source: "chat", plan_id: null, mode: "operator" };
    title.origin = { source: "mcp" };
    renderApp({ path: "/settings/operations" });
    const list = await screen.findByRole("group", { name: "操作记录" });
    const [genreRow, joinedRow, titleRow] = operationItems(list);
    if (genreRow === undefined || joinedRow === undefined || titleRow === undefined) throw new Error("缺少操作记录");
    expect(within(genreRow).getByRole("img", { name: "管家（确认）" })).toBeTruthy();
    expect(within(joinedRow).getByRole("img", { name: "管家（直接执行）" })).toBeTruthy();
    expect(within(titleRow).getByRole("img", { name: "MCP" })).toBeTruthy();
  });

  it("审查批准后自动执行的操作标“管家（审查通过）”；审查转给用户、由用户确认的仍是“管家（确认）”（M6 C7）", async () => {
    const { governance } = setup();
    seedMixed(governance);
    const [, joined, , genre] = governance.operations;
    if (joined === undefined || genre === undefined) throw new Error("种子操作不全");
    const plan = "00000000-0000-4000-8000-0000000000c1";
    const review = "00000000-0000-4000-8000-0000000000e1";
    genre.origin = { source: "chat", plan_id: plan, mode: "steward", review_id: review, review_decision: "approved" };
    joined.origin = { source: "chat", plan_id: plan, mode: "steward", review_id: review, review_decision: "needs_human_confirmation" };
    renderApp({ path: "/settings/operations" });
    const list = await screen.findByRole("group", { name: "操作记录" });
    const [genreRow, joinedRow] = operationItems(list);
    if (genreRow === undefined || joinedRow === undefined) throw new Error("缺少操作记录");
    expect(within(genreRow).getByRole("img", { name: "管家（审查通过）" })).toBeTruthy();
    expect(within(joinedRow).getByRole("img", { name: "管家（确认）" })).toBeTruthy();
  });

  it("按本地日历日分组，同日的记录在一起，人工来源有读屏名", async () => {
    vi.setSystemTime(new Date(2026, 0, 3, 12));
    const { governance } = setup();
    const dates = [1, 2, 3, 3];
    for (const [index, day] of dates.entries()) {
      correct(governance, releaseOf(albumC()), index + 1, "label", `Label ${index + 1}`);
      const operation = governance.operations[index];
      if (operation === undefined) throw new Error("缺少种子操作");
      operation.createdAt = new Date(2026, 0, day, 9, index).toISOString();
    }
    renderApp({ path: "/settings/operations" });

    const ledger = within(await screen.findByRole("group", { name: "操作记录" }));
    const days = ledger.getAllByRole("heading", { level: 3 });
    expect(days.map((heading) => [heading.textContent, heading.nextElementSibling?.children.length])).toEqual([
      ["今天2026-01-03", 2],
      ["昨天2026-01-02", 1],
      ["2026-01-01", 1],
    ]);
    expect(ledger.getAllByRole("img", { name: "人工修改" })).toHaveLength(4);
  });

  it("改动超过两行时可展开并收起", async () => {
    const { governance } = setup();
    const releaseId = releaseOf(albumC());
    const result = respondToCorrect(governance, releaseId, nextKey(), {
      expected_revision: 1,
      changes: {
        title: { mode: "set", value: "Updated Sonatas" },
        genre: { mode: "set", value: "Sonata" },
        label: { mode: "set", value: "New Label" },
      },
    });
    expect(result.status).toBe(200);
    const user = userEvent.setup();
    renderApp({ path: "/settings/operations" });

    const ledger = await screen.findByRole("group", { name: "操作记录" });
    const [item] = operationItems(ledger);
    if (item === undefined) throw new Error("缺少修改记录");
    const row = within(item);
    const more = row.getByRole("button", { name: "还有 1 项" });
    expect(more.getAttribute("aria-expanded")).toBe("false");
    expect(row.getAllByText(/^(标题|流派|厂牌)：/)).toHaveLength(2);

    await user.click(more);
    const collapse = row.getByRole("button", { name: "收起" });
    expect(collapse.getAttribute("aria-expanded")).toBe("true");
    for (const change of [/^标题：.*Updated Sonatas$/, /^流派：.*Sonata$/, /^厂牌：.*New Label$/]) {
      expect(row.getByText(change)).toBeTruthy();
    }

    await user.click(collapse);
    expect(row.getByRole("button", { name: "还有 1 项" }).getAttribute("aria-expanded")).toBe("false");
    expect(row.getAllByText(/^(标题|流派|厂牌)：/)).toHaveLength(2);
  });

  it("来源分段写入 source=curation，选全部清掉来源、提供方与批次并保留对象筛选", async () => {
    setup();
    const target = { release: releaseOf(albumC()), group: albumC().id, artist: nextKey() };
    const filtered = { ...target, source: "curation", provider: "musicbrainz", batch: nextKey() };
    const user = userEvent.setup();
    const { history } = renderApp({ path: `/settings/operations?${new URLSearchParams(filtered)}` });

    const filter = within(await screen.findByRole("navigation", { name: "按来源筛选" }));
    expect(filter.getByRole("link", { name: "自动整理" }).getAttribute("aria-current")).toBe("page");
    await user.click(filter.getByRole("link", { name: "全部" }));
    await waitFor(() => expect(Object.fromEntries(new URLSearchParams(history.location.search))).toEqual(target));
    expect(filter.getByRole("link", { name: "全部" }).getAttribute("aria-current")).toBe("page");

    const curation = filter.getByRole("link", { name: "自动整理" });
    const url = new URL(curation.getAttribute("href") ?? "", "http://localhost");
    expect(Object.fromEntries(url.searchParams)).toEqual({ ...target, source: "curation" });
    await user.click(curation);
    await waitFor(() => expect(Object.fromEntries(new URLSearchParams(history.location.search))).toEqual({ ...target, source: "curation" }));
  });

  it("每页 20 条：请求带页码与页大小，分页导航写明页数，下一页进入第 2 页", async () => {
    const { api, governance } = setup();
    for (let revision = 1; revision <= 25; revision += 1) correct(governance, releaseOf(albumC()), revision, "label", `Label ${revision}`);
    const user = userEvent.setup();
    const { history } = renderApp({ path: "/settings/operations" });
    const list = await screen.findByRole("group", { name: "操作记录" });
    expect(operationItems(list)).toHaveLength(20);
    expect(screen.getByText("共 25 条记录")).toBeTruthy();
    expect(api.requestsTo("GET", "/api/v1/operations")[0]?.path).toContain("page=1&page_size=20");

    const pagination = screen.getByRole("navigation", { name: "操作记录分页" });
    expect(within(pagination).getByText("第 1 / 2 页")).toBeTruthy();
    await user.click(within(pagination).getByRole("link", { name: "下一页" }));
    await waitFor(() => expect(history.location.search).toBe("?page=2"));
    await waitFor(() => expect(operationItems(screen.getByRole("group", { name: "操作记录" }))).toHaveLength(5));
    expect(within(screen.getByRole("navigation", { name: "操作记录分页" })).getByText("第 2 / 2 页")).toBeTruthy();
  });

  it("页码超出末页时地址改到末页（替换历史），不显示越界的空页", async () => {
    const { governance } = setup();
    for (let revision = 1; revision <= 25; revision += 1) correct(governance, releaseOf(albumC()), revision, "label", `Label ${revision}`);
    const { history } = renderApp({ path: "/settings/operations?page=9" });
    await waitFor(() => expect(history.location.search).toBe("?page=2"));
    expect(await screen.findByRole("group", { name: "操作记录" })).toBeTruthy();
    expect(within(screen.getByRole("navigation", { name: "操作记录分页" })).getByText("第 2 / 2 页")).toBeTruthy();
  });

  it("按版本筛选：说明在看哪张专辑的记录，只列这个版本的，“查看全部记录”回到全部", async () => {
    const { api, governance } = setup();
    seedMixed(governance);
    const user = userEvent.setup();
    const { history } = renderApp({ path: `/settings/operations?release=${releaseOf(albumC())}` });
    expect(await screen.findByText("只显示《Gamma Sonatas》的记录。")).toBeTruthy();
    const list = await screen.findByRole("group", { name: "操作记录" });
    expect(operationItems(list)).toHaveLength(1);
    expect(api.requestsTo("GET", "/api/v1/operations")[0]?.path).toContain(`release_id=${releaseOf(albumC())}`);
    expect(screen.getByRole("heading", { level: 2, name: "此发行的记录" })).toBeTruthy();

    await user.click(screen.getByRole("link", { name: "查看全部记录" }));
    await waitFor(() => expect(history.location.search).toBe(""));
    await waitFor(() => expect(operationItems(screen.getByRole("group", { name: "操作记录" }))).toHaveLength(3));
    expect(screen.queryByText(/^只显示/)).toBeNull();
  });

  it("筛选的版本没有记录时说明这一点；release 不是 UUID 时看全部记录，不向后端发无效的筛选", async () => {
    const { api, governance } = setup();
    correct(governance, releaseOf(albumC()), 1, "genre", "Sonata");
    const first = renderApp({ path: `/settings/operations?release=${releaseOf(albumA())}` });
    expect(await screen.findByText("此发行还没有操作记录")).toBeTruthy();
    expect(screen.queryByText("修改发行信息、调整归组或自动整理后，记录会显示在这里。")).toBeNull();
    first.view.unmount();

    renderApp({ path: "/settings/operations?release=not-a-uuid" });
    expect(await screen.findByRole("group", { name: "操作记录" })).toBeTruthy();
    expect(screen.queryByText(/^只显示/)).toBeNull();
    const last = api.requestsTo("GET", "/api/v1/operations").at(-1);
    expect(last?.path).not.toContain("release_id");
  });

  it("记录里的专辑已不可见时只写标题，不给打不开的链接", async () => {
    const { catalog, governance } = setup();
    correct(governance, releaseOf(albumC()), 1, "genre", "Sonata");
    // 专辑被重新扫描移除：组与版本都不再可见。
    catalog.groups.splice(catalog.groups.findIndex((group) => group.id === albumC().id), 1);
    catalog.groupDetails.delete(albumC().id);
    catalog.releases.delete(releaseOf(albumC()));
    renderApp({ path: "/settings/operations" });
    const list = await screen.findByRole("group", { name: "操作记录" });
    expect(within(list).getByText("专辑已不存在")).toBeTruthy();
    expect(within(list).queryByRole("link")).toBeNull();
    expect(within(list).queryByRole("button", { name: /^撤销/ })).toBeNull();
    expect(within(list).getAllByText("专辑已不可见")).not.toHaveLength(0);
  });

  it("读取失败时有错误（不显示请求 ID）与重试；重试成功后显示记录", async () => {
    const { api, governance } = setup();
    correct(governance, releaseOf(albumC()), 1, "genre", "Sonata");
    // 500 立即显示失败（503 与网络错误会被查询自动重试）。
    api.on("GET", "/api/v1/operations", () => jsonResponse(500, { error: { code: "internal_error", message: "boom" }, request_id: "req-ops-1" }));
    const user = userEvent.setup();
    renderApp({ path: "/settings/operations" });
    expect((await screen.findByRole("alert")).textContent).not.toContain("req-ops-1");
    const { respondToOperations } = await import("../test/governance-data");
    api.on("GET", "/api/v1/operations", (request) => {
      const result = respondToOperations(governance, new URL(request.path, "http://localhost").searchParams);
      return jsonResponse(result.status, result.body);
    });
    await user.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByRole("group", { name: "操作记录" })).toBeTruthy();
  });
});

describe("操作记录页：撤销", () => {
  const openRevert = async (user: ReturnType<typeof userEvent.setup>) => {
    const list = await screen.findByRole("group", { name: "操作记录" });
    await user.click(within(list).getByRole("button", { name: /^撤销/ }));
    return screen.findByRole("dialog", { name: "撤销此次修改？" });
  };

  it("确认对话框写明会改回什么；确认后发出撤销请求（带幂等键、没有请求体），提示成功，撤销说明并入原记录", async () => {
    const { api, governance } = setup();
    seedMixed(governance);
    const user = userEvent.setup();
    renderApp({ path: "/settings/operations" });
    const dialog = await openRevert(user);
    // 初始焦点在“取消”上，避免回车直接确认；写明谁在何时做的什么、会改回什么，以及撤销本身的性质。
    expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "取消" }));
    expect(within(dialog).getByText(/撤销 curator 在 .+ 执行的“修改发行信息”。《Gamma Sonatas》会改回：/)).toBeTruthy();
    expect(within(dialog).getByText(/^流派：Sonata → .+（恢复为扫描值）$/)).toBeTruthy();
    expect(within(dialog).getByText("撤销后无法再次撤销，需要时可以重新修改。")).toBeTruthy();

    const target = governance.operations[3];
    await user.click(within(dialog).getByRole("button", { name: "撤销" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const [request] = api.requestsTo("POST", revertPath(target?.id ?? ""));
    expect(request?.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
    expect(request?.body).toBeUndefined();

    expect(await screen.findByText("已撤销此次修改，相关字段已恢复为修改前的状态")).toBeTruthy();
    const list = await screen.findByRole("group", { name: "操作记录" });
    const genreRow = within(list).getByRole("link", { name: "Gamma Sonatas" }).closest("li");
    if (genreRow === null) throw new Error("缺少流派修改记录");
    expect(await within(genreRow).findByText(/^\d{2}:\d{2} curator 撤销了这次修改$/)).toBeTruthy();
    expect(operationItems(list)).toHaveLength(3);
    expect(within(list).queryByText("撤销修改")).toBeNull();
    expect(within(list).queryByText("已撤销")).toBeNull();
    expect(within(list).queryByRole("button", { name: /^撤销/ })).toBeNull();
    // 成功提示里没有“撤销”（已完成）。
    const notice = screen.getByText("已撤销此次修改，相关字段已恢复为修改前的状态").closest<HTMLElement>('[role="status"]');
    if (notice === null) throw new Error("缺少撤销成功提示");
    expect(within(notice).queryByRole("button", { name: "撤销" })).toBeNull();
  });

  it("撤销成功后触发它的按钮已经消失：焦点带到区块标题，不掉回页面顶部", async () => {
    const { governance } = setup();
    seedMixed(governance);
    const user = userEvent.setup();
    renderApp({ path: "/settings/operations" });
    const dialog = await openRevert(user);
    await user.click(within(dialog).getByRole("button", { name: "撤销" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("heading", { level: 2, name: "全部记录" })));
  });

  it("取消：没有请求，焦点回到“撤销”按钮，记录不变", async () => {
    const { api, governance } = setup();
    seedMixed(governance);
    const user = userEvent.setup();
    renderApp({ path: "/settings/operations" });
    const dialog = await openRevert(user);
    await user.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.activeElement).toBe(within(screen.getByRole("group", { name: "操作记录" })).getByRole("button", { name: /^撤销/ }));
    expect(api.requestsTo("POST", /\/revert$/)).toHaveLength(0);
  });

  it("之后又有修改（409 revert_conflict）：对话框关闭，页面提示说明原因，列表刷新后这条不再能撤销", async () => {
    const { api, governance } = setup();
    seedMixed(governance);
    const user = userEvent.setup();
    renderApp({ path: "/settings/operations" });
    const dialog = await openRevert(user);
    // 打开对话框之后别人又改了这张专辑：服务器上这条已经不是最近一次修改。
    correct(governance, releaseOf(albumC()), 2, "label", "Another Label");
    await user.click(within(dialog).getByRole("button", { name: "撤销" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(await screen.findByText("无法完成操作")).toBeTruthy();
    expect(screen.getByText("此专辑之后已被修改，无法撤销此条记录。只有最近一次修改可以撤销。")).toBeTruthy();
    const list = await screen.findByRole("group", { name: "操作记录" });
    // 新的修改成了最近一次，它自己可以撤销；原来的流派修改写出原因。
    await waitFor(() => expect(operationItems(list)).toHaveLength(4));
    const blockedRows = operationItems(list).filter((row) => within(row).queryAllByText("之后已有修改").length > 0);
    expect(blockedRows).toHaveLength(2);
    expect(within(list).getAllByRole("button", { name: /^撤销/ })).toHaveLength(1);
    expect(api.requestsTo("POST", /\/revert$/)).toHaveLength(1);
  });

  it("这条操作已经被撤销（409 already_reverted）：对话框关闭，提示说明，记录已刷新", async () => {
    const { api, governance } = setup();
    seedMixed(governance);
    const user = userEvent.setup();
    renderApp({ path: "/settings/operations" });
    const dialog = await openRevert(user);
    // 另一位管理员刚撤销了它。
    revertFirst(governance, 3);
    await user.click(within(dialog).getByRole("button", { name: "撤销" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(await screen.findByText("此操作已撤销，记录已刷新。")).toBeTruthy();
    const list = await screen.findByRole("group", { name: "操作记录" });
    await waitFor(() => expect(within(list).queryByRole("button", { name: /^撤销/ })).toBeNull());
    expect(api.requestsTo("POST", /\/revert$/)).toHaveLength(1);
  });

  it("结果不确定：对话框保持打开，“撤销”变成“重试撤销”，沿用同一个幂等键，成功后关闭", async () => {
    const { api, governance } = setup();
    seedMixed(governance);
    const user = userEvent.setup();
    renderApp({ path: "/settings/operations" });
    const dialog = await openRevert(user);
    const target = governance.operations[3];
    api.on("POST", revertPath(target?.id ?? ""), () => {
      throw new Error("connection reset");
    });
    await user.click(within(dialog).getByRole("button", { name: "撤销" }));
    expect(await within(dialog).findByText("无法确认结果")).toBeTruthy();
    // 失败由对话框显示，页面上的提示不重复。
    expect(screen.getAllByText("无法确认结果")).toHaveLength(1);

    api.on("POST", revertPath(target?.id ?? ""), (request) => {
      const result = respondToRevert(governance, target?.id ?? "", request.headers.get("Idempotency-Key"));
      return jsonResponse(result.status, result.body);
    });
    await user.click(within(dialog).getByRole("button", { name: "重试撤销" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const requests = api.requestsTo("POST", revertPath(target?.id ?? ""));
    expect(requests).toHaveLength(2);
    expect(requests[1]?.headers.get("Idempotency-Key")).toBe(requests[0]?.headers.get("Idempotency-Key"));
    expect(await screen.findByText("已撤销此次修改，相关字段已恢复为修改前的状态")).toBeTruthy();
  });

  it("撤销归组调整：留在操作记录页（不跟随专辑的新位置），提示写明回到了原来的专辑", async () => {
    const { governance } = setup();
    correct(governance, releaseOf(albumA()), 1, "label", "Corrected Label");
    join(governance, releaseOf(albumA()), 2, albumB().id);
    const user = userEvent.setup();
    const { history } = renderApp({ path: "/settings/operations" });
    const list = await screen.findByRole("group", { name: "操作记录" });
    await user.click(within(list).getByRole("button", { name: /^撤销/ }));
    const dialog = await screen.findByRole("dialog", { name: "撤销此次归组调整？" });
    expect(within(dialog).getByText("从《Beta Quartets》移回《Sample Symphonies》")).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "撤销" }));
    expect(await screen.findByText("已撤销此次归组调整，此发行已回到原专辑")).toBeTruthy();
    expect(history.location.pathname).toBe("/settings/operations");
  });

  it.each([
    { split: false, summary: "按模型判断将 2 个文件归为一张专辑（2 碟）" },
    { split: true, summary: "按模型判断将 2 个文件分为 2 张专辑" },
  ])("模型归组显示“$summary”，撤销恢复扫描归组并留下记录", async ({ split, summary }) => {
    const { api } = setup();
    const page = decodeOperationPage(sampleBody("operations/local-model-grouping"));
    const [sample] = page.items;
    if (sample?.changes?.kind !== "local_model_grouping" || sample.changes.assignments === null || sample.release === null) {
      throw new Error("模型归组样本缺少发行或文件分配");
    }
    const changes = split
      ? { ...sample.changes, assignments: sample.changes.assignments.map((row, index) => ({ ...row, album: `album-${index}`, disc: 1 })) }
      : sample.changes;
    const original = { ...sample, changes };
    const revertId = "40000000-0000-4000-8000-000000000001";
    let reverted = false;
    api.on("GET", "/api/v1/operations", () => {
      const items = reverted
        ? [
            { ...original, id: revertId, type: "revert", reverts: original.id, revertible: false, changes: { ...changes, assignments: changes.previous, previous: changes.assignments } },
            { ...original, reverted_by: revertId, revertible: false },
          ]
        : [original];
      return jsonResponse(200, { items, pagination: { ...page.pagination, total: items.length } });
    });
    const releaseId = sample.release.id;
    api.on("POST", revertPath(original.id), () => {
      reverted = true;
      return jsonResponse(200, { operation_id: revertId, reverts_operation_id: original.id, target_type: "release", target_id: releaseId, revision: 2 });
    });

    const user = userEvent.setup();
    renderApp({ path: "/settings/operations" });
    const list = within(await screen.findByRole("group", { name: "操作记录" }));
    const item = list.getByText("模型归组", { exact: true }).closest("li");
    if (item === null) throw new Error("缺少模型归组记录");
    const row = within(item);
    expect(row.getByText(summary, { exact: true })).toBeTruthy();

    await user.click(row.getByRole("button", { name: /^撤销/ }));
    const dialog = within(await screen.findByRole("dialog", { name: "撤销此次模型归组？" }));
    expect(dialog.getByText("恢复为扫描时的归组")).toBeTruthy();
    await user.click(dialog.getByRole("button", { name: "撤销" }));

    expect(await row.findByText(/撤销了这次修改$/)).toBeTruthy();
    expect(list.queryByText("撤销模型归组", { exact: true })).toBeNull();
    expect(row.queryByRole("button", { name: /^撤销/ })).toBeNull();
    expect(api.requestsTo("POST", revertPath(original.id))).toHaveLength(1);
  });
});

describe("专辑详情：修改记录", () => {
  const detailPath = (group: ReturnType<typeof albumA>) => `/albums/${group.id}`;

  it("管理员有折叠的“修改记录”：默认折叠且不请求，展开后读取这个版本最近的记录", async () => {
    const { api, governance } = setup();
    correct(governance, releaseOf(albumC()), 1, "genre", "Sonata");
    correct(governance, releaseOf(albumA()), 1, "title", "Sample Symphonies (corrected)");
    const user = userEvent.setup();
    renderApp({ path: detailPath(albumC()) });
    await heading("Gamma Sonatas");
    await screen.findByText("Track 01");
    expect(api.requestsTo("GET", "/api/v1/operations/groups")).toHaveLength(0);
    expect(screen.queryByRole("list", { name: "修改记录" })).toBeNull();

    await user.click(historySummary());
    const timeline = await screen.findByRole("list", { name: "修改记录" });
    expect(within(timeline).getAllByRole("listitem")).toHaveLength(1);
    await user.click(within(timeline).getByRole("button", { name: /^修改发行信息/ }));
    expect(within(timeline).getByText(/^流派：/)).toBeTruthy();
    const [request] = api.requestsTo("GET", "/api/v1/operations/groups");
    // 同时请求这个版本与它所在专辑的记录（专辑级的默认版本记录也在这里），“全部记录”带同样的两个筛选。
    expect(request?.path).toContain(`release_id=${releaseOf(albumC())}`);
    expect(request?.path).toContain(`group_id=${albumC().id}`);
    expect(request?.path).toContain("limit=8");
    expect(screen.queryByText(/批更早的/)).toBeNull();
    expect(screen.getByRole("link", { name: "全部记录" }).getAttribute("href")).toBe(`/settings/operations?release=${releaseOf(albumC())}&group=${albumC().id}`);
  });

  it("没有记录时说明；记录多于 8 批时只显示最近 8 批并给出更早的批数", async () => {
    const { governance } = setup();
    const user = userEvent.setup();
    renderApp({ path: detailPath(albumC()) });
    await heading("Gamma Sonatas");
    await screen.findByText("Track 01");
    await user.click(historySummary());
    expect(await screen.findByText("还没有修改记录。")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "全部记录" })).toBeNull();

    for (let revision = 1; revision <= 10; revision += 1) correct(governance, releaseOf(albumC()), revision, "label", `Label ${revision}`);
    // 收起再展开是新的挂载：每次展开都重新读取，别的管理员刚做的修改也能看到。
    await user.click(historySummary());
    await user.click(historySummary());
    const timeline = await screen.findByRole("list", { name: "修改记录" });
    expect(within(timeline).getAllByRole("listitem")).toHaveLength(8);
    expect(screen.getByText("还有 2 批更早的")).toBeTruthy();
  });

  it("在“修改记录”里撤销：结果提示显示在记录区（折叠区块外），头部的操作区没有这条提示，列表随之刷新", async () => {
    const { governance } = setup();
    correct(governance, releaseOf(albumC()), 1, "genre", "Sonata");
    const user = userEvent.setup();
    renderApp({ path: detailPath(albumC()) });
    await heading("Gamma Sonatas");
    await screen.findByText("Track 01");
    await user.click(historySummary());
    const timeline = await screen.findByRole("list", { name: "修改记录" });
    await user.click(within(timeline).getByRole("button", { name: /^撤销/ }));
    const dialog = await screen.findByRole("dialog", { name: "撤销此次修改？" });
    await user.click(within(dialog).getByRole("button", { name: "撤销" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const notice = await screen.findByText("已撤销此次修改，相关字段已恢复为修改前的状态");
    expect(screen.getAllByText("已撤销此次修改，相关字段已恢复为修改前的状态")).toHaveLength(1);
    // 提示与折叠面板同属“修改记录”区块，不在页头的操作区里。
    const header = albumMoreButton().closest("header");
    expect(header?.contains(notice)).toBe(false);
    await waitFor(() => expect(within(screen.getByRole("list", { name: "修改记录" })).getAllByRole("listitem")).toHaveLength(2));
    // 焦点回到标题行（触发撤销的按钮已经消失）。
    await waitFor(() => expect(document.activeElement).toBe(historySummary().closest("summary")));
  });

  it("撤销归组调整：页面回到原来的专辑，结果提示仍在页面上", async () => {
    const { governance } = setup();
    join(governance, releaseOf(albumA()), 1, albumB().id);
    const user = userEvent.setup();
    const { history } = renderApp({ path: `${detailPath(albumB())}?release=${releaseOf(albumA())}` });
    await heading("Sample Symphonies");
    await screen.findByText("Track 01");
    await user.click(historySummary());
    const timeline = await screen.findByRole("list", { name: "修改记录" });
    await user.click(within(timeline).getByRole("button", { name: /^撤销/ }));
    const dialog = await screen.findByRole("dialog", { name: "撤销此次归组调整？" });
    await user.click(within(dialog).getByRole("button", { name: "撤销" }));
    await waitFor(() => expect(history.location.pathname).toBe(detailPath(albumA())));
    expect(await screen.findByText("已撤销此次归组调整，此发行已回到原专辑")).toBeTruthy();
    expect(screen.queryByRole("navigation", { name: "发行" })).toBeNull();
  });

  it("分组标题区分单一类型和混合类型，自动补全合并，超过两种写等", async () => {
    const { api } = setup();
    const [sample] = decodeOperationGroupPage(sampleBody("operations/groups-by-release")).items;
    if (sample === undefined) throw new Error("缺少分组样本");
    const batch = (entries: NonNullable<OperationGroupDTO["types"]>, fields: OperationGroupDTO["field_summary"] = []): OperationGroupDTO => ({
      ...sample,
      batch_id: nextKey(),
      item: null,
      type: entries.length > 1 ? "mixed" : (entries[0]?.type ?? sample.type),
      count: entries.reduce((sum, entry) => sum + entry.count, 0),
      types: entries,
      field_summary: fields,
    });
    const summary: OperationGroupDTO["field_summary"] = [
      ...["title", "label", "country", "edition", "year"].map((field) => ({ field, target: "release" as const, count: 1, shown_count: 1 })),
      { field: "isrc", target: "track", count: 5, shown_count: 3 },
      { field: "lyrics", target: "track", count: 4, shown_count: 0 },
    ];
    const items = [
      sample,
      batch([{ type: "track_correction", count: 2 }]),
      batch([{ type: "release_external_artwork", count: 2 }, { type: "track_external_lyrics", count: 1 }]),
      batch([{ type: "track_auto_correction", count: 5 }, { type: "release_auto_correction", count: 1 }], summary),
      batch([{ type: "track_external_lyrics", count: 4 }, { type: "release_external_artwork", count: 3 }, { type: "external_link", count: 1 }]),
    ];
    api.on("GET", "/api/v1/operations/groups", () => jsonResponse(200, { items, total: items.length }));
    const user = userEvent.setup();
    renderApp({ path: detailPath(albumC()) });
    await user.click(await screen.findByText("修改记录"));
    const timeline = within(await screen.findByRole("list", { name: "修改记录" }));
    expect(timeline.getByRole("button", { name: /^修改曲目信息，/ })).toBeTruthy();
    expect(timeline.getByRole("button", { name: /^修改曲目信息\s*2 条/ })).toBeTruthy();
    expect(timeline.getByRole("button", { name: /^自动补全封面、自动补全歌词/ })).toBeTruthy();
    expect(timeline.getByRole("button", { name: /^自动补全歌词、自动补全封面 等/ })).toBeTruthy();

    const details = timeline.getByRole("button", { name: /^自动补全专辑与曲目信息/ });
    expect(timeline.queryByText("专辑")).toBeNull();
    await user.click(details);
    expect(details.getAttribute("aria-expanded")).toBe("true");
    expect(timeline.getByText("专辑").nextElementSibling?.textContent).toBe("标题、厂牌、地区、版本说明 等 5 个");
    expect(timeline.getByText("ISRC", { exact: true }).nextElementSibling?.textContent).toBe("3 首");
    expect(timeline.getByText("ISRC、歌词也写了新值，页面仍显示原来的值。")).toBeTruthy();
    await user.click(details);
    expect(timeline.queryByText("专辑")).toBeNull();
  });

  it("不认识的操作撤不了：提示只写“无法撤销”，不猜原因", async () => {
    const { api } = setup();
    const sample = decodeOperationGroupPage(sampleBody("operations/groups-by-release")).items.find((group) => group.item != null);
    if (sample?.item == null) throw new Error("缺少单条分组样本");
    const group = { ...sample, type: "artist_future", item: { ...sample.item, type: "artist_future", changes: null, revertible: false, reverted_by: null } };
    api.on("GET", "/api/v1/operations/groups", () => jsonResponse(200, { items: [group], total: 1 }));
    const user = userEvent.setup();
    renderApp({ path: detailPath(albumC()) });
    await user.click(await screen.findByText("修改记录"));
    const undo = await screen.findByRole("button", { name: /^撤销：其他操作/ });
    expect(undo).toHaveProperty("disabled", true);
    await user.hover(undo);
    expect(await screen.findByText("无法撤销", { selector: '[aria-hidden="true"]' })).toBeTruthy();
  });

  it("确认后按游标撤完这一版本的批次，合计撤销和跳过项，其他版本不变", async () => {
    const { api, governance } = setup();
    const curation = installCurationApi(api, governance);
    curation.revertPageSize = 1;
    const batch = nextKey();
    const releaseId = releaseOf(albumC());
    const seed = (id: string, owned = true) => seedAutoOperation(governance, {
      type: "release_auto_correction", releaseId: id, provider: "musicbrainz", batchId: batch, owned: () => owned,
      changes: { kind: "release_auto_correction", fields: [] },
    });
    const first = seed(releaseId);
    const outside = seed(releaseOf(albumA()));
    const skipped = seed(releaseId, false);
    const latest = seed(releaseId);
    const user = userEvent.setup();
    renderApp({ path: detailPath(albumC()) });
    await user.click(await screen.findByText("修改记录"));
    const timeline = within(await screen.findByRole("list", { name: "修改记录" }));
    await user.click(timeline.getByRole("button", { name: "撤销此批次：自动补全发行信息（3 条）" }));
    const dialog = within(await screen.findByRole("dialog", { name: "撤销“自动补全发行信息”此批次？" }));
    expect(dialog.getByText(/此专辑在此批次中的 3 条修改/)).toBeTruthy();
    const path = "/api/v1/admin/curation/reverts";
    expect(api.requestsTo("POST", path)).toHaveLength(0);
    await user.click(dialog.getByRole("button", { name: "撤销此批次" }));
    expect(await screen.findByText("已撤销 2 条，1 条之后又被改过，没有动。")).toBeTruthy();

    const scope = { kind: "batch", id: batch, release_id: releaseId };
    const requests = api.requestsTo("POST", path);
    expect(requests.map(({ body }) => body)).toEqual([{ scope }, { scope, cursor: latest }, { scope, cursor: skipped }]);
    expect(new Set(requests.map((request) => request.headers.get("Idempotency-Key"))).size).toBe(3);
    expect(api.requestsTo("POST", revertPath(first))).toHaveLength(0);
    for (const id of [first, latest]) expect(governance.operations.find((operation) => operation.id === id)?.revertedBy).toBeTruthy();
    for (const id of [outside, skipped]) expect(governance.operations.find((operation) => operation.id === id)?.revertedBy).toBeNull();
    const blocked = await timeline.findByRole("button", { name: "撤销此批次：自动补全发行信息（3 条）" });
    expect(blocked).toHaveProperty("disabled", true);
    await user.hover(blocked);
    expect(await screen.findByText("无法撤销：当前无法撤销", { selector: '[aria-hidden="true"]' })).toBeTruthy();
    await user.click(blocked);
    expect(api.requestsTo("POST", path)).toHaveLength(3);
  });

  it("普通成员没有“修改记录”，也从不请求操作记录接口", async () => {
    const { api, governance } = setup({ role: "user" });
    correct(governance, releaseOf(albumC()), 1, "genre", "Sonata");
    renderApp({ path: detailPath(albumC()) });
    await heading("Gamma Sonatas");
    await screen.findByText("Track 01");
    expect(screen.queryByText("修改记录")).toBeNull();
    expect(api.requestsTo("GET", "/api/v1/operations/groups")).toHaveLength(0);
  });
});

describe("M8 艺人资料操作", () => {
  it.each([
    ["自动补全艺人图片", "补全 960×640 的艺人图片，来自 Wikimedia Commons", "移除自动补全的艺人图片？", "移除自动补全的960×640 的艺人图片，来自 Wikimedia Commons"],
    ["自动补全艺人简介", "补全中文简介（38 字），来自 维基百科", "移除自动补全的艺人简介？", "移除自动补全的中文简介（38 字），来自 维基百科"],
    ["设置艺人图片", "设置 960×640 的艺人图片", "撤销艺人图片的修改？", "删除 960×640 的艺人图片"],
    ["编辑艺人简介", "改写中文简介（38 字 → 52 字）", "撤销艺人简介的修改？", "改写中文简介（52 字 → 38 字）"],
    ["匹配外部艺人", "同时移除自动补全的 1 张图片、2 段简介", "解除此外部艺人匹配？", "同时恢复自动补全的 1 张图片、2 段简介"],
  ])("%s 显示标题、变更说明和撤销确认；同一页里不认识的操作只影响自己", async (title, summary, confirmationTitle, effect) => {
    const { api } = setup();
    const known = [...artistMediaOperations, ...artistEditOperations];
    api.on("GET", "/api/v1/operations", () => jsonResponse(200, {
      items: [{ ...known[0], id: nextKey(), type: "artist_future", changes: { kind: "artist_future" }, revertible: false }, ...known],
      pagination: { page: 1, page_size: 20, total: known.length + 1 },
    }));
    renderApp({ path: "/settings/operations" });

    const list = within(await screen.findByRole("group", { name: "操作记录" }));
    const unknown = list.getByText("其他操作", { exact: true }).closest("li");
    expect(unknown?.textContent).toContain("无法显示修改内容");
    expect(unknown?.textContent).toContain("无法撤销");
    const item = list.getByText(title, { exact: true }).closest("li");
    if (item === null) throw new Error(`缺少${title}记录`);
    const row = within(item);
    expect(row.getByText(summary, { exact: true })).toBeTruthy();
    expect(row.getByRole("link", { name: "测试艺人" }).getAttribute("href")).toBe("/artists/00000000-0000-4000-8000-000000000001");

    await userEvent.click(row.getByRole("button", { name: /^撤销/ }));
    const dialog = within(await screen.findByRole("dialog", { name: confirmationTitle }));
    expect(dialog.getByText(/“测试艺人”会改回/).textContent).toContain(title);
    expect(dialog.getByText(effect, { exact: true })).toBeTruthy();
    expect(dialog.getByRole("button", { name: "撤销" })).toBeTruthy();
  });
});
