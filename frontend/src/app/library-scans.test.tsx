import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { decodeDiagnosticsPage, decodeScan, type ScanDTO } from "../features/library/api/decoders";
import { formatDateTime } from "../shared/lib/time";
import { sampleBody } from "../test/api-samples";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { installLibraryApi, seedScan, type FakeLibrary } from "../test/fake-library";
import { jsonResponse, sampleResponse } from "../test/http";
import { withValue } from "../test/mutate";
import { renderApp } from "../test/render-app";

function setup(options: { role?: "admin" | "user"; library?: Partial<FakeLibrary> } = {}) {
  const api = installFakeApi();
  installFakeSession(api, { current: options.role === "user" ? "listener" : "curator" });
  installOverviewApi(api);
  const library = installLibraryApi(api, options.library);
  return { api, library };
}

const heading = (name: string) => screen.findByRole("heading", { level: 1, name });
const processing = async () => within(await screen.findByRole("list", { name: "全库处理" }, { timeout: 8000 }));
async function scanRow() {
  const list = await processing();
  const row = list.getByText("程序扫描", { exact: true }).closest("li");
  if (row === null) throw new Error("缺少扫描行");
  return within(row);
}

const statusPanel = () => screen.findByRole("region", { name: "状态" });
const scanPath = (scan: ScanDTO) => `/api/v1/scans/${scan.id}`;
const tick = (ms: number) =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });

/** 模拟页面在后台或回到前台：visibilitychange 会冒泡到 window，TanStack Query 据此判断是否在前台。 */
function setVisibility(state: "visible" | "hidden") {
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => state });
  document.dispatchEvent(new Event("visibilitychange", { bubbles: true }));
}

afterEach(() => {
  vi.useRealTimers();
  Reflect.deleteProperty(document, "visibilityState");
});

