import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { COMMUNITY } from "../features/insights/components/community-links";
import { draftOf, getDockState, resetDock, saveDraft, setDockConversation, setDockOpen } from "../features/steward/dock-store";
import { stewardKeys } from "../features/steward/query-keys";
import { decodeUpdateCheck } from "../features/system/api/decoders";
import { decode as d } from "../shared/api";
import { sampleBody } from "../test/api-samples";
import { deferred } from "../test/deferred";
import { installFakeApi, installFakeSession } from "../test/fake-api";
import { conversationOf, installStewardApi, settingsOf, type StewardFake } from "../test/fake-steward";
import { jsonResponse, sampleResponse } from "../test/http";
import { renderApp } from "../test/render-app";

const statusPath = "/api/v1/admin/insights";
const ackPath = "/api/v1/admin/insights/notice-acknowledgement";
const aboutPath = "/api/v1/system/about";
const versionPath = "/api/v1/system/version";
const diagnosticsPath = "/api/v1/admin/diagnostics";
const updatePath = "/api/v1/admin/update-check";
const repo = "https://github.com/qlqqs/ROOMusic";
const version = "0.8.13";
const updateLinkName = "有新版本 0.8.14，查看更新说明";
const commit = "b6654580039af4cd484397f8d5d42de14eca3641";
const enabledBody = d.defineDecoder(d.object({ enabled: d.boolean() }));
type Status = Record<string, unknown> & { enabled: boolean; forced_off: boolean; notice_acknowledged: boolean };

function setup({ current = "curator", status = {} }: { current?: "curator" | "listener"; status?: Partial<Status> } = {}) {
  const api = installFakeApi();
  installFakeSession(api, { current });
  let state = { ...(sampleBody("insights/status") as Status), ...status };
  api.on("GET", statusPath, () => jsonResponse(200, state));
  api.on("PUT", statusPath, ({ body }) => {
    if (state.forced_off) return jsonResponse(409, { error: { code: "insights_forced_off", message: "匿名统计已在部署设置中停用。" }, request_id: "r" });
    state = { ...state, enabled: enabledBody(body).enabled };
    return jsonResponse(200, state);
  });
  api.on("POST", ackPath, () => {
    state = { ...state, notice_acknowledged: true };
    return new Response(null, { status: 204 });
  });
  api.on("GET", aboutPath, () => jsonResponse(200, sampleBody("insights/about")));
  return api;
}

function setupAbout(current: "curator" | "listener", update: "status" | "no-update" | "forced-off" | "failed" = "no-update") {
  const api = setup({ current });
  api.on("GET", versionPath, () => jsonResponse(200, { version, commit }));
  api.on("GET", updatePath, () => sampleResponse(`update-check/${update}`));
  return api;
}

function renderAbout(current: "curator" | "listener" = "curator", update?: Parameters<typeof setupAbout>[1]) {
  const api = setupAbout(current, update);
  renderApp({ path: "/settings/about" });
  return api;
}

