import { onlineManager, QueryClient } from "@tanstack/react-query";
import type { RouterHistory } from "@tanstack/react-router";
import { createBroadcastSessionChannel, createSessionController, syncAccountLocale, type SessionChannel, type SessionController } from "../features/auth";
import { curationPrivateQueries } from "../features/curation";
import { endUploadSession } from "../features/library";
import { resetStewardState, stewardPrivateQueries } from "../features/steward";
import { createConnectionMonitor, probeServer, setConnectionReporter, setSessionBoundary, shouldRetryQuery, windowOnline, type ConnectionMonitor } from "../shared/api";
import { registerProbeSource, setDiagnosticsAuthenticated } from "../shared/diagnostics";
import { queryCacheSnapshot } from "./query-cache-snapshot";
import { createAppRouter, type AppRouter } from "./router";

const privateQueries = [...stewardPrivateQueries, ...curationPrivateQueries];

/** 页面重新可见时，距上次核对超过这么久才重新核对会话。 */
const VISIBILITY_RECHECK_MS = 30_000;

export type AppRuntime = {
  queryClient: QueryClient;
  session: SessionController;
  router: AppRouter;
  /** 能不能连上服务器：顶部的连接胶囊读它，查询在连不上时暂停。 */
  connection: ConnectionMonitor;
  /** 开始确认会话（先查初始化状态，再用 /auth/me）。 */
  start: () => void;
  dispose: () => void;
};

export type AppRuntimeOptions = {
  history?: RouterHistory;
  /** 测试可传入 null 关闭跨标签页通道，或传入内存通道。 */
  channel?: SessionChannel | null;
  now?: () => number;
  /** 测试可替换探测服务器的函数。 */
  probe?: () => Promise<boolean>;
};

/**
 * 装配应用：查询缓存、会话控制器、路由，以及三者之间唯一的接线：
 * - 请求层的 401 通知会话控制器（带请求发出时的代次）；
 * - 会话状态一变就重新执行路由守卫（登录后离开登录页、会话失效后去登录）；
 * - 离开已登录状态时先取消再清空全部查询与写操作缓存，随后才渲染新状态；管家进行中的回答一并中止；
 * - 页面重新可见时核对会话；
 * - 已登录时界面语言同步到账号（管家按账号语言写）；
 * - 页面诊断（main.tsx 安装）跟着登录状态上传，现场检查能读到查询缓存，管家的私人内容不进记录。
 */
export function createAppRuntime(options: AppRuntimeOptions = {}): AppRuntime {
  const queryClient = new QueryClient({
    // 读取只对网络失败与 503 重试；窗口重新聚焦时刷新已过期的数据。写操作从不自动重试（mutation 默认不重试）。
    // 写操作不因离线暂停、等恢复后再悄悄发出：离线时请求层直接以“没有提交”失败。
    defaultOptions: { queries: { retry: shouldRetryQuery, staleTime: 30_000 }, mutations: { networkMode: "always" } },
  });
  const connection = createConnectionMonitor({ probe: options.probe ?? probeServer, browser: windowOnline() });
  setConnectionReporter(connection.report);
  // 查询的“在线”跟着连接状态：连不上时暂停，恢复后继续被暂停的查询，并重新读取过期与失败的查询。
  onlineManager.setEventListener((setOnline) => {
    setOnline(connection.reachable());
    return connection.subscribe(() => setOnline(connection.reachable()));
  });
  const channel = options.channel === undefined ? createBroadcastSessionChannel() : options.channel;
  const session = createSessionController({ channel, ...(options.now === undefined ? {} : { now: options.now }) });
  const router = createAppRouter({ session, connection }, options.history);

  setSessionBoundary({ currentGeneration: session.currentGeneration, onUnauthorized: session.handleUnauthorized });
  const stopRouting = session.subscribe(() => void router.invalidate());
  const stopLocaleSync = syncAccountLocale(session);
  const syncDiagnostics = () => setDiagnosticsAuthenticated(session.getSnapshot().status === "authenticated");
  syncDiagnostics();
  const stopDiagnosticsSync = session.subscribe(syncDiagnostics);
  const stopCacheSource = registerProbeSource("cache", () => queryCacheSnapshot(queryClient, privateQueries));
  const stopCleanup = session.onEnded(() => {
    resetStewardState();
    endUploadSession();
    void queryClient.cancelQueries();
    queryClient.clear();
  });
  const onVisibilityChange = () => {
    if (document.visibilityState === "visible") void session.recheckIfStale(VISIBILITY_RECHECK_MS);
  };
  document.addEventListener("visibilitychange", onVisibilityChange);

  return {
    queryClient,
    session,
    router,
    connection,
    start: () => void session.start(),
    dispose: () => {
      document.removeEventListener("visibilitychange", onVisibilityChange);
      stopRouting();
      stopLocaleSync();
      stopDiagnosticsSync();
      stopCacheSource();
      stopCleanup();
      setSessionBoundary(null);
      setConnectionReporter(null);
      connection.dispose();
      onlineManager.setEventListener(() => undefined);
      onlineManager.setOnline(true);
      session.dispose();
      resetStewardState();
      void queryClient.cancelQueries();
      queryClient.clear();
    },
  };
}