describe("曲库：全库处理的扫描", () => {
  it("还没有扫描过时显示空态与两个可用的扫描按钮", async () => {
    setup();
    renderApp({ path: "/settings/library" });
    const row = await scanRow();
    expect(await row.findByText("还没有扫描过")).toBeTruthy();
    const choice = row.getByRole<HTMLSelectElement>("combobox", { name: "程序扫描的做法" });
    expect(Array.from(choice.options).map((option) => option.text)).toEqual(["扫描改动", "全部重新扫描"]);
    expect(choice.value).toBe("incremental");
    expect(choice.disabled).toBe(false);
    const button = row.getByRole("button", { name: "开始扫描改动" });
    expect(button.getAttribute("aria-disabled")).toBeNull();
    expect(button.hasAttribute("disabled")).toBe(false);
  });

  it("没有可扫描的目录时提示先添加目录，两个扫描按钮都停用且点击不发请求", async () => {
    const { api } = setup({ library: { roots: [] } });
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });
    const row = await scanRow();
    expect(await row.findByText("还没有目录，请先在上方添加")).toBeTruthy();
    expect(row.getByRole<HTMLSelectElement>("combobox", { name: "程序扫描的做法" }).disabled).toBe(true);
    const button = row.getByRole("button", { name: "开始扫描改动" });
    expect(button.getAttribute("aria-disabled")).toBe("true");
    expect(button.hasAttribute("disabled")).toBe(false);
    await user.click(button);
    expect(screen.queryByRole("dialog", { name: "全部重新扫描？" })).toBeNull();
    expect(api.requestsTo("POST", "/api/v1/scans")).toHaveLength(0);
  });

  it.each([
    { status: "succeeded", result: "完成" },
    { status: "failed", result: "失败" },
    { status: "canceled", result: "已停止" },
    { status: "incomplete", result: "未完成" },
  ] as const)("空闲时扫描行链接显示最近一次扫描的结束时间与结果（$result）", async ({ status, result }) => {
    const { library } = setup();
    const finishedAt = "2026-01-03T01:02:00Z";
    const latest = seedScan(library, { status, started_at: "2026-01-03T01:00:00Z", finished_at: finishedAt });
    seedScan(library, { status: "succeeded", started_at: "2026-01-02T00:00:00Z", finished_at: "2026-01-02T00:01:00Z" });
    const { history } = renderApp({ path: "/settings/library" });

    const row = await scanRow();
    const link = await row.findByRole("link", { name: `${formatDateTime(finishedAt)} ${result}` });
    expect(row.getAllByRole("link")).toEqual([link]);
    expect(link.getAttribute("href")).toBe(`/settings/library/scans/${latest.id}`);
    await userEvent.click(link);
    expect(await heading("扫描详情")).toBeTruthy();
    expect(history.location.pathname).toBe(`/settings/library/scans/${latest.id}`);
  });

  it("扫描改动（202）后留在曲库，显示链接到详情的准备状态", async () => {
    const { api, library } = setup();
    const { history } = renderApp({ path: "/settings/library" });
    const scan = await scanRow();
    await userEvent.click(await scan.findByRole("button", { name: "开始扫描改动" }));

    const detail = await scan.findByRole("link", { name: "正在准备" });
    expect(history.location.href).toBe("/settings/library");
    expect(detail.getAttribute("href")).toBe(`/settings/library/scans/${library.activeScanId}`);
    expect(scan.getByRole("button", { name: "停止扫描" })).toHaveProperty("disabled", false);
    const [request] = api.requestsTo("POST", "/api/v1/scans");
    expect(request?.body).toBeUndefined();
  });

  it("已有扫描在运行（200）：不新建，留在本页弹出提示并给出进入该扫描的链接", async () => {
    const { library } = setup();
    const { history } = renderApp({ path: "/settings/library" });
    const scan = await scanRow();
    const button = await scan.findByRole("button", { name: "开始扫描改动" });
    // 界面还显示“没有活动扫描”时，别处已经开始了扫描。
    const running = seedScan(library, {}, true);
    await userEvent.click(button);

    const toast = within(await screen.findByRole("region", { name: "提示" }));
    await toast.findByText(/已有扫描正在运行。/);
    expect(scan.getByRole("link", { name: "正在准备" })).toBeTruthy();
    expect(history.location.pathname).toBe("/settings/library");
    expect(toast.getByRole("link", { name: "查看此扫描" }).getAttribute("href")).toBe(`/settings/library/scans/${running.id}`);
    expect(scan.queryByRole("button", { name: "开始扫描改动" })).toBeNull();
  });

  it("503 scan_coordination_unavailable：说明无法协调扫描任务并提供重试，重试成功后就地显示活动扫描", async () => {
    const { library } = setup();
    library.startScanFailure = jsonResponse(
      503,
      withValue(sampleBody("errors/database-unavailable"), ["error", "code"], "scan_coordination_unavailable"),
    );
    const { history } = renderApp({ path: "/settings/library" });
    await userEvent.click(await screen.findByRole("button", { name: "开始扫描改动" }));

    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("暂时无法协调扫描任务，请稍后重试。")).toBeTruthy();
    expect(within(alert).queryByText(/请求 ID/)).toBeNull();

    library.startScanFailure = null;
    await userEvent.click(within(alert).getByRole("button", { name: "重试" }));
    expect(await screen.findByRole("link", { name: "正在准备" })).toBeTruthy();
    expect(history.location.href).toBe("/settings/library");
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("有活动扫描时用百分比链接进入详情，行操作是停止扫描", async () => {
    const { library } = setup();
    const scan = seedScan(library, decodeScan(sampleBody("scan-feedback/second-root-reading")), true);
    renderApp({ path: "/settings/library" });

    const row = await scanRow();
    const detail = await row.findByRole("link", { name: "正在扫描 49%" });
    expect(detail.getAttribute("href")).toBe(`/settings/library/scans/${scan.id}`);
    expect(row.getAllByRole("button")).toEqual([row.getByRole("button", { name: "停止扫描" })]);
  });

  it("曲库扫描行可以就地停止，收到受理响应后改名、停用并保持在本页", async () => {
    const { api, library } = setup();
    const active = seedScan(library, {}, true);
    const { history } = renderApp({ path: "/settings/library" });
    const scan = await scanRow();
    const stop = await scan.findByRole("button", { name: "停止扫描" });
    expect(scan.getByRole("link", { name: "正在准备" })).toBeTruthy();
    await userEvent.click(stop);
    expect(await scan.findByRole("button", { name: "正在停止扫描…" })).toHaveProperty("disabled", true);
    expect(scan.getByRole("link", { name: "正在停止" }).getAttribute("href")).toBe(`/settings/library/scans/${active.id}`);
    expect(history.location.href).toBe("/settings/library");
    expect(api.requestsTo("POST", `${scanPath(active)}/cancel`)).toHaveLength(1);
  });

  it("取消请求中的活动扫描显示“正在停止”并停用停止按钮", async () => {
    const { library } = setup();
    seedScan(library, { cancel_requested_at: "2026-01-02T00:00:05Z" }, true);
    renderApp({ path: "/settings/library" });
    const row = await scanRow();
    expect(await row.findByRole("link", { name: "正在停止" })).toBeTruthy();
    expect(row.getByRole("button", { name: "正在停止扫描…" })).toHaveProperty("disabled", true);
  });

  it("活动扫描结束后，卡片在下一次轮询（5 秒）里自己更新", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { api, library } = setup();
    const scan = seedScan(library, {}, true);
    renderApp({ path: "/settings/library" });
    const row = await scanRow();
    expect(await row.findByRole("link", { name: "正在准备" })).toBeTruthy();
    const reads = () => api.requestsTo("GET", "/api/v1/scans/active").length;
    const first = reads();

    library.scans.set(scan.id, { ...scan, status: "succeeded", finished_at: "2026-01-02T00:01:00Z" });
    library.activeScanId = null;
    await tick(5000);
    expect(await row.findByRole("button", { name: "开始扫描改动" })).toBeTruthy();
    expect(await row.findByRole("link", { name: `${formatDateTime("2026-01-02T00:01:00Z")} 完成` })).toBeTruthy();
    expect(reads()).toBeGreaterThan(first);

    // 没有活动扫描后不再轮询。
    const settled = reads();
    await tick(30_000);
    expect(reads()).toBe(settled);
  });
});

