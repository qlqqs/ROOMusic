import { useState, type ReactNode } from "react";
import { Button, FailureNotice, PlayButton } from "../../shared/ui";
import { PERSONAL_TRACK_LIMIT, usePersonalQueue, type PersonalQueueDTO, type PersonalQueueSource } from "../../features/personal";
import { usePlaybackCapabilities, usePlayerEngine, type CapabilityTable } from "../../features/player";
import { useRecordPlaybackOrigin } from "../shell/playback-origin";
import { queueFullText } from "./track-actions";
import { playerTrackOfSummary, unplayableReason } from "./track-playback";
import styles from "./play-all.module.css";
import { messagesFor, useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/**
 * 放进队列的提示：放了几首；跳过了几首（文件缺失的与这个浏览器放不了的分开说）；超出队列上限、这次没放进来的有几首。
 * 跳过与省略是三组不同的数，不重复计算。
 */
export function personalQueueNotice(queued: number, queue: Pick<PersonalQueueDTO, "missing_count" | "omitted_count">, unsupported: number): string {
  const m = messagesFor(routeMessages);
  const skipped = [queue.missing_count > 0 ? m.missingFiles(queue.missing_count) : "", unsupported > 0 ? m.unsupportedHere(unsupported) : ""].filter((part) => part !== "");
  const head = queued === 0 ? m.nothingPlayable : m.selectedTracks(queued);
  const skippedText = skipped.length === 0 ? "" : m.skippedList(skipped);
  const omitted = queue.omitted_count > 0 ? m.personalOmitted(queue.omitted_count, PERSONAL_TRACK_LIMIT) : "";
  return [head, skippedText, omitted].filter((part) => part !== "").join(m.sentenceJoin);
}

export function playableOf(queue: PersonalQueueDTO, table: CapabilityTable) {
  const tracks = queue.items.map(playerTrackOfSummary).filter((track) => unplayableReason(track, true, table) === null);
  return { tracks, unsupported: queue.items.length - tracks.length };
}

/**
 * 收藏的曲目、一个歌单或当前筛选下评过分的曲目的“播放全部”：每次按下都向服务端读一次（先去掉文件缺失的，再按顺序取前 10,000 首），
 * 去掉这个浏览器放不了的，替换当前队列开始播放；原来的队列满了也不影响。一首都不能播放、读取失败或身份变了时，当前队列不变。
 */
export function PersonalPlayAll({ source, label, trailing }: { source: PersonalQueueSource; label?: string; /** 跟在按钮后面的操作（歌单的“···”）。 */ trailing?: ReactNode }) {
  const m = useMessages(routeMessages);
  const engine = usePlayerEngine();
  const capability = usePlaybackCapabilities();
  const queue = usePersonalQueue(source);
  const recordOrigin = useRecordPlaybackOrigin();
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
        const { tracks, unsupported } = playableOf(data, table);
        if (tracks.length === 0) {
          setNotice(data.total === 0 ? m.noTracksQueueUnchanged : personalQueueNotice(0, data, unsupported));
          return;
        }
        if (engine.playTracks(tracks) === "queue_full") {
          setNotice(queueFullText());
          return;
        }
        // 侧栏据此在这个歌单（或“我喜欢的音乐”）旁标出正在播放。
        recordOrigin({ key: source.kind === "playlist" ? `playlist:${source.playlistId}` : source.kind, trackIds: tracks.map((track) => track.trackId) });
        setNotice(personalQueueNotice(tracks.length, data, unsupported));
        setQuiet(unsupported === 0 && data.missing_count === 0 && data.omitted_count === 0);
      },
    });
  }
  return (
    <div className={styles.playAll}>
      <div className={styles.actions}>
        <PlayButton size="page" tone="ink" label={queue.pending ? m.loadingEllipsis : (label ?? m.playAll)} disabled={disabledReason !== null} busy={queue.pending} onClick={start} />
        {trailing}
      </div>
      {disabledReason === null ? null : <p>{disabledReason}</p>}
      {capability.isError ? <FailureNotice error={capability.error} action={<Button onClick={() => void capability.refetch()}>{m.retryCheck}</Button>} /> : null}
      {queue.error === null ? null : <FailureNotice error={queue.error} title={m.personalLoadFailed} action={<Button onClick={start}>{m.retry}</Button>} />}
      <p role="status" className={quiet ? styles.quiet : undefined}>{notice}</p>
    </div>
  );
}
