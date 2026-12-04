import { Shuffle } from "lucide-react";
import { useState, type ReactNode } from "react";
import { newIdempotencyKey } from "../../shared/lib/ids";
import { Button, FailureNotice, PlayButton } from "../../shared/ui";
import { ARTIST_QUEUE_LIMIT, useArtistQueue, type ArtistQueueDTO, type ArtistQueueOrder } from "../../features/artists";
import { usePlaybackCapabilities, usePlayerEngine } from "../../features/player";
import { queueFullText } from "./track-actions";
import { playerTrackOfSummary, unplayableReason } from "./track-playback";
import styles from "./artist-playback.module.css";
import { messagesFor, useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/**
 * 放进队列的提示：放了几首；跳过了几首（文件缺失的与这个浏览器放不了的分开说）；超过 10,000 首时一句话说明这次只放了前 10,000 首。
 */
export function artistQueueNotice(queued: number, queue: Pick<ArtistQueueDTO, "missing_total" | "truncated">, unsupported: number): string {
  const m = messagesFor(routeMessages);
  const skipped = [queue.missing_total > 0 ? m.missingFiles(queue.missing_total) : "", unsupported > 0 ? m.unsupportedHere(unsupported) : ""].filter((part) => part !== "");
  const head = queued === 0 ? m.nothingPlayable : m.selectedTracks(queued);
  const skippedText = skipped.length === 0 ? "" : m.skippedList(skipped);
  const truncated = queue.truncated ? m.artistTruncated(ARTIST_QUEUE_LIMIT) : "";
  return [head, skippedText, truncated].filter((part) => part !== "").join(m.sentenceJoin);
}

type ArtistPlayback = {
  /** 读一次候选并替换当前队列开始播放：album 按专辑顺序，random 在全部曲目里打乱。 */
  start: (kind: ArtistQueueOrder["kind"]) => void;
  /** 正在读取的是哪一种；没有在读是 null。 */
  pending: ArtistQueueOrder["kind"] | null;
  /** 不能开始播放的原因（能力检查失败或还在检查）；能播放时是 null。 */
  disabledReason: string | null;
  /** 不能播放的原因、能力检查与读取失败、上一次的结果；放在按钮下方，没有内容时不占位。 */
  status: ReactNode;
  /** 同样的结果压成一句话（列表行里放不下完整的失败提示）；quiet 时只给读屏。 */
  brief: { text: string; quiet: boolean };
};

/**
 * 艺人的“播放全部”（按专辑顺序）与“随机播放”（在全部曲目里打乱后取前 10,000 首）：每次按下都向服务端读一次，
 * 去掉这个浏览器放不了的，替换当前队列开始播放；不改变播放器的随机与循环设置。一首都不能播放、读取失败或身份变了时当前队列不变。
 * 艺人页头部与艺人列表每一行的播放键共用它。
 */
export function useArtistPlayback(artistId: string): ArtistPlayback {
  const m = useMessages(routeMessages);
  const engine = usePlayerEngine();
  const capability = usePlaybackCapabilities();
  const queue = useArtistQueue(artistId);
  const [notice, setNotice] = useState("");
  // 只是“已选择 N 首”、没有跳过或省略时，结果只给读屏播报，不显示。
  const [quiet, setQuiet] = useState(false);
  const [lastOrder, setLastOrder] = useState<ArtistQueueOrder["kind"]>("album");
  const disabledReason = capability.isError ? m.checkPlaybackFailed : capability.data === undefined ? m.checkingPlayback : null;
  function start(kind: ArtistQueueOrder["kind"]) {
    const table = capability.data;
    if (table === undefined) return;
    setNotice("");
    setQuiet(false);
    setLastOrder(kind);
    // 随机播放每次换一个 seed：同一个 seed 在数据不变时得到同一个顺序（重试结果一致），换一次按钮就是新的随机。
    const order: ArtistQueueOrder = kind === "random" ? { kind, seed: newIdempotencyKey() } : { kind };
    queue.load(order, (data) => {
      const tracks = data.items.map(playerTrackOfSummary).filter((track) => unplayableReason(track, true, table) === null);
      const unsupported = data.items.length - tracks.length;
      if (tracks.length === 0) {
        setNotice(data.total === 0 && data.missing_total === 0 ? m.noTracksQueueUnchanged : artistQueueNotice(0, data, unsupported));
        return;
      }
      if (engine.playTracks(tracks) === "queue_full") {
        setNotice(queueFullText());
        return;
      }
      setNotice(artistQueueNotice(tracks.length, data, unsupported));
      setQuiet(unsupported === 0 && data.missing_total === 0 && !data.truncated);
    });
  }
  return {
    start,
    pending: queue.pending,
    brief: queue.error === null ? { text: notice, quiet } : { text: m.loadTracksFailedRetry, quiet: false },
    disabledReason,
    status: (
      <>
        {disabledReason === null ? null : <p>{disabledReason}</p>}
        {capability.isError ? <FailureNotice error={capability.error} action={<Button onClick={() => void capability.refetch()}>{m.retryCheck}</Button>} /> : null}
        {queue.error === null ? null : <FailureNotice error={queue.error} title={m.loadTracksFailed} action={<Button onClick={() => start(lastOrder)}>{m.retry}</Button>} />}
        <p role="status" className={quiet ? styles.quiet : undefined}>
          {notice}
        </p>
      </>
    ),
  };
}

/**
 * 艺人页头部的操作行（与专辑页同一套）：墨色圆形的“播放全部”（唯一的主要操作）、“随机播放”，再接调用方给的心形与“更多”；
 * 结果与说明在操作行下方。
 */
export function ArtistPlayActions({ artistId, extra }: { artistId: string; extra?: ReactNode }) {
  const m = useMessages(routeMessages);
  const playback = useArtistPlayback(artistId);
  const disabled = playback.disabledReason !== null;
  return (
    <div className={styles.playAll}>
      <div className={styles.actions}>
        <span className={styles.disc}>
          <PlayButton size="page" tone="ink" label={m.playAll} disabled={disabled} busy={playback.pending === "album"} onClick={() => playback.start("album")} />
        </span>
        <Button icon={<Shuffle size={16} />} disabled={disabled} busy={playback.pending === "random"} onClick={() => playback.start("random")}>
          {playback.pending === "random" ? m.loadingEllipsis : m.shuffle}
        </Button>
        {extra}
      </div>
      {playback.status}
    </div>
  );
}
