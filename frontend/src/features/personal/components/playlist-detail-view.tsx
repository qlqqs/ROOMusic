import { type Announcements, closestCenter, DndContext, type DragEndEvent, KeyboardSensor, PointerSensor, type UniqueIdentifier, useSensor, useSensors } from "@dnd-kit/core";
import { arrayMove, SortableContext, sortableKeyboardCoordinates, useSortable, verticalListSortingStrategy } from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import { Link, useNavigate } from "@tanstack/react-router";
import { CalendarClock, Download, GripVertical, ListMusic, MoreHorizontal, RefreshCw, Trash2 } from "lucide-react";
import { type ReactNode, useEffect, useMemo, useRef, useState } from "react";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { isUuid } from "../../../shared/lib/ids";
import { formatDate } from "../../../shared/lib/time";
import { pageCountOf } from "../../../shared/lib/pagination";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { Button, buttonClassName, ConfirmDialog, EmptyState, FailureNotice, failureToast, type MenuAction, MenuButton, Notice, Page, Pagination, QueryFailure, Skeleton, StatusPage, ToastButton, useResultToast, useToast } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import { trackTitleOf, useArtworkTint } from "../../catalog";
import type { ItemMovedDTO, ItemRemovedDTO, ItemRestoredDTO, PlaylistItemDTO, PlaylistItemsPageDTO, PlaylistSummaryDTO } from "../api/decoders";
import { playlistExportPath, type PlaylistMove } from "../api/playlists";
import type { CommandCallbacks } from "../hooks/use-idempotent-command";
import { PLAYLIST_ITEMS_PAGE_SIZE, usePlaylistCommands, usePlaylistDetail, usePlaylistItems } from "../hooks/use-playlists";
import { overLimitText, playlistDurationText, playlistFailureMessages } from "../playlist-text";
import { useDailyMix, useRefreshDailyMix } from "../hooks/use-daily-mix";
import { usePersonalQueue } from "../hooks/use-favorites";
import { CollectionHero, SongsHeading } from "./collection-hero";
import { CreatePlaylistDialog } from "./create-playlist-dialog";
import { DailyMixStamp } from "./daily-mix-stamp";
import { FreshMark } from "./fresh-mark";
import { SystemPlaylistBadge } from "./system-playlist-badge";
import { FavoriteStatusScope } from "./favorite-status-scope";
import { RatingStatusScope } from "./rating-status-scope";
import { PlaylistCover } from "./playlist-cover";
import { RenamePlaylistDialog } from "./rename-playlist-dialog";
import { TrackTable, TrackTableRow } from "./track-table";
import styles from "./playlist-detail-view.module.css";
import { useMessages } from "../../../shared/i18n";
import { personalMessages } from "../messages";

type PlaylistDetailViewProps = {
  playlistId: string;
  /** URL 里的页码，从 1 起。 */
  page: number;
  /** 页头的“播放全部”：由 app 组合播放器动作；trailing（“···”）放在同一行按钮后面。 */
  renderPlayAll: (playlist: PlaylistSummaryDTO, trailing: ReactNode) => ReactNode;
  /** 一行的播放、心形与“更多”：由 app 组合；actions 是这个歌单的移动与移除，放进同一个“更多”菜单。 */
  renderTrackActions: (item: PlaylistItemDTO, actions: readonly MenuAction[]) => ReactNode;
};


/** 导出为 .m3u8：附件响应，交给浏览器下载，不经过 JSON 请求。 */
function downloadPlaylist(playlistId: string) {
  const link = document.createElement("a");
  link.href = playlistExportPath(playlistId);
  link.download = "";
  document.body.append(link);
  link.click();
  link.remove();
}

function NotFound() {
  const m = useMessages(personalMessages);
  return (
    <StatusPage
      icon={<ListMusic />}
      title={m.playlistNotFound}
      description={m.playlistNotFoundDescription}
      action={<Link to="/me/playlists" className={buttonClassName("primary")}>{m.backToPlaylists}</Link>}
    />
  );
}

export function PlaylistDetailView(props: PlaylistDetailViewProps) {
  return isUuid(props.playlistId) ? <PlaylistDetailContent key={props.playlistId} {...props} /> : <NotFound />;
}

