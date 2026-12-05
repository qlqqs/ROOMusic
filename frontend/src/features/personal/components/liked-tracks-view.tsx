import { Link, useNavigate } from "@tanstack/react-router";
import { Heart } from "lucide-react";
import { type ReactNode, useMemo } from "react";
import { pageCountOf } from "../../../shared/lib/pagination";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { EmptyState, Page, Pagination, QueryFailure, Skeleton } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import { useArtworkTint } from "../../catalog";
import type { FavoriteTrackDTO } from "../api/decoders";
import { useFavoriteTracks } from "../hooks/use-favorites";
import { useRetainedRows } from "../hooks/use-retained-rows";
import { CollectionHero, LikedCover, SongsHeading } from "./collection-hero";
import { FavoriteStatusScope } from "./favorite-status-scope";
import { RatingStatusScope } from "./rating-status-scope";
import { UpdatedHint, useCarriedRevision, useResultsTop } from "./favorite-list-parts";
import styles from "./favorites-view.module.css";
import { TrackTable, TrackTableRow } from "./track-table";
import { useMessages } from "../../../shared/i18n";
import { personalMessages } from "../messages";

type LikedTracksViewProps = {
  /** URL 里的页码，从 1 起。 */
  page: number;
  /** 页头的“播放全部”：由 app 组合播放器动作。 */
  renderPlayAll: () => ReactNode;
  /** 曲目一行的播放、心形与“更多”：由 app 组合（传入稳定的函数引用）。 */
  renderTrackActions: (item: FavoriteTrackDTO) => ReactNode;
};

/** 地址里的页码只在 2 及以上时出现。 */
const pageSearch = (page: number) => ({ page: page > 1 ? page : undefined });

/**
 * 我喜欢的音乐：最近收藏曲目的封面压心形的页头（头像与用户名、“播放全部”）、“歌曲 N”，收藏的曲目按收藏时间倒序；没有收藏时是说明怎么收藏的空状态。在这一页里取消收藏后，这一行留在原处、心形变空心，离开这一页或按“刷新”后才消失。
 * 翻页时带上第一页的集合版本，期间收藏有变化就重新读这一页，不把两个版本的结果拼在一起。
 */
export function LikedTracksView({ page, renderPlayAll, renderTrackActions }: LikedTracksViewProps) {
  const m = useMessages(personalMessages);
  const carried = useCarriedRevision(page);
  const list = useFavoriteTracks(page, carried.revision);
  // 页头封面取最近收藏的那首（第一页第一行）；在第一页时与列表是同一个查询。
  const newest = useFavoriteTracks(1, page === 1 ? carried.revision : null);
  const newestArtwork = newest.data?.items[0]?.track.release.artwork ?? null;
  const tint = useArtworkTint(newestArtwork);
  const changed = carried.dropIfChanged(list.error);
  const navigate = useNavigate();
  const { viewer } = useViewerScope();
  const { headingRef, showTop } = useResultsTop();
  const ready = list.data !== undefined && !list.isPlaceholderData && !list.isError;
  const retained = useRetainedRows(ready ? list.data?.items : undefined, (item) => item.track.track_id, `tracks:${page}`);
  const total = list.data?.pagination.total ?? 0;
  const pageCount = pageCountOf(total, list.data?.pagination.page_size ?? 1);
  // 这一页还留着刚取消收藏的行时不规范化页码：末页的收藏全部取消后，这些行仍留在原处，直到离开或刷新。
  const outOfRange = useClampedPage({
    page,
    pageCount,
    ready: ready && retained.rows.length === 0,
    onOutOfRange: (target) => void navigate({ to: "/me/liked", search: pageSearch(target), replace: true }),
  });
  const trackIds = useMemo(() => retained.rows.map((item) => item.track.track_id), [retained.rows]);
  // 序号按当前页的偏移连续编号（留在原处的已取消行也算）。
  const offset = (page - 1) * (list.data?.pagination.page_size ?? 0);

  const failure = list.isError && !changed ? <QueryFailure query={list} /> : null;
  const loaded = list.data !== undefined && !outOfRange;
  const empty = total === 0 && retained.rows.length === 0;
  return (
    <Page
      title={m.liked}
      header={
        <CollectionHero
          title={m.liked}
          cover={<LikedCover artwork={newestArtwork} />}
          tint={newestArtwork === null ? "var(--color-accent-100)" : tint}
          owner={viewer.username}
          actions={loaded && !empty ? renderPlayAll() : null}
        />
      }
    >
      <div className={styles.view}>
        {/* 没有收藏时只有空状态：只有“歌曲”一类，不再显示“歌曲 0”。 */}
        {loaded && empty ? null : <SongsHeading headingRef={headingRef} count={list.data === undefined ? null : total} />}
        {failure}
        {!loaded ? (
          failure === null ? <Skeleton label={m.loadingLiked} lines={4} /> : null
        ) : empty ? (
          <EmptyState icon={<Heart />} title={m.noLiked} action={<Link to="/albums">{m.browseAlbums}</Link>}>
            {m.noLikedHint}
          </EmptyState>
        ) : (
          <div className={styles.results} aria-busy={list.isPlaceholderData || changed}>
            {retained.hasNew ? <UpdatedHint onRefresh={retained.refresh} /> : null}
            {retained.rows.length === 0 ? (
              <p>
                {m.noFavoritesOnPage}{" "}
                <Link to="/me/liked" search={{}}>
                  {m.backToFirstPage}
                </Link>
              </p>
            ) : (
              <FavoriteStatusScope trackIds={trackIds}>
                <RatingStatusScope trackIds={trackIds}>
                  <TrackTable label={m.likedTracks}>
                    {retained.rows.map((item, index) => (
                      <TrackTableRow key={item.track.track_id} track={item.track} number={offset + index + 1} actions={renderTrackActions(item)} />
                    ))}
                  </TrackTable>
                </RatingStatusScope>
              </FavoriteStatusScope>
            )}
            <Pagination
              label={m.likedPagination}
              page={page}
              pageCount={pageCount}
              renderLink={(target, props) => (
                <Link
                  activeOptions={{ exact: true }}
                  to="/me/liked"
                  search={pageSearch(target)}
                  onClick={() => {
                    if (list.data !== undefined) carried.carry(target, list.data.revision);
                    showTop();
                  }}
                  {...props}
                />
              )}
            />
          </div>
        )}
      </div>
    </Page>
  );
}
