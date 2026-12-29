import { Link, useNavigate } from "@tanstack/react-router";
import { FolderPlus, Music, SearchX } from "lucide-react";
import { type ReactNode, useMemo, useRef } from "react";
import { punct, useMessages } from "../../../shared/i18n";
import { formatDuration } from "../../../shared/lib/duration";
import { boundedTotalText } from "../../../shared/lib/pagination";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { buttonClassName, type Column, DataTable, EmptyState, Pagination, type PaginationLinkProps, Panel, QueryContent, Skeleton, StatusTag, VisuallyHidden } from "../../../shared/ui";
import { trackArtistOf, trackArtistRefsOf, trackTitleOf, type TrackSummaryDTO } from "../api/track-summary";
import { useSongPage } from "../hooks/use-song-page";
import { knownPageCount, pageExtent } from "../list-pages";
import { catalogMessages } from "../messages";
import type { SongSearch } from "../song-search";
import { ArtistNames } from "./artist-names";
import { Cover } from "./cover";
import { SongFilters } from "./song-filters";
import styles from "./song-list-view.module.css";

/** 发行说明（重制版、纪念版……）：同一首歌的几个发行在列表里各占一行，靠它区分；没有说明时为 null。 */
function editionOf(item: TrackSummaryDTO): string | null {
  const edition = item.release.edition?.trim() ?? "";
  return edition === "" ? null : edition;
}

/**
 * 歌曲列表：全库能播放的曲目平铺成一张表，专辑的每个发行都列出（同一首歌的原版与重制版各占一行，专辑栏的发行说明标签区分）。
 * 筛选词、排序与页码都在地址里；页码越界时用替换历史的方式改到末页，筛选结果太多、末页未知时改为提示此页没有结果；翻页与改筛选时旧结果保持可见并标明“正在更新”。
 * 每行的动作与收藏状态范围由 app 经插槽组合（catalog 不导入播放器与个人库）。isAdmin 只决定空库时的说明，后端仍独立鉴权。
 */
