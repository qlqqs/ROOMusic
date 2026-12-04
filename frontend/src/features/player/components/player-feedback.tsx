import { RotateCcw } from "lucide-react";
import { Button, VisuallyHidden } from "../../../shared/ui";
import { usePlayer } from "../player-provider";
import { failureLabels, rejectionLabels, statusLabels } from "./player-labels";
import styles from "./player-feedback.module.css";
import { useMessages } from "../../../shared/i18n";
import { playerMessages } from "../messages";

/**
 * 仅离散事件进入 live region，进度变化不播报；外壳常驻渲染，所以在任何页面都能听到失败与“请按播放”。
 * live region 本身不随事件重建（新插入的 live region 不一定被读屏读出），只按事件序号换掉里面的文字，同样的文字再次发生也会再读。
 */
export function PlayerAnnouncement() {
  const m = useMessages(playerMessages);
  const { snapshot } = usePlayer();
  const event = snapshot.event;
  let message = "";
  if (event?.kind === "track_started") message = m.trackSelected(snapshot.queue.entries.find((entry) => entry.entryId === event.entryId)?.track.title ?? m.track);
  if (event?.kind === "track_failed") message = failureLabels[event.reason];
  if (event?.kind === "all_failed") message = m.allFailed;
  if (event?.kind === "failures_stopped") message = m.failuresStopped;
  if (event?.kind === "transient_failure") message = m.transientFailure;
  if (event?.kind === "no_stream_format") message = m.noStreamFormat;
  if (event?.kind === "autoplay_blocked") message = snapshot.isLocal ? m.autoplayBlocked : m.pressPlayOnDevice;
  if (event?.kind === "queue_restored") message = m.queueRestored(event.restored, event.dropped);
  const rejection = snapshot.rejection;
  return <VisuallyHidden><span role="status">
    <span key={event?.seq}>{message}</span>
    <span key={`rejection-${rejection?.seq}`}>{rejection === null ? "" : rejectionLabels[rejection.reason]}</span>
  </span></VisuallyHidden>;
}
/**
 * 播放栏与全屏里的一行状态：命令被拒（目标设备已离线）时先说这个；暂时性故障写原因并给“重试播放”图标按钮，被拒的自动播放写“请按播放”（远端写“请在该设备上点击播放”），
 * 当前条目失败写原因，整个队列都不能播放或连续失败停下时说一句；showStatus 时没有问题也写出加载与缓冲。都没有时不渲染。
 */
export function PlayerFaultInline({ showStatus = false, className }: { showStatus?: boolean; className?: string | undefined }) {
  const m = useMessages(playerMessages);
  const { engine, snapshot } = usePlayer();
  const fault = snapshot.fault?.kind;
  const currentFailure = snapshot.current === null ? undefined : snapshot.failures[snapshot.current.entryId];
  const retryable = snapshot.rejection === null && fault === "transient";
  const text = snapshot.rejection !== null ? rejectionLabels[snapshot.rejection.reason]
    : fault === "transient" ? m.loadFailed
    : fault === "autoplay_blocked" ? (snapshot.isLocal ? m.pressPlay : m.pressPlayOnDeviceShort)
    : fault === "no_stream_format" ? m.noStreamFormat
    : currentFailure !== undefined ? failureLabels[currentFailure]
    : snapshot.event?.kind === "all_failed" ? m.allFailedHint
    : snapshot.event?.kind === "failures_stopped" ? m.failuresStopped
    : showStatus && (snapshot.status === "loading" || snapshot.status === "buffering") ? statusLabels[snapshot.status]
    : null;
  if (text === null) return null;
  return <p className={`${styles.inline} ${className ?? ""}`}>
    <span className={styles.text}>{text}</span>
    {retryable ? <Button variant="icon" size="sm" icon={<RotateCcw size={16} />} label={m.retryPlayback} onClick={() => engine.retry()} /> : null}
  </p>;
}