describe("匿名统计", () => {
  it("概览说明：管理员“知道了”后记为已确认、不再显示", async () => {
    const user = userEvent.setup();
    const api = setup();
    renderApp({ path: "/" });
    expect(await screen.findByText(/每天向项目发送一次匿名统计/)).toBeTruthy();
    expect(screen.getByRole("link", { name: "查看发送内容" }).getAttribute("href")).toBe("/settings/insights");
    await user.click(screen.getByRole("button", { name: "知道了" }));
    await waitFor(() => expect(screen.queryByText(/每天向项目发送一次匿名统计/)).toBeNull());
    expect(api.requestsTo("POST", ackPath)).toHaveLength(1);
    expect(api.requestsTo("PUT", statusPath)).toHaveLength(0);
  });

  it("概览说明：“停用统计”先关开关再确认", async () => {
    const user = userEvent.setup();
    const api = setup();
    renderApp({ path: "/" });
    await user.click(await screen.findByRole("button", { name: "停用统计" }));
    await waitFor(() => expect(api.requestsTo("POST", ackPath)).toHaveLength(1));
    expect(api.requestsTo("PUT", statusPath).map(({ body }) => body)).toEqual([{ enabled: false }]);
    await waitFor(() => expect(screen.queryByText(/每天向项目发送一次匿名统计/)).toBeNull());
  });

  it("已确认后不显示说明", async () => {
    setup({ status: { notice_acknowledged: true } });
    renderApp({ path: "/" });
    expect(await screen.findByRole("heading", { level: 1, name: "概览" })).toBeTruthy();
    expect(screen.queryByText(/每天向项目发送一次匿名统计/)).toBeNull();
  });

  it("成员看不到说明，也不请求管理接口", async () => {
    const api = setup({ current: "listener" });
    renderApp({ path: "/" });
    expect(await screen.findByRole("heading", { level: 1, name: "概览" })).toBeTruthy();
    expect(screen.queryByText(/每天向项目发送一次匿名统计/)).toBeNull();
    expect(api.requestsTo("GET", statusPath)).toHaveLength(0);
  });

  it("设置页：开关、上次发送与完整载荷", async () => {
    const user = userEvent.setup();
    const api = setup();
    renderApp({ path: "/settings/insights" });
    const toggle = await screen.findByRole<HTMLInputElement>("switch", { name: "发送匿名统计" });
    expect(toggle.checked).toBe(true);
    expect(screen.getByText(/尚未发送。最早将在/)).toBeTruthy();
    const payload = screen.getByLabelText("将要发送的内容");
    expect(payload.textContent).toContain('"instance_id": "00000000-0000-4000-8000-000000000001"');
    expect(payload.textContent).toContain('"tracks": "0"');
    await user.click(toggle);
    await waitFor(() => expect(toggle.checked).toBe(false));
    expect(api.requestsTo("PUT", statusPath).map(({ body }) => body)).toEqual([{ enabled: false }]);
  });

  it("部署层关闭时开关不可改，说明原因", async () => {
    setup({ status: { forced_off: true, enabled: true } });
    renderApp({ path: "/settings/insights" });
    const toggle = await screen.findByRole<HTMLInputElement>("switch", { name: "发送匿名统计" });
    expect(toggle.disabled).toBe(true);
    expect(toggle.checked).toBe(false);
    expect(screen.getByText(/ROOMUSIC_INSIGHTS_DISABLED/)).toBeTruthy();
  });
});

