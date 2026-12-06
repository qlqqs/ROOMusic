import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { albumGroup } from "../test/catalog-data";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { installCatalogApi } from "../test/fake-catalog";
import { installGovernanceApi } from "../test/fake-governance";
import { jsonResponse } from "../test/http";
import { albumAdminActions, chooseAlbumAction } from "../test/album-actions";
import { renderApp } from "../test/render-app";

// 专辑页“更多操作 › 复制整理信息”（仅管理员）：读专辑整理报告，复制成 ```json 代码块；超长或不能复制时下载，结果弹在顶部。
const album = () => albumGroup(1, { title: "Sample Symphonies", artist: "Sample Orchestra", year: 1998 });
const reportPath = (groupId: string) => `/api/v1/admin/diagnostics/release-groups/${groupId}`;
const report = (groupId: string, note = "sample") => ({
  generated_at: "2026-01-01T00:00:02Z",
  group_id: groupId,
  releases: [{ release_id: "r1", title: "Sample Symphonies", common_tags: [{ key: "COMMENT", value: note }], files: [] }],
});
const fenced = (body: unknown) => `\`\`\`json\n${JSON.stringify(body, null, 2)}\n\`\`\`\n`;

function setup(role: "admin" | "user" = "admin") {
  const api = installFakeApi();
  installFakeSession(api, { current: role === "user" ? "listener" : "curator" });
  installOverviewApi(api);
  const catalog = installCatalogApi(api, { groups: [album()] });
  installGovernanceApi(api, catalog);
  return api;
}

function captureDownloads() {
  const createObjectURL = vi.fn<(blob: Blob) => string>().mockReturnValue("blob:curation");
  vi.stubGlobal("URL", class extends URL {
    static createObjectURL = createObjectURL;
    static revokeObjectURL = vi.fn();
  });
  const downloads: string[] = [];
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
    downloads.push(this.download);
  });
  return downloads;
}

const heading = () => screen.findByRole("heading", { level: 1, name: "Sample Symphonies" });

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("复制整理信息", () => {
  it("普通成员看不到这一项，也不请求报告接口", async () => {
    const api = setup("user");
    renderApp({ path: `/albums/${album().id}` });
    await heading();
    expect(await albumAdminActions(userEvent.setup())).toEqual([]);
    expect(api.requestsTo("GET", /\/admin\/diagnostics\/release-groups\//)).toHaveLength(0);
  });

  it("管理员复制成 JSON 代码块，顶部提示已复制", async () => {
    const api = setup();
    const groupId = album().id;
    api.on("GET", reportPath(groupId), () => jsonResponse(200, report(groupId)));
    vi.stubGlobal("isSecureContext", true);
    vi.stubGlobal("ClipboardItem", undefined);
    const user = userEvent.setup();
    const writeText = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue(undefined);
    renderApp({ path: `/albums/${groupId}` });
    await heading();
    expect(await albumAdminActions(user)).toContain("复制整理信息");
    await chooseAlbumAction(user, "复制整理信息");
    expect(await screen.findByText("已复制整理信息")).toBeTruthy();
    expect(writeText).toHaveBeenCalledExactlyOnceWith(fenced(report(groupId)));
    expect(api.requestsTo("GET", reportPath(groupId))).toHaveLength(1);
  });

  it("交给 ClipboardItem 的内容超长时不写剪贴板，改为下载并照实提示", async () => {
    const api = setup();
    const groupId = album().id;
    const long = report(groupId, "x".repeat(60001));
    api.on("GET", reportPath(groupId), () => jsonResponse(200, long));
    vi.stubGlobal("isSecureContext", true);
    vi.stubGlobal("ClipboardItem", class {
      constructor(readonly items: Record<string, Promise<Blob>>) {}
    });
    const user = userEvent.setup();
    // 剪贴板等交出的 Promise：超长时它拒绝，写入随之失败。
    const write = vi.spyOn(navigator.clipboard, "write").mockImplementation(async (items) => {
      await (items[0] as unknown as { items: Record<string, Promise<Blob>> }).items["text/plain"];
    });
    const downloads = captureDownloads();
    renderApp({ path: `/albums/${groupId}` });
    await heading();
    await chooseAlbumAction(user, "复制整理信息");
    expect(await screen.findByText("内容较长，已下载为文件，请拖进 issue")).toBeTruthy();
    expect(write).toHaveBeenCalledTimes(1);
    expect(downloads).toEqual(["roomusic-curation-2026-01-01T00-00-02Z.json"]);
  });

  it("不能用剪贴板时菜单项是“下载整理信息”，下载后提示拖进 issue", async () => {
    const api = setup();
    const groupId = album().id;
    api.on("GET", reportPath(groupId), () => jsonResponse(200, report(groupId)));
    vi.stubGlobal("isSecureContext", false);
    const downloads = captureDownloads();
    const user = userEvent.setup();
    renderApp({ path: `/albums/${groupId}` });
    await heading();
    await chooseAlbumAction(user, "下载整理信息");
    expect(await screen.findByText("已下载整理信息，请把文件拖进 issue")).toBeTruthy();
    expect(downloads).toEqual(["roomusic-curation-2026-01-01T00-00-02Z.json"]);
  });

  it("读取失败时顶部显示后端的错误文字", async () => {
    const api = setup();
    const groupId = album().id;
    api.on("GET", reportPath(groupId), () => jsonResponse(400, { error: { code: "invalid_release_group", message: "专辑编号无效。" }, request_id: "sample-request" }));
    vi.stubGlobal("isSecureContext", true);
    vi.stubGlobal("ClipboardItem", undefined);
    const user = userEvent.setup();
    const writeText = vi.spyOn(navigator.clipboard, "writeText");
    renderApp({ path: `/albums/${groupId}` });
    await heading();
    await chooseAlbumAction(user, "复制整理信息");
    const alert = await screen.findByRole("alert");
    await waitFor(() => expect(alert.textContent).toContain("无法获取整理信息"));
    expect(within(alert).getByText(/专辑编号无效/)).toBeTruthy();
    expect(writeText).not.toHaveBeenCalled();
  });
});
