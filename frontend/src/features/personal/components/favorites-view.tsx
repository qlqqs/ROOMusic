import { Link, useNavigate } from "@tanstack/react-router";
import { useMemo } from "react";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { pageCountOf } from "../../../shared/lib/pagination";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { LinkSegments, Pagination, Panel, QueryFailure, Skeleton, StatusTag } from "../../../shared/ui";
import { AlbumGridLayout, AlbumGridSkeleton, albumMeta, artistMetaText, Cover, useCatalogState } from "../../catalog";
import type { FavoriteAlbumDTO, FavoriteArtistDTO } from "../api/decoders";
import { useFavoriteAlbums, useFavoriteArtists } from "../hooks/use-favorites";
import { useRetainedRows } from "../hooks/use-retained-rows";
import { FavoriteButton } from "./favorite-button";
import { FavoriteStatusScope } from "./favorite-status-scope";
import { UpdatedHint, useCarriedRevision, useResultsTop } from "./favorite-list-parts";
import styles from "./favorites-view.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { personalMessages } from "../messages";

export type FavoritesTab = "albums" | "artists";

const tabs: readonly { tab: FavoritesTab; label: string }[] = [
  { tab: "albums", get label() { return messagesFor(personalMessages).albums; } },
  { tab: "artists", get label() { return messagesFor(personalMessages).artists; } },
];

/** 地址里的 tab：专辑是默认，不写进地址。 */
function tabSearch(tab: FavoritesTab, page?: number) {
  return { tab: tab === "albums" ? undefined : tab, page: page !== undefined && page > 1 ? page : undefined };
}

/**
 * 我的收藏：专辑与艺人两栏（写进地址），都按收藏时间倒序。在这一页里取消收藏后，这一项留在原处、心形变空心，
 * 离开这一页或按“刷新”后才消失。翻页时带上第一页的集合版本，期间收藏有变化就重新读这一页，不把两个版本的结果拼在一起。
 * 收藏的曲目在“我喜欢的音乐”（LikedTracksView）。
 */
export function FavoritesView({ tab, page }: { tab: FavoritesTab; page: number }) {
  const m = useMessages(personalMessages);
  // “艺人”一栏只在后端有艺人能力（整理中或已就绪）时出现，与侧栏的“艺人”入口一致。
  const artistsState = useCatalogState().data?.artists_state;
  const artistsAvailable = artistsState === "preparing" || artistsState === "ready";
  return (
    <div className={styles.view}>
      {artistsAvailable ? (
        <LinkSegments
          label={m.favoriteCategories}
          variant="tabs"
          items={tabs.map((item) => ({ key: item.tab, label: item.label, accessibleName: item.label, current: item.tab === tab }))}
          renderLink={(item, props) => <Link to="/me/favorites" search={tabSearch(tabs.find((entry) => entry.tab === item.key)?.tab ?? tab)} activeOptions={{ explicitUndefined: true }} {...props} />}
        />
      ) : null}
      {tab === "artists" ? <FavoriteArtistsSection key="artists" page={page} /> : <FavoriteAlbumsSection key="albums" page={page} />}
    </div>
  );
}

/** 收藏的一张专辑：可见时整张卡片是去专辑详情的链接；暂时没有可见版本时灰色显示、标“暂时不可用”，没有链接。心形在卡片下方，不放进链接里。 */
function FavoriteAlbumCard({ item }: { item: FavoriteAlbumDTO }) {
  const m = useMessages(personalMessages);
  const { album } = item;
  const representative = album.representative;
  const title = album.title.trim() === "" ? (album.available ? m.untitled : m.unavailableAlbum) : album.title;
  const body = (
    <>
      <Cover artwork={representative?.artwork ?? null} title={title} variant="card" />
      <span className={styles.cardTitle}>{title}</span> <span className={styles.cardArtist}>{album.artist}</span>{" "}
      {representative === null ? null : <span className={styles.cardMeta}>{albumMeta(representative)}</span>}
    </>
  );
  return (
    <li className={styles.album} data-available={album.available ? undefined : "false"}>
      {album.available ? (
        <Link to="/albums/$groupId" params={{ groupId: album.group_id }} className={styles.card}>
          {body}
        </Link>
      ) : (
        <div className={styles.card}>
          {body}
          <span className={styles.cardTags}>
            <StatusTag tone="outline">{m.unavailable}</StatusTag>
          </span>
        </div>
      )}
      <FavoriteButton target={{ kind: "album", id: album.group_id, title }} />
    </li>
  );
}