describe("设置 › 关于", () => {
  afterEach(() => vi.restoreAllMocks());

  it("成员看到项目与反馈链接，没有版本、诊断信息或检查新版本开关", async () => {
    const api = renderAbout("listener");
    const project = within(await screen.findByRole("region", { name: "项目" }));
    const feedback = within(screen.getByRole("region", { name: "反馈" }));
    const links = [
      ["源代码", repo],
      ["更新说明", `${repo}/releases`],
      ["许可 AGPL-3.0", "https://www.gnu.org/licenses/agpl-3.0.html"],
      ["第三方许可", `${repo}/blob/main/THIRD-PARTY-NOTICES.md`],
    ] as const;
    for (const [name, href] of links) {
      expect(project.getByRole("link", { name }).getAttribute("href")).toBe(href);
    }
    expect(feedback.getByRole("link", { name: "反馈问题" }).getAttribute("href")).toBe(`${repo}/issues/new?template=bug_report.yml`);
    const community = within(screen.getByRole("region", { name: "社群" }));
    expect(community.getByText(COMMUNITY.qqGroup)).toBeTruthy();
    expect(community.queryByRole("button", { name: /QQ 群号/ })).toBeNull();
    expect(community.queryByRole("link", { name: /QQ/ })).toBeNull();
    const discussions = community.getByRole("link", { name: "讨论区" });
    expect(discussions.getAttribute("href")).toBe("https://github.com/qlqqs/ROOMusic/discussions");
    expect(discussions.getAttribute("target")).toBe("_blank");
    const main = within(screen.getByRole("main"));
    expect(main.queryByText("版本")).toBeNull();
    expect(main.queryByText(version)).toBeNull();
    expect(main.queryByRole("link", { name: "b665458" })).toBeNull();
    expect(main.queryByRole("button", { name: /诊断信息/ })).toBeNull();
    expect(main.queryByRole("switch", { name: "检查新版本" })).toBeNull();
    expect(api.requestsTo("GET", versionPath)).toHaveLength(0);
    expect(api.requestsTo("GET", diagnosticsPath)).toHaveLength(0);
    expect(api.requestsTo("GET", updatePath)).toHaveLength(0);
  });

  it("管理员看到版本、commit 和带版本的反馈链接", async () => {
    renderAbout();
    const about = within(await screen.findByRole("region", { name: "ROOMusic" }));
    expect(await about.findByText(version)).toBeTruthy();
    expect(about.getByRole("link", { name: "b665458" }).getAttribute("href")).toBe(`${repo}/commit/${commit}`);
    const project = within(screen.getByRole("region", { name: "项目" }));
    const feedback = within(screen.getByRole("region", { name: "反馈" }));
    expect(project.getByRole("link", { name: `${version} 的更新说明` }).getAttribute("href")).toBe(`${repo}/releases/tag/v${version}`);
    expect(feedback.getByRole("link", { name: "反馈问题" }).getAttribute("href")).toBe(`${repo}/issues/new?template=bug_report.yml&version=${version}+%28b665458%29`);
  });

  it("管理员看到新版本号，可在新标签页打开该版本的更新说明", async () => {
    renderAbout("curator", "status");
    const about = within(await screen.findByRole("region", { name: "ROOMusic" }));
    const link = await about.findByRole("link", { name: updateLinkName });
    expect(link.textContent).toBe("有新版本 0.8.14");
    expect(link.getAttribute("href")).toBe(`${repo}/releases/tag/v0.8.14`);
    expect(link.getAttribute("target")).toBe("_blank");
  });

  it("开关发送 PUT，关闭时隐藏新版本，重新开启后恢复提示", async () => {
    const user = userEvent.setup();
    const api = renderAbout("curator", "status");
    const status = decodeUpdateCheck(sampleBody("update-check/status"));
    api.on("PUT", updatePath, ({ body }) => jsonResponse(200,
      enabledBody(body).enabled ? status : { ...status, enabled: false, update_available: false, latest_version: null, release_url: null },
    ));
    const toggle = await screen.findByRole<HTMLInputElement>("switch", { name: "检查新版本" });
    expect(toggle.checked).toBe(true);
    expect(screen.getByRole("link", { name: updateLinkName })).toBeTruthy();

    await user.click(toggle);
    await waitFor(() => {
      expect(toggle.checked).toBe(false);
      expect(toggle.disabled).toBe(false);
      expect(screen.queryByRole("link", { name: updateLinkName })).toBeNull();
    });
    await user.click(toggle);
    expect(await screen.findByRole("link", { name: updateLinkName })).toBeTruthy();
    expect(toggle.checked).toBe(true);
    expect(api.requestsTo("PUT", updatePath).map(({ body }) => body)).toEqual([{ enabled: false }, { enabled: true }]);
  });

  it("部署关闭时开关不可改，说明关联到该开关", async () => {
    const api = renderAbout("curator", "forced-off");
    const toggle = await screen.findByRole<HTMLInputElement>("switch", { name: "检查新版本" });
    expect(toggle.disabled).toBe(true);
    expect(toggle.checked).toBe(false);
    const description = document.getElementById(toggle.getAttribute("aria-describedby") ?? "");
    expect(description?.textContent).toContain("已由部署配置（ROOMUSIC_UPDATE_CHECK_DISABLED）关闭");
    await userEvent.click(toggle);
    expect(api.requestsTo("PUT", updatePath)).toHaveLength(0);
  });

  it("上一次检查失败时显示失败说明并保留新版本提示", async () => {
    renderAbout("curator", "failed");
    const toggle = await screen.findByRole<HTMLInputElement>("switch", { name: "检查新版本" });
    const description = document.getElementById(toggle.getAttribute("aria-describedby") ?? "");
    expect(description?.textContent).toContain("检查失败，将于明天重试");
    expect(screen.getByRole("link", { name: updateLinkName })).toBeTruthy();
  });

  it("能用剪贴板时点击 QQ 群这一行复制群号，读屏名换成已复制", async () => {
    const user = userEvent.setup();
    vi.stubGlobal("isSecureContext", true);
    const writeText = vi.spyOn(navigator.clipboard, "writeText");
    renderAbout("listener");
    const community = within(await screen.findByRole("region", { name: "社群" }));
    await user.click(community.getByRole("button", { name: `复制 QQ 群号 ${COMMUNITY.qqGroup}` }));
    expect(await community.findByRole("button", { name: `已复制 QQ 群号 ${COMMUNITY.qqGroup}` })).toBeTruthy();
    expect(writeText).toHaveBeenCalledExactlyOnceWith(COMMUNITY.qqGroup);
  });

  it("管理员点击后复制带 JSON 围栏的诊断报告并更新按钮读屏名", async () => {
    const user = userEvent.setup();
    vi.stubGlobal("isSecureContext", true);
    vi.stubGlobal("ClipboardItem", undefined);
    const writeText = vi.spyOn(navigator.clipboard, "writeText");
    const api = renderAbout();
    await user.click(await screen.findByRole("button", { name: "复制诊断信息" }));
    expect(await screen.findByRole("button", { name: "已复制诊断信息" })).toBeTruthy();
    expect(writeText).toHaveBeenCalledExactlyOnceWith(`\`\`\`json\n${JSON.stringify(sampleBody("diagnostics/admin"), null, 2)}\n\`\`\`\n`);
    expect(api.requestsTo("GET", diagnosticsPath)).toHaveLength(1);
  });

  it("诊断接口返回 503 时显示错误提示", async () => {
    const user = userEvent.setup();
    vi.stubGlobal("isSecureContext", true);
    vi.stubGlobal("ClipboardItem", undefined);
    const writeText = vi.spyOn(navigator.clipboard, "writeText");
    const api = renderAbout();
    api.on("GET", diagnosticsPath, () => jsonResponse(503, {
      error: { code: "diagnostics_unavailable", message: "暂时无法加载诊断信息。" },
      request_id: "sample-request",
    }));
    await user.click(await screen.findByRole("button", { name: "复制诊断信息" }));
    expect((await screen.findByRole("alert")).textContent).toContain("无法获取诊断信息");
    expect(writeText).not.toHaveBeenCalled();
  });

  it("ClipboardItem 写入先被拒绝、诊断接口随后返回 503 时显示错误且没有未处理拒绝", async () => {
    const user = userEvent.setup();
    vi.stubGlobal("isSecureContext", true);
    vi.stubGlobal("ClipboardItem", class {
      constructor(readonly items: Record<string, Promise<Blob>>) {}
    });
    const write = vi.spyOn(navigator.clipboard, "write").mockRejectedValue(new DOMException("剪贴板权限被拒绝", "NotAllowedError"));
    const response = deferred<Response>();
    const api = renderAbout();
    api.on("GET", diagnosticsPath, () => response.promise);

    await user.click(await screen.findByRole("button", { name: "复制诊断信息" }));
    await waitFor(() => expect(write).toHaveBeenCalledExactlyOnceWith([expect.any(ClipboardItem)]));
    expect(screen.getByRole("button", { name: "正在复制诊断信息" })).toBeTruthy();

    // 剪贴板替身没有消费 Blob Promise，泄漏的拒绝会由 Vitest 报错。
    response.resolve(jsonResponse(503, {
      error: { code: "diagnostics_unavailable", message: "暂时无法加载诊断信息。" },
      request_id: "sample-request",
    }));
    expect((await screen.findByRole("alert")).textContent).toContain("无法获取诊断信息");
    expect(screen.getByRole("button", { name: "复制诊断信息" })).toBeTruthy();
  });

  it("诊断报告超过剪贴板上限时不写剪贴板，改为下载", async () => {
    const user = userEvent.setup();
    vi.stubGlobal("isSecureContext", true);
    vi.stubGlobal("ClipboardItem", undefined);
    const writeText = vi.spyOn(navigator.clipboard, "writeText");
    vi.stubGlobal("URL", class extends URL {
      static createObjectURL = vi.fn().mockReturnValue("blob:diagnostics");
      static revokeObjectURL = vi.fn();
    });
    const downloads: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      downloads.push(this.download);
    });
    const api = renderAbout();
    const body = sampleBody("diagnostics/admin") as Record<string, unknown>;
    api.on("GET", diagnosticsPath, () => jsonResponse(200, { ...body, padding: "x".repeat(60001) }));
    await user.click(await screen.findByRole("button", { name: "复制诊断信息" }));
    expect(await screen.findByRole("button", { name: "已下载诊断信息" })).toBeTruthy();
    expect(downloads).toEqual(["roomusic-diagnostics-2026-01-01T00-00-02Z.json"]);
    expect(writeText).not.toHaveBeenCalled();
  });

  it.each([
    { scenario: "非安全上下文", secureContext: false, buttonName: "下载诊断信息", writeAttempts: 0 },
    { scenario: "剪贴板写入被拒绝后", secureContext: true, buttonName: "复制诊断信息", writeAttempts: 1 },
  ])("$scenario 下载 JSON 文件并更新按钮读屏名", async ({ secureContext, buttonName, writeAttempts }) => {
    const user = userEvent.setup();
    vi.stubGlobal("isSecureContext", secureContext);
    vi.stubGlobal("ClipboardItem", undefined);
    const writeText = vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(new DOMException("剪贴板权限被拒绝", "NotAllowedError"));
    const createObjectURL = vi.fn<(blob: Blob) => string>().mockReturnValue("blob:diagnostics");
    const revokeObjectURL = vi.fn();
    vi.stubGlobal("URL", class extends URL {
      static createObjectURL = createObjectURL;
      static revokeObjectURL = revokeObjectURL;
    });
    const downloads: { href: string; filename: string }[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      downloads.push({ href: this.href, filename: this.download });
    });
    renderAbout();
    await user.click(await screen.findByRole("button", { name: buttonName }));
    expect(await screen.findByRole("button", { name: "已下载诊断信息" })).toBeTruthy();
    expect(downloads).toEqual([{ href: "blob:diagnostics", filename: "roomusic-diagnostics-2026-01-01T00-00-02Z.json" }]);
    expect(createObjectURL).toHaveBeenCalledTimes(1);
    const blob = createObjectURL.mock.calls[0]?.[0];
    if (blob === undefined) throw new Error("缺少诊断报告文件");
    expect(blob.type).toBe("application/json");
    const text = await new Promise<string | ArrayBuffer | null>((resolve) => {
      const reader = new FileReader();
      reader.addEventListener("loadend", () => resolve(reader.result));
      reader.readAsText(blob);
    });
    expect(text).toBe(JSON.stringify(sampleBody("diagnostics/admin"), null, 2));
    expect(revokeObjectURL).toHaveBeenCalledWith("blob:diagnostics");
    expect(writeText).toHaveBeenCalledTimes(writeAttempts);
  });
});