/** 预置 count 个已成功的扫描：开始时间每个晚一分钟，所以最后预置的在列表（最新在前）里排第一。 */
function seedHistory(library: FakeLibrary, count: number, overrides: (index: number) => Partial<ScanDTO> = () => ({})): ScanDTO[] {
  return Array.from({ length: count }, (_, index) =>
    seedScan(library, {
      status: "succeeded",
      started_at: new Date(Date.UTC(2026, 0, 1, 0, index)).toISOString(),
      finished_at: new Date(Date.UTC(2026, 0, 1, 0, index, 30)).toISOString(),
      ...overrides(index),
    }),
  );
}

const historyRegion = () => screen.findByRole("region", { name: "扫描记录" });
const historyTable = () => screen.findByRole("table", { name: "扫描记录" });

function historyRows(table: HTMLElement): HTMLElement[] {
  return within(table).getAllByRole("row").slice(1);
}

function rowAt(table: HTMLElement, index: number): HTMLElement {
  const row = historyRows(table)[index];
  if (row === undefined) throw new Error(`扫描记录没有第 ${index + 1} 行`);
  return row;
}

const lastScanListRequest = (api: ReturnType<typeof setup>["api"]) => api.requestsTo("GET", "/api/v1/scans").at(-1)?.path;

describe("曲库：扫描记录", () => {
  it("没有扫描：说明还没有记录，不显示表格与分页", async () => {
    setup();
    renderApp({ path: "/settings/library?tab=records" });
    const region = await historyRegion();
    expect(await within(region).findByText("还没有扫描记录。")).toBeTruthy();
    expect(within(region).queryByRole("table")).toBeNull();
    expect(within(region).queryByRole("navigation")).toBeNull();
  });

  it("列出扫描：最新的在前；开始时间、状态、结束时间与诊断数；运行中显示“进行中”；每行有进入详情的链接", async () => {
    const { library } = setup();
    const failed = seedScan(library, {
      status: "failed",
      started_at: "2026-01-01T00:00:00Z",
      finished_at: "2026-01-01T00:01:00Z",
      diagnostics: { total: 1234, counts: [{ kind: "parse_failure", count: 1234 }] },
    });
    const succeeded = seedScan(library, { status: "succeeded", started_at: "2026-01-02T00:00:00Z", finished_at: "2026-01-02T00:02:00Z" });
    const canceling = seedScan(library, { started_at: "2026-01-03T00:00:00Z", cancel_requested_at: "2026-01-03T00:00:10Z" }, true);
    renderApp({ path: "/settings/library?tab=records" });

    const table = await historyTable();
    expect(historyRows(table)).toHaveLength(3);
    const [first, second, third] = [rowAt(table, 0), rowAt(table, 1), rowAt(table, 2)];
    expect(within(first).getByRole("rowheader").textContent).toBe(formatDateTime(canceling.started_at));
    expect(within(first).getByText("取消请求中")).toBeTruthy();
    expect(within(first).getByText("进行中")).toBeTruthy();
    expect(within(second).getByRole("rowheader").textContent).toBe(formatDateTime(succeeded.started_at));
    expect(within(second).getByText("成功")).toBeTruthy();
    expect(within(second).getByText(formatDateTime("2026-01-02T00:02:00Z"))).toBeTruthy();
    expect(within(third).getByText("失败")).toBeTruthy();
    expect(within(third).getByText("1,234")).toBeTruthy();
    expect(within(third).getByText(formatDateTime(failed.finished_at ?? ""))).toBeTruthy();

    // 每行只有图标，开始时间在链接的可访问名称里。
    const link = within(third).getByRole("link", { name: `查看详情（${formatDateTime(failed.started_at)} 开始的扫描）` });
    expect(link.getAttribute("href")).toBe(`/settings/library/scans/${failed.id}`);
    expect(link.textContent).toBe("");
    expect(link.querySelector("svg")).toBeTruthy();
    expect(within(await historyRegion()).getByText("共 3 次扫描")).toBeTruthy();
  });

  it("扫描记录为触发方式单列图标及读屏文字，状态仅显示扫描状态", async () => {
    const { library } = setup();
    const triggers = [
      ["manual", "手动开始"],
      ["scheduled", "每天自动扫描"],
      ["upgrade", "升级后自动扫描"],
      ["unknown", "其他方式开始"],
    ] as const;
    seedHistory(library, triggers.length, (index) => ({ trigger: triggers[index]?.[0] ?? "unknown" }));
    renderApp({ path: "/settings/library?tab=records" });
    const table = await historyTable();
    const headers = within(table).getAllByRole("columnheader").map((header) => header.textContent);
    expect(headers).toContain("触发");
    const triggerIndex = headers.indexOf("触发") - 1;
    const statusIndex = headers.indexOf("状态") - 1;
    for (const [index, [, label]] of [...triggers].reverse().entries()) {
      const cells = within(rowAt(table, index)).getAllByRole("cell");
      expect(cells[triggerIndex]?.textContent).toContain(label);
      expect(cells[triggerIndex]?.querySelector("svg")).toBeTruthy();
      expect(cells[statusIndex]?.textContent).toBe("成功");
    }
  });

  it("从记录进入详情：显示该次扫描的状态", async () => {
    const { library } = setup();
    const scan = seedHistory(library, 1, () => ({ status: "incomplete" }))[0];
    if (scan === undefined) throw new Error("没有预置扫描");
    renderApp({ path: "/settings/library?tab=records" });
    await userEvent.click(await within(await historyTable()).findByRole("link", { name: /^查看详情/ }));
    expect(await heading("扫描详情")).toBeTruthy();
    expect(within(await statusPanel()).getByText("不完整")).toBeTruthy();
  });

  it("超过一页：显示分页，翻页更新地址（第 1 页不写参数），两端的上一页与下一页不可用，翻页请求带页码与页大小", async () => {
    const { api, library } = setup();
    seedHistory(library, 45);
    const { history } = renderApp({ path: "/settings/library?tab=records" });
    const nav = await screen.findByRole("navigation", { name: "扫描记录分页" });
    expect(within(nav).getByText("第 1 / 3 页").parentElement?.getAttribute("aria-current")).toBe("page");
    expect(within(nav).queryByRole("link", { name: "上一页" })).toBeNull();
    expect(historyRows(await historyTable())).toHaveLength(20);
    expect(lastScanListRequest(api)).toBe("/api/v1/scans?page=1&page_size=20");

    await userEvent.click(within(nav).getByRole("link", { name: "下一页" }));
    await waitFor(() => expect(history.location.search).toBe("?tab=records&scan_page=2"));
    await waitFor(() => expect(within(screen.getByRole("navigation", { name: "扫描记录分页" })).getByText("第 2 / 3 页")).toBeTruthy());
    expect(lastScanListRequest(api)).toBe("/api/v1/scans?page=2&page_size=20");
    expect(historyRows(await historyTable())).toHaveLength(20);

    await userEvent.click(within(screen.getByRole("navigation", { name: "扫描记录分页" })).getByRole("link", { name: "下一页" }));
    await waitFor(() => expect(history.location.search).toBe("?tab=records&scan_page=3"));
    await waitFor(() => expect(historyRows(screen.getByRole("table", { name: "扫描记录" }))).toHaveLength(5));
    const last = screen.getByRole("navigation", { name: "扫描记录分页" });
    expect(within(last).getByText("第 3 / 3 页")).toBeTruthy();
    expect(within(last).queryByRole("link", { name: "下一页" })).toBeNull();

    await userEvent.click(within(last).getByRole("link", { name: "上一页" }));
    await waitFor(() => expect(history.location.search).toBe("?tab=records&scan_page=2"));
    await userEvent.click(within(await screen.findByRole("navigation", { name: "扫描记录分页" })).getByRole("link", { name: "上一页" }));
    await waitFor(() => expect(history.location.search).toBe("?tab=records"));
    await waitFor(() => expect(within(screen.getByRole("navigation", { name: "扫描记录分页" })).getByText("第 1 / 3 页")).toBeTruthy());
  });

  it("一页放得下时不显示分页", async () => {
    const { library } = setup();
    seedHistory(library, 20);
    renderApp({ path: "/settings/library?tab=records" });
    expect(historyRows(await historyTable())).toHaveLength(20);
    expect(screen.queryByRole("navigation", { name: "扫描记录分页" })).toBeNull();
  });

  it.each([
    ["?scan_page=2", 2],
    ["?scan_page=3", 3],
    ["?scan_page=abc", 1],
    ["?scan_page=0", 1],
    ["?scan_page=1", 1],
    ["?scan_page=-2", 1],
    ["?scan_page=2.5", 1],
    ["?scan_page=1000001", 1],
  ])("地址 %s：请求第 %i 页，不合法的值回到第 1 页", async (search, expectedPage) => {
    const { api, library } = setup();
    seedHistory(library, 45);
    renderApp({ path: `/settings/library?tab=records&${search.slice(1)}` });
    await historyTable();
    const expectedPages = expectedPage === 1 ? [1] : [1, expectedPage];
    expect(api.requestsTo("GET", "/api/v1/scans").map((request) => request.path).sort()).toEqual(expectedPages.map((page) => `/api/v1/scans?page=${page}&page_size=20`));
  });

  it("页码超出末页：用替换历史的方式改到末页，不新增历史项，并显示末页的内容", async () => {
    const { library } = setup();
    seedHistory(library, 45);
    const { history } = renderApp({ path: "/settings/library?tab=records&scan_page=99" });
    await waitFor(() => expect(history.location.search).toBe("?tab=records&scan_page=3"));
    await waitFor(() => expect(historyRows(screen.getByRole("table", { name: "扫描记录" }))).toHaveLength(5));
    expect(within(screen.getByRole("navigation", { name: "扫描记录分页" })).getByText("第 3 / 3 页")).toBeTruthy();
    expect(history.length).toBe(1);
  });

  it("没有扫描时带了页码：回到第 1 页的空态，地址里不再有参数", async () => {
    setup();
    const { history } = renderApp({ path: "/settings/library?tab=records&scan_page=3" });
    expect(await within(await historyRegion()).findByText(/还没有扫描记录/)).toBeTruthy();
    await waitFor(() => expect(history.location.search).toBe("?tab=records"));
    expect(history.length).toBe(1);
  });

  it("读取失败（503）：区段内显示错误（不显示请求 ID）与重试，其他区段不受影响，重试成功后显示记录", async () => {
    const { api, library } = setup();
    seedHistory(library, 2);
    api.on("GET", "/api/v1/scans", () => sampleResponse("errors/database-unavailable"));
    renderApp({ path: "/settings/library?tab=records" });
    const region = await historyRegion();
    // 503 会被自动重试（最多 2 次，带退避），耗尽后才显示错误。
    const alert = await within(region).findByRole("alert", {}, { timeout: 8000 });
    expect(within(alert).queryByText(/请求 ID/)).toBeNull();
    expect(within(screen.getByRole("list", { name: "曲库的处理流程" })).getByRole("link", { name: /^目录：1 个/ })).toBeTruthy();

    api.on("GET", "/api/v1/scans", () => jsonResponse(200, sampleBody("scans/list")));
    await userEvent.click(within(alert).getByRole("button", { name: "重试" }));
    expect(historyRows(await historyTable())).toHaveLength(4);
    expect(within(region).queryByRole("alert")).toBeNull();
  }, 15_000);

  it("已有扫描在运行（200）：留在本页，扫描记录随之刷新并出现这个运行中的扫描", async () => {
    const { library } = setup();
    seedHistory(library, 1);
    renderApp({ path: "/settings/library?tab=records" });
    expect(historyRows(await historyTable())).toHaveLength(1);
    await userEvent.click(screen.getByRole("link", { name: "目录与扫描" }));
    const button = await screen.findByRole("button", { name: "开始扫描改动" });
    // 界面还显示“没有活动扫描”时，别处已经开始了扫描。
    seedScan(library, { started_at: "2026-02-01T00:00:00Z" }, true);
    await userEvent.click(button);
    await screen.findByRole("link", { name: "查看此扫描" });
    await userEvent.click(within(screen.getByRole("navigation", { name: "曲库" })).getByRole("link", { name: "记录" }));

    await waitFor(() => expect(historyRows(screen.getByRole("table", { name: "扫描记录" }))).toHaveLength(2));
    expect(within(rowAt(screen.getByRole("table", { name: "扫描记录" }), 0)).getByText("运行中")).toBeTruthy();
  });

  it("活动扫描结束：记录页的流程条与扫描记录一起更新为结束", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { library } = setup();
    const scan = seedScan(library, { started_at: "2026-02-01T00:00:00Z" }, true);
    renderApp({ path: "/settings/library?tab=records" });
    expect(within(rowAt(await historyTable(), 0)).getByText("运行中")).toBeTruthy();

    library.scans.set(scan.id, { ...scan, status: "failed", finished_at: "2026-02-01T00:03:00Z" });
    library.activeScanId = null;
    await tick(5000);
    expect(await within(screen.getByRole("list", { name: "曲库的处理流程" })).findByRole("link", { name: /^扫描：.*完成$/ })).toBeTruthy();
    await waitFor(() => expect(within(rowAt(screen.getByRole("table", { name: "扫描记录" }), 0)).getByText("失败")).toBeTruthy());
    expect(within(rowAt(screen.getByRole("table", { name: "扫描记录" }), 0)).queryByText("进行中")).toBeNull();
  });

  it("扫描在详情页结束后回到扫描目录页：扫描记录显示终态，不是缓存里的“运行中”", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { library } = setup();
    const scan = seedScan(library, { started_at: "2026-02-01T00:00:00Z" }, true);
    renderApp({ path: "/settings/library?tab=records" });
    expect(within(rowAt(await historyTable(), 0)).getByText("运行中")).toBeTruthy();

    await userEvent.click(within(await historyTable()).getByRole("link", { name: /^查看详情/ }));
    const panel = await statusPanel();
    library.scans.set(scan.id, { ...scan, status: "succeeded", finished_at: "2026-02-01T00:01:00Z" });
    library.activeScanId = null;
    await tick(2000);
    await waitFor(() => expect(within(panel).getByRole("status").textContent).toBe("成功"));

    await userEvent.click(screen.getByRole("link", { name: "返回曲库" }));
    await userEvent.click(within(await screen.findByRole("navigation", { name: "曲库" })).getByRole("link", { name: "记录" }));
    await waitFor(() => expect(within(rowAt(screen.getByRole("table", { name: "扫描记录" }), 0)).getByText("成功")).toBeTruthy());
  });
});

