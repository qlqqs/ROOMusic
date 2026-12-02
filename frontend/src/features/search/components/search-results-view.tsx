import { Link } from "@tanstack/react-router";
import { History, Search, Trash2, X } from "lucide-react";
import { useId, type ReactNode } from "react";
import { cx } from "../../../shared/lib/class-names";
import { Button, FailureNotice, LinkSegments, Page, Skeleton, useShelf, type LinkSegment } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import { AlbumGridSkeleton, useCatalogState, type ArtistSummaryDTO, type ReleaseGroupSummaryDTO } from "../../catalog";
import type { SearchTrackItemDTO } from "../api/decoders";
import { bestMatchOf, type BestMatch } from "../best-match";
import { CATEGORY_PAGE_SIZE, OVERVIEW_PAGE_SIZE, useAlbumResults, useArtistResults, useTrackResults } from "../hooks/use-search-results";
import { useRecentSearches } from "../recent-searches";
import { searchCategories, searchPageFor, type SearchCategory, type SearchPageSearch } from "../search-params";
import { AlbumResults } from "./album-results";
import { ArtistResults } from "./artist-results";
import { BestMatchCard } from "./best-match-card";
import { GlobalSearchBox } from "./global-search-box";
import { CategorySection, MoreLink, OverviewSection, resultTotalText } from "./result-section";
import { TrackResults } from "./track-results";
import styles from "./search-results-view.module.css";

type SearchResultsViewProps = {
  /** 地址里的查询词、类别与页码（路由已校验）。 */
  search: SearchPageSearch;
  /** 曲目一行的动作：由 app 组合（播放、心形、“更多”）。 */
  renderTrackActions: (item: SearchTrackItemDTO) => ReactNode;
  /** 包住一页曲目行的范围（例如一次读出这一页的收藏状态）：由 app 提供；传入稳定的函数引用。 */
  renderTrackRowsScope?: ((items: readonly SearchTrackItemDTO[], children: ReactNode) => ReactNode) | undefined;
  /** 曲目上方的提示（例如无法检查播放能力时的重试）：由 app 提供，没有时不渲染。 */
  tracksNotice?: ReactNode;
  /** 专辑卡片封面上的播放键：由 app 组合。 */
  renderAlbumPlay?: ((group: ReleaseGroupSummaryDTO) => ReactNode) | undefined;
  /** 艺人头像上的播放键（播放全部曲目）：由 app 组合。 */
  renderArtistPlay?: ((artist: ArtistSummaryDTO) => ReactNode) | undefined;
  /** 最佳匹配右下角的播放键：由 app 组合。 */
  renderBestMatchPlay?: ((best: BestMatch) => ReactNode) | undefined;
  /** 整屏搜索层里曲目建议的播放（窄屏页面里的搜索框）：由 app 组合。 */
  onPlayTrack?: ((item: SearchTrackItemDTO) => void) | undefined;
};

/** 标题超过这么多个字符时降一级字号（与专辑详情的长标题同一种处理）。 */
const COMPACT_TITLE_LENGTH = 40;

/**
 * 搜索结果页：标题下是类别切换（全部、艺人、专辑、曲目，各带数量，写进地址），“全部”是总览：名字完全相同时左边一块最佳匹配、右边前几首曲目，
 * 下面一排专辑、一排艺人；单个类别是完整列表与分页。没有查询词时列出最近搜索。
 * 页面里的搜索框只在窄屏出现（宽屏用顶栏的那一个）。
 */
export function SearchResultsView(props: SearchResultsViewProps) {
  const q = props.search.q;
  const title = q === undefined ? "搜索" : `搜索“${q}”`;
  return (
    <Page title={title} compactTitle={title.length > COMPACT_TITLE_LENGTH}>
      <div className={styles.narrowBox}>
        <GlobalSearchBox currentQuery={q} onPlayTrack={props.onPlayTrack} />
      </div>
      {q === undefined ? <RecentSearchesPanel /> : <Results {...props} q={q} />}
    </Page>
  );
}

/** 没有查询词时：这台浏览器上的最近搜索，一行一个词（点它搜索），行尾删除，标题行清空；没有时一句引导。 */
function RecentSearchesPanel() {
  const { viewer } = useViewerScope();
  const recent = useRecentSearches(viewer.id);
  const titleId = useId();
  if (recent.list.length === 0) {
    return (
      <p className={styles.hint}>
        <Search size={20} aria-hidden="true" />
        输入艺人、专辑或曲目名开始搜索。
      </p>
    );
  }
  return (
    <section className={styles.recent} aria-labelledby={titleId}>
      <div className={styles.recentHead}>
        <h2 id={titleId}>最近搜索</h2>
        <Button variant="icon" icon={<Trash2 size={16} />} label="清空最近搜索" onClick={recent.clear} />
      </div>
      <ul className={styles.recentList}>
        {recent.list.map((q) => (
          <li key={q} className={styles.recentItem}>
            <Link to="/search" search={searchPageFor(q)} className={styles.recentLink} onClick={() => recent.remember(q)}>
              <History size={16} aria-hidden="true" />
              <span>{q}</span>
            </Link>
            <Button variant="icon" icon={<X size={16} />} label={`从最近搜索中删除“${q}”`} onClick={() => recent.remove(q)} />
          </li>
        ))}
      </ul>
    </section>
  );
}

