import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../../shared/api";
import { deferred } from "../../../test/deferred";
import { deviceWire, fakeZoneServer, testPlayerController } from "../../../test/fake-zones";
import { playerTrack } from "../../../test/player-data";
import type { LockManagerLike } from "./device";
import { requestOutputLock } from "./output-lock";

const LOCK_NAME = "roomusic:output:test-device";

/** 同一设备的独占锁。授予时先占住锁，应用回调随后异步执行；被抢的通知是单独的一个任务，可能晚于持有者自己放手。 */
function fakeOutputLocks(lockName = LOCK_NAME) {
  const pending: (() => void)[] = [];
  let holder: { stolen: boolean; reject: (reason: unknown) => void } | null = null;

  const request = vi.fn<LockManagerLike["request"]>((name, { ifAvailable, signal, steal }, callback) => {
    expect(name).toBe(lockName);
    if (signal?.aborted) return Promise.reject(signal.reason);
    if (ifAvailable && holder !== null) return Promise.resolve().then(() => callback(null));

    return new Promise((resolve, reject) => {
      const lock = { stolen: false, reject };
      const release = () => {
        if (holder !== lock) return;
        holder = null;
        pending.shift()?.();
      };
      const abort = () => {
        const index = pending.indexOf(grant);
        if (index >= 0) pending.splice(index, 1);
        reject(signal?.reason);
        release();
      };
      const grant = () => {
        holder = lock;
        void Promise.resolve().then(() => {
          if (signal?.aborted) return;
          signal?.removeEventListener("abort", abort);
          return callback({ name });
        }).then((value) => {
          if (lock.stolen) return;
          release();
          resolve(value);
        }, (error: unknown) => {
          release();
          reject(error);
        });
      };

      signal?.addEventListener("abort", abort, { once: true });
      if (steal) {
        const old = holder;
        if (old !== null) {
          old.stolen = true;
          setTimeout(() => old.reject(new DOMException("锁被抢走", "AbortError")), 0);
        }
        grant();
      } else if (holder === null) {
        grant();
      } else {
        pending.push(grant);
      }
    });
  });

  return { request, steals: () => request.mock.calls.filter(([, options]) => options.steal === true) };
}

function occupy(locks: LockManagerLike, name = LOCK_NAME, options: Parameters<LockManagerLike["request"]>[1] = {}) {
  const held = deferred<void>();
  const result = locks.request(name, options, () => held.promise).catch((error: unknown) => error);
  return { release: held.resolve, result };
}

function requestFromTab(locks: LockManagerLike) {
  const controller = new AbortController();
  const held = deferred<void>();
  const hold = vi.fn(() => held.promise);
  const onLost = vi.fn();
  const listeners = new Set<() => void>();
  let state = { online: false, hidden: false };

  requestOutputLock({
    locks,
    name: LOCK_NAME,
    signal: controller.signal,
    hold,
    onLost,
    canTakeOver: () => !state.online && !state.hidden,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => { listeners.delete(listener); };
    },
  });

  return {
    hold,
    onLost,
    release: held.resolve,
    abort: () => controller.abort(),
    listeners,
    setState: (change: Partial<typeof state>) => {
      state = { ...state, ...change };
      for (const listener of listeners) listener();
    },
  };
}

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

it("立即拿到输出锁时按普通认领持有", async () => {
  const locks = fakeOutputLocks();
  const tab = requestFromTab(locks);
  await vi.advanceTimersByTimeAsync(5_000);

  expect(locks.request.mock.calls.map(([, options]) => options)).toEqual([{ ifAvailable: true }]);
  expect(tab.hold).toHaveBeenCalledExactlyOnceWith(false);
  expect(tab.listeners.size).toBe(0);
  tab.release();
  await vi.advanceTimersByTimeAsync(0);
  expect(tab.onLost).not.toHaveBeenCalled();
});

it("排队页可见且设备持续离线满 5 秒后抢锁接管", async () => {
  const locks = fakeOutputLocks();
  const old = occupy(locks);
  const tab = requestFromTab(locks);
  await vi.advanceTimersByTimeAsync(4_999);

  const queuedSignal = locks.request.mock.calls[2]?.[1].signal;
  expect(queuedSignal?.aborted).toBe(false);
  expect(locks.steals()).toHaveLength(0);
  expect(tab.hold).not.toHaveBeenCalled();

  await vi.advanceTimersByTimeAsync(1);
  expect(locks.steals()).toEqual([[LOCK_NAME, { steal: true }, expect.any(Function)]]);
  expect(tab.hold).toHaveBeenCalledExactlyOnceWith(true);
  expect(queuedSignal?.aborted).toBe(true);
  // 被抢的通知是下一个任务。
  await vi.advanceTimersByTimeAsync(1);
  expect(await old.result).toMatchObject({ name: "AbortError" });
  expect(tab.onLost).not.toHaveBeenCalled();
  expect(tab.listeners.size).toBe(0);
  old.release();
  tab.release();
});

