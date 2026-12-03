import type { ReactNode } from "react";
import type { ArtistSummaryDTO, ReleaseGroupSummaryDTO } from "../../features/catalog";
import { SearchResultsView, type BestMatch, type SearchPageSearch, type SearchTrackItemDTO } from "../../features/search";
import { AlbumCardPlay } from "./album-card-play";
import { ArtistRowPlay } from "./artist-row-play";
import { SearchBestMatchPlay, SearchPlaybackNotice, SearchTrackActions, useSearchTrackPlay } from "./search-playback";
import { TrackFavoritesScope } from "./track-favorites-scope";

// 插槽保持同一个函数引用，表格的列定义才不会每次重建。
const renderTrackActions = (item: SearchTrackItemDTO) => <SearchTrackActions item={item} />;
const renderTrackRowsScope = (items: readonly SearchTrackItemDTO[], children: ReactNode) => <TrackFavoritesScope tracks={items}>{children}</TrackFavoritesScope>;
const renderAlbumPlay = (group: ReleaseGroupSummaryDTO) => <AlbumCardPlay group={group} />;
const renderArtistPlay = (artist: ArtistSummaryDTO) => <ArtistRowPlay artistId={artist.id} name={artist.name} placement="card" />;
const renderBestMatchPlay = (best: BestMatch) => <SearchBestMatchPlay best={best} />;

/**
 * 全局搜索的结果页：search 给出类别切换、总览与各类的列表；播放（曲目行、专辑卡片、艺人头像、最佳匹配、窄屏搜索框的建议）由这里经插槽组合，
 * 曲目的收藏状态按页一次读出。查询词、类别与页码来自地址（路由已校验）。
 */
export function SearchPage({ search }: { search: SearchPageSearch }) {
  const { onPlayTrack } = useSearchTrackPlay();
  return (
    <SearchResultsView
      search={search}
      renderTrackActions={renderTrackActions}
      renderTrackRowsScope={renderTrackRowsScope}
      tracksNotice={<SearchPlaybackNotice />}
      renderAlbumPlay={renderAlbumPlay}
      renderArtistPlay={renderArtistPlay}
      renderBestMatchPlay={renderBestMatchPlay}
      onPlayTrack={onPlayTrack}
    />
  );
}
