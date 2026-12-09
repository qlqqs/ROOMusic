import { useState } from "react";
import { DailyMixPanel, useDailyMix, usePersonalQueue } from "../../features/personal";
import { usePlaybackCapabilities, usePlayerEngine } from "../../features/player";
import { Button, FailureNotice } from "../../shared/ui";
import { useRecordPlaybackOrigin } from "../shell/playback-origin";
import { personalQueueNotice, playableOf } from "./personal-playback";
import { queueFullText } from "./track-actions";
import styles from "./overview-playback.module.css";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/**
 * 概览的每日推荐：personal 给出区块，播放由这里组合。整份或从某一首开始播放时都向服务端读一次歌单的队列，
 * 去掉这个浏览器放不了的，替换当前队列；结果只在跳过了歌、队列已满或读取失败时显示在区块下方。
 */
export function DailyMix() {
  const m = useMessages(routeMessages);
  const mix = useDailyMix();
  const playlistId = mix.data?.playlist_id ?? null;
  const engine = usePlayerEngine();
  const capability = usePlaybackCapabilities();
  const queue = usePersonalQueue({ kind: "playlist", playlistId: playlistId ?? "" });
  const recordOrigin = useRecordPlaybackOrigin();
  // 最近一次按下的是整份还是哪一首；只在读取队列期间显示为进行中。
  const [target, setTarget] = useState<string | null>(null);
  const pending = queue.pending ? target : null;
  const [notice, setNotice] = useState("");
  function start(fromTrackId: string | null) {
    const table = capability.data;
    if (table === undefined || playlistId === null || queue.pending) return;
    setTarget(fromTrackId ?? "all");
    setNotice("");
    queue.load({
      onLoaded: (data) => {
        const { tracks, unsupported } = playableOf(data, table);
        if (tracks.length === 0) {
          setNotice(data.total === 0 ? m.noTracksQueueUnchanged : personalQueueNotice(0, data, unsupported));
          return;
        }
        const at = fromTrackId === null ? 0 : Math.max(0, tracks.findIndex((track) => track.trackId === fromTrackId));
        if (engine.playTracks(tracks, at) === "queue_full") {
          setNotice(queueFullText());
          return;
        }
        recordOrigin({ key: `playlist:${playlistId}`, trackIds: tracks.map((track) => track.trackId) });
        // 全部放进去时不说话，变化在播放栏上看得到。
        setNotice(unsupported === 0 && data.missing_count === 0 && data.omitted_count === 0 ? "" : personalQueueNotice(tracks.length, data, unsupported));
      },
    });
  }
  const status = (
    <>
      {queue.error === null ? null : <FailureNotice error={queue.error} title={m.personalLoadFailed} action={<Button onClick={() => start(null)}>{m.retry}</Button>} />}
      {notice === "" ? null : (
        <p role="status" className={styles.status}>
          {notice}
        </p>
      )}
    </>
  );
  return <DailyMixPanel playback={{ start, ready: capability.data !== undefined, pending }} status={status} />;
}
