import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../../shared/ui";
import { draftOf, resetDock } from "../dock-store";
import type { ReportDTO } from "./decoders";
import { changeOf, ReportCard } from "./report-card";
import { useReport } from "./use-report";

const navigate = vi.fn();
vi.mock("@tanstack/react-router", () => ({ useNavigate: () => navigate }));
vi.mock("./use-report", () => ({ useReport: vi.fn() }));

const conversation = "00000000-0000-4000-8000-000000000002";

function reportOf(overrides: Partial<ReportDTO> = {}, body: Partial<NonNullable<ReportDTO["report"]>> = {}): ReportDTO {
  return {
    id: "00000000-0000-4000-8000-000000000001",
    conversation_id: conversation,
    origin: "background",
    state: "ready",
    verdict: "bug",
    app_version: "0.8.19",
    created_at: "2026-12-07T03:12:00Z",
    closed_at: null,
    opened_on_github_at: null,
    rechecked_at: null,
    report: {
      title: "扫描收尾超时后一直显示进行中",
      version: "0.8.19 (c4e1a9b)",
      what_happened: "扫描进度停在 99%。",
      steps: "1. 开始扫描",
      request_id: "req_1",
      diagnostics: "version: 0.8.19",
      environment: "Docker Compose",
      duplicates: [{ number: 142, title: "扫描卡在 99%", state: "open", url: "https://github.com/qlqqs/ROOMusic/issues/142" }],
      ...body,
    },
    ...overrides,
  };
}

const mutation = () => ({ mutate: vi.fn(), isPending: false, status: "idle" as const, submittedAt: 0 });
let opened = mutation();
let closed = mutation();

function show(report: ReportDTO) {
  vi.mocked(useReport).mockReturnValue({ report, opened, closed } as unknown as ReturnType<typeof useReport>);
  return render(
    <ToastProvider>
      <ReportCard report={report} />
    </ToastProvider>,
  );
}

beforeEach(() => {
  opened = mutation();
  closed = mutation();
  navigate.mockReset();
});

afterEach(() => {
  resetDock();
  vi.restoreAllMocks();
});

describe("程序问题", () => {
  it("逐栏列出将要公开的内容和可能重复的问题，标明将公开", () => {
    show(reportOf());
    const card = screen.getByRole("region", { name: "问题报告" });
    expect(within(card).getByRole("heading", { name: "扫描收尾超时后一直显示进行中" })).toBeTruthy();
    expect(within(card).getByText("将公开")).toBeTruthy();
    for (const label of ["发生了什么", "复现步骤", "错误编号", "版本", "诊断信息", "使用环境"]) expect(within(card).getByText(label)).toBeTruthy();
    const duplicate = within(card).getByRole("link", { name: /#142/ });
    expect(duplicate.getAttribute("href")).toBe("https://github.com/qlqqs/ROOMusic/issues/142");
    expect(within(card).getByRole("button", { name: "不提交" })).toBeTruthy();
  });

  it("在 GitHub 上提交：打开预填链接并记下已打开", async () => {
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    show(reportOf());
    await userEvent.click(screen.getByRole("button", { name: "在 GitHub 上提交" }));
    const url = new URL(String(open.mock.calls[0]?.[0]));
    expect(url.pathname).toBe("/qlqqs/ROOMusic/issues/new");
    expect(url.searchParams.get("title")).toBe("扫描收尾超时后一直显示进行中");
    expect(opened.mutate).toHaveBeenCalledTimes(1);
  });

  it("打开过之后显示打开时间、再次打开与关闭报告，再次打开不重复记录", async () => {
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    show(reportOf({ opened_on_github_at: "2026-12-07T06:32:00Z" }));
    expect(screen.getByText(/已在 GitHub 打开/)).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "再次打开" }));
    expect(open).toHaveBeenCalledTimes(1);
    expect(opened.mutate).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole("button", { name: "关闭报告" }));
    expect(closed.mutate).toHaveBeenCalledTimes(1);
  });

  it("内容过长时提示链接已截短", () => {
    show(reportOf({}, { diagnostics: "日志行 ERROR module=library\n".repeat(600) }));
    expect(screen.getByText(/链接过长/)).toBeTruthy();
  });

  it("已关闭的报告没有操作按钮", () => {
    show(reportOf({ state: "closed", closed_at: "2026-12-07T07:00:00Z" }));
    expect(screen.getByText("已关闭")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "在 GitHub 上提交" })).toBeNull();
    expect(screen.queryByRole("button", { name: "不提交" })).toBeNull();
  });
});

