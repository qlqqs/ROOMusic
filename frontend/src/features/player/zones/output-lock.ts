// 本机设备的声音只在一个标签页里：谁先拿到，别的页什么时候接管。
import type { LockManagerLike } from "./device";

/** 不出声的页看到本机设备离线、自己又可见，持续这么久后接管。活着的出声页在服务重启后约 1–2 秒就会重新认领。 */
export const OUTPUT_TAKEOVER_AFTER_MS = 5_000;

export type TakeoverDeps = {
  /** 卸载时中止：清掉计时与订阅。 */
  signal: AbortSignal;
  /** 是否可以接管：本机设备离线且本页可见。 */
  canTakeOver: () => boolean;
  /** 订阅可能改变 canTakeOver 的变化（store、页面可见性），返回取消订阅。 */
  subscribe: (listener: () => void) => () => void;
  takeoverAfterMs?: number;
};

/** 可以接管的状态持续满 OUTPUT_TAKEOVER_AFTER_MS 后调一次 ready。返回放弃等待的函数。 */
export function waitForTakeover(deps: TakeoverDeps, ready: () => void): () => void {
  let timer: ReturnType<typeof setTimeout> | null = null;
  const clearTimer = () => {
    if (timer !== null) clearTimeout(timer);
    timer = null;
  };
  const check = () => {
    if (!deps.canTakeOver()) {
      clearTimer();
      return;
    }
    if (timer !== null) return;
    timer = setTimeout(() => {
      timer = null;
      if (!deps.canTakeOver()) return;
      stop();
      ready();
    }, deps.takeoverAfterMs ?? OUTPUT_TAKEOVER_AFTER_MS);
  };
  const unsubscribe = deps.subscribe(check);
  const stop = () => {
    clearTimer();
    unsubscribe();
    deps.signal.removeEventListener("abort", stop);
  };
  deps.signal.addEventListener("abort", stop, { once: true });
  check();
  return stop;
}

export type OutputLockDeps = TakeoverDeps & {
  locks: LockManagerLike;
  name: string;
  /** 拿到锁：创建输出端；返回的 Promise 结束即释放锁。takeover：排队等到或抢到的锁。 */
  hold: (takeover: boolean) => Promise<void>;
  /** 拿到过的锁被别的标签页抢走。通知可能晚于自己放手（先收到回报被拒而停声）。 */
  onLost: () => void;
};

/**
 * 请求本设备的输出锁：立即拿到就出声；拿不到就排队，排队期间本机设备一直离线（持锁的页面被冻结、不再认领）时抢锁接管。
 * 拿到之后锁请求以失败结束，说明被抢，交给 onLost。
 */
export function requestOutputLock(deps: OutputLockDeps): void {
  const { locks, name, signal } = deps;
  let granted = false;
  const held = (takeover: boolean) => () => {
    if (signal.aborted) return Promise.resolve();
    granted = true;
    return deps.hold(takeover);
  };
  const lost = () => {
    if (granted) deps.onLost();
  };

  let queued = false;
  locks.request(name, { ifAvailable: true }, (lock) => {
    if (lock === null) {
      queued = true;
      return Promise.resolve();
    }
    return held(false)();
  }).then(() => {
    if (queued && !signal.aborted) waitInQueue();
  }, lost);

  function waitInQueue(): void {
    const queue = new AbortController();
    const leave = () => queue.abort();
    signal.addEventListener("abort", leave, { once: true });
    const stopWaiting = waitForTakeover(deps, () => {
      leave();
      locks.request(name, { steal: true }, held(true)).catch(lost);
    });
    locks.request(name, { signal: queue.signal }, () => {
      stopWaiting();
      return held(true)();
    }).catch(lost);
  }
}
