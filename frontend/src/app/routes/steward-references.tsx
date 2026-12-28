import { Music, Pause, Play, SkipForward } from "lucide-react";
import { useState, type ReactNode } from "react";
import { ArtistMonogram, artworkPath, fetchTrackSummaries, useReleaseLoader } from "../../features/catalog";
import { usePersonalQueue } from "../../features/personal";
import { playerTracksOf, usePlaybackCapabilities, usePlayerEngine, usePlayerSelector } from "../../features/player";
import type { StewardReferenceArt, StewardReferencePlay } from "../../features/steward";
import { Button, useResultToast, useToast } from "../../shared/ui";
import { useRecordPlaybackOrigin } from "../shell/playback-origin";
import { personalQueueNotice, playableOf } from "./personal-playback";
import { queueFullText } from "./track-actions";
import { playerTrackOfSummary, unplayableReason } from "./track-playback";
import styles from "./steward-references.module.css";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

// 管家对话卡片的封面、播放键与播放控制卡（由 app 组合：steward 不导入 catalog、personal 与 player）。
// 播放的结果用顶部提示（同一个 key，连续播放只留最新一条）。

const playToast = "steward-play";

/** 艺人是头像（没有图时是首字母），其余是封面；没有封面时返回 null，由管家显示占位。 */
export function renderStewardArt(art: StewardReferenceArt): ReactNode {
  if (art.kind === "artist") return <ArtistMonogram id={art.id} name={art.name} image={art.artwork?.resource_id ?? null} size="fill" />;
  return art.artwork === null ? null : <ArtImage key={art.artwork.resource_id} resourceId={art.artwork.resource_id} />;
}

/** 读失败时留空（管家的封面框有底色），不显示破图。 */
function ArtImage({ resourceId }: { resourceId: string }) {
  const [failed, setFailed] = useState(false);
  if (failed) return null;
  return <img src={artworkPath(resourceId, 128)} alt="" loading="lazy" decoding="async" onError={() => setFailed(true)} />;
}

export function renderStewardPlay(play: StewardReferencePlay): ReactNode {
  switch (play.kind) {
    case "release":
      return <ReleasePlay releaseId={play.releaseId} groupId={play.groupId} title={play.title} />;
    case "track":
      return <TrackPlay trackId={play.trackId} title={play.title} />;
    case "playlist":
      return <PlaylistPlay playlistId={play.playlistId} title={play.title} />;
  }
}

export function renderStewardPlaybackCard(zoneId: string | null): ReactNode {
  return <StewardPlaybackCard zoneId={zoneId} />;
}

const playIcon = <Play size={16} fill="currentColor" />;

/** 放整张版本（专辑放代表版本）里能播放的曲目，替换当前队列。 */
function ReleasePlay({ releaseId, groupId, title }: { releaseId: string; groupId: string; title: string }) {
  const m = useMessages(routeMessages);
  const engine = usePlayerEngine();
  const capability = usePlaybackCapabilities();
  const loadRelease = useReleaseLoader();
  const toast = useToast();
  const [pending, setPending] = useState(false);
  async function play() {
    const table = capability.data;
    if (table === undefined) return;
    setPending(true);
    try {
      const detail = await loadRelease(releaseId);
      const tracks = playerTracksOf(detail, groupId).filter((track) => unplayableReason(track, true, table) === null);
      if (tracks.length === 0) toast.show({ key: playToast, tone: "warning", message: m.noPlayableIn(title) });
      else if (engine.playTracks(tracks) === "queue_full") toast.show({ key: playToast, tone: "warning", message: queueFullText() });
      else toast.show({ key: playToast, tone: "info", message: m.nowPlayingTitle(title) });
    } catch {
      // 401 由请求层结束会话；其余失败说一句，再按一次就是重试。
      toast.show({ key: playToast, tone: "error", message: m.loadTitleFailed(title) });
    } finally {
      setPending(false);
    }
  }
  return <Button variant="icon" icon={playIcon} label={m.playTitle(title)} disabled={capability.data === undefined} busy={pending} onClick={() => void play()} />;
}