describe("扫描详情：状态", () => {
  const finishedAt = "2026-01-02T00:01:00Z";
  const phases: { label: string; scan: Partial<ScanDTO>; note: RegExp; reconciles: boolean }[] = [
    { label: "运行中", scan: {}, note: /^正在准备…$/, reconciles: false },
    {
      label: "取消请求中",
      scan: { cancel_requested_at: "2026-01-02T00:00:30Z" },
      note: /正在取消，当前步骤完成后将停止/,
      reconciles: false,
    },
    { label: "成功", scan: { status: "succeeded", finished_at: finishedAt }, note: /^扫描完成。$/, reconciles: true },
    { label: "失败", scan: { status: "failed", finished_at: finishedAt }, note: /扫描失败，未扫描的曲目保持不变/, reconciles: false },
    { label: "已取消", scan: { status: "canceled", finished_at: finishedAt, cancel_requested_at: "2026-01-02T00:00:30Z" }, note: /扫描已取消，未扫描的曲目保持不变/, reconciles: false },
    { label: "不完整", scan: { status: "incomplete", finished_at: finishedAt }, note: /部分目录未扫描完成，其中的曲目保持不变。/, reconciles: false },
  ];

  it.each(phases)("$label：旧扫描的阶段说明不混同，没有数据时不伪造百分比或剩余时间", async ({ label, scan: overrides, note }) => {
    const { library } = setup();
    const scan = seedScan(library, overrides);
    renderApp({ path: `/settings/library/scans/${scan.id}` });

    const panel = await statusPanel();
    expect(within(panel).getByRole("status").textContent).toBe(label);
    expect(within(panel).getByText(note)).toBeTruthy();
    // 旧扫描没有服务端进度快照，不能把诊断条数当进度；新扫描的确定进度另测。
    expect(panel.textContent).not.toMatch(/\d+\s*%|预计剩余|ETA/);
    // 六种阶段里只有这一种标签出现。
    for (const other of phases.filter((phase) => phase.label !== label)) {
      expect(within(panel).getByRole("status").textContent).not.toBe(other.label);
    }
    expect(document.title).toBe("扫描详情 · ROOMusic");
  });

  it("显示开始、结束与取消请求时间、诊断数；运行中没有结束时间", async () => {
    const { library } = setup();
    const scan = seedScan(library, { cancel_requested_at: "2026-01-02T00:00:30Z", diagnostics: { total: 3, counts: [{ kind: "parse_failure", count: 3 }] } });
    renderApp({ path: `/settings/library/scans/${scan.id}` });
    const panel = await statusPanel();
    const facts = within(panel).getByText("开始时间").closest("dl");
    if (facts === null) throw new Error("没有找到事实列表");
    expect(within(facts).getByText("结束时间").nextElementSibling?.textContent).toBe("—");
    expect(within(facts).getByText("请求取消")).toBeTruthy();
    expect(within(facts).getByText("3 条")).toBeTruthy();
  });

  it("运行中每 2 秒轮询，读到终态就停止；回到扫描目录页时活动扫描已是最新", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { api, library } = setup();
    const scan = seedScan(library, {}, true);
    renderApp({ path: "/settings/library" });
    await userEvent.click(await screen.findByRole("link", { name: "正在准备" }));
    const panel = await statusPanel();
    expect(within(panel).getByText("运行中")).toBeTruthy();
    const reads = () => api.requestsTo("GET", scanPath(scan)).length;

    const first = reads();
    await tick(2000);
    expect(reads()).toBeGreaterThan(first);
    const second = reads();
    await tick(2000);
    expect(reads()).toBeGreaterThan(second);

    library.scans.set(scan.id, { ...scan, status: "succeeded", finished_at: "2026-01-02T00:01:00Z" });
    library.activeScanId = null;
    await tick(2000);
    await waitFor(() => expect(within(panel).getByRole("status").textContent).toBe("成功"));
    const settled = reads();
    await tick(30_000);
    expect(reads()).toBe(settled);

    // 终态让活动扫描的缓存过期：回到扫描目录页时立刻显示没有活动扫描，而不是等 30 秒的保鲜期或下一次轮询。
    await userEvent.click(screen.getByRole("link", { name: "返回曲库" }));
    expect(await (await processing()).findByRole("button", { name: "开始扫描改动" })).toBeTruthy();
  });

  it("页面隐藏时暂停轮询，重新可见时立刻刷新", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { api, library } = setup();
    const scan = seedScan(library);
    renderApp({ path: `/settings/library/scans/${scan.id}` });
    await statusPanel();
    const reads = () => api.requestsTo("GET", scanPath(scan)).length;

    setVisibility("hidden");
    const hiddenAt = reads();
    await tick(20_000);
    expect(reads()).toBe(hiddenAt);

    setVisibility("visible");
    await waitFor(() => expect(reads()).toBeGreaterThan(hiddenAt));
  });

  it("读到终态之后，晚到的轮询不会把它改回运行中（终态不再请求）", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { api, library } = setup();
    const scan = seedScan(library, { status: "failed", finished_at: "2026-01-02T00:01:00Z" });
    renderApp({ path: `/settings/library/scans/${scan.id}` });
    await statusPanel();
    const first = api.requestsTo("GET", scanPath(scan)).length;
    await tick(60_000);
    expect(api.requestsTo("GET", scanPath(scan))).toHaveLength(first);
  });
});