/** 这一类已经读到第 1 页而且一条结果也没有（不是翻到了超出范围的页码）。 */
function settledEmpty(query: { data?: { items: readonly unknown[]; pagination: { total: number; page: number } } | undefined }): boolean {
  const data = query.data;
  return data !== undefined && data.pagination.total === 0 && data.items.length === 0 && data.pagination.page === 1;
}

const categoryLabels: Readonly<Record<SearchCategory, { label: string; unit: string }>> = {
  artists: { label: "艺人", unit: "位" },
  albums: { label: "专辑", unit: "张" },
  tracks: { label: "曲目", unit: "首" },
};

function Results(props: SearchResultsViewProps & { q: string }) {
  const { search, q } = props;
  // 艺人一类只在艺人数据就绪时出现；整理中不出现，也不说明。
  const artistsReady = useCatalogState().data?.artists_state === "ready";
  const type = search.type === "artists" && !artistsReady ? undefined : search.type;
  const page = search.page ?? 1;
  // 总览的三次查询总是发出：类别切换上的数量来自它们，在单个类别里也从缓存取。
  const overview = {
    artists: useArtistResults(q, 1, OVERVIEW_PAGE_SIZE.artists, artistsReady),
    albums: useAlbumResults(q, 1, OVERVIEW_PAGE_SIZE.albums),
    tracks: useTrackResults(q, 1, OVERVIEW_PAGE_SIZE.tracks),
  };
  const category = {
    artists: useArtistResults(q, page, CATEGORY_PAGE_SIZE.artists, artistsReady && type === "artists"),
    albums: useAlbumResults(q, page, CATEGORY_PAGE_SIZE.albums, type === "albums"),
    tracks: useTrackResults(q, page, CATEGORY_PAGE_SIZE.tracks, type === "tracks"),
  };
  const shown = artistsReady ? [overview.artists, overview.albums, overview.tracks] : [overview.albums, overview.tracks];

  // 几类都失败且没有旧结果时（通常是同一个原因，例如服务器没有响应），只显示一条错误和一个“重试”（重试所有类）。
  if (shown.every((query) => query.status === "error" && query.data === undefined)) {
    return (
      <FailureNotice
        error={overview.albums.error}
        title="暂时搜不到结果"
        action={
          shown.some((query) => query.isFetching) ? (
            <Button busy>正在重试…</Button>
          ) : (
            <Button onClick={() => shown.forEach((query) => void query.refetch())}>重试</Button>
          )
        }
      />
    );
  }
  if (shown.every(settledEmpty)) {
    return <p className={styles.empty}>没有找到与“{q}”有关的{artistsReady ? "艺人、" : ""}专辑或曲目。</p>;
  }

  const segment = (key: SearchCategory | "all"): LinkSegment => {
    if (key === "all") return { key, label: "全部", current: type === undefined, accessibleName: "全部" };
    const data = overview[key].data;
    const count = data === undefined ? null : resultTotalText(data.pagination);
    const { label, unit } = categoryLabels[key];
    return {
      key,
      label,
      count,
      current: type === key,
      disabled: settledEmpty(overview[key]),
      accessibleName: count === null ? label : `${label}，${count} ${unit}`,
    };
  };
  const segments = [segment("all"), ...(artistsReady ? [segment("artists")] : []), segment("albums"), segment("tracks")];

  return (
    <>
      <LinkSegments
        label="结果类别"
        variant="tabs"
        items={segments}
        renderLink={(item, linkProps) => (
          <Link to="/search" search={{ q, type: searchCategories.find((category) => category === item.key), page: undefined }} activeOptions={{ explicitUndefined: true }} {...linkProps} />
        )}
      />
      {type === undefined ? (
        <Overview {...props} overview={overview} artistsReady={artistsReady} />
      ) : (
        <Category {...props} type={type} queries={category} />
      )}
    </>
  );
}

type OverviewQueries = {
  artists: ReturnType<typeof useArtistResults>;
  albums: ReturnType<typeof useAlbumResults>;
  tracks: ReturnType<typeof useTrackResults>;
};

/**
 * “全部”：最佳匹配（只在名字完全相同时，等几类都读到再定，免得读到一半换人）与前几首曲目并排，没有最佳匹配时曲目占满整行；
 * 下面一排专辑书架、一排艺人书架。有结果的块才出现；每块标题行右侧的“全部 N …”进入这一类。
 */
