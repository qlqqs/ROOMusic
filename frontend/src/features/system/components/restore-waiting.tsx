import { History } from "lucide-react";
import { useEffect, useId, useState } from "react";
import { probeReady } from "../../../shared/api";
import { useMessages } from "../../../shared/i18n";
import { ModalDialog } from "../../../shared/ui";
import { restoreSettled } from "../api/endpoints";
import { systemMessages } from "../messages";
import styles from "./restore-waiting.module.css";

/** 每次探测的间隔。 */
const PROBE_MS = 2_000;
/** 一直没确认到重启完成时，最多等这么久就刷新（恢复请求没有生效等少见情况）。 */
const NEVER_DOWN_MS = 60_000;

const elapsedText = (seconds: number) => `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;

/**
 * 恢复期间盖住整个应用：应用停止服务、恢复数据库、重新启动，这段时间网页问不到进展，只显示真实的已用时间。
 * 每 2 秒探测一次 /readyz。就绪时，见到过应用停下、或者概览里这次恢复已有结果，就整页刷新（之后由备份页报告结果）。
 * 小数据库重启只要一两秒，探测常常碰不到停下的那一刻，所以要再问一次概览。不能关闭。
 */
export function RestoreWaiting({ backupTime, requestedAt }: { backupTime: string; requestedAt: string }) {
  const m = useMessages(systemMessages);
  const titleId = useId();
  const [seconds, setSeconds] = useState(0);

  useEffect(() => {
    const started = Date.now();
    const timer = window.setInterval(() => setSeconds(Math.floor((Date.now() - started) / 1000)), 1000);
    return () => window.clearInterval(timer);
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    const started = Date.now();
    let sawDown = false;
    let timer = 0;
    const probe = async () => {
      const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(5_000)]);
      const ready = await probeReady(signal);
      if (controller.signal.aborted) return;
      if (!ready) sawDown = true;
      const done = ready && (sawDown || Date.now() - started >= NEVER_DOWN_MS || (await restoreSettled(requestedAt, signal)));
      if (controller.signal.aborted) return;
      if (done) {
        window.location.reload();
        return;
      }
      timer = window.setTimeout(() => void probe(), PROBE_MS);
    };
    timer = window.setTimeout(() => void probe(), PROBE_MS);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [requestedAt]);

  return (
    <ModalDialog open titleId={titleId} onRequestClose={() => undefined} className={styles.dialog}>
      <div className={styles.screen}>
        <div className={styles.box} role="status">
          <span className={styles.ring} aria-hidden="true">
            <History size={26} />
          </span>
          <h2 id={titleId} className={styles.title}>
            {m.restoringTitle}
          </h2>
          <p className={styles.text}>{m.restoringTo(backupTime)}</p>
          <span className={styles.elapsed}>{m.elapsed(elapsedText(seconds))}</span>
        </div>
      </div>
    </ModalDialog>
  );
}