describe("扫描详情：取消", () => {
  it("取消请求被接受后显示“取消请求中”，不宣称已取消，也不再提供取消按钮", async () => {
    const { api, library } = setup();
    const scan = seedScan(library);
    renderApp({ path: `/settings/library/scans/${scan.id}` });
    await userEvent.click(await screen.findByRole("button", { name: "取消扫描" }));

    const panel = await statusPanel();
    await waitFor(() => expect(within(panel).getByRole("status").textContent).toBe("取消请求中"));
    expect(within(panel).getByText(/正在取消，当前步骤完成后将停止/)).toBeTruthy();
    expect(within(panel).queryByRole("button", { name: /取消扫描|正在请求取消/ })).toBeNull();
    expect(screen.queryByText("已取消")).toBeNull();
    expect(api.requestsTo("POST", `${scanPath(scan)}/cancel`)).toHaveLength(1);
  });

  it("取消时扫描恰好结束（200）：状态面板显示终态，取消按钮消失，不显示成已取消", async () => {
    const { library } = setup();
    const scan = seedScan(library);
    renderApp({ path: `/settings/library/scans/${scan.id}` });
    const cancel = await screen.findByRole("button", { name: "取消扫描" });
    // 界面还是运行中时，扫描已经结束。
    library.scans.set(scan.id, { ...scan, status: "succeeded", finished_at: "2026-01-02T00:01:00Z" });
    await userEvent.click(cancel);
    const panel = await statusPanel();
    await waitFor(() => expect(within(panel).getByRole("status").textContent).toBe("成功"));
    expect(screen.queryByRole("button", { name: "取消扫描" })).toBeNull();
    expect(screen.queryByText("已取消")).toBeNull();
  });

  it("取消失败（503）：显示错误（不显示请求 ID），可以重试", async () => {
    const { api, library } = setup();
    const scan = seedScan(library);
    api.on("POST", `${scanPath(scan)}/cancel`, () => sampleResponse("errors/database-unavailable"));
    renderApp({ path: `/settings/library/scans/${scan.id}` });
    await userEvent.click(await screen.findByRole("button", { name: "取消扫描" }));
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("服务暂时不可用，请稍后重试。")).toBeTruthy();
    expect(within(alert).getByRole("button", { name: "重试" })).toBeTruthy();
    expect(within(await statusPanel()).getByRole("status").textContent).toBe("运行中");
  });
});

