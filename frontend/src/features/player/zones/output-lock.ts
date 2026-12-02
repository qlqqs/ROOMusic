import type { LockManagerLike } from "./device";

/** 排队页看到本机设备离线、自己又可见，持续这么久后抢锁接管。活着的出声页服务重启后约 1–2 秒就会重新认领。 */
export const OUTPUT_TAKEOVER_AFTER_MS = 5_000;

export type OutputLockDeps = {
  locks: LockManagerLike;
  name: string;
  /** 卸载时中止：清掉计时与订阅，放弃排队。 */
  signal: AbortSignal;
  /** 拿到锁：创建输出端；返回的 Promise 结束即释放锁。takeover：排队等到或抢到的锁。 */
  hold: (takeover: boolean) => Promise<void>;
  /** 正持有的锁被别的标签页抢走。 */
  onLost: () => void;
  /** 是否可以接管：本机设备离线且本页可见。 */
  canTakeOver: () => boolean;
  /** 订阅可能改变 canTakeOver 的变化（store、页面可见性），返回取消订阅。 */
  subscribe: (listener: () => void) => () => void;
  takeoverAfterMs?: number;
};

/**
 * 请求本设备的输出锁：立即拿到就出声；拿不到就排队，排队期间本机设备一直离线（持锁的页面被冻结、不再认领）时抢锁接管。
 * 正持有时锁请求以失败结束，说明被抢，交给 onLost。
 */
export function requestOutputLock(deps: OutputLockDeps): void {
  const { locks, name, signal } = deps;
  let holding = false;
  const held = (takeover: boolean) => () => {
    if (signal.aborted) return Promise.resolve();
    holding = true;
    return deps.hold(takeover).finally(() => {
      holding = false;
    });
  };
  const lost = () => {
    if (!holding) return;
    holding = false;
    deps.onLost();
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
    let timer: ReturnType<typeof setTimeout> | null = null;
    const clearTimer = () => {
      if (timer !== null) clearTimeout(timer);
      timer = null;
    };
    const finish = () => {
      clearTimer();
      unsubscribe();
      signal.removeEventListener("abort", onAbort);
    };
    const onAbort = () => {
      finish();
      queue.abort();
    };
    const check = () => {
      if (!deps.canTakeOver()) {
        clearTimer();
        return;
      }
      if (timer !== null) return;
      timer = setTimeout(() => {
        timer = null;
        if (signal.aborted || !deps.canTakeOver()) return;
        finish();
        queue.abort();
        locks.request(name, { steal: true }, held(true)).catch(lost);
      }, deps.takeoverAfterMs ?? OUTPUT_TAKEOVER_AFTER_MS);
    };
    const unsubscribe = deps.subscribe(check);
    signal.addEventListener("abort", onAbort, { once: true });
    locks.request(name, { signal: queue.signal }, () => {
      finish();
      return held(true)();
    }).catch(lost);
    check();
  }
}