function FavoriteAlbumsSection({ page }: { page: number }) {
  const m = useMessages(personalMessages);
  const carried = useCarriedRevision(page);
  const list = useFavoriteAlbums(page, carried.revision);
  const changed = carried.dropIfChanged(list.error);
  const navigate = useNavigate();
  const { headingRef, showTop } = useResultsTop();
  const ready = list.data !== undefined && !list.isPlaceholderData && !list.isError;
  const retained = useRetainedRows(ready ? list.data?.items : undefined, (item) => item.album.group_id, `albums:${page}`);
  const total = list.data?.pagination.total ?? 0;
  const pageCount = pageCountOf(total, list.data?.pagination.page_size ?? 1);
  // 这一页还留着刚取消收藏的行时不规范化页码：末页的收藏全部取消后，这些行仍留在原处，直到离开或刷新。
  const outOfRange = useClampedPage({
    page,
    pageCount,
    ready: ready && retained.rows.length === 0,
    onOutOfRange: (target) => void navigate({ to: "/me/favorites", search: tabSearch("albums", target), replace: true }),
  });
  const groupIds = useMemo(() => retained.rows.map((item) => item.album.group_id), [retained.rows]);
  const failure = list.isError && !changed ? <QueryFailure query={list} /> : null;
  return (
    <Panel title={m.favoriteAlbums} headingRef={headingRef}>
      {failure}
      {list.data === undefined || outOfRange ? (
        failure === null ? <AlbumGridSkeleton /> : null
      ) : total === 0 && retained.rows.length === 0 ? (
        <p>
          {m.noFavoriteAlbums} <Link to="/albums">{m.browseAlbums}</Link>
        </p>
      ) : (
        <div className={styles.results} aria-busy={list.isPlaceholderData || changed}>
          {retained.hasNew ? <UpdatedHint onRefresh={retained.refresh} /> : null}
          {retained.rows.length === 0 ? (
            <p>
              {m.noFavoritesOnPage}{" "}
              <Link to="/me/favorites" search={tabSearch("albums")}>
                {m.backToFirstPage}
              </Link>
            </p>
          ) : (
            <FavoriteStatusScope groupIds={groupIds}>
              <AlbumGridLayout>
                {retained.rows.map((item) => (
                  <FavoriteAlbumCard key={item.album.group_id} item={item} />
                ))}
              </AlbumGridLayout>
            </FavoriteStatusScope>
          )}
          <p className={styles.note}>{m.totalAlbums(total)}</p>
          <Pagination
            label={m.favoriteAlbumsPagination}
            page={page}
            pageCount={pageCount}
            renderLink={(target, props) => (
              <Link
                activeOptions={{ exact: true }}
                to="/me/favorites"
                search={tabSearch("albums", target)}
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
    </Panel>
  );
}

/** 收藏的一位艺人：名字是去艺人页的链接，下面是概况；暂时没有存在的曲目时标“暂时不可用”，仍可取消收藏。心形不放进链接里。 */
function FavoriteArtistRow({ item }: { item: FavoriteArtistDTO }) {
  const m = useMessages(personalMessages);
  const { artist } = item;
  const meta = artistMetaText(artist);
  return (
    <li className={styles.artistRow} data-available={item.available ? undefined : "false"}>
      <span className={styles.artistText}>
        <Link to="/artists/$artistId" params={{ artistId: artist.id }} className={styles.artistName}>
          {artist.name}
        </Link>
        {meta === "" ? null : <span className={styles.cardMeta}>{meta}</span>}
        {item.available ? null : (
          <span className={styles.cardTags}>
            <StatusTag tone="outline">{m.unavailable}</StatusTag>
          </span>
        )}
      </span>
      <FavoriteButton target={{ kind: "artist", id: artist.id, title: artist.name }} />
    </li>
  );
}

/** 艺人数据还在整理：只说一句，不把它显示成“没有收藏”。 */
function isPreparing(error: unknown): boolean {
  return isHttpFailure(failureOf(error), 503, "artist_catalog_preparing");
}

function FavoriteArtistsSection({ page }: { page: number }) {
  const m = useMessages(personalMessages);
  const carried = useCarriedRevision(page);
  const list = useFavoriteArtists(page, carried.revision);
  const changed = carried.dropIfChanged(list.error);
  const navigate = useNavigate();
  const { headingRef, showTop } = useResultsTop();
  const ready = list.data !== undefined && !list.isPlaceholderData && !list.isError;
  const retained = useRetainedRows(ready ? list.data?.items : undefined, (item) => item.artist.id, `artists:${page}`);
  const total = list.data?.pagination.total ?? 0;
  const pageCount = pageCountOf(total, list.data?.pagination.page_size ?? 1);
  const outOfRange = useClampedPage({
    page,
    pageCount,
    ready: ready && retained.rows.length === 0,
    onOutOfRange: (target) => void navigate({ to: "/me/favorites", search: tabSearch("artists", target), replace: true }),
  });
  const artistIds = useMemo(() => retained.rows.map((item) => item.artist.id), [retained.rows]);
  const preparing = list.isError && list.data === undefined && isPreparing(list.error);
  const failure = list.isError && !changed && !preparing ? <QueryFailure query={list} /> : null;
  return (
    <Panel title={m.favoriteArtists} headingRef={headingRef}>
      {failure}
      {preparing ? (
        <p role="status">{m.artistsPreparing}</p>
      ) : list.data === undefined || outOfRange ? (
        failure === null ? <Skeleton label={m.loadingFavoriteArtists} lines={4} /> : null
      ) : total === 0 && retained.rows.length === 0 ? (
        <p>
          {m.noFavoriteArtists} <Link to="/artists">{m.browseArtists}</Link>
        </p>
      ) : (
        <div className={styles.results} aria-busy={list.isPlaceholderData || changed}>
          {retained.hasNew ? <UpdatedHint onRefresh={retained.refresh} /> : null}
          {retained.rows.length === 0 ? (
            <p>
              {m.noFavoritesOnPage}{" "}
              <Link to="/me/favorites" search={tabSearch("artists")}>
                {m.backToFirstPage}
              </Link>
            </p>
          ) : (
            <FavoriteStatusScope artistIds={artistIds}>
              <ul className={styles.artistList}>
                {retained.rows.map((item) => (
                  <FavoriteArtistRow key={item.artist.id} item={item} />
                ))}
              </ul>
            </FavoriteStatusScope>
          )}
          <p className={styles.note}>{m.totalArtists(total)}</p>
          <Pagination
            label={m.favoriteArtistsPagination}
            page={page}
            pageCount={pageCount}
            renderLink={(target, props) => (
              <Link
                activeOptions={{ exact: true }}
                to="/me/favorites"
                search={tabSearch("artists", target)}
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
    </Panel>
  );
}
