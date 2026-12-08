import type { ScanDTO } from "../api/decoders";
import { Meter, VisuallyHidden } from "../../../shared/ui";
import { progressFilesText, progressPercent, progressStageText, progressValueText } from "../scan-progress";
import styles from "./scan-progress.module.css";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

/**
 * 扫描进度：只读的进度条（不是滑块，不可调节、不抢焦点）加当前阶段与累计文件数（曲库页的活动扫描）。扫描详情用自己的三段与进度行（scan-flow）。
 * 数值全部来自服务端：整体进度按各目录文件数加权、不会倒退；没有成功结束的扫描停在停下的位置，不补满、不动画。
 * 没有进度数据时进度条不给数值：运行中说“正在准备”，已结束的旧扫描不显示这一块。
 */
export function ScanProgress({ scan }: { scan: ScanDTO }) {
  const m = useMessages(libraryMessages);
  const running = scan.status === "running";
  const percent = progressPercent(scan);
  if (percent === null && !running) return null;

  const stage = progressStageText(scan);
  const files = progressFilesText(scan);
  const stopped = !running && scan.status !== "succeeded";

  return (
    <div className={styles.progress}>
      <div className={styles.track}>
        <Meter label={m.scanProgress} value={percent} max={100} valueText={progressValueText(scan)} tone={stopped ? "muted" : "accent"} />
      </div>
      <p className={styles.summary} aria-hidden="true">
        {percent === null ? (
          <span>{m.preparingEllipsis}</span>
        ) : (
          <>
            <span className={styles.percent}>{percent}%</span>
            {stage === null ? null : <span>{stopped ? m.stoppedAt(stage) : stage}</span>}
          </>
        )}
      </p>
      {files === null ? null : <p className={styles.meta}>{files}</p>}
      {/* 礼貌型播报：只在阶段或目录变化时读一次（文字不变就不播报），不读每次轮询的数字。用 aria-live 而不是 role="status"：
          终态由所在区块的状态标签播报。 */}
      {running ? (
        <VisuallyHidden>
          <span aria-live="polite">{stage ?? ""}</span>
        </VisuallyHidden>
      ) : null}
    </div>
  );
}
