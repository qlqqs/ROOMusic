import { type Announcements, closestCenter, DndContext, type DragEndEvent, KeyboardSensor, PointerSensor, type UniqueIdentifier, useSensor, useSensors } from "@dnd-kit/core";
import { arrayMove, SortableContext, sortableKeyboardCoordinates, useSortable, verticalListSortingStrategy } from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import { ArrowDown, ArrowUp, ChevronRight, GripVertical, MoreHorizontal, Play, Trash2, X } from "lucide-react";
import { memo, type ReactNode, useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import { formatDuration, formatSpokenDuration } from "../../../shared/lib/duration";
import { formatCount } from "../../../shared/lib/number";
import { useMediaQuery } from "../../../shared/lib/use-media-query";
import { Button, ConfirmDialog, type MenuAction, MenuButton } from "../../../shared/ui";
import type { PlayerTrack, QueueEntry } from "../engine/queue";
import { usePlayerEngine, usePlayerSelector } from "../player-provider";
import { PlayerArtwork } from "./player-artwork";
import { failureLabels, statusLabels } from "./player-labels";
import styles from "./player-queue.module.css";
import { useMessages } from "../../../shared/i18n";
import { playerMessages } from "../messages";

type PlayerQueueProps = {
  /** 标题的 id：队列抽屉用它作对话框的名称。 */
  headingId: string;
  /** 关闭抽屉。 */
  onClose: () => void;
  /** 队列标题旁的动作（例如“存为歌单”）：拿到的是此刻队列里的曲目（按队列顺序，可能重复）；由 app 组合，player 不认识歌单。 */
  renderQueueActions?: ((tracks: readonly PlayerTrack[]) => ReactNode) | undefined;
};

const REDUCED_MOTION = "(prefers-reduced-motion: reduce)";
/** 移除时行收起的时长，与样式里的动画一致。 */
const REMOVE_MS = 160;
/** 每段渲染的行数：万首队列只渲染正在播放附近的一段，“接下来”滚到底时再接一段，“已播放”往前一段一段展开。 */
const QUEUE_PAGE = 100;

/** 头部统计：“23 首 · 1 小时 32 分钟”；有曲目时长未知时总时长写“以上”。 */
function summaryText(entries: readonly QueueEntry[], m: (typeof playerMessages)[keyof typeof playerMessages]): string {
  if (entries.length === 0) return m.queueEmpty;
  const known = entries.filter((entry) => entry.track.durationSeconds !== null);
  const total = known.reduce((sum, entry) => sum + (entry.track.durationSeconds ?? 0), 0);
  const count = m.queueTracks(entries.length);
  if (known.length === 0) return count;
  const duration = formatSpokenDuration(total, { floor: known.length < entries.length });
  return `${count} · ${known.length < entries.length ? m.atLeast(duration) : duration}`;
}

/** “正在播放”封面角上的三根律动条：只在播放中跳动（减少动态效果时静止），装饰性的。 */
function PlayingBars({ playing }: { playing: boolean }) {
  return <span className={styles.bars} data-playing={playing ? "" : undefined} aria-hidden="true"><i /><i /><i /></span>;
}

/** 拖动传感器的选项放在模块里：dnd-kit 按选项引用缓存传感器，渲染里新建会让拖动上下文每次更换，所有行跟着重绘。 */
const POINTER_OPTIONS = { activationConstraint: { distance: 4 } };
const KEYBOARD_OPTIONS = { coordinateGetter: sortableKeyboardCoordinates };

type RowProps = {
  entry: QueueEntry;
  /** 是否在完整队列的首、尾：决定“上移”“下移”能否用。不传下标，队首插入时其余行不用重绘。 */
  first: boolean;
  last: boolean;
  current: boolean;
  secondary: string;
  /** 正在播放的状态（律动条）；只有当前行用。 */
  playing: boolean;
  removing: boolean;
  dimmed?: boolean;
  /** 三个动作都由抽屉给出稳定的函数，按条目 ID 操作；行用 memo，只有自己的属性变了才重绘。 */
  onPlay: (entryId: string) => void;
  /** 上移（-1）或下移（1）一位。 */
  onMoveBy: (entryId: string, delta: -1 | 1) => void;
  onRemove: (entryId: string) => void;
};

/**
 * 队列的一行：把手、封面、标题与艺人（失败时写原因）、时长，行尾“移除”与“更多”（播放此项、上移、下移、移除）。
 * 除当前项外，点行（封面与文字）播放这一项。当前项不能拖（没有把手），但别的行可以越过它。
 */
const QueueRow = memo(function QueueRow({ entry, first, last, current, secondary, playing, removing, dimmed = false, onPlay: play, onMoveBy: moveBy, onRemove: removeEntry }: RowProps) {
  const m = useMessages(playerMessages);
  const onPlay = () => play(entry.entryId);
  const onRemove = () => removeEntry(entry.entryId);
  const { attributes, listeners, setNodeRef, setActivatorNodeRef, transform, transition, isDragging } = useSortable({
    id: entry.entryId,
    // 当前项不能拖，但仍是放置目标：别的行可以越过它。
    disabled: removing ? true : current ? { draggable: true, droppable: false } : false,
  });
  const title = entry.track.title;
  const actions: MenuAction[] = [
    { id: "play", label: m.playThis, icon: <Play size={16} />, onSelect: onPlay },
    { id: "up", label: m.moveUp, icon: <ArrowUp size={16} />, disabled: first, onSelect: () => moveBy(entry.entryId, -1) },
    { id: "down", label: m.moveDown, icon: <ArrowDown size={16} />, disabled: last, onSelect: () => moveBy(entry.entryId, 1) },
    { id: "remove", label: m.remove, icon: <Trash2 size={16} />, danger: true, onSelect: onRemove },
  ];
  const body = <>
    <span className={styles.art} aria-hidden="true"><PlayerArtwork track={entry.track} variant="thumb" />{current ? <PlayingBars playing={playing} /> : null}</span>
    <span className={styles.text}>
      <span className={styles.title} title={title}>{title}</span>
      <span className={styles.secondary} title={secondary}>{secondary}</span>
    </span>
  </>;
  return <li
    ref={setNodeRef}
    className={styles.row}
    data-entry-id={entry.entryId}
    data-current={current ? "" : undefined}
    data-dragging={isDragging ? "" : undefined}
    data-removing={removing ? "" : undefined}
    data-dimmed={dimmed ? "" : undefined}
    aria-current={current ? "true" : undefined}
    style={{ transform: CSS.Translate.toString(transform), transition }}
  >
    <span className={styles.handle}>
      {current ? null : <button ref={setActivatorNodeRef} type="button" aria-label={m.dragToReorder(title)} {...attributes} {...listeners}><GripVertical size={16} aria-hidden="true" /></button>}
    </span>
    {current ? <div className={styles.main}>{body}</div> : <button type="button" className={styles.main} aria-label={m.playTitle(title)} onClick={onPlay}>{body}</button>}
    <span className={styles.duration}>{formatDuration(entry.track.durationSeconds)}</span>
    <span className={styles.actions}>
      <Button variant="icon" icon={<X size={16} />} label={m.removeTitle(title)} data-remove onClick={onRemove} />
      <MenuButton iconOnly label={m.titleActions(title)} icon={<MoreHorizontal size={16} />} actions={actions} />
    </span>
  </li>;
});

/** 一段之后的“再显示”：auto 时按钮滚进视野就自动接一段（往下滚的人不用点），键盘和读屏用户照样可以按。 */
function MoreRows({ label, auto, onMore }: { label: string; auto: boolean; onMore: () => void }) {
  const ref = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    const element = ref.current;
    if (!auto || element === null) return;
    const observer = new IntersectionObserver((records) => {
      if (records.some((record) => record.isIntersecting)) onMore();
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, [auto, onMore]);
  return <div className={styles.more}><Button ref={ref} variant="outline" size="sm" onClick={onMore}>{label}</Button></div>;
}

/**
 * 队列抽屉的内容（参考 Spotify 队列面板、Apple Music“接下来”）：头部“队列”与“N 首 · 总时长”、存为歌单、清空、关闭；
 * 下面三段：“已播放 N 首”（默认收起）、“正在播放”、“接下来”。整行点击播放；把手拖动排序（鼠标、触屏、键盘），可以越过正在播放；
 * 放下后先按新顺序显示，服务端的结果到达后以它为准，命令失败时回到原顺序。
 */
export function PlayerQueue({ headingId, onClose, renderQueueActions }: PlayerQueueProps) {
  const m = useMessages(playerMessages);
  const engine = usePlayerEngine();
  // 只订阅队列用到的字段：音量、设备等其他变化不重绘抽屉。
  const entries = usePlayerSelector((snapshot) => snapshot.queue.entries);
  const currentId = usePlayerSelector((snapshot) => snapshot.current?.entryId ?? null);
  const status = usePlayerSelector((snapshot) => snapshot.status);
  const failures = usePlayerSelector((snapshot) => snapshot.failures);
  const shuffle = usePlayerSelector((snapshot) => snapshot.queue.mode === "shuffle");
  const reduced = useMediaQuery(REDUCED_MOTION);
  const [confirm, setConfirm] = useState(false);
  const [showPlayed, setShowPlayed] = useState(false);
  const [playedLimit, setPlayedLimit] = useState(QUEUE_PAGE);
  const [upcomingLimit, setUpcomingLimit] = useState(QUEUE_PAGE);
  const playedId = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  const root = useRef<HTMLDivElement>(null);

  // 放下后的临时顺序（条目 ID）：服务端的队列一变就丢掉，以服务端为准。
  const [order, setOrder] = useState<readonly string[] | null>(null);
  const [seenEntries, setSeenEntries] = useState(entries);
  if (seenEntries !== entries) {
    setSeenEntries(entries);
    setOrder(null);
  }
  const { byId, rows, ids, indexOf } = useMemo(() => {
    const byId = new Map(entries.map((entry) => [entry.entryId, entry]));
    const rows = order === null ? entries : order.flatMap((id) => byId.get(id) ?? []);
    const ids = rows.map((entry) => entry.entryId);
    return { byId, rows, ids, indexOf: new Map(ids.map((id, index) => [id, index])) };
  }, [entries, order]);
  const tracks = useMemo(() => entries.map((entry) => entry.track), [entries]);
  const summary = useMemo(() => summaryText(entries, m), [entries, m]);
  const currentIndex = currentId === null ? -1 : (indexOf.get(currentId) ?? -1);
  // 分段只随队列、当前项和展开范围变化。拖动目标列表换新数组会让每一行的 useSortable 重绘，所以按内容缓存：
  // 可见范围外的增删（例如往队尾追加）不换数组。
  const { played, upcoming, nowPlaying, shownPlayed, shownUpcoming, visibleKey } = useMemo(() => {
    const played = currentIndex < 0 ? [] : rows.slice(0, currentIndex);
    const upcoming = currentIndex < 0 ? rows : rows.slice(currentIndex + 1);
    const nowPlaying = currentIndex < 0 ? null : (rows[currentIndex] ?? null);
    // 已播放从紧挨正在播放的那段往前展开，接下来从头往后接。
    const shownPlayed = showPlayed ? played.slice(Math.max(0, played.length - playedLimit)) : [];
    const shownUpcoming = upcoming.slice(0, upcomingLimit);
    const visibleKey = [...shownPlayed, ...(nowPlaying === null ? [] : [nowPlaying]), ...shownUpcoming].map((entry) => entry.entryId).join("\n");
    return { played, upcoming, nowPlaying, shownPlayed, shownUpcoming, visibleKey };
  }, [rows, currentIndex, showPlayed, playedLimit, upcomingLimit]);
  const visibleIds = useMemo(() => (visibleKey === "" ? [] : visibleKey.split("\n")), [visibleKey]);
  const morePlayed = useCallback(() => setPlayedLimit((limit) => limit + QUEUE_PAGE), []);
  const moreUpcoming = useCallback(() => setUpcomingLimit((limit) => limit + QUEUE_PAGE), []);

  // 打开时把“正在播放”放到可视区上部；之后切歌时平滑跟随（减少动态效果时直接到位）。
  const scrolled = useRef(false);
  useEffect(() => {
    const row = root.current?.querySelector("[data-current]");
    if (row === null || row === undefined) return;
    row.scrollIntoView({ block: scrolled.current ? "nearest" : "start", behavior: scrolled.current && !reduced ? "smooth" : "auto" });
    scrolled.current = true;
  }, [currentId, reduced]);

  // 移除：行先收起（160ms），再发命令；删除后的焦点落在相邻条目的“移除”（窄屏是“更多”），列表空了回到标题。移除要等服务端的结果，所以等这一项真的消失后再移焦点。
  const [removingIds, setRemovingIds] = useState<ReadonlySet<string>>(new Set());
  const removing = useRef<{ entryId: string; index: number } | null>(null);
  useEffect(() => {
    const pending = removing.current;
    if (pending === null || entries.some((entry) => entry.entryId === pending.entryId)) return;
    removing.current = null;
    const items = root.current?.querySelectorAll<HTMLLIElement>("li[data-entry-id]");
    const target = items?.[Math.min(pending.index, (items?.length ?? 0) - 1)];
    // 窄屏隐藏了“移除”（在菜单里），这时落到同一行的“更多”。
    const remove = target?.querySelector<HTMLButtonElement>("[data-remove]");
    const visible = remove !== null && remove !== undefined && getComputedStyle(remove).display !== "none" ? remove : target?.querySelector<HTMLButtonElement>("button[aria-haspopup='menu']");
    (visible ?? heading.current)?.focus();
  }, [entries]);
  const remove = useCallback((entryId: string) => {
    const visible = Array.from(root.current?.querySelectorAll<HTMLLIElement>("li[data-entry-id]") ?? []);
    removing.current = { entryId, index: Math.max(0, visible.findIndex((row) => row.dataset.entryId === entryId)) };
    setRemovingIds((current) => new Set(current).add(entryId));
    window.setTimeout(() => engine.removeEntry(entryId), reduced ? 0 : REMOVE_MS);
  }, [engine, reduced]);

  // 移动按最新的顺序计算；经 ref 读取，回调保持不变，队列变化时各行不必因此重绘。
  const latestOrder = useRef({ ids, indexOf });
  useLayoutEffect(() => {
    latestOrder.current = { ids, indexOf };
  }, [ids, indexOf]);
  const move = useCallback((entryId: string, toIndex: number) => {
    const { ids, indexOf } = latestOrder.current;
    const from = indexOf.get(entryId) ?? -1;
    if (from < 0 || toIndex < 0 || toIndex >= ids.length || from === toIndex) return;
    setOrder(arrayMove([...ids], from, toIndex));
    engine.moveEntry(entryId, toIndex).catch(() => setOrder(null));
  }, [engine]);
  const moveBy = useCallback((entryId: string, delta: -1 | 1) => {
    const from = latestOrder.current.indexOf.get(entryId);
    if (from !== undefined) move(entryId, from + delta);
  }, [move]);
  const play = useCallback((entryId: string) => engine.playEntry(entryId), [engine]);

  const sensors = useSensors(useSensor(PointerSensor, POINTER_OPTIONS), useSensor(KeyboardSensor, KEYBOARD_OPTIONS));
  const titleOf = (id: UniqueIdentifier) => byId.get(String(id))?.track.title ?? m.track;
  const positionOf = (id: UniqueIdentifier) => (indexOf.get(String(id)) ?? 0) + 1;
  const announcements: Announcements = {
    onDragStart: ({ active }) => m.dragStart(titleOf(active.id), positionOf(active.id)),
    onDragOver: ({ active, over }) => (over === null ? undefined : m.dragOver(titleOf(active.id), positionOf(over.id))),
    onDragEnd: ({ active, over }) => (over === null ? m.dragBack(titleOf(active.id)) : m.dragEnd(titleOf(active.id), positionOf(over.id))),
    onDragCancel: ({ active }) => m.dragCancel(titleOf(active.id)),
  };
  function dragEnd({ active, over }: DragEndEvent) {
    if (over === null || active.id === over.id) return;
    move(String(active.id), indexOf.get(String(over.id)) ?? -1);
  }

  const secondaryOf = (entry: QueueEntry, current: boolean) => {
    const failure = failures[entry.entryId];
    if (failure !== undefined) return failureLabels[failure];
    if (current && (status === "loading" || status === "buffering")) return statusLabels[status];
    return entry.track.artist;
  };
  const rowOf = (entry: QueueEntry, dimmed = false) => {
    const current = entry.entryId === currentId;
    return <QueueRow
      key={entry.entryId}
      entry={entry}
      first={indexOf.get(entry.entryId) === 0}
      last={indexOf.get(entry.entryId) === ids.length - 1}
      current={current}
      secondary={secondaryOf(entry, current)}
      playing={current && status === "playing"}
      removing={removingIds.has(entry.entryId)}
      dimmed={dimmed}
      onPlay={play}
      onMoveBy={moveBy}
      onRemove={remove}
    />;
  };

  return <div ref={root} className={styles.section} data-reduced={reduced ? "" : undefined}>
    <div className={styles.header}>
      <span className={styles.grabber} aria-hidden="true" />
      <div className={styles.headingBlock}>
        <h2 ref={heading} id={headingId} tabIndex={-1} className={styles.heading}>{m.queue}</h2>
        <p className={styles.summary}>{summary}</p>
      </div>
      <div className={styles.headerActions}>
        {renderQueueActions === undefined || entries.length === 0 ? null : renderQueueActions(tracks)}
        <Button variant="icon" icon={<Trash2 size={16} />} label={m.clearQueue} disabled={entries.length === 0} onClick={() => setConfirm(true)} />
        <Button variant="icon" icon={<X size={18} />} label={m.closeQueue} onClick={onClose} />
      </div>
    </div>
    <DndContext
      sensors={sensors}
      collisionDetection={closestCenter}
      onDragEnd={dragEnd}
      accessibility={{ announcements, screenReaderInstructions: { draggable: m.dragInstructions } }}
    >
      <SortableContext items={visibleIds} strategy={verticalListSortingStrategy}>
        {played.length === 0 ? null : <section className={styles.group}>
          <button type="button" className={styles.toggle} aria-expanded={showPlayed} aria-controls={playedId} onClick={() => setShowPlayed(!showPlayed)}>
            <ChevronRight size={16} aria-hidden="true" className={styles.chevron} />
            {m.playedCount(formatCount(played.length))}
          </button>
          {showPlayed ? <div id={playedId}>
            {shownPlayed.length < played.length ? <MoreRows label={m.showEarlier(formatCount(Math.min(QUEUE_PAGE, played.length - shownPlayed.length)))} auto={false} onMore={morePlayed} /> : null}
            <ol role="list" className={styles.list}>{shownPlayed.map((entry) => rowOf(entry, true))}</ol>
          </div> : null}
        </section>}
        {nowPlaying === null ? null : <section className={styles.group} aria-labelledby={`${playedId}-now`}>
          <h3 id={`${playedId}-now`} className={styles.groupTitle}>{m.nowPlaying}</h3>
          <ol role="list" className={styles.list}>{rowOf(nowPlaying)}</ol>
        </section>}
        <section className={styles.group} aria-labelledby={`${playedId}-next`}>
          <h3 id={`${playedId}-next`} className={styles.groupTitle}>{m.upNext}</h3>
          {shuffle && upcoming.length > 0 ? <p className={styles.note}>{m.shuffleOrderNote}</p> : null}
          {upcoming.length === 0 ? <p className={styles.empty}>{m.noUpcoming}</p> : <ol role="list" className={styles.list}>{shownUpcoming.map((entry) => rowOf(entry))}</ol>}
          {shownUpcoming.length < upcoming.length ? <MoreRows label={m.showLater(formatCount(Math.min(QUEUE_PAGE, upcoming.length - shownUpcoming.length)))} auto onMore={moreUpcoming} /> : null}
        </section>
      </SortableContext>
    </DndContext>
    <ConfirmDialog open={confirm} title={m.clearQueueQuestion} confirmLabel={m.clearQueue} onCancel={() => setConfirm(false)} onConfirm={() => { engine.clearQueue(); setConfirm(false); queueMicrotask(() => (heading.current ?? document.getElementById("main"))?.focus()); }}><p>{m.clearQueueBody}</p></ConfirmDialog>
  </div>;
}
