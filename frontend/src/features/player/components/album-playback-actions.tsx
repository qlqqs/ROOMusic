import { ListEnd, ListStart, Shuffle } from "lucide-react";
import { type ReactNode, useState } from "react";
import type { ReleaseDetailDTO } from "../../catalog";
import { Button, FailureNotice, type MenuAction, PlayButton } from "../../../shared/ui";
import { playerTracksOf } from "../engine/tracks";
import { unplayableText } from "../engine/capability";
import { MAX_QUEUE_ENTRIES, type PlayerTrack } from "../engine/queue";
import { usePlaybackCapabilities } from "../hooks/use-playback-capabilities";
import { usePlayerEngine, usePlayerSelector } from "../player-provider";
import styles from "./album-playback-actions.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { playerMessages } from "../messages";

function reasonOf(track: PlayerTrack, table: ReturnType<typeof usePlaybackCapabilities>["data"]): string | null {
  const m = messagesFor(playerMessages);
  if (table === undefined) return m.checkingPlaybackShort;
  const verdict = table.verdictOf(track.source);
  if (verdict.playable) return null;
  return unplayableText(verdict);
}

type AlbumPlayback = {
  /**
   * 墨色圆形的主要操作：当前曲目属于这张专辑（这个版本或同组的其他版本）时是“暂停播放”/“继续播放”，
   * 否则是“播放整张专辑”（从第一首放起）。
   */
  play: ReactNode;
  /** “随机播放”：切到随机模式，从随机的一首开始放整张。 */
  shuffle: ReactNode;
  /** 放进“更多”菜单的项：下一首播放（整张插到当前曲目之后）、加入队列。 */
  actions: MenuAction[];
  /** 不能播放的原因、跳过的曲目、能力检查失败与上一次操作的结果；放在操作行下方，没有内容时不占位。 */
  status: ReactNode;
};

type Kind = "play" | "shuffle" | "next" | "enqueue";

/**
 * 专辑头部的播放动作：页面（app）把它们与收藏、“添加到歌单…”、管理员的项组合成一条操作行与一个“更多”菜单。
 * 四种动作都只放这个版本里能播放的曲目，跳过的曲目数写在结果里；队列放不下时整批不放并说明。
 */
export function useAlbumPlayback({ release, groupId }: { release: ReleaseDetailDTO; groupId: string }): AlbumPlayback {
  const m = useMessages(playerMessages);
  const engine = usePlayerEngine();
  // 只订阅两个基本值：当前曲目是否属于这张专辑、播放区的意图是不是播放（与播放栏的播放键同一判定）。
  const ours = usePlayerSelector((snapshot) => {
    const track = snapshot.current?.track;
    return track !== undefined && (track.releaseId === release.id || track.groupId === groupId);
  });
  const intendsPlay = usePlayerSelector((snapshot) => snapshot.zone?.intent === "play");
  const capability = usePlaybackCapabilities();
  // quiet：只是“已选择 N 首”这类没有新信息的结果，只给读屏播报，不显示。
  const [notice, setNotice] = useState({ text: "", quiet: false });
  const tracks = playerTracksOf(release, groupId);
  const playable = capability.data === undefined ? [] : tracks.filter((track) => reasonOf(track, capability.data) === null);
  const skipped = tracks.length - playable.length;
  const unavailable = playable.length === 0;
  const disabledReason = capability.isError ? m.checkPlaybackFailed : capability.data === undefined ? m.checkingPlayback : unavailable ? m.releaseNotPlayable : null;
  function perform(kind: Kind) {
    let result;
    if (kind === "shuffle") {
      // 先确认放得下再切模式：放不下时模式也不变。随机起点：playTracks 默认从第一首开始，随机播放每次都从第一首放起就不像随机了。
      if (playable.length > MAX_QUEUE_ENTRIES) result = "queue_full" as const;
      else {
        engine.setMode("shuffle");
        result = engine.playTracks(playable, Math.floor(Math.random() * playable.length));
      }
    } else if (kind === "play") result = engine.playTracks(playable);
    else if (kind === "next") result = engine.playNext(playable);
    else result = engine.enqueue(playable);
    if (result === "queue_full") {
      setNotice({ text: m.queueFull, quiet: false });
      return;
    }
    setNotice({ text: m.albumDone(kind, playable.length, skipped), quiet: (kind === "play" || kind === "shuffle") && skipped === 0 });
  }
  return {
    play: (
      ours ? (
        // 正在放这张专辑：按下去暂停或从原处继续，不再从第一首重放。
        <PlayButton size="page" tone="ink" playing={intendsPlay} label={intendsPlay ? m.pausePlayback : m.resumePlayback} onClick={() => (intendsPlay ? engine.pause() : engine.play())} />
      ) : (
        <PlayButton size="page" tone="ink" label={m.playAlbum} disabled={unavailable} onClick={() => perform("play")} />
      )
    ),
    shuffle: (
      <Button icon={<Shuffle size={16} />} disabled={unavailable} onClick={() => perform("shuffle")}>
        {m.shuffle}
      </Button>
    ),
    actions: [
      { id: "play-next", label: m.playNext, icon: <ListStart size={16} />, disabled: unavailable, onSelect: () => perform("next") },
      { id: "enqueue", label: m.addToQueue, icon: <ListEnd size={16} />, disabled: unavailable, onSelect: () => perform("enqueue") },
    ],
    status: (
      <div className={styles.status}>
        {disabledReason === null ? skipped > 0 ? <p>{m.willSkip(skipped)}</p> : null : <p>{disabledReason}</p>}
        {capability.isError ? <FailureNotice error={capability.error} action={<Button onClick={() => void capability.refetch()}>{m.retryCheck}</Button>} /> : null}
        <p role="status" className={notice.quiet ? styles.quiet : undefined}>
          {notice.text}
        </p>
      </div>
    ),
  };
}