/** 翻页时带上的歌单版本（只对目标页有效）；读到“歌单变了”的 409 就丢掉，从当前版本重新读。自己的修改成功后也丢掉。 */
function useCarriedRevision(page: number) {
  const [carried, setCarried] = useState<{ page: number; revision: number } | null>(null);
  return {
    revision: carried !== null && carried.page === page ? carried.revision : null,
    carry: (target: number, revision: number) => setCarried({ page: target, revision }),
    reset: () => setCarried(null),
    dropIfChanged: (error: unknown) => {
      const changed = isHttpFailure(failureOf(error), 409, "revision_conflict");
      if (changed && carried !== null) setCarried(null);
      return changed;
    },
  };
}

/**
 * 歌单详情：页头（封面、名字与改名、头像与创建日期、“播放全部”与“···”里的删除），“歌曲 N”与总时长；条目按歌单顺序，每行有拖动把手、播放、心形与“更多”
 * （下一首播放、加入队列、添加到歌单…、上移、下移、移到最前、移到最后、从歌单移除）。拖动只在这一页之内，菜单的移动按整个歌单。
 * 同一时间只有一条修改在进行；歌单在别处改过时重新读取并说一句，不静默覆盖。移除后给一个“撤销”。
 */
function PlaylistDetailContent({ playlistId, page, renderPlayAll, renderTrackActions }: PlaylistDetailViewProps) {
  const m = useMessages(personalMessages);
  const navigate = useNavigate();
  const detail = usePlaylistDetail(playlistId);
  const carried = useCarriedRevision(page);
  const items = usePlaylistItems(playlistId, page, carried.revision);
  const changed = carried.dropIfChanged(items.error);
  const commands = usePlaylistCommands(playlistId);
  const { viewer } = useViewerScope();
  // 每日推荐由系统维护：没有改名、删除、排序与移除；页头有日期签、“换一批”与“另存为歌单…”。
  const system = (detail.data?.system_kind ?? items.data?.playlist.system_kind) === "daily_mix";
  const mix = useDailyMix(system);
  const refresh = useRefreshDailyMix();
  const queue = usePersonalQueue({ kind: "playlist", playlistId });
  // 另存的曲目来自播放队列（只有在场的），missing 是没放进去的文件缺失条目数，保存后在提示里说明。
  const [saving, setSaving] = useState<{ ids: readonly string[]; missing: number } | null>(null);
  // 拼图左上那张（单封面时就是显示的那张）的主色。
  const tint = useArtworkTint(detail.data?.cover_groups[0]?.artwork ?? null);
  const toast = useToast();
  const [renaming, setRenaming] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [lastCommand, setLastCommand] = useState<"remove" | "restore" | "move" | null>(null);
  // 拖动放下后的临时顺序：只对放下时的这一页数据有效，新数据到达（成功后重新读取）就回到服务端的顺序；失败时立即丢掉。
  const [dropped, setDropped] = useState<{ base: readonly PlaylistItemDTO[]; order: readonly string[] } | null>(null);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const focusHeading = useRef(false);
  // 上一条失败命令的“重试”：同一个键、同一个请求，成功后的提示与第一次一样。
  const retryRef = useRef<(() => void) | null>(null);

  useEffect(() => {
    if (!focusHeading.current) return;
    focusHeading.current = false;
    headingRef.current?.focus();
  });

  const data = items.data;
  const ready = data !== undefined && !items.isPlaceholderData && !items.isError;
  const total = data?.pagination.total ?? 0;
  const pageCount = pageCountOf(total, data?.pagination.page_size ?? PLAYLIST_ITEMS_PAGE_SIZE);
  const goToPage = (target: number, replace = false) => void navigate({ to: "/me/playlists/$playlistId", params: { playlistId }, search: { page: target > 1 ? target : undefined }, replace });
  const outOfRange = useClampedPage({ page, pageCount, ready, onOutOfRange: (target) => goToPage(target, true) });

  const missing = (detail.isError && isHttpFailure(failureOf(detail.error), 404)) || (items.isError && isHttpFailure(failureOf(items.error), 404));
  const commandFailure = lastCommand === null ? null : commands[lastCommand].state;
  const retryLast = () => retryRef.current?.();
  // 命令失败弹在顶部；结果不确定时可以重试。
  useResultToast(commandFailure, () =>
    commandFailure?.status === "failed"
      ? { ...failureToast(commandFailure.error, { context: "write", messages: playlistFailureMessages(), key: TOAST_KEY }), ...(commandFailure.uncertain ? { action: <ToastButton onClick={retryLast}>{m.retry}</ToastButton> } : {}) }
      : null,
  );
  const refreshError = refresh.error;
  const exhausted = refresh.exhausted;
  const resetRefresh = refresh.reset;
  useEffect(() => {
    if (refreshError === null && !exhausted) return;
    toast.show(refreshError === null ? { key: TOAST_KEY, tone: "info", message: m.dailyMixExhausted } : failureToast(refreshError, { title: m.dailyMixRefreshFailed, key: TOAST_KEY }));
    resetRefresh();
  }, [refreshError, exhausted, resetRefresh, toast, m]);
  useEffect(() => {
    if (queue.error !== null) toast.show(failureToast(queue.error, { title: m.loadTracksFailed, key: TOAST_KEY }));
  }, [queue.error, toast, m]);
  if (missing) return <NotFound />;

  const busy = [commands.remove, commands.restore, commands.move, commands.rename, commands.destroy].some((command) => command.state.status === "pending");
  const state = data?.playlist;
  const summary = detail.data;
  const name = state?.name ?? summary?.name ?? m.playlist;

  const succeeded = () => {
    carried.reset();
  };
  const failed = (error: unknown) => {
    if (isHttpFailure(failureOf(error), 409, "revision_conflict")) carried.reset();
  };

  function move(item: PlaylistItemDTO, request: PlaylistMove, order?: readonly string[]) {
    if (state === undefined || busy) return;
    setLastCommand("move");
    if (order !== undefined && data !== undefined) setDropped({ base: data.items, order });
    const title = trackTitleOf(item.track);
    const callbacks: CommandCallbacks<ItemMovedDTO> = {
      onSucceeded: (result) => {
        succeeded();
        // 拖动的结果眼前就看得到；菜单的移动可能移出这一页，说一句移到了哪里。
        if (request.action === "before") return;
        const targetPage = Math.ceil(result.moved.position / PLAYLIST_ITEMS_PAGE_SIZE);
        toast.show({ key: TOAST_KEY, tone: "success", message: m.movedTo(title, result.moved.position, targetPage === page ? null : targetPage) });
      },
      onFailed: (error) => {
        setDropped(null);
        failed(error);
      },
    };
    retryRef.current = () => commands.move.retry(callbacks);
    commands.move.run({ expectedRevision: state.revision, itemId: item.id, move: request }, callbacks);
  }

  function remove(item: PlaylistItemDTO) {
    if (state === undefined || busy) return;
    setLastCommand("remove");
    const title = trackTitleOf(item.track);
    const callbacks: CommandCallbacks<ItemRemovedDTO> = {
      onSucceeded: (result) => {
        succeeded();
        toast.show({ key: TOAST_KEY, tone: "success", message: m.removed(title), action: <ToastButton onClick={() => restore(result.undo.token, title)}>{m.undo}</ToastButton> });
        // 打开菜单的那一行已经不在了：焦点回到区块标题。
        focusHeading.current = true;
      },
      onFailed: failed,
    };
    retryRef.current = () => commands.remove.retry(callbacks);
    commands.remove.run({ expectedRevision: state.revision, itemId: item.id }, callbacks);
  }

  function restore(token: string, title: string) {
    if (busy) return;
    setLastCommand("restore");
    const callbacks: CommandCallbacks<ItemRestoredDTO> = {
      onSucceeded: (result) => {
        succeeded();
        const position = result.item.position;
        const targetPage = Math.ceil(position / PLAYLIST_ITEMS_PAGE_SIZE);
        toast.show({ key: TOAST_KEY, tone: "success", message: result.outcome === "already_present" ? m.alreadyInPlaylist(title) : m.restored(title, position) });
        if (targetPage !== page) goToPage(targetPage);
      },
    };
    retryRef.current = () => commands.restore.retry(callbacks);
    commands.restore.run({ token }, callbacks);
  }

  const actionsOf = (item: PlaylistItemDTO): MenuAction[] => {
    const count = state?.track_count ?? total;
    const first = item.position <= 1;
    const last = item.position >= count;
    return [
      { id: "up", label: m.moveUp, disabled: busy || first, onSelect: () => move(item, { action: "up" }) },
      { id: "down", label: m.moveDown, disabled: busy || last, onSelect: () => move(item, { action: "down" }) },
      { id: "first", label: m.moveFirst, disabled: busy || first, onSelect: () => move(item, { action: "first" }) },
      { id: "last", label: m.moveLast, disabled: busy || last, onSelect: () => move(item, { action: "last" }) },
      { id: "remove", label: m.removeFromPlaylist, disabled: busy, onSelect: () => remove(item) },
    ];
  };

  const showTop = () => {
    const heading = headingRef.current;
    if (heading === null) return;
    heading.scrollIntoView({ block: "start" });
    heading.focus({ preventScroll: true });
  };


  const trackCount = state?.track_count ?? summary?.track_count;
  // 摘要到达之前用 Page 的默认页头（标题“歌单”）。
  const mixData = system && mix.data !== undefined && mix.data !== null && mix.data.playlist_id === playlistId ? mix.data : null;
  const fresh = new Set(mixData?.fresh_track_ids ?? []);
  // 日期签用当天推荐的日期；推荐还没读到时用歌单的更新时间（按本机时区的日期）。
  const stampDate = mixData?.date ?? (summary === undefined ? null : formatDate(summary.updated_at));
  const saveAs = () =>
    queue.load({
      onLoaded: (result) => setSaving({ ids: result.items.map((track) => track.track_id), missing: result.missing_count }),
    });
  const menuActions: MenuAction[] = system
    ? [
        { id: "save-as", label: m.saveAsPlaylist, icon: <ListMusic size={16} />, disabled: queue.pending, onSelect: saveAs },
        { id: "export", label: m.exportPlaylist, icon: <Download size={16} />, onSelect: () => downloadPlaylist(playlistId) },
      ]
    : [
        { id: "export", label: m.exportPlaylist, icon: <Download size={16} />, onSelect: () => downloadPlaylist(playlistId) },
        { id: "delete", label: m.deletePlaylist, icon: <Trash2 size={16} />, disabled: state === undefined, onSelect: () => setDeleting(true) },
      ];
  const header =
    summary === undefined ? undefined : (
      <CollectionHero
        title={name}
        cover={
          <PlaylistCover
            playlist={{ name, cover_groups: summary.cover_groups }}
            overlay={system && stampDate !== null ? <DailyMixStamp date={stampDate} /> : undefined}
          />
        }
        tint={tint}
        system={
          system
            ? {
                badge: <SystemPlaylistBadge />,
                note: (
                  <>
                    <CalendarClock size={15} aria-hidden="true" />
                    {m.dailyMixSchedule}
                  </>
                ),
              }
            : undefined
        }
        onRename={state === undefined || system ? undefined : () => setRenaming(true)}
        renameBusy={commands.rename.state.status === "pending"}
        owner={viewer.username}
        createdAt={summary.created_at}
        actions={renderPlayAll(
          summary,
          <>
            {system ? <Button variant="icon" icon={<RefreshCw size={18} />} label={m.dailyMixRefresh} busy={refresh.pending} onClick={refresh.refresh} /> : null}
            <MenuButton iconOnly icon={<MoreHorizontal size={16} />} label={m.playlistActions} actions={menuActions} />
          </>,
        )}
      />
    );

  return (
    <>
      <Page title={name} header={header}>
        <div className={styles.body}>
          {summary === undefined && detail.isError ? <QueryFailure query={detail} /> : null}
          <SongsHeading
            headingRef={headingRef}
            count={trackCount ?? null}
            detail={summary === undefined ? "" : playlistDurationText({ ...summary, track_count: trackCount ?? summary.track_count })}
          />
          {state !== undefined && state.over_limit_count > 0 ? <Notice tone="warning">{overLimitText(state.over_limit_count)}</Notice> : null}
          {changed ? <p role="status" className={styles.note}>{m.playlistChanged}</p> : null}
          {items.isError && !changed ? <QueryFailure query={items} /> : null}
          {data === undefined || outOfRange ? (
            items.isError ? null : <Skeleton label={m.loadingPlaylist} lines={6} />
          ) : total === 0 ? (
            <EmptyState icon={<ListMusic />} title={m.playlistEmpty} action={<Link to="/albums">{m.browseAlbums}</Link>}>
              {m.playlistEmptyHint}
            </EmptyState>
          ) : data.items.length === 0 ? (
            <p>
              {m.noTracksOnPage}{" "}
              <Link to="/me/playlists/$playlistId" params={{ playlistId }} search={{}}>
                {m.backToFirstPage}
              </Link>
            </p>
          ) : (
            <div className={styles.results} aria-busy={items.isPlaceholderData || changed}>
              <PlaylistItems
                data={data}
                readOnly={system}
                fresh={fresh}
                order={dropped !== null && dropped.base === data.items ? dropped.order : null}
                busy={busy}
                renderTrackActions={renderTrackActions}
                actionsOf={actionsOf}
                onDrop={(item, order, beforeItemId) => move(item, { action: "before", beforeItemId }, order)}
              />
              <Pagination
                label={m.playlistPagination}
                page={page}
                pageCount={pageCount}
                renderLink={(target, linkProps) => (
                  <Link
                    activeOptions={{ exact: true }}
                    to="/me/playlists/$playlistId"
                    params={{ playlistId }}
                    search={{ page: target > 1 ? target : undefined }}
                    onClick={() => {
                      carried.carry(target, data.playlist.revision);
                      showTop();
                    }}
                    {...linkProps}
                  />
                )}
              />
            </div>
          )}
        </div>
      </Page>
      <CreatePlaylistDialog
        open={saving !== null}
        title={m.saveAsPlaylistTitle}
        submitLabel={m.save}
        initialName={stampDate === null ? name : `${name} ${stampDate}`}
        {...(saving === null ? {} : { trackIds: saving.ids })}
        onClose={() => setSaving(null)}
        onCreated={(result) => {
          const missing = saving?.missing ?? 0;
          setSaving(null);
          toast.show({
            key: TOAST_KEY,
            tone: missing > 0 ? "warning" : "success",
            message: missing > 0 ? m.savedAsMissing(result.playlist.name, missing) : m.savedAs(result.playlist.name),
            action: <ToastButton onClick={() => void navigate({ to: "/me/playlists/$playlistId", params: { playlistId: result.playlist.id } })}>{m.openPlaylist}</ToastButton>,
          });
        }}
      />
      {state === undefined || system ? null : (
        <RenamePlaylistDialog
          open={renaming}
          name={state.name}
          revision={state.revision}
          command={commands.rename}
          onClose={() => {
            setRenaming(false);
          }}
        />
      )}
      <ConfirmDialog
        open={deleting}
        title={m.deletePlaylistQuestion}
        confirmLabel={m.deletePlaylist}
        pending={commands.destroy.state.status === "pending"}
        error={
          commands.destroy.state.status === "failed" ? (
            <FailureNotice
              error={commands.destroy.state.error}
              context="write"
              messages={playlistFailureMessages()}
              action={commands.destroy.state.uncertain ? <Button onClick={() => commands.destroy.retry({ onSucceeded: () => void navigate({ to: "/me/playlists" }) })}>{m.retry}</Button> : undefined}
            />
          ) : undefined
        }
        onCancel={() => {
          commands.destroy.dismiss();
          setDeleting(false);
        }}
        onConfirm={() => {
          if (state === undefined) return;
          commands.destroy.run({ expectedRevision: state.revision }, { onSucceeded: () => void navigate({ to: "/me/playlists" }) });
        }}
      >
        <p>{m.deletePlaylistBody(name)}</p>
      </ConfirmDialog>
    </>
  );
}

