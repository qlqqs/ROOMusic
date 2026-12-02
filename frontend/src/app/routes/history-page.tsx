import { useCallback, type ReactNode } from "react";
import { HistoryView, type HistoryItemDTO } from "../../features/listening";
import { CurrentTrackScope } from "../../features/personal";
import { useCurrentTrackMarker } from "../../features/player";
import { HistoryPlayAll, HistoryTrackActions } from "./history-playback";
import { TrackFavoritesScope } from "./track-favorites-scope";

/**
 * 播放历史：listening 给出列表、移除与清除；播放全部、每行的播放、心形与“更多”菜单由这里经插槽组合，
 * 这一页的收藏状态一次读出（包住表格的范围），当前曲目（序号换成音柱）经 CurrentTrackScope 交给曲目表。
 * page 来自地址（2 及以上才写进地址）。
 */
export function HistoryPage({ page }: { page: number }) {
  const marker = useCurrentTrackMarker();
  // 插槽保持同一个函数引用，行不必每次重建。
  const renderPlayAll = useCallback((trailing: ReactNode) => <HistoryPlayAll trailing={trailing} />, []);
  const renderTrackActions = useCallback((item: HistoryItemDTO, requestRemove: () => void) => <HistoryTrackActions item={item} onRemove={requestRemove} />, []);
  const renderRowsScope = useCallback((items: readonly HistoryItemDTO[], children: ReactNode) => <TrackFavoritesScope tracks={items}>{children}</TrackFavoritesScope>, []);
  return (
    <CurrentTrackScope marker={marker}>
      <HistoryView page={page} renderPlayAll={renderPlayAll} renderTrackActions={renderTrackActions} renderRowsScope={renderRowsScope} />
    </CurrentTrackScope>
  );
}
