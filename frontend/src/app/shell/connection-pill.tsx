import { CircleCheck, CloudOff, LoaderCircle, RotateCcw, WifiOff } from "lucide-react";
import { useEffect, useState, useSyncExternalStore, type ReactNode } from "react";
import type { ConnectionMonitor, ConnectionPhase, ConnectionSnapshot } from "../../shared/api";
import { VisuallyHidden } from "../../shared/ui";
import styles from "./connection-pill.module.css";

/** 读屏播报的一句话：只在阶段变化时播报，倒计时的秒数不播报。 */
const announcements: Record<ConnectionPhase, string> = {
  online: "",
  waiting: "",
  browser_offline: "网络已断开，恢复后会自动重新连接。",
  unreachable: "无法连接服务器，稍后将自动重新连接。",
  probing: "",
  recovered: "已恢复连接。",
};

function useConnection(connection: ConnectionMonitor): ConnectionSnapshot {
  return useSyncExternalStore(connection.subscribe, connection.snapshot, connection.snapshot);
}

/** 离下一次探测还有几秒；每秒刷新一次。 */
function useSecondsUntil(at: number | null): number | null {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (at === null) return;
    const tick = () => setNow(Date.now());
    // 换了下一次探测的时刻先对一次表，之后每秒走一次。
    const first = window.setTimeout(tick, 0);
    const timer = window.setInterval(tick, 1_000);
    return () => {
      window.clearTimeout(first);
      window.clearInterval(timer);
    };
  }, [at]);
  return at === null ? null : Math.max(1, Math.ceil((at - now) / 1_000));
}

/**
 * 顶部的连接胶囊：断开超过宽限期才出现，放在弹出提示的上方（ToastViewport 的 top）。
 * 浏览器离线时只说“网络已断开”，不给重试；连不上服务器时写倒计时并给“重试”；恢复后绿色“已恢复连接”两秒。
 * 正常与宽限期内返回 null。
 */
export function useConnectionPill(connection: ConnectionMonitor): ReactNode {
  const { phase, nextProbeAt } = useConnection(connection);
  const seconds = useSecondsUntil(phase === "unreachable" ? nextProbeAt : null);
  if (phase === "online" || phase === "waiting") return null;
  if (phase === "recovered") {
    return (
      <div className={styles.pill} data-tone="success" aria-hidden="true">
        <CircleCheck size={15} />
        <span>已恢复连接</span>
      </div>
    );
  }
  if (phase === "browser_offline") {
    return (
      <div className={styles.pill} aria-hidden="true">
        <WifiOff size={15} />
        <span>网络已断开</span>
      </div>
    );
  }
  const probing = phase === "probing";
  return (
    <div className={styles.pill}>
      {probing ? <LoaderCircle className={styles.spin} size={15} aria-hidden="true" /> : <CloudOff size={15} aria-hidden="true" />}
      <span aria-hidden="true">
        {probing ? "正在重连" : "连不上服务器"}
        {probing || seconds === null ? null : <span className={styles.countdown}>{seconds} 秒后重连</span>}
      </span>
      <button type="button" className={styles.retry} disabled={probing} aria-label="重试连接" onClick={connection.retryNow}>
        <RotateCcw size={13} aria-hidden="true" />
        重试
      </button>
    </div>
  );
}

/** 常驻的读屏播报：胶囊本身随状态挂载卸载，新插入的 live region 不一定被读出，所以播报单独放。 */
export function ConnectionAnnouncement({ connection }: { connection: ConnectionMonitor }) {
  const { phase } = useConnection(connection);
  // 探测中沿用上一句，避免“连不上”与“正在重连”来回播报。
  const [spoken, setSpoken] = useState<ConnectionPhase>(phase);
  if (phase !== "probing" && phase !== spoken) setSpoken(phase);
  return (
    <VisuallyHidden>
      <span role="status">{announcements[spoken]}</span>
    </VisuallyHidden>
  );
}
