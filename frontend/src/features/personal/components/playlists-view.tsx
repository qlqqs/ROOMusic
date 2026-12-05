import { Link, useNavigate } from "@tanstack/react-router";
import { ListMusic, Plus } from "lucide-react";
import { useRef, useState } from "react";
import { pageCountOf } from "../../../shared/lib/pagination";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { Button, EmptyState, Pagination, Panel, QueryContent } from "../../../shared/ui";
import { AlbumGridLayout, AlbumGridSkeleton } from "../../catalog";
import type { PlaylistSummaryDTO } from "../api/decoders";
import { usePlaylists } from "../hooks/use-playlists";
import { playlistMetaText } from "../playlist-text";
import { CreatePlaylistDialog } from "./create-playlist-dialog";
import { PlaylistCover } from "./playlist-cover";
import styles from "./playlists-view.module.css";
import { useMessages } from "../../../shared/i18n";
import { personalMessages } from "../messages";

function PlaylistCard({ playlist }: { playlist: PlaylistSummaryDTO }) {
  return (
    <li className={styles.item}>
      <Link to="/me/playlists/$playlistId" params={{ playlistId: playlist.id }} className={styles.card}>
        <PlaylistCover playlist={playlist} />
        <span className={styles.name}>{playlist.name}</span> <span className={styles.meta}>{playlistMetaText(playlist)}</span>
      </Link>
    </li>
  );
}

/**
 * 我的歌单：本人的歌单，按最近修改倒序，卡片显示封面、名字、曲目数与总时长。
 * “新建歌单”只要名字，建好后直接进入这个歌单。还没有歌单时“新建歌单”放在居中的空状态里，标题行不再重复。
 */
export function PlaylistsView({ page }: { page: number }) {
  const m = useMessages(personalMessages);
  const list = usePlaylists(page);
  const navigate = useNavigate();
  const [creating, setCreating] = useState(false);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const ready = list.data !== undefined && !list.isPlaceholderData;
  const empty = list.data !== undefined && list.data.pagination.total === 0;
  const pageCount = pageCountOf(list.data?.pagination.total ?? 0, list.data?.pagination.page_size ?? 1);
  const outOfRange = useClampedPage({
    page,
    pageCount,
    ready,
    onOutOfRange: (target) => void navigate({ to: "/me/playlists", search: { page: target > 1 ? target : undefined }, replace: true }),
  });
  const showTop = () => {
    const heading = headingRef.current;
    if (heading === null) return;
    heading.scrollIntoView({ block: "start" });
    heading.focus({ preventScroll: true });
  };
  return (
    <>
      <Panel
        title={m.allPlaylists}
        headingRef={headingRef}
        action={
          empty ? undefined : (
            <Button icon={<Plus size={16} />} onClick={() => setCreating(true)}>
              {m.newPlaylist}
            </Button>
          )
        }
      >
        <QueryContent query={list} loading={<AlbumGridSkeleton />}>
          {(data) =>
            outOfRange ? (
              <AlbumGridSkeleton />
            ) : data.pagination.total === 0 ? (
              <EmptyState
                icon={<ListMusic />}
                title={m.noPlaylistsTitle}
                action={
                  <Button variant="primary" icon={<Plus size={16} />} onClick={() => setCreating(true)}>
                    {m.newPlaylist}
                  </Button>
                }
              >
                {m.noPlaylistsHint}
              </EmptyState>
            ) : (
              <div className={styles.results} aria-busy={list.isPlaceholderData}>
                <AlbumGridLayout>
                  {data.items.map((playlist) => (
                    <PlaylistCard key={playlist.id} playlist={playlist} />
                  ))}
                </AlbumGridLayout>
                <p className={styles.note}>{m.totalPlaylists(data.pagination.total)}</p>
                <Pagination
                  label={m.playlistPagination}
                  page={data.pagination.page}
                  pageCount={pageCount}
                  renderLink={(target, props) => <Link activeOptions={{ exact: true }} to="/me/playlists" search={{ page: target > 1 ? target : undefined }} onClick={showTop} {...props} />}
                />
              </div>
            )
          }
        </QueryContent>
      </Panel>
      <CreatePlaylistDialog
        open={creating}
        title={m.newPlaylist}
        submitLabel={m.create}
        onClose={() => setCreating(false)}
        onCreated={(result) => {
          setCreating(false);
          void navigate({ to: "/me/playlists/$playlistId", params: { playlistId: result.playlist.id } });
        }}
      />
    </>
  );
}
