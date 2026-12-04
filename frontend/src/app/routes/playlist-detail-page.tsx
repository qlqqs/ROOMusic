import { useCallback, type ReactNode } from "react";
import { CurrentTrackScope, PlaylistDetailView, type PlaylistItemDTO, type PlaylistSummaryDTO } from "../../features/personal";
import { useCurrentTrackMarker } from "../../features/player";
import type { MenuAction } from "../../shared/ui";
import { PersonalPlayAll } from "./personal-playback";
import { TrackActions } from "./track-actions";
import { playerTrackOfSummary } from "./track-playback";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 歌单的一行：与各页相同的心形与“更多”，播放按钮在序号的位置，歌单自己的移动与移除接在菜单后面。 */
function PlaylistTrackActions({ item, actions }: { item: PlaylistItemDTO; actions: readonly MenuAction[] }) {
  const m = useMessages(routeMessages);
  const track = playerTrackOfSummary(item.track);
  return <TrackActions track={track} present={item.track.present} playLabel={m.playTrack(track.title)} playPlacement="lead" retryHint={m.retryAtPlayAll} extraActions={actions} />;
}

/**
 * 歌单详情：personal 给出整页（页头、内容、排序、移除与撤销、改名与删除）；“播放全部”与每行的播放、心形、“更多”由这里经插槽组合。
 * 当前曲目经 CurrentTrackScope 交给曲目表。playlistId 与 page 来自地址。
 */
export function PlaylistDetailPage({ playlistId, page }: { playlistId: string; page: number }) {
  const marker = useCurrentTrackMarker();
  const renderPlayAll = useCallback(
    (playlist: PlaylistSummaryDTO, trailing: ReactNode) => <PersonalPlayAll source={{ kind: "playlist", playlistId: playlist.id }} trailing={trailing} />,
    [],
  );
  const renderTrackActions = useCallback((item: PlaylistItemDTO, actions: readonly MenuAction[]) => <PlaylistTrackActions item={item} actions={actions} />, []);
  return (
    <CurrentTrackScope marker={marker}>
      <PlaylistDetailView playlistId={playlistId} page={page} renderPlayAll={renderPlayAll} renderTrackActions={renderTrackActions} />
    </CurrentTrackScope>
  );
}
