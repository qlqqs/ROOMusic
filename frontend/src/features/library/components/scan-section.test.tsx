import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { sampleBody } from "../../../test/api-samples";
import { installFakeApi, installFakeSession } from "../../../test/fake-api";
import { installLibraryApi, seedScan } from "../../../test/fake-library";
import { jsonResponse, type RecordedRequest } from "../../../test/http";
import { processStart } from "../../../test/process-action";
import { renderApp } from "../../../test/render-app";
import { decodeScanReport } from "../api/decoders";

const scanModes = [
  { mode: "incremental", name: "扫描改动", body: undefined },
  { mode: "full", name: "全部重新扫描", body: { mode: "full" } },
] as const;

function setup() {
  const api = installFakeApi();
  installFakeSession(api, { current: "curator" });
  const library = installLibraryApi(api);
  return { api, library };
}

async function openFullScanConfirmation(user: ReturnType<typeof userEvent.setup>) {
  const processing = within(await screen.findByRole("region", { name: "全库处理" }));
  await user.click(await processStart(processing, "全部重新扫描"));
  return within(await screen.findByRole("dialog", { name: "全部重新扫描？" }));
}

async function requestScan(mode: (typeof scanModes)[number]["mode"], user: ReturnType<typeof userEvent.setup>) {
  if (mode === "incremental") {
    await user.click(await screen.findByRole("button", { name: "开始扫描改动" }));
    return;
  }
  const dialog = await openFullScanConfirmation(user);
  await user.click(dialog.getByRole("button", { name: "全部重新扫描" }));
}

function expectScanRequest(request: RecordedRequest | undefined, body: { mode: "full" } | undefined) {
  if (request === undefined) throw new Error("没有发出开始扫描请求");
  expect(request.method).toBe("POST");
  expect(request.path).toBe("/api/v1/scans");
  expect(request.body).toEqual(body);
  expect(request.init.body).toBe(body === undefined ? undefined : JSON.stringify(body));
  expect(request.headers.get("Content-Type")).toBe(body === undefined ? null : "application/json");
}

