import { useCallback } from "react";
import type { BestMatch, SearchNowPlaying, SearchTrackItemDTO } from "../../features/search";
import { useCurrentTrackMarker, usePlaybackCapabilities, usePlayerEngine } from "../../features/player";
import { Button, FailureNotice, PlayButton, useToast } from "../../shared/ui";
import { AlbumCardPlay } from "./album-card-play";
import { ArtistRowPlay } from "./artist-row-play";
import { queueFullText, TrackActions } from "./track-actions";
import { playerTrackOfSummary, unplayableReason } from "./track-playback";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

// 搜索里的播放由 app 组合：search 不导入 player 与 personal，player 也不认识搜索结果。
// 结果页曲目行的动作是各页共用的 TrackActions（播放、心形、“更多”里的下一首播放、加入队列、添加到歌单…），与历史、收藏、歌单页一致；
// 心形的状态来自结果页按页包住的收藏状态范围（search-page.tsx）。专辑卡片、艺人头像与最佳匹配的播放键沿用专辑库与艺人列表的同一套部件。

/**
 * 一行的动作：“播放”替换当前队列并只播放这一首；文件缺失或不能播放时播放与入队不可用，但仍可以收藏、加入歌单。
 */
export function SearchTrackActions({ item }: { item: SearchTrackItemDTO }) {
  const m = useMessages(routeMessages);
  const track = playerTrackOfSummary(item);
  return <TrackActions track={track} present={item.present} playLabel={m.playTrack(track.title)} retryHint={m.retryAboveTracks} />;
}

/** 曲目列表上方：无法检查播放能力时给一次重试（不在每一行重复）；能检查时不渲染。 */
export function SearchPlaybackNotice() {
  const m = useMessages(routeMessages);
  const capability = usePlaybackCapabilities();
  if (!capability.isError) return null;
  return <FailureNotice error={capability.error} title={m.checkPlaybackFailedTitle} action={<Button onClick={() => void capability.refetch()}>{m.retryCheck}</Button>} />;
}

/**
 * 搜索框建议里的“直接播放”：替换当前队列，只放这一首；结果用顶部提示（同一个 key，连续播放只留最新一条），不能播放时说明原因。
 * nowPlaying 给建议里同一首的封面画音柱。
 */
export function useSearchTrackPlay(): { onPlayTrack: (item: SearchTrackItemDTO) => void; nowPlaying: SearchNowPlaying } {
  const m = useMessages(routeMessages);
  const engine = usePlayerEngine();
  const capability = usePlaybackCapabilities();
  const toast = useToast();
  const marker = useCurrentTrackMarker();
  const onPlayTrack = useCallback(
    (item: SearchTrackItemDTO) => {
      const track = playerTrackOfSummary(item);
      const reason = item.present && capability.isError ? m.checkPlaybackFailedLater : unplayableReason(track, item.present, capability.data);
      if (reason !== null) {
        toast.show({ key: "search-play", tone: "warning", message: m.unplayableTitle(track.title, reason) });
        return;
      }
      if (engine.playTracks([track]) === "queue_full") {
        toast.show({ key: "search-play", tone: "warning", message: queueFullText() });
        return;
      }
      toast.show({ key: "search-play", tone: "info", message: m.nowPlayingTitle(track.title) });
    },
    [engine, capability.isError, capability.data, toast, m],
  );
  const nowPlaying = marker.trackId === undefined ? null : { trackId: marker.trackId, playing: marker.playing };
  return { onPlayTrack, nowPlaying };
}

/** 最佳匹配右下角的播放键：艺人播放全部曲目，专辑放整张，曲目只放这一首（与曲目行的播放相同）。 */
export function SearchBestMatchPlay({ best }: { best: BestMatch }) {
  if (best.kind === "artist") return <ArtistRowPlay artistId={best.item.artist.id} name={best.item.artist.name} placement="card" />;
  if (best.kind === "album") return <AlbumCardPlay group={best.item.group} />;
  return <BestTrackPlay item={best.item} />;
}

function BestTrackPlay({ item }: { item: SearchTrackItemDTO }) {
  const m = useMessages(routeMessages);
  const { onPlayTrack } = useSearchTrackPlay();
  const capability = usePlaybackCapabilities();
  const track = playerTrackOfSummary(item);
  const reason = unplayableReason(track, item.present, capability.data);
  return <PlayButton size="card" tone="accent" label={m.playTrack(track.title)} tooltip={reason ?? undefined} disabled={reason !== null} onClick={() => onPlayTrack(item)} />;
}