function Overview({
  q,
  overview,
  artistsReady,
  renderTrackActions,
  renderTrackRowsScope,
  tracksNotice,
  renderAlbumPlay,
  renderArtistPlay,
  renderBestMatchPlay,
}: SearchResultsViewProps & { q: string; overview: OverviewQueries; artistsReady: boolean }) {
  const albumShelf = useShelf("专辑");
  const artistShelf = useShelf("艺人");
  const shown = artistsReady ? [overview.artists, overview.albums, overview.tracks] : [overview.albums, overview.tracks];
  const decided = shown.every((query) => query.data !== undefined || query.status === "error");
  const best = decided ? bestMatchOf(artistsReady ? overview.artists.data?.items : undefined, overview.albums.data?.items, overview.tracks.data?.items) : null;
  const more = (type: SearchCategory) => (children: ReactNode, className: string) => (
    <Link to="/search" search={{ q, type, page: undefined }} className={className}>
      {children}
    </Link>
  );
  const moreFor = (type: SearchCategory, shownCount: number) => {
    const pagination = overview[type].data?.pagination;
    if (pagination === undefined || (pagination.total <= shownCount && !pagination.has_more)) return undefined;
    return <MoreLink render={more(type)} pagination={pagination} unit={categoryLabels[type].unit} />;
  };
  const tracks = settledEmpty(overview.tracks) ? null : (
    <OverviewSection title="曲目" query={overview.tracks} action={moreFor("tracks", OVERVIEW_PAGE_SIZE.tracks)} loading={<Skeleton label="正在查找曲目" lines={5} />}>
      {(items) => (
        <>
          {tracksNotice}
          {renderTrackRowsScope === undefined ? (
            <TrackResults items={items} renderTrackActions={renderTrackActions} />
          ) : (
            renderTrackRowsScope(items, <TrackResults items={items} renderTrackActions={renderTrackActions} />)
          )}
        </>
      )}
    </OverviewSection>
  );
  return (
    <div className={styles.overview}>
      {best === null ? tracks : (
        <div className={cx(styles.lead, tracks === null && styles.leadAlone)}>
          <BestMatchCard best={best} play={renderBestMatchPlay?.(best) ?? null} />
          {tracks}
        </div>
      )}
      {settledEmpty(overview.albums) ? null : (
        <OverviewSection
          title="专辑"
          query={overview.albums}
          action={
            <span className={styles.actions}>
              {moreFor("albums", OVERVIEW_PAGE_SIZE.albums)}
              {albumShelf.controls}
            </span>
          }
          loading={<AlbumGridSkeleton count={6} />}
        >
          {(items) => (
            <div className={albumShelf.hostClassName}>
              <AlbumResults items={items} listRef={albumShelf.ref} renderPlay={renderAlbumPlay} />
            </div>
          )}
        </OverviewSection>
      )}
      {!artistsReady || settledEmpty(overview.artists) ? null : (
        <OverviewSection
          title="艺人"
          query={overview.artists}
          action={
            <span className={styles.actions}>
              {moreFor("artists", OVERVIEW_PAGE_SIZE.artists)}
              {artistShelf.controls}
            </span>
          }
        >
          {(items) => (
            <div className={artistShelf.hostClassName}>
              <ArtistResults items={items} listRef={artistShelf.ref} renderPlay={renderArtistPlay} />
            </div>
          )}
        </OverviewSection>
      )}
    </div>
  );
}

/** 单个类别：完整列表与分页（页码写进地址）。 */
function Category({
  search,
  q,
  type,
  queries,
  renderTrackActions,
  renderTrackRowsScope,
  tracksNotice,
  renderAlbumPlay,
  renderArtistPlay,
}: SearchResultsViewProps & { q: string; type: SearchCategory; queries: OverviewQueries }) {
  const { label } = categoryLabels[type];
  const renderPageLink = (target: number, linkProps: { className: string; rel: "prev" | "next"; children: ReactNode; onClick: () => void }) => (
    <Link to="/search" search={{ ...search, q, type, page: target > 1 ? target : undefined }} {...linkProps} />
  );
  if (type === "tracks") {
    return (
      <CategorySection title={label} query={queries.tracks} emptyText="没有找到匹配的曲目。" renderPageLink={renderPageLink}>
        {(items) => (
          <>
            {tracksNotice}
            {renderTrackRowsScope === undefined ? (
              <TrackResults items={items} renderTrackActions={renderTrackActions} />
            ) : (
              renderTrackRowsScope(items, <TrackResults items={items} renderTrackActions={renderTrackActions} />)
            )}
          </>
        )}
      </CategorySection>
    );
  }
  if (type === "albums") {
    return (
      <CategorySection title={label} query={queries.albums} emptyText="没有找到匹配的专辑。" renderPageLink={renderPageLink} loading={<AlbumGridSkeleton />}>
        {(items) => <AlbumResults items={items} renderPlay={renderAlbumPlay} />}
      </CategorySection>
    );
  }
  return (
    <CategorySection title={label} query={queries.artists} emptyText="没有找到匹配的艺人。" renderPageLink={renderPageLink}>
      {(items) => <ArtistResults items={items} renderPlay={renderArtistPlay} />}
    </CategorySection>
  );
}