describe("环境问题", () => {
  it("程序内能改：修复方案列出现值与新值，按方案修复把请求填进调查对话", async () => {
    show(reportOf({ verdict: "environment" }, { fix: { kind: "in_app", tools: ["设置 › 管家"], changes: ["整理模型 · 接口地址：https://api.exmaple.com/v1 → https://api.example.com/v1"] } }));
    expect(screen.queryByText("将公开")).toBeNull();
    expect(screen.queryByRole("button", { name: "在 GitHub 上提交" })).toBeNull();
    expect(screen.getByText("https://api.exmaple.com/v1").tagName).toBe("DEL");
    expect(screen.getByText("https://api.example.com/v1").tagName).toBe("INS");
    await userEvent.click(screen.getByRole("button", { name: "按方案修复" }));
    expect(draftOf(conversation)).toBe("请按报告里的修复方案修改。");
    expect(navigate).toHaveBeenCalledWith({ to: "/steward/$conversationId", params: { conversationId: conversation } });
  });

  it("服务器上的：列出步骤和命令，复查未通过时提示，已处理按钮请管家重新检查", async () => {
    show(reportOf({ verdict: "environment", rechecked_at: "2026-12-07T07:10:00Z" }, { fix: { kind: "on_server", steps: ["删掉 /music 挂载下的 read_only: true"], commands: ["docker compose up -d app"] } }));
    expect(screen.getByText("删掉 /music 挂载下的 read_only: true")).toBeTruthy();
    expect(screen.getByText("docker compose up -d app")).toBeTruthy();
    expect(screen.getByText(/复查未通过/)).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "已处理，重新检查" }));
    expect(draftOf(conversation)).toBe("我已按报告里的步骤处理，请重新检查。");
  });

  it("复查通过后关闭", () => {
    show(reportOf({ verdict: "environment", state: "closed", closed_at: "2026-12-07T08:00:00Z", rechecked_at: "2026-12-07T08:00:00Z" }, { fix: { kind: "on_server", steps: ["重建容器"] } }));
    expect(screen.getByText("复查通过，已关闭")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "已处理，重新检查" })).toBeNull();
  });
});

describe("查不出", () => {
  const undetermined = (overrides: Partial<ReportDTO> = {}) =>
    reportOf({ verdict: "undetermined", ...overrides }, { what_happened: "已查过：日志\n还缺少：出错时的网络状态", duplicates: [] });

  it("只有经过与证据，可以关闭", async () => {
    show(undetermined());
    expect(screen.getByText(/还缺少/)).toBeTruthy();
    expect(screen.queryByText("诊断信息")).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "关闭" }));
    expect(closed.mutate).toHaveBeenCalledTimes(1);
  });

  it("底部关闭报告", async () => {
    show(undetermined());
    await userEvent.click(screen.getByRole("button", { name: "关闭报告" }));
    expect(closed.mutate).toHaveBeenCalledTimes(1);
  });

  it("继续调查把请求填进调查对话", async () => {
    show(undetermined());
    await userEvent.click(screen.getByRole("button", { name: "继续调查" }));
    expect(draftOf(conversation)).toBe("请接着调查这个问题，补齐报告里还缺的信息。");
    expect(navigate).toHaveBeenCalledWith({ to: "/steward/$conversationId", params: { conversationId: conversation } });
    expect(closed.mutate).not.toHaveBeenCalled();
  });

  it("没有调查对话时只能关闭", () => {
    show(undetermined({ conversation_id: null }));
    expect(screen.getByRole("button", { name: "关闭报告" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "继续调查" })).toBeNull();
  });

  it("已关闭的没有关闭报告与继续调查", () => {
    show(undetermined({ state: "closed", closed_at: "2026-12-07T07:00:00Z" }));
    expect(screen.getByText("已关闭")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "关闭报告" })).toBeNull();
    expect(screen.queryByRole("button", { name: "继续调查" })).toBeNull();
  });
});

describe("修改的写法", () => {
  it.each([
    ["整理模型 · 接口地址：a → b", { name: "整理模型 · 接口地址", from: "a", to: "b" }],
    ["Model: old → new", { name: "Model", from: "old", to: "new" }],
    ["自动整理：→ 开启", { name: "自动整理", from: "", to: "开启" }],
    ["恢复自动整理", null],
    ["地址：只有说明", null],
  ] as const)("%s", (line, expected) => {
    expect(changeOf(line)).toEqual(expected);
  });
});