describe.each(scanModes)("全库处理：$name", ({ mode, body }) => {
  it("202 新建扫描后留在曲库，按钮发出约定的真实请求", async () => {
    const { api, library } = setup();
    const user = userEvent.setup();
    const { history } = renderApp({ path: "/settings/library" });
    const processing = within(await screen.findByRole("region", { name: "全库处理" }));
    if (mode === "full") {
      const dialog = await openFullScanConfirmation(user);
      expect(dialog.getByRole("heading", { name: "全部重新扫描？" })).toBeTruthy();
      expect(dialog.getAllByRole("paragraph").map((paragraph) => paragraph.textContent)).toEqual([
        "重新扫描整个曲库。启用自动整理时，只有内容发生变化的专辑会进入模型处理。",
        "如需让模型单独重做，请使用“全部重新修正”或“全部重新判断”。",
      ]);
      expect(api.requestsTo("POST", "/api/v1/scans")).toHaveLength(0);
      await user.click(dialog.getByRole("button", { name: "取消" }));
      expect(screen.queryByRole("dialog", { name: "全部重新扫描？" })).toBeNull();
      expect(api.requestsTo("POST", "/api/v1/scans")).toHaveLength(0);
    }
    await requestScan(mode, user);

    const detail = await processing.findByRole("link", { name: "正在准备" });
    expect(detail.getAttribute("href")).toBe(`/settings/library/scans/${library.activeScanId}`);
    expect(history.location.pathname).toBe("/settings/library");
    const requests = api.requestsTo("POST", "/api/v1/scans");
    expect(requests).toHaveLength(1);
    expectScanRequest(requests[0], body);
    expect(library.scans.get(library.activeScanId ?? "")?.mode).toBe(mode);
    await user.click(detail);
    const details = await screen.findByRole("region", { name: "状态" });
    expect(within(details).queryByText("全部重新读取") !== null).toBe(mode === "full");
  });

  it("200 返回已有扫描时留在本页，不覆盖服务端实际模式", async () => {
    const { api, library } = setup();
    const { history } = renderApp({ path: "/settings/library" });
    await screen.findByRole("button", { name: "开始扫描改动" });
    // 按钮仍显示空闲时，另一个客户端已经以不同模式开始扫描。
    const existing = seedScan(library, { mode: mode === "full" ? "incremental" : "full" }, true);
    await requestScan(mode, userEvent.setup());

    expect(await screen.findByText(/已有扫描正在运行。/)).toBeTruthy();
    expect(history.location.pathname).toBe("/settings/library");
    expect(screen.getByRole("link", { name: "查看此扫描" }).getAttribute("href")).toBe(`/settings/library/scans/${existing.id}`);
    expect(library.scans.size).toBe(1);
    const requests = api.requestsTo("POST", "/api/v1/scans");
    expect(requests).toHaveLength(1);
    expectScanRequest(requests[0], body);

    await userEvent.click(screen.getByRole("link", { name: "查看此扫描" }));
    expect(await screen.findByRole("heading", { level: 1, name: "扫描详情" })).toBeTruthy();
    const status = await screen.findByRole("region", { name: "状态" });
    expect(within(status).queryByText("全部重新读取") !== null).toBe(existing.mode === "full");
  });

  it("失败后的重试沿用失败模式，两次实际请求的请求体一致", async () => {
    const { api, library } = setup();
    library.startScanFailure = jsonResponse(503, {
      error: { code: "scan_coordination_unavailable", message: "暂时无法协调扫描任务" },
      request_id: "scan-mode-retry",
    });
    const { history } = renderApp({ path: "/settings/library" });
    await requestScan(mode, userEvent.setup());

    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("暂时无法协调扫描任务，请稍后重试。")).toBeTruthy();
    expect(history.location.pathname).toBe("/settings/library");
    expect(library.activeScanId).toBeNull();
    expect(api.requestsTo("POST", "/api/v1/scans")).toHaveLength(1);
    expectScanRequest(api.requestsTo("POST", "/api/v1/scans")[0], body);

    library.startScanFailure = null;
    await userEvent.click(within(alert).getByRole("button", { name: "重试" }));
    const detail = await screen.findByRole("link", { name: "正在准备" });
    expect(detail.getAttribute("href")).toBe(`/settings/library/scans/${library.activeScanId}`);
    expect(history.location.pathname).toBe("/settings/library");
    const requests = api.requestsTo("POST", "/api/v1/scans");
    expect(requests).toHaveLength(2);
    for (const request of requests) expectScanRequest(request, body);
    expect(library.scans.get(library.activeScanId ?? "")?.mode).toBe(mode);
  });
});

describe("扫描记录与详情的模式标签", () => {
  it.each(["incremental", "full"] as const)("%s 只在全量模式下显示“全部重新读取”标签", async (mode) => {
    const { library } = setup();
    const scan = seedScan(library, { mode, status: "succeeded", finished_at: "2026-01-02T00:01:00Z" });
    const { history } = renderApp({ path: "/settings/library?tab=records" });

    const table = await screen.findByRole("table", { name: "扫描记录" });
    expect(within(table).queryByText("全部重新读取") !== null).toBe(mode === "full");
    await userEvent.click(within(table).getByRole("link", { name: /查看详情/ }));
    expect(await screen.findByRole("heading", { level: 1, name: "扫描详情" })).toBeTruthy();
    await waitFor(() => expect(history.location.pathname).toBe(`/settings/library/scans/${scan.id}`));
    const status = await screen.findByRole("region", { name: "状态" });
    expect(within(status).getByText("成功")).toBeTruthy();
    expect(within(status).queryByText("全部重新读取") !== null).toBe(mode === "full");
  });
});

it("扫描报告显示等待写完的文件数", async () => {
  const { api, library } = setup();
  const scan = seedScan(library, { status: "succeeded", report_status: "ready", finished_at: "2026-01-02T00:01:00Z" });
  const report = decodeScanReport(sampleBody("scan-feedback/report-ready"));
  api.on("GET", `/api/v1/scans/${scan.id}/report`, () => jsonResponse(200, {
    ...report,
    scan_run_id: scan.id,
    files: { ...report.files, waiting_for_write: 3 },
  }));
  renderApp({ path: `/settings/library/scans/${scan.id}` });

  const region = await screen.findByRole("region", { name: "扫描报告" });
  expect(await within(region).findByText(/等待 3 个文件写入完成/)).toBeTruthy();
});
