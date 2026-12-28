import { Star } from "lucide-react";
import { useCallback } from "react";
import { useViewerScope } from "../../features/auth";
import { CollectionHero, CurrentTrackScope, FavoritesView, IconCover, LikedTracksView, type FavoriteTrackDTO, type FavoritesTab } from "../../features/personal";
import { useCurrentTrackMarker } from "../../features/player";
import { Page } from "../../shared/ui";
import { PersonalPlayAll } from "./personal-playback";
import { TrackActions } from "./track-actions";
import { playerTrackOfSummary } from "./track-playback";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

const favoritesSource = { kind: "favorites" } as const;

/** 收藏的一首曲目的行内动作：心形与“更多”，播放按钮在序号的位置（与专辑曲目行相同）。 */
function FavoriteTrackActions({ item }: { item: FavoriteTrackDTO }) {
  const m = useMessages(routeMessages);
  const track = playerTrackOfSummary(item.track);
  return <TrackActions track={track} present={item.track.present} playLabel={m.playTrack(track.title)} playPlacement="lead" retryHint={m.retryAtPlayAll} />;
}

/**
 * 我喜欢的音乐：personal 给出整页（页头、收藏的曲目、翻页与保留行）；“播放全部”与每行的播放、心形、“更多”由这里经插槽组合。
 * 当前曲目（序号换成音柱）从播放器读出后经 CurrentTrackScope 交给曲目表。page 来自地址。
 */
export function LikedPage({ page }: { page: number }) {
  const marker = useCurrentTrackMarker();
  // 插槽保持同一个函数引用，行不必每次重建。
  const renderPlayAll = useCallback(() => <PersonalPlayAll source={favoritesSource} />, []);
  const renderTrackActions = useCallback((item: FavoriteTrackDTO) => <FavoriteTrackActions item={item} />, []);
  return (
    <CurrentTrackScope marker={marker}>
      <LikedTracksView page={page} renderPlayAll={renderPlayAll} renderTrackActions={renderTrackActions} />
    </CurrentTrackScope>
  );
}

/** 我的收藏：合集页头（星形封面，没有“播放全部”），下面是收藏的专辑与艺人两栏；tab 与 page 来自地址。 */
export function FavoritesPage({ tab, page }: { tab: FavoritesTab; page: number }) {
  const m = useMessages(routeMessages);
  const { viewer } = useViewerScope();
  return (
    <Page
      width="browse"
      title={m.favorites}
      header={<CollectionHero title={m.favorites} cover={<IconCover artwork={null} icon={<Star strokeWidth={1.5} />} />} tint="var(--color-accent-100)" owner={viewer.username} actions={null} />}
    >
      <FavoritesView tab={tab} page={page} />
    </Page>
  );
}
