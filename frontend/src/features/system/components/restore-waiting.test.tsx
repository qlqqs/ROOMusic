import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setSessionBoundary } from "../../../shared/api";
import { lastRestore, restoreRequestedAt } from "../../../test/backup-restore-data";
import { failure } from "../../../test/catalog-data";
import { jsonResponse, sampleResponse } from "../../../test/http";
import { backupsPath, setupBackupApi } from "../../../test/render-backup";
import type { LastRestoreDTO } from "../api/decoders";
import { RestoreWaiting } from "./restore-waiting";

const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
const backupTime = "2026-12-07 08:00";
const dialog = () => screen.getByRole<HTMLDialogElement>("dialog", { name: "正在恢复数据库" });
const renderWaiting = () => render(<RestoreWaiting backupTime={backupTime} requestedAt={restoreRequestedAt} />);
const ready = () => jsonResponse(200, { status: "ready" });

function setup(restore: LastRestoreDTO | null = null) {
  const { api } = setupBackupApi({ lastRestore: restore });
  api.on("GET", "/readyz", ready);
  const reload = vi.fn();
  vi.spyOn(window, "location", "get").mockReturnValue({ ...window.location, reload });
  return { api, reload };
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  setSessionBoundary(null);
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("恢复等待页", () => {
  it("应用先不可用、再就绪才刷新；等待期间显示已用时", async () => {
    const { api, reload } = setup();
    api.on("GET", "/readyz", vi.fn(ready).mockImplementationOnce(ready).mockImplementationOnce(() => jsonResponse(503, { status: "not_ready" })));
    renderWaiting();
    expect(within(dialog()).getByText(`恢复到 ${backupTime} 的备份。完成后页面会自动刷新。`)).toBeTruthy();
    await advance(1999);
    expect(api.requestsTo("GET", "/readyz")).toHaveLength(0);
    await advance(1);
    expect(api.requestsTo("GET", "/readyz")).toHaveLength(1);
    expect(reload).not.toHaveBeenCalled();
    await advance(2000);
    expect(api.requestsTo("GET", "/readyz")).toHaveLength(2);
    expect(within(dialog()).getByText("已用时 0:04")).toBeTruthy();
    expect(reload).not.toHaveBeenCalled();
    await advance(2000);
    expect(api.requestsTo("GET", "/readyz")).toHaveLength(3);
    expect(api.requestsTo("GET", backupsPath)).toHaveLength(1);
    expect(reload).toHaveBeenCalledOnce();
  });

  it("应用一直就绪且概览没有恢复结果时等满 60 秒才刷新", async () => {
    const { api, reload } = setup();
    renderWaiting();
    await advance(59_999);
    expect(reload).not.toHaveBeenCalled();
    await advance(1);
    expect(api.requestsTo("GET", "/readyz")).toHaveLength(30);
    expect(reload).toHaveBeenCalledOnce();
  });

  it("应用始终就绪，且概览显示同一请求时刻的恢复已完成，首次探测就刷新", async () => {
    const { api, reload } = setup({ ...lastRestore("restored"), requested_at: "2026-12-08T20:15:00+08:00" });
    renderWaiting();
    await advance(2000);
    expect(api.requestsTo("GET", "/readyz")).toHaveLength(1);
    expect(api.requestsTo("GET", backupsPath)).toHaveLength(1);
    expect(reload).toHaveBeenCalledOnce();
  });

  it.each([
    { label: "本次恢复未完成", restore: { ...lastRestore("restored"), finished_at: null } },
    { label: "只有更早的恢复结果", restore: { ...lastRestore("restored"), requested_at: "2026-12-07T12:15:00Z", finished_at: "2026-12-07T12:16:00Z" } },
  ])("概览中$label时继续探测", async ({ restore }) => {
    const { api, reload } = setup(restore);
    renderWaiting();
    await advance(2000);
    expect(api.requestsTo("GET", backupsPath)).toHaveLength(1);
    expect(reload).not.toHaveBeenCalled();
    await advance(2000);
    expect(api.requestsTo("GET", "/readyz")).toHaveLength(2);
    expect(api.requestsTo("GET", backupsPath)).toHaveLength(2);
    expect(reload).not.toHaveBeenCalled();
  });

  it("应用就绪且概览返回 401 时刷新，会话边界不触发登出", async () => {
    const { api, reload } = setup();
    const onUnauthorized = vi.fn();
    setSessionBoundary({ currentGeneration: () => 1, onUnauthorized });
    api.on("GET", backupsPath, () => sampleResponse("errors/unauthorized"));
    renderWaiting();
    await advance(2000);
    expect(api.requestsTo("GET", backupsPath)).toHaveLength(1);
    expect(reload).toHaveBeenCalledOnce();
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it.each([
    {
      label: "返回 500",
      respond: () => {
        const error = failure(500, "internal_error", "服务器内部错误。");
        return jsonResponse(error.status, error.body);
      },
    },
    {
      label: "请求断网",
      respond: () => {
        throw new TypeError("Failed to fetch");
      },
    },
  ])("概览$label时继续探测", async ({ respond }) => {
    const { api, reload } = setup();
    api.on("GET", backupsPath, respond);
    renderWaiting();
    await advance(2000);
    expect(api.requestsTo("GET", backupsPath)).toHaveLength(1);
    expect(reload).not.toHaveBeenCalled();
    await advance(2000);
    expect(api.requestsTo("GET", "/readyz")).toHaveLength(2);
    expect(api.requestsTo("GET", backupsPath)).toHaveLength(2);
    expect(reload).not.toHaveBeenCalled();
  });

  it("Esc 的原生 cancel 事件被阻止，等待页保持打开", () => {
    renderWaiting();
    const waiting = dialog();
    const cancel = new Event("cancel", { cancelable: true });
    fireEvent(waiting, cancel);
    expect(cancel.defaultPrevented).toBe(true);
    expect(waiting.open).toBe(true);
    expect(within(waiting).queryByRole("button")).toBeNull();
  });
});