it.each([
  { reason: "设备上线", blocked: { online: true }, resumed: { online: false } },
  { reason: "页面隐藏", blocked: { hidden: true }, resumed: { hidden: false } },
])("计时中$reason时取消抢锁，条件恢复后重新等满 5 秒", async ({ blocked, resumed }) => {
  const locks = fakeOutputLocks();
  const old = occupy(locks);
  const tab = requestFromTab(locks);
  await vi.advanceTimersByTimeAsync(3_000);
  tab.setState(blocked);
  expect(vi.getTimerCount()).toBe(0);
  await vi.advanceTimersByTimeAsync(5_000);

  expect(locks.steals()).toHaveLength(0);
  expect(tab.hold).not.toHaveBeenCalled();

  tab.setState(resumed);
  await vi.advanceTimersByTimeAsync(4_999);
  expect(locks.steals()).toHaveLength(0);
  expect(tab.hold).not.toHaveBeenCalled();

  await vi.advanceTimersByTimeAsync(1);
  expect(locks.steals()).toHaveLength(1);
  expect(tab.hold).toHaveBeenCalledExactlyOnceWith(true);
  old.release();
  tab.release();
});

it("原持有者正常释放后，排队页拿锁接替并取消抢锁计时", async () => {
  const locks = fakeOutputLocks();
  const old = occupy(locks);
  const tab = requestFromTab(locks);
  await vi.advanceTimersByTimeAsync(3_000);
  expect(tab.hold).not.toHaveBeenCalled();

  old.release();
  await vi.advanceTimersByTimeAsync(0);
  expect(tab.hold).toHaveBeenCalledExactlyOnceWith(true);
  expect(tab.listeners.size).toBe(0);
  expect(vi.getTimerCount()).toBe(0);
  await vi.advanceTimersByTimeAsync(5_000);
  expect(locks.steals()).toHaveLength(0);
  expect(tab.onLost).not.toHaveBeenCalled();
  tab.release();
});

it("自己中止排队时取消订阅和计时，释放旧锁后也不再持有", async () => {
  const locks = fakeOutputLocks();
  const old = occupy(locks);
  const tab = requestFromTab(locks);
  await vi.advanceTimersByTimeAsync(3_000);
  expect(tab.listeners.size).toBe(1);

  tab.abort();
  expect(tab.listeners.size).toBe(0);
  expect(vi.getTimerCount()).toBe(0);
  expect(locks.request.mock.calls[2]?.[1].signal?.aborted).toBe(true);
  await expect(locks.request.mock.results[2]?.value).rejects.toMatchObject({ name: "AbortError" });
  await vi.advanceTimersByTimeAsync(5_000);
  old.release();
  await vi.advanceTimersByTimeAsync(0);
  expect(locks.steals()).toHaveLength(0);
  expect(tab.hold).not.toHaveBeenCalled();
  expect(tab.onLost).not.toHaveBeenCalled();
});

it("首次拿锁的回调前中止时不持有、不排队", async () => {
  const locks = fakeOutputLocks();
  const tab = requestFromTab(locks);
  tab.abort();
  await vi.advanceTimersByTimeAsync(5_000);

  expect(locks.request).toHaveBeenCalledTimes(1);
  expect(tab.hold).not.toHaveBeenCalled();
  expect(tab.onLost).not.toHaveBeenCalled();
  expect(tab.listeners.size).toBe(0);
});

it("正持有的锁被另一页抢走时只通知一次 onLost", async () => {
  const locks = fakeOutputLocks();
  const tab = requestFromTab(locks);
  await vi.advanceTimersByTimeAsync(0);
  expect(tab.hold).toHaveBeenCalledExactlyOnceWith(false);

  const next = occupy(locks, LOCK_NAME, { steal: true });
  await vi.advanceTimersByTimeAsync(0);
  expect(tab.onLost).toHaveBeenCalledTimes(1);
  tab.release();
  next.release();
  await vi.advanceTimersByTimeAsync(0);
  expect(tab.onLost).toHaveBeenCalledTimes(1);
});

