import { Award } from "lucide-react";
import { useCallback } from "react";
import { useViewerScope } from "../../features/auth";
import { CollectionHero, CurrentTrackScope, IconCover, RatingsView, type RatedTrackDTO, type RatingSort, type RatingsTab } from "../../features/personal";
import { useCurrentTrackMarker } from "../../features/player";
import { Page } from "../../shared/ui";
import { PersonalPlayAll } from "./personal-playback";
import { TrackActions } from "./track-actions";
import { playerTrackOfSummary } from "./track-playback";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 评过分的一首曲目的行内动作：与收藏页相同，播放按钮在序号的位置。 */
function RatedTrackActions({ item }: { item: RatedTrackDTO }) {
  const m = useMessages(routeMessages);
  const track = playerTrackOfSummary(item.track);
  return <TrackActions track={track} present={item.track.present} playLabel={m.playTrack(track.title)} playPlacement="lead" retryHint={m.retryAtPlayAll} />;
}

/**
 * 我的评分：合集页头（徽章封面；曲目栏时页头里是“播放全部”，播放当前筛选与排序下的曲目），下面 personal 给出三栏、筛选、排序与列表；
 * 每行的动作由这里经插槽组合。当前曲目经 CurrentTrackScope 交给曲目表。栏、筛选、排序与页码来自地址。
 */
export function RatingsPage({ tab, minRating, sort, page }: { tab: RatingsTab; minRating: number; sort: RatingSort; page: number }) {
  const m = useMessages(routeMessages);
  const marker = useCurrentTrackMarker();
  const { viewer } = useViewerScope();
  const renderTrackActions = useCallback((item: RatedTrackDTO) => <RatedTrackActions item={item} />, []);
  return (
    <Page
      title={m.ratings}
      header={
        <CollectionHero
          title={m.ratings}
          cover={<IconCover artwork={null} icon={<Award strokeWidth={1.5} />} />}
          tint="var(--color-accent-100)"
          owner={viewer.username}
          actions={tab === "tracks" ? <PersonalPlayAll source={{ kind: "ratings", minRating, sort }} /> : null}
        />
      }
    >
      <CurrentTrackScope marker={marker}>
        <RatingsView tab={tab} minRating={minRating} sort={sort} page={page} renderTrackActions={renderTrackActions} />
      </CurrentTrackScope>
    </Page>
  );
}
