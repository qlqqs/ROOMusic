import { useState, type ReactNode } from "react";
import { Button, FailureNotice, PlayButton } from "../../shared/ui";
import { HISTORY_QUEUE_LIMIT, useHistoryQueue, type HistoryItemDTO } from "../../features/listening";
import { usePlaybackCapabilities, usePlayerEngine } from "../../features/player";
import { queueFullText, TrackActions } from "./track-actions";
import { playerTrackOfSummary, unplayableReason } from "./track-playback";
import styles from "./play-all.module.css";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

// 历史页的播放动作由 app 组合：listening 不导入 player（player 已导入 listening 的上报器），player 也不认识历史条目。
// 行内动作是各页共用的 TrackActions（播放、心形、“更多”），“从历史中移除”作为这一页自己的菜单项接在后面。

/**
 * 历史页一行的动作：播放按钮在序号的位置（与其他曲目表相同），“播放”替换当前队列并只播放这一首（不像专辑页那样从这首起放整张）；
 * “更多”里有“下一首播放”“加入队列”“添加到歌单…”与“从历史中移除”。
 */
export function HistoryTrackActions({ item, onRemove }: { item: HistoryItemDTO; onRemove: () => void }) {
  const m = useMessages(routeMessages);
  const track = playerTrackOfSummary(item);
  return (
    <TrackActions
      track={track}
      present={item.present}
      playLabel={m.playTrack(track.title)}
      playPlacement="lead"
      retryHint={m.retryAtPlayAll}
      extraActions={[{ id: "remove", label: m.removeFromHistory, onSelect: onRemove }]}
    />
  );
}

/**
 * 历史页页头的“播放全部”（trailing 是跟在后面的“···”）：向服务端读最近最多 1,000 首历史曲目（与列表同一顺序），放入其中可以播放的、替换当前队列并开始播放；
 * 不往更早的历史补位。提示写明放入几首、跳过几首（跳过只算这 1,000 首里不能播放的），历史更长时另说明只处理了最近的 1,000 首。
 * 一首都不能播放时不动当前队列。
 */
export function HistoryPlayAll({ trailing }: { trailing?: ReactNode }) {
  const m = useMessages(routeMessages);
  const engine = usePlayerEngine();
  const capability = usePlaybackCapabilities();
  const queue = useHistoryQueue();
  const [notice, setNotice] = useState("");
  // 只是“已选择 N 首”、没有跳过或省略时，结果只给读屏播报，不显示。
  const [quiet, setQuiet] = useState(false);
  const disabledReason = capability.isError ? m.checkPlaybackFailed : capability.data === undefined ? m.checkingPlayback : null;
  function start() {
    const table = capability.data;
    if (table === undefined) return;
    setNotice("");
    setQuiet(false);
    queue.load({
      onLoaded: (data) => {
        const tracks = data.items.filter((item) => unplayableReason(playerTrackOfSummary(item), item.present, table) === null).map(playerTrackOfSummary);
        const skipped = data.items.length - tracks.length;
        const scope = data.truncated ? m.historyTruncated(HISTORY_QUEUE_LIMIT) : "";
        if (tracks.length === 0) {
          setNotice([data.items.length === 0 ? m.historyEmpty : m.historyNonePlayable(data.items.length), scope].filter((part) => part !== "").join(m.sentenceJoin));
          return;
        }
        if (engine.playTracks(tracks) === "queue_full") {
          setNotice(queueFullText());
          return;
        }
        const text = [m.historySelected(tracks.length, skipped), scope].filter((part) => part !== "").join(m.sentenceJoin);
        setNotice(text);
        setQuiet(skipped === 0 && scope === "");
      },
    });
  }
  return (
    <div className={styles.playAll}>
      <div className={styles.actions}>
        <PlayButton size="page" tone="ink" label={queue.pending ? m.loadingHistory : m.playAll} disabled={disabledReason !== null} busy={queue.pending} onClick={start} />
        {trailing}
      </div>
      {disabledReason === null ? null : <p>{disabledReason}</p>}
      {capability.isError ? <FailureNotice error={capability.error} action={<Button onClick={() => void capability.refetch()}>{m.retryCheck}</Button>} /> : null}
      {queue.error === null ? null : <FailureNotice error={queue.error} title={m.loadHistoryFailed} action={<Button onClick={start}>{m.retry}</Button>} />}
      <p role="status" className={quiet ? styles.quiet : undefined}>{notice}</p>
    </div>
  );
}