describe("扫描详情：诊断", () => {
  const multiple = decodeDiagnosticsPage(sampleBody("scans/diagnostics-multiple-kinds"));

  it("按类别汇总并列出明细：已知类别显示中文名，路径只显示相对路径，没有路径的显示占位", async () => {
    const { library } = setup();
    const scan = seedScan(library, { status: "failed", finished_at: "2026-01-02T00:01:00Z", diagnostics: multiple.summary });
    library.diagnostics.set(scan.id, multiple);
    renderApp({ path: `/settings/library/scans/${scan.id}` });

    const summary = await screen.findByRole("list", { name: "按类别汇总" });
    expect(within(summary).getAllByRole("listitem").map((item) => item.textContent)).toEqual([
      "数据库操作失败1",
      "音频解析失败1",
      "没有读取权限1",
      "格式暂不支持1",
    ]);
    const table = screen.getByRole("table", { name: "诊断明细" });
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(4);
    expect(within(rows[0] as HTMLElement).getByText("disc-1/01.flac").tagName).toBe("CODE");
    expect(within(rows[0] as HTMLElement).getByText("音频文件解析失败")).toBeTruthy();
    expect(within(rows[2] as HTMLElement).getAllByRole("cell")[2]?.textContent).toBe("—");
  });

  it("未知的诊断类别原样显示，不让界面出错", async () => {
    const { library } = setup();
    const scan = seedScan(library, { status: "incomplete", finished_at: "2026-01-02T00:01:00Z" });
    const unknown = decodeDiagnosticsPage(
      withValue(withValue(sampleBody("scans/diagnostics"), ["items", 0, "kind"], "brand_new_kind"), ["summary", "counts", 0, "kind"], "brand_new_kind"),
    );
    library.diagnostics.set(scan.id, unknown);
    renderApp({ path: `/settings/library/scans/${scan.id}` });
    const summary = await screen.findByRole("list", { name: "按类别汇总" });
    expect(within(summary).getByText("brand_new_kind")).toBeTruthy();
    const table = screen.getByRole("table", { name: "诊断明细" });
    expect(within(table).getAllByText("brand_new_kind").length).toBeGreaterThan(0);
  });

  it("没有诊断：运行中与已结束分别说明", async () => {
    const { library } = setup();
    const running = seedScan(library);
    renderApp({ path: `/settings/library/scans/${running.id}` });
    expect(await screen.findByText("目前未发现需要检查的问题。")).toBeTruthy();
    expect(screen.queryByRole("table", { name: "诊断明细" })).toBeNull();
  });

  it("已结束的扫描没有诊断：说明本次没有发现问题", async () => {
    const { library } = setup();
    const done = seedScan(library, { status: "succeeded", finished_at: "2026-01-02T00:01:00Z" });
    renderApp({ path: `/settings/library/scans/${done.id}` });
    expect(await screen.findByText("本次扫描未发现需要检查的问题。")).toBeTruthy();
  });

  it("诊断总数超过明细上限时，提示只显示前 100 条", async () => {
    const { library } = setup();
    const scan = seedScan(library, { status: "failed", finished_at: "2026-01-02T00:01:00Z", diagnostics: { total: 150, counts: [{ kind: "parse_failure", count: 150 }] } });
    library.diagnostics.set(scan.id, {
      items: Array.from({ length: 100 }, (_, index) => ({ id: String(index + 1), kind: "parse_failure", path: `disc/${index + 1}.flac`, message: "音频文件解析失败" })),
      summary: { total: 150, counts: [{ kind: "parse_failure", count: 150 }] },
    });
    renderApp({ path: `/settings/library/scans/${scan.id}` });
    expect(await screen.findByText("共 150 条诊断，只显示前 100 条明细。")).toBeTruthy();
  });

  it("不轮询诊断：运行中手动刷新，扫描结束时自动刷新一次", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { api, library } = setup();
    const scan = seedScan(library, { diagnostics: { total: 0, counts: [] } });
    renderApp({ path: `/settings/library/scans/${scan.id}` });
    await screen.findByText("目前未发现需要检查的问题。");
    const reads = () => api.requestsTo("GET", `${scanPath(scan)}/diagnostics`).length;
    expect(reads()).toBe(1);

    // 轮询状态不会带动诊断请求。
    await tick(6000);
    expect(reads()).toBe(1);

    // 手动刷新。
    library.diagnostics.set(scan.id, decodeDiagnosticsPage(sampleBody("scans/diagnostics")));
    await userEvent.click(screen.getByRole("button", { name: "刷新诊断" }));
    expect(await screen.findByRole("table", { name: "诊断明细" })).toBeTruthy();
    expect(reads()).toBe(2);

    // 扫描结束：自动刷新一次，之后不再请求。
    library.scans.set(scan.id, { ...scan, status: "succeeded", finished_at: "2026-01-02T00:01:00Z" });
    await tick(2000);
    await waitFor(() => expect(reads()).toBe(3));
    await tick(30_000);
    expect(reads()).toBe(3);
  });

  it("一进来就是已结束的扫描：诊断只加载一次", async () => {
    const { api, library } = setup();
    const scan = seedScan(library, { status: "failed", finished_at: "2026-01-02T00:01:00Z" });
    renderApp({ path: `/settings/library/scans/${scan.id}` });
    await screen.findByText("本次扫描未发现需要检查的问题。");
    expect(api.requestsTo("GET", `${scanPath(scan)}/diagnostics`)).toHaveLength(1);
  });
});

