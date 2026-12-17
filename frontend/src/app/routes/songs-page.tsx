import type { ReactNode } from "react";
import { useViewerScope } from "../../features/auth";
import { LibrarySwitch, SongListView, type SongSearch, type TrackSummaryDTO } from "../../features/catalog";
import { useMessages } from "../../shared/i18n";
import { Page } from "../../shared/ui";
import { routeMessages } from "./messages";
import { SongPlayActions } from "./songs-playback";
import { TrackActions } from "./track-actions";
import { TrackFavoritesScope } from "./track-favorites-scope";
import { playerTrackOfSummary } from "./track-playback";

/** 一行的动作：与艺人页、搜索结果同一套（播放、心形、“更多”）。列表只有能播放的曲目。 */
function SongTrackActions({ item }: { item: TrackSummaryDTO }) {
  const m = useMessages(routeMessages);
  const track = playerTrackOfSummary(item);
  return <TrackActions track={track} present={item.present} playLabel={m.playTrack(track.title)} retryHint={m.retryAtPlayAll} />;
}

const renderTrackActions = (item: TrackSummaryDTO) => <SongTrackActions item={item} />;
const renderTrackRowsScope = (items: readonly TrackSummaryDTO[], children: ReactNode) => <TrackFavoritesScope tracks={items}>{children}</TrackFavoritesScope>;

/**
 * 歌曲：所有登录用户都能浏览；筛选词、排序与页码来自地址（路由已校验）。头部是播放全部与随机播放（按当前筛选与排序），
 * 每行的动作与收藏状态由这里组合；窄屏顶部有专辑 / 歌曲切换。
 */
export function SongsPage({ search }: { search: SongSearch }) {
  const m = useMessages(routeMessages);
  const { viewer } = useViewerScope();
  return (
    <Page title={m.songs} back={<LibrarySwitch current="songs" />} actions={<SongPlayActions search={search} />}>
      <SongListView search={search} isAdmin={viewer.role === "admin"} renderTrackActions={renderTrackActions} renderTrackRowsScope={renderTrackRowsScope} />
    </Page>
  );
}