it("控制器被抢锁后停声、断开旧输出会话，重新排到新持有者后面", async () => {
  const server = fakeZoneServer();
  const name = `roomusic:output:${server.device().deviceId}`;
  const locks = fakeOutputLocks(name);
  const open = vi.fn(server.api.openEventStream);
  const { controller, playing } = testPlayerController(server, {
    audio: true,
    deps: { locks, api: { ...server.api, openEventStream: open } },
  });

  try {
    controller.attach();
    await vi.advanceTimersByTimeAsync(0);
    expect(server.claims).toHaveLength(1);
    controller.playTracks([playerTrack("一")]);
    await vi.advanceTimersByTimeAsync(0);
    const audio = playing();
    if (audio === undefined) throw new Error("没有在放的元素");
    audio.beginPlaying();
    audio.tick(12);
    await vi.advanceTimersByTimeAsync(0);
    const [oldSession, oldSignal] = open.mock.lastCall ?? [];
    expect(oldSession).toBe(server.device().outputSessionId);
    expect(oldSignal?.aborted).toBe(false);

    const next = occupy(locks, name, { steal: true });
    await vi.advanceTimersByTimeAsync(5_000);
    expect(audio.paused).toBe(true);
    expect(audio.src).toBe("");
    expect(server.released).toBe(1);
    expect(oldSignal?.aborted).toBe(true);
    expect(open).toHaveBeenLastCalledWith(null, expect.any(AbortSignal));
    expect(locks.request.mock.lastCall?.[1].signal?.aborted).toBe(false);
    expect(locks.steals()).toHaveLength(1);
    expect(server.claims).toHaveLength(1);

    // 等新持有者释放后才能认领，不能沿用被抢前的播放位置。
    next.release();
    await vi.advanceTimersByTimeAsync(0);
    expect(server.claims).toHaveLength(2);
    expect(server.claims[1]).toMatchObject({ takeover: true, playing: null });
  } finally {
    controller.endSession();
  }
});

describe("持锁的控制器回报时得知会话已被接走", () => {
  /** 正在出声；superseded() 之后的回报都得 409 output_superseded，deviceIs 经事件流改设备状态。 */
  async function sounding() {
    const server = fakeZoneServer();
    const name = `roomusic:output:${server.device().deviceId}`;
    const locks = fakeOutputLocks(name);
    let replaced = false;
    let push: (text: string) => void = () => { throw new Error("事件流尚未打开"); };
    const { controller, playing } = testPlayerController(server, { audio: true, deps: { locks, api: {
      ...server.api,
      postOutputReport: async (sessionId, body) => {
        if (replaced) throw new ApiError({ kind: "http", status: 409, code: "output_superseded", message: "output_superseded", requestId: "fake" });
        return server.api.postOutputReport(sessionId, body);
      },
      openEventStream: async () => new Response(new ReadableStream<Uint8Array>({ start(sink) { push = (text) => sink.enqueue(new TextEncoder().encode(text)); } })),
    } } });
    controller.attach();
    await vi.advanceTimersByTimeAsync(0);
    controller.playTracks([playerTrack("一")]);
    await vi.advanceTimersByTimeAsync(0);
    const audio = playing();
    if (audio === undefined) throw new Error("没有在放的元素");
    audio.beginPlaying();
    await vi.advanceTimersByTimeAsync(0);
    return {
      server, controller, audio, locks, name,
      superseded: () => {
        replaced = true;
        audio.stall();
      },
      deviceIs: (online: boolean) => push(`event: device\ndata: ${JSON.stringify({ device: deviceWire({ ...server.device(), online, outputSessionId: null }) })}\n\n`),
    };
  }

  it("锁也被抢走，但通知比回报的结果晚到：停声后只重新排一次队", async () => {
    const { server, controller, audio, locks, name, superseded } = await sounding();
    try {
      superseded();
      const next = occupy(locks, name, { steal: true });
      await vi.advanceTimersByTimeAsync(0);
      expect(audio.src).toBe("");
      // 首次请求、对方抢锁、重新请求未果、排队。
      expect(locks.request).toHaveBeenCalledTimes(4);
      expect(server.claims).toHaveLength(1);

      next.release();
      await vi.advanceTimersByTimeAsync(0);
      expect(server.claims).toHaveLength(2);
      expect(server.claims[1]).toMatchObject({ takeover: true });
    } finally {
      controller.endSession();
    }
  });

  it("锁没有被抢（同一设备在别处打开）：不立即抢回，设备离线满 5 秒后再认领", async () => {
    const { server, controller, audio, superseded, deviceIs } = await sounding();
    try {
      superseded();
      await vi.advanceTimersByTimeAsync(60_000);
      expect(audio.src).toBe("");
      expect(server.claims).toHaveLength(1);

      deviceIs(false);
      await vi.advanceTimersByTimeAsync(0);
      await vi.advanceTimersByTimeAsync(4_999);
      expect(server.claims).toHaveLength(1);
      await vi.advanceTimersByTimeAsync(1);
      expect(server.claims).toHaveLength(2);
      expect(server.claims[1]).toMatchObject({ takeover: true });
    } finally {
      controller.endSession();
    }
  });
});