describe("设置 › 关于 › 通过管家报告问题", () => {
  const reportButton = "通过管家报告问题";
  const reportPrompt = "我遇到了一个问题，请调查原因并写问题报告。情况是：";
  const feedback = async () => within(await screen.findByRole("region", { name: "反馈" }));

  function renderAboutWithSteward(initial: Partial<StewardFake> = {}, current: "curator" | "listener" = "curator") {
    const api = setupAbout(current);
    const state = installStewardApi(api, { settings: settingsOf({ display_name: "" }), ...initial });
    const { runtime, history } = renderApp({ path: "/settings/about" });
    const refreshSettings = () => act(async () => {
      await runtime.queryClient.invalidateQueries({ queryKey: stewardKeys.settings(runtime.session.currentGeneration()) });
    });
    return { api, state, runtime, history, refreshSettings };
  }

  afterEach(() => {
    resetDock();
    setDockOpen(false);
    vi.restoreAllMocks();
  });

  it("管理员的管家入口排在 GitHub 反馈链接前，标签随管家显示名变化", async () => {
    const { state, refreshSettings } = renderAboutWithSteward();
    const group = await feedback();
    const report = await group.findByRole("button", { name: reportButton });
    const github = group.getByRole("link", { name: "反馈问题" });
    const [first, second] = group.getAllByRole("listitem");
    expect(first?.contains(report)).toBe(true);
    expect(second?.contains(github)).toBe(true);
    expect(report.hasAttribute("data-steward-handoff")).toBe(true);

    state.settings = settingsOf({ display_name: "小蓝" });
    await refreshSettings();
    expect(await group.findByRole("button", { name: "通过小蓝报告问题" })).toBeTruthy();
    expect(group.queryByRole("button", { name: reportButton })).toBeNull();
  });

  it("宽屏打开空白新对话并聚焦草稿，保留原会话草稿且点击不发管家请求", async () => {
    const existing = conversationOf("00000000-0000-4000-8000-000000000001");
    const { api, runtime, history } = renderAboutWithSteward({ conversations: [existing] });
    const report = await (await feedback()).findByRole("button", { name: reportButton });
    const conversationsKey = stewardKeys.conversations(runtime.session.currentGeneration());
    await waitFor(() => expect(runtime.queryClient.getQueryState(conversationsKey)?.status).toBe("success"));
    const oldDraft = "原对话的草稿";
    act(() => {
      setDockConversation(existing.id);
      saveDraft(existing.id, oldDraft);
    });
    expect(screen.queryByRole("complementary", { name: "管家" })).toBeNull();
    const beforeClick = api.requests.length;

    await userEvent.click(report);

    const panel = within(await screen.findByRole("complementary", { name: "管家" }));
    const draft = panel.getByRole("textbox", { name: "询问管家" });
    expect(draft).toHaveProperty("value", reportPrompt);
    expect(document.activeElement).toBe(draft);
    expect(history.location.pathname).toBe("/settings/about");
    expect(getDockState()).toMatchObject({ conversationId: null, blankIntent: true, open: true });
    expect(draftOf("new")).toBe(reportPrompt);
    expect(draftOf(existing.id)).toBe(oldDraft);
    expect(api.requests.slice(beforeClick).filter(({ path }) => path.startsWith("/api/v1/me/steward/"))).toEqual([]);
  });

  it("窄屏转到 /steward 的空白新对话并预填草稿", async () => {
    const matchMedia = window.matchMedia;
    vi.spyOn(window, "matchMedia").mockImplementation((query) => ({ ...matchMedia(query), matches: query === "(max-width: 767px)" }));
    const existing = conversationOf("00000000-0000-4000-8000-000000000001");
    const { history, api } = renderAboutWithSteward({ conversations: [existing] });

    await userEvent.click(await (await feedback()).findByRole("button", { name: reportButton }));

    const conversation = within(await screen.findByRole("region", { name: "对话" }));
    expect(await conversation.findByRole("textbox", { name: "询问管家" })).toHaveProperty("value", reportPrompt);
    expect(history.location.pathname).toBe("/steward");
    expect(screen.queryByRole("complementary", { name: "管家" })).toBeNull();
    expect(api.requestsTo("POST", /^\/api\/v1\/me\/steward\//)).toHaveLength(0);
  });

  it.each([
    { reason: "返回 403 steward_disabled", change: { disabled: true } },
    { reason: "没有配置模型", change: { settings: null } },
  ])("重读设置后管家$reason，隐藏管家入口并保留 GitHub 链接", async ({ change }) => {
    const { state, refreshSettings } = renderAboutWithSteward();
    const group = await feedback();
    await group.findByRole("button", { name: reportButton });

    Object.assign(state, change);
    await refreshSettings();

    await waitFor(() => expect(group.queryByRole("button", { name: reportButton })).toBeNull());
    expect(group.getByRole("link", { name: "反馈问题" }).getAttribute("href")).toBe(`${repo}/issues/new?template=bug_report.yml&version=${version}+%28b665458%29`);
  });

  it("管家已配置时，成员在反馈组也只看到 GitHub 反馈入口", async () => {
    renderAboutWithSteward({}, "listener");
    const group = await feedback();
    await screen.findByRole("button", { name: "管家" });
    expect(group.queryByRole("button", { name: reportButton })).toBeNull();
    expect(group.getByRole("link", { name: "反馈问题" }).getAttribute("href")).toBe(`${repo}/issues/new?template=bug_report.yml`);
  });
});
