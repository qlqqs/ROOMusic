import { Link, useNavigate } from "@tanstack/react-router";
import { Disc3, FolderPlus, SearchX } from "lucide-react";
import { type ReactNode, useRef } from "react";
import { boundedTotalText } from "../../../shared/lib/pagination";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { buttonClassName, EmptyState, Pagination, type PaginationLinkProps, Panel, QueryContent } from "../../../shared/ui";
import { type AlbumSearch, isFiltered } from "../album-search";
import type { ReleaseGroupSummaryDTO } from "../api/decoders";
import { useAlbumPage } from "../hooks/use-album-page";
import { knownPageCount, pageExtent } from "../list-pages";
import { AlbumFilters } from "./album-filters";
import { AlbumGrid, AlbumGridSkeleton } from "./album-grid";
import styles from "./album-list-view.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { catalogMessages } from "../messages";

/** 结果区块的标题：说明现在看到的是哪一组专辑。 */
function resultsTitle(search: AlbumSearch): string {
  const m = messagesFor(catalogMessages);
  if (search.q !== undefined && search.attention !== undefined) return m.attentionIn(search.q);
  if (search.q !== undefined) return m.filterResults(search.q);
  if (search.attention !== undefined) return m.attentionAlbums;
  return m.allAlbums;
}

/**
 * 专辑列表：搜索、筛选与排序、卡片网格、分页。搜索词、筛选、排序与页码都在地址里（可刷新、可前进后退）；页码越界时用替换历史的方式改到末页，
 * 筛选结果太多、末页未知时改为提示此页没有结果。
 * 翻页与改筛选时旧结果保持可见并标明“正在更新”。isAdmin 只决定空库时的说明，后端仍独立鉴权。
 */
export function AlbumListView({
  search,
  isAdmin,
  renderAlbumPlay,
  toolbarEnd,
}: {
  search: AlbumSearch;
  isAdmin: boolean;
  renderAlbumPlay?: ((group: ReleaseGroupSummaryDTO) => ReactNode) | undefined;
  /** 工具条末尾由页面放进来的操作。 */
  toolbarEnd?: ReactNode;
}) {
  const m = useMessages(catalogMessages);
  const query = useAlbumPage(search);
  const navigate = useNavigate();
  const resultsHeading = useRef<HTMLHeadingElement>(null);
  // 页码链接在结果的下方：不挪动的话，新的一页会停在滚到底的位置，键盘用户还要倒着穿过整页卡片才能到第一张。
  // 点页码链接时把结果顶部滚到视野里并聚焦结果标题，接着 Tab 就是第一张卡片。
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
    onOutOfRange: (lastPage) => void navigate({ to: "/albums", search: { ...search, page: lastPage > 1 ? lastPage : undefined }, replace: true }),
  });
  const filtered = isFiltered(search);
  const pageLink = (target: number, props: PaginationLinkProps) => (
    <Link
      activeOptions={{ exact: true }}
      to="/albums"
      search={{ q: search.q, attention: search.attention, sort: search.sort, page: target > 1 ? target : undefined }}
      onClick={showResultsTop}
      {...props}
    />
  );

  return (
    <>
      <AlbumFilters search={search} end={toolbarEnd} />
      <Panel
        title={resultsTitle(search)}
        headingRef={resultsHeading}
        action={
          pagination === undefined ? undefined : (
            <span className={styles.count}>
              {/* 读屏只在结果到达、数量变化时播报一次；“正在更新”只给看得见的人，不制造多余的播报。 */}
              <span aria-live="polite">{m.albumTotal(filtered, pagination.total, boundedTotalText(pagination))}</span>
              {query.isPlaceholderData ? <span aria-hidden="true">{m.updating}</span> : null}
            </span>
          )
        }
      >
        <QueryContent query={query} loading={<AlbumGridSkeleton />}>
          {(data) => {
            if (outOfRange) return <AlbumGridSkeleton />;
            if (data.pagination.total === 0) {
              return filtered ? (
                <EmptyState
                  icon={<SearchX />}
                  title={m.noMatchingAlbums}
                  action={
                    <Link to="/albums" search={{ sort: search.sort }} className={buttonClassName("secondary")}>
                      {m.clearFilter}
                    </Link>
                  }
                >
                  {m.noMatchingHint}
                </EmptyState>
              ) : (
                <EmptyState
                  icon={<Disc3 />}
                  title={m.noAlbumsYet}
                  action={
                    isAdmin ? (
                      <Link to="/settings/library" className={buttonClassName("primary")}>
                        <FolderPlus size={16} aria-hidden="true" />
                        {m.addMusicFolder}
                      </Link>
                    ) : undefined
                  }
                >
                  {m.noAlbumsHint(isAdmin)}
                </EmptyState>
              );
            }
            return (
              <div className={styles.results} aria-busy={query.isPlaceholderData}>
                {data.items.length === 0 && data.pagination.total_relation === "gte" ? (
                  <p className={styles.pageEmpty}>
                    {m.pageEmpty} {pageLink(1, { className: "", rel: "prev", children: m.backToFirstPage })}
                  </p>
                ) : (
                  <AlbumGrid groups={data.items} search={search} renderPlay={renderAlbumPlay} />
                )}
                <Pagination label={m.albumPagination} {...pageExtent(data.pagination, search.page ?? 1, query.isPlaceholderData)} renderLink={pageLink} />
              </div>
            );
          }}
        </QueryContent>
      </Panel>
    </>
  );
}