type PlaylistItemsProps = {
  data: PlaylistItemsPageDTO;
  /** 系统维护的歌单：没有拖动把手，菜单里没有移动与移除。 */
  readOnly: boolean;
  /** 标金色圆点的曲目（每日推荐里你还没怎么听过的）。 */
  fresh: ReadonlySet<string>;
  /** 放下后的临时顺序（条目 ID）；没有时按服务端的顺序。 */
  order: readonly string[] | null;
  /** 有修改正在进行：不能开始新的拖动。 */
  busy: boolean;
  renderTrackActions: PlaylistDetailViewProps["renderTrackActions"];
  actionsOf: (item: PlaylistItemDTO) => MenuAction[];
  /** 拖动放下：beforeItemId 是放下后紧跟在它后面的条目（本页最后时是下一页的第一项，整个歌单的最后时是 null）。 */
  onDrop: (item: PlaylistItemDTO, order: readonly string[], beforeItemId: string | null) => void;
};

/**
 * 一页条目与拖动排序。鼠标与触屏按住把手拖动，键盘在把手上按空格拿起、方向键移动、空格放下（Esc 取消），过程由读屏播报。
 * 放下后先按新顺序显示，服务端的结果到达后以它为准；失败时回到原来的顺序。
 */
function PlaylistItems({ data, readOnly, fresh, order, busy, renderTrackActions, actionsOf, onDrop }: PlaylistItemsProps) {
  const m = useMessages(personalMessages);
  const sensors = useSensors(useSensor(PointerSensor), useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates }));
  const byId = useMemo(() => new Map(data.items.map((item) => [item.id, item])), [data.items]);
  const rows = order === null ? data.items : order.flatMap((id) => byId.get(id) ?? []);
  const ids = rows.map((item) => item.id);
  const trackIds = useMemo(() => data.items.map((item) => item.track.track_id), [data.items]);
  const firstPosition = data.items[0]?.position ?? 1;
  const titleOf = (id: UniqueIdentifier) => {
    const item = byId.get(String(id));
    return item === undefined ? m.track : trackTitleOf(item.track);
  };
  const positionOf = (id: UniqueIdentifier) => firstPosition + Math.max(0, ids.indexOf(String(id)));
  const announcements: Announcements = {
    onDragStart: ({ active }) => m.dragStart(titleOf(active.id), positionOf(active.id)),
    onDragOver: ({ active, over }) => (over === null ? undefined : m.dragOver(titleOf(active.id), positionOf(over.id))),
    onDragEnd: ({ active, over }) => (over === null ? m.dragBack(titleOf(active.id)) : m.dragEnd(titleOf(active.id), positionOf(over.id))),
    onDragCancel: ({ active }) => m.dragCancel(titleOf(active.id)),
  };
  function dragEnd({ active, over }: DragEndEvent) {
    if (over === null || active.id === over.id) return;
    const from = ids.indexOf(String(active.id));
    const to = ids.indexOf(String(over.id));
    const item = byId.get(String(active.id));
    if (from < 0 || to < 0 || item === undefined) return;
    const next = arrayMove(ids, from, to);
    onDrop(item, next, next[to + 1] ?? data.page_after_item_id);
  }
  if (readOnly)
    return (
      <FavoriteStatusScope trackIds={trackIds}>
        <RatingStatusScope trackIds={trackIds}>
          <TrackTable label={m.playlistTracks}>
            {data.items.map((item) => (
              <TrackTableRow
                key={item.id}
                track={item.track}
                number={item.position}
                lead={fresh.has(item.track.track_id) ? <FreshMark /> : undefined}
                actions={renderTrackActions(item, [])}
              />
            ))}
          </TrackTable>
        </RatingStatusScope>
      </FavoriteStatusScope>
    );
  return (
    <FavoriteStatusScope trackIds={trackIds}>
      <RatingStatusScope trackIds={trackIds}>
        {/* DndContext 在表格外面：它在自己的位置渲染读屏说明与播报区，放进表体会让 rowgroup 里出现不是 row 的元素。 */}
        <DndContext
          sensors={sensors}
          collisionDetection={closestCenter}
          onDragEnd={dragEnd}
          accessibility={{ announcements, screenReaderInstructions: { draggable: m.dragInstructions } }}
        >
          <TrackTable label={m.playlistTracks} sortable>
            <SortableContext items={ids} strategy={verticalListSortingStrategy}>
              {rows.map((item) => (
                <PlaylistRow key={item.id} item={item} disabled={busy} actions={renderTrackActions(item, actionsOf(item))} />
              ))}
            </SortableContext>
          </TrackTable>
        </DndContext>
      </RatingStatusScope>
    </FavoriteStatusScope>
  );
}

function PlaylistRow({ item, disabled, actions }: { item: PlaylistItemDTO; disabled: boolean; actions: ReactNode }) {
  const m = useMessages(personalMessages);
  const { attributes, listeners, setNodeRef, setActivatorNodeRef, transform, transition, isDragging } = useSortable({ id: item.id, disabled });
  return (
    <TrackTableRow
      ref={setNodeRef}
      track={item.track}
      number={item.position}
      actions={actions}
      style={{ transform: CSS.Translate.toString(transform), transition }}
      dragging={isDragging}
      handle={
        // 修改进行中不能开始新的拖动，但把手不设 disabled：键盘放下后焦点留在把手上，不丢到页面开头。
        <button ref={setActivatorNodeRef} type="button" aria-label={m.dragToReorder(trackTitleOf(item.track))} {...attributes} {...listeners}>
          <GripVertical size={18} aria-hidden="true" />
        </button>
      }
    />
  );
}


const TOAST_KEY = "playlist-command";
