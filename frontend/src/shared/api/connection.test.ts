import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { deferred } from "../../test/deferred";
import { createConnectionMonitor } from "./connection";

function setup() {
  const browserEvents = new EventTarget();
  let online = true;
  const probe = vi.fn<() => Promise<boolean>>().mockResolvedValue(false);
  const monitor = createConnectionMonitor({
    probe,
    now: () => Date.now(),
    setTimer: (callback, ms) => setTimeout(callback, ms),
    clearTimer: (timer) => clearTimeout(timer as ReturnType<typeof setTimeout>),
    browser: {
      online: () => online,
      subscribe: (listener) => {
        browserEvents.addEventListener("change", listener);
        return () => browserEvents.removeEventListener("change", listener);
      },
    },
  });
  return {
    monitor,
    probe,
    setOnline: (value: boolean) => {
      online = value;
      browserEvents.dispatchEvent(new Event("change"));
    },
  };
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(10_000);
});

afterEach(() => {
  vi.useRealTimers();
});

it("宽限期内探测成功时直接回到 online", async () => {
  const { monitor, probe } = setup();
  const attempt = deferred<boolean>();
  probe.mockReturnValueOnce(attempt.promise);
  const changes = vi.fn(() => monitor.snapshot().phase);
  monitor.subscribe(changes);

  expect(monitor.reachable()).toBe(true);
  monitor.report("network");
  expect(monitor.snapshot()).toEqual({ phase: "waiting", nextProbeAt: null });
  expect(monitor.reachable()).toBe(false);
  expect(probe).toHaveBeenCalledTimes(1);

  await vi.advanceTimersByTimeAsync(1_999);
  expect(monitor.snapshot().phase).toBe("waiting");
  attempt.resolve(true);
  await vi.advanceTimersByTimeAsync(1);
  expect(monitor.snapshot().phase).toBe("online");
  expect(monitor.reachable()).toBe(true);
  expect(changes.mock.results.map(({ value }) => value)).toEqual(["waiting", "online"]);
});

it("宽限期满后按 2、5、10、30 秒探测，之后保持 30 秒", async () => {
  const { monitor, probe } = setup();
  monitor.report("network");
  await vi.advanceTimersByTimeAsync(2_000);

  const intervals: number[] = [];
  for (let index = 0; index < 5; index += 1) {
    const { phase, nextProbeAt } = monitor.snapshot();
    expect(phase).toBe("unreachable");
    if (nextProbeAt === null) throw new Error("缺少下次探测时间");
    const interval = nextProbeAt - Date.now();
    intervals.push(interval);
    await vi.advanceTimersByTimeAsync(interval - 1);
    expect(probe).toHaveBeenCalledTimes(index + 1);
    await vi.advanceTimersByTimeAsync(1);
    expect(probe).toHaveBeenCalledTimes(index + 2);
  }
  expect(intervals).toEqual([2_000, 5_000, 10_000, 30_000, 30_000]);
});

it("到点进入 probing，失败后继续等探测，成功后显示 recovered 两秒", async () => {
  const { monitor, probe } = setup();
  const failed = deferred<boolean>();
  const succeeded = deferred<boolean>();
  probe.mockResolvedValueOnce(false).mockReturnValueOnce(failed.promise).mockReturnValueOnce(succeeded.promise);
  monitor.report("network");
  await vi.advanceTimersByTimeAsync(2_000);
  expect(monitor.snapshot().phase).toBe("unreachable");
  expect(monitor.reachable()).toBe(false);

  await vi.advanceTimersToNextTimerAsync();
  expect(monitor.snapshot()).toEqual({ phase: "probing", nextProbeAt: null });
  expect(monitor.reachable()).toBe(false);
  failed.resolve(false);
  await failed.promise;
  expect(monitor.snapshot().phase).toBe("unreachable");

  await vi.advanceTimersToNextTimerAsync();
  expect(monitor.snapshot().phase).toBe("probing");
  succeeded.resolve(true);
  await succeeded.promise;
  expect(monitor.snapshot()).toEqual({ phase: "recovered", nextProbeAt: null });
  expect(monitor.reachable()).toBe(true);
  await vi.advanceTimersByTimeAsync(1_999);
  expect(monitor.snapshot().phase).toBe("recovered");
  await vi.advanceTimersByTimeAsync(1);
  expect(monitor.snapshot().phase).toBe("online");
});

it("浏览器离线时过宽限期后停止探测，online 事件立即探测", async () => {
  const { monitor, probe, setOnline } = setup();
  setOnline(false);
  expect(monitor.snapshot().phase).toBe("waiting");
  await vi.advanceTimersByTimeAsync(2_000);
  expect(monitor.snapshot()).toEqual({ phase: "browser_offline", nextProbeAt: null });
  expect(monitor.reachable()).toBe(false);
  monitor.retryNow();
  await vi.advanceTimersByTimeAsync(60_000);
  expect(probe).not.toHaveBeenCalled();

  probe.mockResolvedValueOnce(true);
  setOnline(true);
  expect(probe).toHaveBeenCalledTimes(1);
  expect(monitor.snapshot().phase).toBe("probing");
  await vi.advanceTimersByTimeAsync(0);
  expect(monitor.snapshot().phase).toBe("recovered");
});

it("宽限期内浏览器离线后，先前的探测成功不能覆盖离线状态", async () => {
  const { monitor, probe, setOnline } = setup();
  const attempt = deferred<boolean>();
  probe.mockReturnValueOnce(attempt.promise);
  monitor.report("network");
  setOnline(false);

  attempt.resolve(true);
  await vi.advanceTimersByTimeAsync(2_000);
  expect(monitor.snapshot()).toEqual({ phase: "browser_offline", nextProbeAt: null });
  expect(monitor.reachable()).toBe(false);
  expect(probe).toHaveBeenCalledTimes(1);
});

it("手动重试立即探测，请求上报 ok 后恢复并丢弃过时探测结果", async () => {
  const { monitor, probe } = setup();
  const attempt = deferred<boolean>();
  probe.mockResolvedValueOnce(false).mockReturnValueOnce(attempt.promise);
  monitor.report("network");
  await vi.advanceTimersByTimeAsync(2_000);
  expect(monitor.snapshot().phase).toBe("unreachable");

  monitor.retryNow();
  expect(probe).toHaveBeenCalledTimes(2);
  expect(monitor.snapshot().phase).toBe("probing");
  monitor.report("ok");
  expect(monitor.snapshot().phase).toBe("recovered");
  await vi.advanceTimersByTimeAsync(2_000);
  attempt.resolve(false);
  await attempt.promise;
  expect(monitor.snapshot()).toEqual({ phase: "online", nextProbeAt: null });
  await vi.advanceTimersByTimeAsync(60_000);
  expect(probe).toHaveBeenCalledTimes(2);
});

it("释放后忽略浏览器事件、请求上报和正在进行的探测", async () => {
  const { monitor, probe, setOnline } = setup();
  const attempt = deferred<boolean>();
  probe.mockReturnValueOnce(attempt.promise);
  const listener = vi.fn();
  monitor.subscribe(listener);
  monitor.report("network");
  expect(listener).toHaveBeenCalledTimes(1);
  const beforeDispose = monitor.snapshot();

  monitor.dispose();
  setOnline(false);
  setOnline(true);
  monitor.report("ok");
  monitor.report("network");
  monitor.retryNow();
  attempt.resolve(true);
  await vi.advanceTimersByTimeAsync(60_000);
  expect(monitor.snapshot()).toEqual(beforeDispose);
  expect(listener).toHaveBeenCalledTimes(1);
  expect(probe).toHaveBeenCalledTimes(1);
});