export function SongListView({
  search,
  isAdmin,
  renderTrackActions,
  renderTrackRowsScope,
}: {
  search: SongSearch;
  isAdmin: boolean;
  renderTrackActions: (item: TrackSummaryDTO) => ReactNode;
  renderTrackRowsScope?: ((items: readonly TrackSummaryDTO[], children: ReactNode) => ReactNode) | undefined;
}) {
  const m = useMessages(catalogMessages);
  const query = useSongPage(search);
  const navigate = useNavigate();
  const resultsHeading = useRef<HTMLHeadingElement>(null);
  // 页码链接在结果下方：点了以后把结果顶部滚进视野并聚焦标题，接着 Tab 就是第一行（同专辑列表）。
  const showResultsTop = () => {
    const heading = resultsHeading.current;
    if (heading === null) return;
    heading.scrollIntoView({ block: "start" });
    heading.focus({ preventScroll: true });
  };
  const pagination = query.data?.pagination;
  const pageCount = knownPageCount(pagination);
  const outOfRange = useClampedPage({
    page: search.page ?? 1,
    pageCount: pageCount ?? 0,
    ready: pageCount !== undefined && !query.isPlaceholderData,
    onOutOfRange: (lastPage) => void navigate({ to: "/songs", search: { ...search, page: lastPage > 1 ? lastPage : undefined }, replace: true }),
  });
  const filtered = search.q !== undefined;
  const pageLink = (target: number, props: PaginationLinkProps) => (
    <Link activeOptions={{ exact: true }} to="/songs" search={{ q: search.q, sort: search.sort, page: target > 1 ? target : undefined }} onClick={showResultsTop} {...props} />
  );

  const columns = useMemo(
    (): Column<TrackSummaryDTO>[] => [
      {
        id: "track",
        header: m.track,
        rowHeader: true,
        truncate: true,
        width: "38%",
        cellTitle: (item) => trackTitleOf(item),
        cell: (item) => (
          <span className={styles.title}>
            <Cover artwork={item.release.artwork} title={item.release.album_title} variant="thumb" size={36} />
            <span className={styles.titleText}>{trackTitleOf(item)}</span>
          </span>
        ),
      },
      {
        id: "artist",
        header: m.artist,
        truncate: true,
        width: "22%",
        secondary: true,
        cellTitle: (item) => trackArtistOf(item),
        cell: (item) => <ArtistNames text={trackArtistOf(item)} refs={trackArtistRefsOf(item)} />,
      },
      {
        id: "album",
        header: m.album,
        truncate: true,
        width: "28%",
        secondary: true,
        cellTitle: (item) => {
          const edition = editionOf(item);
          return edition === null ? item.release.album_title : `${item.release.album_title}${punct().paren(edition)}`;
        },
        cell: (item) => {
          const edition = editionOf(item);
          return (
            <span className={styles.album}>
              <Link to="/albums/$groupId" params={{ groupId: item.group_id }} search={{ release: item.release.id }} className={styles.albumLink}>
                {item.release.album_title}
              </Link>
              {edition === null ? null : (
                <span className={styles.edition}>
                  <StatusTag tone="outline">
                    <span className={styles.editionText}>{edition}</span>
                  </StatusTag>
                </span>
              )}
            </span>
          );
        },
      },
      { id: "actions", header: m.songActions, headerContent: <VisuallyHidden>{m.songActions}</VisuallyHidden>, hideLabelWhenStacked: true, besideRowHeader: true, cell: (item) => renderTrackActions(item) },
      { id: "duration", header: m.duration, numeric: true, secondary: true, cell: (item) => <span className={styles.duration}>{formatDuration(item.duration_seconds)}</span> },
    ],
    [renderTrackActions, m],
  );

  return (
    <Panel
      title={filtered ? m.filterResults(search.q ?? "") : m.allSongs}
      headingRef={resultsHeading}
      action={
        <SongFilters
          search={search}
          count={
            pagination === undefined ? null : (
              <span className={styles.count}>
                {/* 读屏只在结果到达、数量变化时播报一次；“正在更新”只给看得见的人。 */}
                <span aria-live="polite">{m.songTotal(filtered, pagination.total, boundedTotalText(pagination))}</span>
                {query.isPlaceholderData ? <span aria-hidden="true">{m.updating}</span> : null}
              </span>
            )
          }
        />
      }
    >
      <QueryContent query={query} loading={<Skeleton label={m.loadingSongs} lines={6} />}>
        {(data) => {
          if (outOfRange) return <Skeleton label={m.loadingSongs} lines={6} />;
          if (data.pagination.total === 0) {
            return filtered ? (
              <EmptyState
                icon={<SearchX />}
                title={m.noMatchingSongs}
                action={
                  <Link to="/songs" search={{ sort: search.sort }} className={buttonClassName("secondary")}>
                    {m.clearFilter}
                  </Link>
                }
              >
                {m.noMatchingSongsHint}
              </EmptyState>
            ) : (
              <EmptyState
                icon={<Music />}
                title={m.noSongsYet}
                action={
                  isAdmin ? (
                    <Link to="/settings/library" className={buttonClassName("primary")}>
                      <FolderPlus size={16} aria-hidden="true" />
                      {m.addMusicFolder}
                    </Link>
                  ) : undefined
                }
              >
                {m.noSongsHint(isAdmin)}
              </EmptyState>
            );
          }
          const table = <DataTable caption={m.songsCaption} columns={columns} rows={data.items} rowKey={(item) => item.track_id} contextRows />;
          return (
            <div className={styles.results} aria-busy={query.isPlaceholderData}>
              {data.items.length === 0 && data.pagination.total_relation === "gte" ? (
                <p className={styles.pageEmpty}>
                  {m.pageEmpty} {pageLink(1, { className: "", rel: "prev", children: m.backToFirstPage })}
                </p>
              ) : renderTrackRowsScope === undefined ? (
                table
              ) : (
                renderTrackRowsScope(data.items, table)
              )}
              <Pagination label={m.songPagination} {...pageExtent(data.pagination, search.page ?? 1, query.isPlaceholderData)} renderLink={pageLink} />
            </div>
          );
        }}
      </QueryContent>
    </Panel>
  );
}
