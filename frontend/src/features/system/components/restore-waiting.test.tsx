import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { probeReady } from "../../../shared/api";
import { RestoreWaiting } from "./restore-waiting";

vi.mock("../../../shared/api", async (importOriginal) => ({ ...await importOriginal<typeof import("../../../shared/api")>(), probeReady: vi.fn() }));

const probe = vi.mocked(probeReady);
const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
const backupTime = "2026-12-07 08:00";
const dialog = () => screen.getByRole<HTMLDialogElement>("dialog", { name: "正在恢复数据库" });

beforeEach(() => {
  vi.useFakeTimers();
  probe.mockReset();
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("恢复等待页", () => {
  it("应用先不可用、再就绪才刷新；等待期间显示已用时", async () => {
    const reload = vi.fn();
    vi.spyOn(window, "location", "get").mockReturnValue({ ...window.location, reload });
    probe.mockResolvedValueOnce(true).mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    render(<RestoreWaiting backupTime={backupTime} />);
    expect(within(dialog()).getByText(`恢复到 ${backupTime} 的备份。完成后页面会自动刷新。`)).toBeTruthy();
    await advance(1999);
    expect(probe).not.toHaveBeenCalled();
    await advance(1);
    expect(probe).toHaveBeenCalledTimes(1);
    expect(reload).not.toHaveBeenCalled();
    await advance(2000);
    expect(probe).toHaveBeenCalledTimes(2);
    expect(within(dialog()).getByText("已用时 0:04")).toBeTruthy();
    expect(reload).not.toHaveBeenCalled();
    await advance(2000);
    expect(probe).toHaveBeenCalledTimes(3);
    expect(reload).toHaveBeenCalledOnce();
  });

  it("探测一直成功时等满 60 秒才刷新", async () => {
    const reload = vi.fn();
    vi.spyOn(window, "location", "get").mockReturnValue({ ...window.location, reload });
    probe.mockResolvedValue(true);
    render(<RestoreWaiting backupTime={backupTime} />);
    await advance(59_999);
    expect(reload).not.toHaveBeenCalled();
    await advance(1);
    expect(probe).toHaveBeenCalledTimes(30);
    expect(reload).toHaveBeenCalledOnce();
  });

  it("Esc 的原生 cancel 事件被阻止，等待页保持打开", () => {
    render(<RestoreWaiting backupTime={backupTime} />);
    const waiting = dialog();
    const cancel = new Event("cancel", { cancelable: true });
    fireEvent(waiting, cancel);
    expect(cancel.defaultPrevented).toBe(true);
    expect(waiting.open).toBe(true);
    expect(within(waiting).queryByRole("button")).toBeNull();
  });
});
