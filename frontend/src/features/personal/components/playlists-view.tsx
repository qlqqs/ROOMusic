import { Link, useNavigate } from "@tanstack/react-router";
import { FileUp, ListMusic, Plus } from "lucide-react";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { pageCountOf } from "../../../shared/lib/pagination";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { Button, EmptyState, Pagination, Panel, QueryContent, useToast } from "../../../shared/ui";
import { AlbumGridLayout, AlbumGridSkeleton } from "../../catalog";
import type { PlaylistSummaryDTO } from "../api/decoders";
import { useImportPlaylists } from "../hooks/use-import-playlists";
import { isPlaylistFile, usePlaylistFileDrop } from "../hooks/use-playlist-file-drop";
import { usePlaylists } from "../hooks/use-playlists";
import { playlistMetaText } from "../playlist-text";
import { CreatePlaylistDialog } from "./create-playlist-dialog";
import { ImportPlaylistsDialog } from "./import-playlists-dialog";
import { PlaylistCover } from "./playlist-cover";
import { DailyMixStamp } from "./daily-mix-stamp";
import { SystemPlaylistBadge } from "./system-playlist-badge";
import { useDailyMix } from "../hooks/use-daily-mix";
import { formatDate } from "../../../shared/lib/time";
import styles from "./playlists-view.module.css";
import { useMessages } from "../../../shared/i18n";
import { personalMessages } from "../messages";

/** stampDate：系统维护的每日推荐封面上的日期签；普通歌单是 null。 */
function PlaylistCard({ playlist, fresh, stampDate }: { playlist: PlaylistSummaryDTO; fresh: boolean; stampDate: string | null }) {
  return (
    <li className={styles.item} data-fresh={fresh || undefined}>
      <Link to="/me/playlists/$playlistId" params={{ playlistId: playlist.id }} className={styles.card}>
        <PlaylistCover playlist={playlist} overlay={stampDate === null ? undefined : <DailyMixStamp date={stampDate} small />} />
        <span className={styles.name}>
          {playlist.name}
          {playlist.system_kind === null ? null : <SystemPlaylistBadge size={13} />}
        </span>{" "}
        <span className={styles.meta}>{playlistMetaText(playlist)}</span>
      </Link>
    </li>
  );
}

/**
 * 我的歌单：本人的歌单，系统维护的每日推荐排第一（封面带日期签、名字旁有锁），其余按最近修改倒序；卡片显示封面、名字、曲目数与总时长。
 * “新建歌单”只要名字，建好后直接进入这个歌单。还没有歌单时“新建歌单”放在居中的空状态里，标题行不再重复。
 * 旁边的图标按钮导入 M3U/M3U8 文件（可多选），也可以把文件拖到页面上的任何地方；每个文件建一个歌单，结果在对话框里逐个列出。
 * 关掉结果对话框后，刚建好的歌单卡片描一圈强调色再淡出，指明新歌单在哪里。
 */
/** 关掉导入结果后新歌单卡片强调的时长，与 playlists-view.module.css 的 fresh 动画一致。 */
const FRESH_MS = 2400;

export function PlaylistsView({ page, generate }: { page: number; generate?: ReactNode }) {
  const m = useMessages(personalMessages);
  const list = usePlaylists(page);
  const hasDailyMix = list.data?.items.some((playlist) => playlist.system_kind === "daily_mix") === true;
  const mix = useDailyMix(hasDailyMix);
  const stampOf = (playlist: PlaylistSummaryDTO) =>
    playlist.system_kind !== "daily_mix" ? null : mix.data?.playlist_id === playlist.id ? mix.data.date : formatDate(playlist.updated_at);
  const navigate = useNavigate();
  const [creating, setCreating] = useState(false);
  const imports = useImportPlaylists();
  const toaster = useToast();
  const [fresh, setFresh] = useState<ReadonlySet<string>>(new Set());
  useEffect(() => {
    if (fresh.size === 0) return;
    const timer = window.setTimeout(() => setFresh(new Set()), FRESH_MS);
    return () => window.clearTimeout(timer);
  }, [fresh]);
  /** 选好或拖进来的文件：不是 .m3u/.m3u8 的不导入，弹出提示说明忽略了几个。 */
  const take = (files: readonly File[]) => {
    const accepted = files.filter(isPlaylistFile);
    const ignored = files.length - accepted.length;
    if (accepted.length === 0) toaster.show({ tone: "warning", message: m.dropNoPlaylists });
    else if (ignored > 0) toaster.show({ message: m.dropIgnored(ignored) });
    if (accepted.length > 0) imports.start(accepted);
  };
  const dragging = usePlaylistFileDrop(take);
  const closeImports = () => {
    setFresh(new Set(imports.jobs.flatMap((job) => (job.status === "done" ? [job.result.playlist.id] : []))));
    imports.reset();
  };
  const fileInputRef = useRef<HTMLInputElement>(null);
  const importButton = (
    <Button variant="icon" icon={<FileUp size={18} />} label={m.importPlaylists} tooltip={m.importTooltip} onClick={() => fileInputRef.current?.click()} />
  );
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
            <div className={styles.actions}>
              {generate}
              {importButton}
              <Button icon={<Plus size={16} />} onClick={() => setCreating(true)}>
                {m.newPlaylist}
              </Button>
            </div>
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
                  <div className={styles.actions}>
                    <Button variant="primary" icon={<Plus size={16} />} onClick={() => setCreating(true)}>
                      {m.newPlaylist}
                    </Button>
                    {generate}
                    {importButton}
                  </div>
                }
              >
                <p>{m.noPlaylistsHint}</p>
                <p className={styles.emptyDrop}>{m.noPlaylistsDropHint}</p>
              </EmptyState>
            ) : (
              <div className={styles.results} aria-busy={list.isPlaceholderData}>
                <AlbumGridLayout>
                  {data.items.map((playlist) => (
                    <PlaylistCard key={playlist.id} playlist={playlist} fresh={fresh.has(playlist.id)} stampDate={stampOf(playlist)} />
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
      <input
        ref={fileInputRef}
        type="file"
        accept=".m3u,.m3u8,audio/x-mpegurl,audio/mpegurl"
        multiple
        hidden
        onChange={(event) => {
          const files = Array.from(event.currentTarget.files ?? []);
          event.currentTarget.value = "";
          if (files.length > 0) take(files);
        }}
      />
      {dragging && imports.jobs.length === 0 ? (
        <div className={styles.dropOverlay} aria-hidden="true">
          <div className={styles.dropFrame}>
            <FileUp className={styles.dropIcon} size={28} strokeWidth={1.5} />
            <p className={styles.dropTitle}>{m.dropTitle}</p>
            <p className={styles.dropHint}>{m.dropHint}</p>
          </div>
        </div>
      ) : null}
      <ImportPlaylistsDialog jobs={imports.jobs} busy={imports.busy} dropping={dragging} onRetry={imports.retry} onClose={closeImports} />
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