describe("扫描详情：访问", () => {
  it("扫描 ID 不是 UUID：直接显示“扫描不存在”，不发任何扫描请求", async () => {
    const { api } = setup();
    renderApp({ path: "/settings/library/scans/not-a-uuid" });
    expect(await heading("扫描不存在")).toBeTruthy();
    expect(api.requests.filter((request) => request.path.includes("/api/v1/scans/"))).toHaveLength(0);
    expect(screen.getByRole("link", { name: "返回曲库" })).toBeTruthy();
  });

  it("扫描 ID 是 UUID 但服务器返回 404：同样显示“扫描不存在”，不显示诊断区段", async () => {
    setup();
    renderApp({ path: "/settings/library/scans/00000000-0000-4000-8000-0000000000ff" });
    expect(await heading("扫描不存在")).toBeTruthy();
    expect(screen.queryByRole("heading", { level: 2, name: "诊断" })).toBeNull();
  });

  it("成员访问：显示“需要管理员权限”，不请求扫描与诊断", async () => {
    const { api, library } = setup({ role: "user" });
    const scan = seedScan(library);
    renderApp({ path: `/settings/library/scans/${scan.id}` });
    expect(await heading("需要管理员权限")).toBeTruthy();
    expect(api.requests.filter((request) => request.path.includes("/api/v1/scans/"))).toHaveLength(0);
  });

  it("读取失败（503）：显示错误（不显示请求 ID）与重试，重试成功后显示状态", async () => {
    const { api, library } = setup();
    const scan = seedScan(library);
    let failing = true;
    api.on("GET", scanPath(scan), () => (failing ? sampleResponse("errors/database-unavailable") : jsonResponse(200, library.scans.get(scan.id))));
    renderApp({ path: `/settings/library/scans/${scan.id}` });
    const alert = await screen.findByRole("alert", {}, { timeout: 8000 });
    expect(within(alert).queryByText(/请求 ID/)).toBeNull();
    failing = false;
    await userEvent.click(within(alert).getByRole("button", { name: "重试" }));
    expect(within(await statusPanel()).getByText("运行中")).toBeTruthy();
  }, 15_000);
});