/** 只放这一首（与搜索结果里曲目的播放相同）。 */
function TrackPlay({ trackId, title }: { trackId: string; title: string }) {
  const m = useMessages(routeMessages);
  const engine = usePlayerEngine();
  const capability = usePlaybackCapabilities();
  const toast = useToast();
  const [pending, setPending] = useState(false);
  async function play() {
    const table = capability.data;
    if (table === undefined) return;
    setPending(true);
    try {
      const item = (await fetchTrackSummaries([trackId])).data.items[0];
      if (item === undefined) {
        toast.show({ key: playToast, tone: "warning", message: m.notFoundTitleNamed(title) });
        return;
      }
      const track = playerTrackOfSummary(item);
      const reason = unplayableReason(track, item.present, table);
      if (reason !== null) toast.show({ key: playToast, tone: "warning", message: m.unplayableTitle(track.title, reason) });
      else if (engine.playTracks([track]) === "queue_full") toast.show({ key: playToast, tone: "warning", message: queueFullText() });
      else toast.show({ key: playToast, tone: "info", message: m.nowPlayingTitle(track.title) });
    } catch {
      toast.show({ key: playToast, tone: "error", message: m.loadTitleFailed(title) });
    } finally {
      setPending(false);
    }
  }
  return <Button variant="icon" icon={playIcon} label={m.playTitle(title)} disabled={capability.data === undefined} busy={pending} onClick={() => void play()} />;
}

/** 放歌单里能播放的曲目（与歌单页的“播放全部”相同：每次读最新的，替换当前队列）。 */
function PlaylistPlay({ playlistId, title }: { playlistId: string; title: string }) {
  const m = useMessages(routeMessages);
  const engine = usePlayerEngine();
  const capability = usePlaybackCapabilities();
  const queue = usePersonalQueue({ kind: "playlist", playlistId });
  const recordOrigin = useRecordPlaybackOrigin();
  const toast = useToast();
  useResultToast(queue.error, () => (queue.error === null ? null : { key: playToast, tone: "error", message: m.loadPlaylistFailed(title) }));
  function start() {
    const table = capability.data;
    if (table === undefined) return;
    queue.load({
      onLoaded: (data) => {
        const { tracks, unsupported } = playableOf(data, table);
        if (tracks.length === 0) {
          toast.show({ key: playToast, tone: "warning", message: data.total === 0 ? m.playlistEmpty(title) : personalQueueNotice(0, data, unsupported) });
          return;
        }
        if (engine.playTracks(tracks) === "queue_full") {
          toast.show({ key: playToast, tone: "warning", message: queueFullText() });
          return;
        }
        recordOrigin({ key: `playlist:${playlistId}`, trackIds: tracks.map((track) => track.trackId) });
        toast.show({ key: playToast, tone: "info", message: personalQueueNotice(tracks.length, data, unsupported) });
      },
    });
  }
  return <Button variant="icon" icon={playIcon} label={m.playPlaylist(title)} disabled={capability.data === undefined} busy={queue.pending} onClick={start} />;
}

/**
 * 管家替你播放之后，回答末尾的正在播放：封面、曲名、艺人与播放区名，播放或暂停、下一首。
 * 只显示正在控制的播放区；管家放的是别的播放区（转移到别处）时不显示，由播放栏切换。
 */
function StewardPlaybackCard({ zoneId }: { zoneId: string | null }) {
  const m = useMessages(routeMessages);
  const engine = usePlayerEngine();
  const controlled = usePlayerSelector((snapshot) => snapshot.zone?.zoneId ?? null);
  const zoneName = usePlayerSelector((snapshot) => snapshot.device?.name ?? "");
  const track = usePlayerSelector((snapshot) => snapshot.current?.track ?? null);
  const playing = usePlayerSelector((snapshot) => snapshot.zone?.intent === "play");
  if (controlled === null || track === null || (zoneId !== null && zoneId !== controlled)) return null;
  return (
    <section className={styles.card} aria-label={m.nowPlaying}>
      <span className={styles.art} aria-hidden="true">
        {track.artworkId === null ? <Music /> : <ArtImage key={track.artworkId} resourceId={track.artworkId} />}
      </span>
      <span className={styles.body}>
        <span className={styles.title}>{track.title}</span>
        <span className={styles.meta}>{[track.artist, zoneName].filter((part) => part !== "").join(" · ")}</span>
      </span>
      <span className={styles.controls}>
        <Button variant="icon" icon={playing ? <Pause size={16} fill="currentColor" /> : playIcon} label={playing ? m.pause : m.play} onClick={() => engine.togglePlayback()} />
        <Button variant="icon" icon={<SkipForward size={16} />} label={m.nextTrack} onClick={() => engine.next()} />
      </span>
    </section>
  );
}
