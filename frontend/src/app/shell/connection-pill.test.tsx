import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { ConnectionMonitor, ConnectionSnapshot } from "../../shared/api";
import { ConnectionAnnouncement, useConnectionPill } from "./connection-pill";

function fakeMonitor() {
  let snapshot: ConnectionSnapshot = { phase: "online", nextProbeAt: null };
  const listeners = new Set<() => void>();
  const monitor = {
    snapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    reachable: () => snapshot.phase === "online" || snapshot.phase === "recovered",
    report: vi.fn(),
    retryNow: vi.fn(),
    dispose: vi.fn(),
  } satisfies ConnectionMonitor;

  return {
    monitor,
    setPhase: (phase: ConnectionSnapshot["phase"], nextProbeAt: number | null = null) => {
      act(() => {
        snapshot = { phase, nextProbeAt };
        listeners.forEach((listener) => listener());
      });
    },
  };
}

function Pill({ monitor }: { monitor: ConnectionMonitor }) {
  return <>{useConnectionPill(monitor)}</>;
}

afterEach(() => {
  vi.useRealTimers();
});

it("在线与宽限期不显示胶囊，浏览器离线时无重试按钮，恢复后显示提示", () => {
  const { monitor, setPhase } = fakeMonitor();
  const { container } = render(<Pill monitor={monitor} />);
  expect(container.firstChild).toBeNull();
  setPhase("waiting");
  expect(container.firstChild).toBeNull();

  setPhase("browser_offline");
  expect(screen.getByText("网络已断开")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "重试连接" })).toBeNull();

  setPhase("recovered");
  expect(screen.getByText("已恢复连接")).toBeTruthy();
  setPhase("online");
  expect(container.firstChild).toBeNull();
});

it("服务器不可达时显示倒计时并可手动重试，探测中停用重试按钮", () => {
  vi.useFakeTimers();
  const { monitor, setPhase } = fakeMonitor();
  render(<Pill monitor={monitor} />);

  setPhase("unreachable", Date.now() + 5_000);
  expect(screen.getByText("连不上服务器")).toBeTruthy();
  expect(screen.getByText("5 秒后重连")).toBeTruthy();
  act(() => vi.advanceTimersByTime(1_000));
  expect(screen.getByText("4 秒后重连")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "重试连接" }));
  expect(monitor.retryNow).toHaveBeenCalledTimes(1);

  setPhase("probing");
  expect(screen.getByText("正在重连")).toBeTruthy();
  expect(screen.queryByText(/秒后重连/)).toBeNull();
  const retry = screen.getByRole("button", { name: "重试连接" });
  expect(retry).toHaveProperty("disabled", true);
  fireEvent.click(retry);
  expect(monitor.retryNow).toHaveBeenCalledTimes(1);
});

it("读屏播报按阶段变化，探测中沿用上一句且不播报倒计时", () => {
  const { monitor, setPhase } = fakeMonitor();
  render(<ConnectionAnnouncement connection={monitor} />);
  const status = screen.getByRole("status");
  expect(status.textContent).toBe("");
  setPhase("waiting");
  expect(status.textContent).toBe("");
  setPhase("browser_offline");
  expect(status.textContent).toBe("网络已断开，恢复后会自动重新连接。");
  setPhase("probing");
  expect(status.textContent).toBe("网络已断开，恢复后会自动重新连接。");
  setPhase("unreachable", Date.now() + 2_000);
  expect(status.textContent).toBe("无法连接服务器，稍后将自动重新连接。");
  setPhase("probing");
  expect(status.textContent).toBe("无法连接服务器，稍后将自动重新连接。");
  setPhase("recovered");
  expect(status.textContent).toBe("已恢复连接。");
  setPhase("online");
  expect(status.textContent).toBe("");
  expect(screen.getByRole("status")).toBe(status);
});
