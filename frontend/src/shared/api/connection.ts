// 连接状态：合并浏览器的在线事件与请求层的上报，判断现在能不能连上服务器，连不上时按退避探测。
// 纯逻辑，不依赖 React 与查询库；时钟、定时器、探测与浏览器事件都由调用方注入，测试里可以替换。

/**
 * - online：正常；
 * - waiting：刚断开，宽限期内先不显示（期间会探测一次，网络抖一下不闪出提示）；
 * - browser_offline：浏览器报告离线，等它恢复，不探测；
 * - unreachable：浏览器在线但连不上服务器，等下一次探测（nextProbeAt）；
 * - probing：正在探测；
 * - recovered：刚恢复，显示一会儿后回到 online。
 */
export type ConnectionPhase = "online" | "waiting" | "browser_offline" | "unreachable" | "probing" | "recovered";

export type ConnectionSnapshot = { phase: ConnectionPhase; nextProbeAt: number | null };

export type ConnectionMonitor = {
  snapshot: () => ConnectionSnapshot;
  subscribe: (listener: () => void) => () => void;
  /** 现在能不能发请求：online 与 recovered 为真，其余为假（查询据此暂停）。 */
  reachable: () => boolean;
  /** 请求层的上报：拿到任何 HTTP 响应报 "ok"，连不上报 "network"。 */
  report: (outcome: "ok" | "network") => void;
  /** 立即探测一次（胶囊上的“重试”）。 */
  retryNow: () => void;
  dispose: () => void;
};

export type BrowserOnline = {
  online: () => boolean;
  subscribe: (listener: () => void) => () => void;
};

export type ConnectionMonitorDeps = {
  /** 探测服务器：拿到任何 HTTP 响应就返回 true。 */
  probe: () => Promise<boolean>;
  browser?: BrowserOnline | undefined;
  now?: () => number;
  setTimer?: (callback: () => void, ms: number) => unknown;
  clearTimer?: (timer: unknown) => void;
  /** 断开后多久才显示。 */
  graceMs?: number;
  /** “已恢复连接”显示多久。 */
  recoveredMs?: number;
  /** 连不上时各次探测的间隔，用完后一直用最后一个。 */
  probeDelaysMs?: readonly number[];
};

export const CONNECTION_GRACE_MS = 2_000;
export const CONNECTION_RECOVERED_MS = 2_000;
export const CONNECTION_PROBE_DELAYS_MS = [2_000, 5_000, 10_000, 30_000] as const;

/** 浏览器的 online/offline 事件。 */
export function windowOnline(): BrowserOnline {
  return {
    online: () => navigator.onLine,
    subscribe: (listener) => {
      window.addEventListener("online", listener);
      window.addEventListener("offline", listener);
      return () => {
        window.removeEventListener("online", listener);
        window.removeEventListener("offline", listener);
      };
    },
  };
}

export function createConnectionMonitor({
  probe,
  browser,
  now = Date.now,
  setTimer = (callback, ms) => setTimeout(callback, ms),
  clearTimer = (timer) => clearTimeout(timer as ReturnType<typeof setTimeout>),
  graceMs = CONNECTION_GRACE_MS,
  recoveredMs = CONNECTION_RECOVERED_MS,
  probeDelaysMs = CONNECTION_PROBE_DELAYS_MS,
}: ConnectionMonitorDeps): ConnectionMonitor {
  let snapshot: ConnectionSnapshot = { phase: "online", nextProbeAt: null };
  const listeners = new Set<() => void>();
  /** 宽限期或“已恢复”的计时。 */
  let phaseTimer: unknown = null;
  let probeTimer: unknown = null;
  /** 连续失败的探测次数，决定下一次的间隔。 */
  let failures = 0;
  /** 每次探测加一：过时的结果（已经恢复、已经释放）丢弃。 */
  let probeToken = 0;
  let probing = false;
  let disposed = false;

  const browserOffline = () => browser !== undefined && !browser.online();
  const down = () => snapshot.phase !== "online" && snapshot.phase !== "recovered";

  const set = (phase: ConnectionPhase, nextProbeAt: number | null = null) => {
    if (snapshot.phase === phase && snapshot.nextProbeAt === nextProbeAt) return;
    snapshot = { phase, nextProbeAt };
    listeners.forEach((listener) => listener());
  };
  const clearPhaseTimer = () => {
    if (phaseTimer !== null) clearTimer(phaseTimer);
    phaseTimer = null;
  };
  const clearProbeTimer = () => {
    if (probeTimer !== null) clearTimer(probeTimer);
    probeTimer = null;
  };

  /** 宽限期过后、或探测失败后，落到可见的断开状态。 */
  const settleDown = () => {
    if (browserOffline()) {
      clearProbeTimer();
      set("browser_offline");
      return;
    }
    const delay = probeDelaysMs[Math.min(failures, probeDelaysMs.length - 1)] ?? 30_000;
    clearProbeTimer();
    probeTimer = setTimer(() => {
      probeTimer = null;
      runProbe();
    }, delay);
    set("unreachable", now() + delay);
  };

  const recover = () => {
    clearProbeTimer();
    clearPhaseTimer();
    probeToken += 1;
    probing = false;
    failures = 0;
    // 宽限期内恢复：用户什么都没看到，直接回到 online。
    if (snapshot.phase === "waiting") {
      set("online");
      return;
    }
    set("recovered");
    phaseTimer = setTimer(() => {
      phaseTimer = null;
      set("online");
    }, recoveredMs);
  };

  const runProbe = () => {
    if (disposed || probing || !down() || browserOffline()) return;
    probing = true;
    const token = ++probeToken;
    if (snapshot.phase !== "waiting") set("probing");
    void probe().then(
      (ok) => finishProbe(token, ok),
      () => finishProbe(token, false),
    );
  };

  const finishProbe = (token: number, ok: boolean) => {
    if (disposed || token !== probeToken) return;
    probing = false;
    if (ok) {
      recover();
      return;
    }
    // 宽限期内的失败不计入退避：等宽限期结束再显示，第一次间隔仍从最短的开始。
    if (snapshot.phase === "waiting") return;
    failures += 1;
    settleDown();
  };

  /** 从正常进入断开：先宽限，期间探测一次（浏览器离线时不探测）。 */
  const enterDown = () => {
    if (down()) return;
    clearPhaseTimer();
    failures = 0;
    set("waiting");
    phaseTimer = setTimer(() => {
      phaseTimer = null;
      if (snapshot.phase === "waiting") settleDown();
    }, graceMs);
    runProbe();
  };

  const onBrowserChange = () => {
    if (browserOffline()) {
      // 浏览器报告离线：还在路上的探测作废，结果不再改变状态。
      probeToken += 1;
      probing = false;
      if (!down()) {
        enterDown();
      } else if (snapshot.phase !== "waiting") {
        settleDown();
      }
      return;
    }
    // 浏览器恢复在线：立即探测，不等退避。
    if (down()) {
      clearProbeTimer();
      runProbe();
    }
  };

  const unsubscribeBrowser = browser?.subscribe(onBrowserChange);
  if (browserOffline()) enterDown();

  return {
    snapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    reachable: () => !down(),
    report: (outcome) => {
      if (disposed) return;
      if (outcome === "ok") {
        if (down()) recover();
        return;
      }
      enterDown();
    },
    retryNow: () => {
      if (!down()) return;
      clearProbeTimer();
      runProbe();
    },
    dispose: () => {
      disposed = true;
      clearPhaseTimer();
      clearProbeTimer();
      unsubscribeBrowser?.();
      listeners.clear();
    },
  };
}
