import { Shuffle } from "lucide-react";
import { SONG_QUEUE_LIMIT, useSongQueue, type SongQueueOrder, type SongSearch } from "../../features/catalog";
import { usePlaybackCapabilities, usePlayerEngine } from "../../features/player";
import { useMessages } from "../../shared/i18n";
import { newIdempotencyKey } from "../../shared/lib/ids";
import { Button, failureToast, FailureNotice, PlayButton, ToastAction, useToast } from "../../shared/ui";
import styles from "./artist-playback.module.css";
import { routeMessages } from "./messages";
import { playableCandidates, queueNotice } from "./queue-playback";
import { queueFullText } from "./track-actions";

/**
 * 歌曲页头部的操作行（与艺人页同一套按钮）：墨色圆形的“播放全部”按列表当前的筛选与排序，“随机播放”在全部候选里打乱；
 * 每次按下都向服务端读一次（最多 10,000 首），去掉这个浏览器放不了的，替换当前队列开始播放，不改变播放器的随机与循环设置。
 * 结果、跳过与截断用顶部提示（同一个 key，只留最新一条）；一首都不能播放、读取失败或身份变了时当前队列不变。
 * 播放能力还在检查或检查失败时按钮不可用，原因与重试留在按钮下方。
 */
export function SongPlayActions({ search }: { search: SongSearch }) {
  const m = useMessages(routeMessages);
  const engine = usePlayerEngine();
  const capability = usePlaybackCapabilities();
  const queue = useSongQueue(search);
  const toast = useToast();
  const disabledReason = capability.isError ? m.checkPlaybackFailed : capability.data === undefined ? m.checkingPlayback : null;
  function start(kind: SongQueueOrder["kind"]) {
    const table = capability.data;
    if (table === undefined) return;
    // 随机播放每次换一个 seed：同一个 seed 在数据不变时得到同一个顺序，换一次按钮就是新的随机。
    const order: SongQueueOrder = kind === "random" ? { kind, seed: newIdempotencyKey() } : { kind };
    queue.load(
      order,
      (data) => {
        const { tracks, unsupported } = playableCandidates(data.items, table);
        const counts = { missing: 0, unsupported, truncated: data.truncated ? m.songsTruncated(SONG_QUEUE_LIMIT) : "" };
        if (tracks.length === 0) {
          toast.show({ key: "songs-play", tone: "warning", message: data.total === 0 ? m.noTracksQueueUnchanged : queueNotice(0, counts) });
          return;
        }
        if (engine.playTracks(tracks) === "queue_full") {
          toast.show({ key: "songs-play", tone: "warning", message: queueFullText() });
          return;
        }
        toast.show({ key: "songs-play", tone: unsupported > 0 || data.truncated ? "warning" : "info", message: queueNotice(tracks.length, counts) });
      },
      (error) =>
        toast.show(failureToast(error, { title: m.loadTracksFailed, key: "songs-play", action: <ToastAction onClick={() => start(kind)}>{m.retry}</ToastAction> })),
    );
  }
  const disabled = disabledReason !== null;
  return (
    <div className={styles.playAll}>
      <div className={styles.actions}>
        <span className={styles.disc}>
          <PlayButton size="page" tone="ink" label={m.playAll} disabled={disabled} busy={queue.pending === "list"} onClick={() => start("list")} />
        </span>
        <Button icon={<Shuffle size={16} />} disabled={disabled} busy={queue.pending === "random"} onClick={() => start("random")}>
          {queue.pending === "random" ? m.loadingEllipsis : m.shuffle}
        </Button>
      </div>
      {disabledReason === null ? null : <p>{disabledReason}</p>}
      {capability.isError ? <FailureNotice error={capability.error} action={<Button onClick={() => void capability.refetch()}>{m.retryCheck}</Button>} /> : null}
    </div>
  );
}