describe("概览里的入口", () => {
  it("管理员的概览有进入扫描目录与目录管理的链接，活动扫描可进入详情", async () => {
    const { library } = setup();
    const scan = seedScan(library, {}, true);
    renderApp({ path: "/" });
    const table = await screen.findByRole("region", { name: "资料库状态" });
    // 状态表里：扫描一行（进行中）进入扫描详情，音乐目录一行进入扫描目录。
    const scanLink = await within(table).findByRole("link", { name: /^扫描/ });
    expect(scanLink.getAttribute("href")).toBe(`/settings/library/scans/${scan.id}`);
    expect((await within(table).findByRole("link", { name: /^音乐目录/ })).getAttribute("href")).toBe("/settings/library");
    // 配置入口已移出主导航；概览里进入扫描目录的入口只有音乐目录这一行。
    const hrefs = screen.getAllByRole("link").map((link) => link.getAttribute("href"));
    expect(hrefs.filter((href) => href === "/settings/library")).toHaveLength(1);
  });

  it("成员的概览只看到扫描状态，没有管理链接", async () => {
    const { library } = setup({ role: "user" });
    seedScan(library, {}, true);
    renderApp({ path: "/" });
    const table = await screen.findByRole("region", { name: "资料库状态" });
    expect(await within(table).findByRole("progressbar", { name: "扫描进度" })).toBeTruthy();
    expect(within(table).queryByRole("link", { name: /^扫描/ })).toBeNull();
    expect(within(table).queryByRole("link", { name: /^音乐目录/ })).toBeNull();
    expect(screen.queryAllByRole("link").filter((link) => link.getAttribute("href")?.startsWith("/settings/library"))).toHaveLength(0);
  });
});
