import { Link } from "@tanstack/react-router";
import { createContext, type CSSProperties, type ReactNode, type Ref, useContext } from "react";
import { cx } from "../../../shared/lib/class-names";
import { formatDuration } from "../../../shared/lib/duration";
import { formatCount } from "../../../shared/lib/number";
import { playOnDoubleClick, preventWordSelection } from "../../../shared/lib/track-row-gestures";
import { StatusTag, VisuallyHidden } from "../../../shared/ui";
import { ArtistNames, Equalizer, trackArtistOf, trackArtistRefsOf, type TrackSummaryDTO, trackTitleOf } from "../../catalog";
import styles from "./track-table.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { personalMessages } from "../messages";

/** 当前曲目与它的标记文字（“正在播放”“已暂停”……，只给读屏）；playing 时音柱跳动。 */
export type CurrentTrackMarker = { trackId: string | undefined; label: string | undefined; playing: boolean };

const CurrentTrackContext = createContext<CurrentTrackMarker | null>(null);

/** 曲目表的当前曲目：由 app 从播放器读出后包在页面外面（personal 不导入 player）。 */
export function CurrentTrackScope({ marker, children }: { marker: CurrentTrackMarker; children: ReactNode }) {
  return <CurrentTrackContext value={marker}>{children}</CurrentTrackContext>;
}

type TrackTableProps = {
  /** 表格的可访问名称。 */
  label: string;
  /** 歌单可以拖动排序：多出最前面的把手列。 */
  sortable?: boolean;
  /** 专辑之后、操作之前的列：默认是“发行”（年份）；播放历史换成“最近播放”与播放次数。行的 details 按同样的顺序给出。 */
  details?: readonly TrackTableDetail[];
  /** 表体的行（TrackTableRow）；歌单在外面再包一层拖动排序。 */
  children: ReactNode;
};

/** 专辑之后的一列：列标题与宽度（宽容器里的列轨道，例如 4em）。 */
export type TrackTableDetail = { id: string; header: string; width: string };

const releaseDetails: readonly TrackTableDetail[] = [{ id: "year", get header() { return messagesFor(personalMessages).releaseYear; }, width: "4em" }];

/**
 * 我喜欢的音乐、我的评分、歌单详情与播放历史共用的曲目表：[把手]、#、标题、艺人（曲目艺人）、专辑、发行（或页面自己的列）、操作、时长，带表头；宽容器里每首一行，过长省略。
 * 用 div 加表格角色：各行用 subgrid 与表头对齐，窄容器（< 640px）折叠成“标题 + 艺人 · 专辑 · 发行”两行，操作与时长留在右边，不横向滚动。
 * 交互与专辑曲目表相同：操作里的播放按钮（playPlacement="lead"）放在序号的位置，悬停、聚焦或触屏时换掉序号；双击一行等同于点它；
 * 当前曲目（CurrentTrackScope）的序号换成音柱、标题用强调色。
 */
export function TrackTable({ label, sortable = false, details = releaseDetails, children }: TrackTableProps) {
  const m = useMessages(personalMessages);
  const columns = { "--detail-cols": details.map((detail) => detail.width).join(" ") } as CSSProperties;
  return (
    <div className={styles.container}>
      <div role="table" aria-label={label} className={cx(styles.table, sortable && styles.sortable)} style={columns}>
        <div role="rowgroup" className={styles.group}>
          <div role="row" className={cx(styles.row, styles.head)}>
            {sortable ? (
              <div role="columnheader">
                <VisuallyHidden>{m.reorder}</VisuallyHidden>
              </div>
            ) : null}
            <div role="columnheader" className={styles.number}>
              <span aria-hidden="true">#</span>
              <VisuallyHidden>{m.number}</VisuallyHidden>
            </div>
            <div role="columnheader">{m.title}</div>
            <div role="columnheader">{m.artist}</div>
            <div role="columnheader">{m.album}</div>
            {details.map((detail) => (
              <div key={detail.id} role="columnheader">
                {detail.header}
              </div>
            ))}
            <div role="columnheader">
              <VisuallyHidden>{m.actions}</VisuallyHidden>
            </div>
            <div role="columnheader" className={styles.duration}>
              {m.duration}
            </div>
          </div>
        </div>
        <div role="rowgroup" className={styles.group}>
          {children}
        </div>
      </div>
    </div>
  );
}

type TrackTableRowProps = {
  track: TrackSummaryDTO;
  /** 序号：收藏是按页偏移的连续编号，歌单是歌单里的位置。 */
  number: number;
  /** 播放、心形与“更多”：由 app 组合；播放按钮带 data-track-play，放在序号的位置。 */
  actions: ReactNode;
  /** 专辑之后各列的内容，与表的 details 一一对应；不给时是发行年份。 */
  details?: readonly ReactNode[];
  /** 歌单的拖动把手；只在 sortable 的表里给。 */
  handle?: ReactNode;
  /** 标题前的小标记（每日推荐里“你还没怎么听过”的金色圆点）。 */
  lead?: ReactNode;
  ref?: Ref<HTMLDivElement>;
  style?: CSSProperties;
  dragging?: boolean;
};

export function TrackTableRow({ track, number, actions, details, handle, lead, ref, style, dragging = false }: TrackTableRowProps) {
  const m = useMessages(personalMessages);
  const { release } = track;
  const current = useContext(CurrentTrackContext);
  const marker = current !== null && current.trackId === track.track_id ? current.label : undefined;
  return (
    <div
      ref={ref}
      role="row"
      className={styles.row}
      style={style}
      data-context-row=""
      data-current={marker === undefined ? undefined : ""}
      data-dragging={dragging ? "" : undefined}
      data-missing={track.present ? undefined : ""}
      onMouseDown={preventWordSelection}
      onDoubleClick={playOnDoubleClick}
    >
      {handle === undefined ? null : (
        <div role="cell" className={styles.handle}>
          {handle}
        </div>
      )}
      <div role="cell" className={styles.number}>
        <span className={styles.numberContent}>{marker === undefined ? formatCount(number) : <Equalizer playing={current?.playing === true} />}</span>
      </div>
      <div role="rowheader" className={styles.title} title={trackTitleOf(track)}>
        {lead}
        <span className={styles.name}>{trackTitleOf(track)}</span>
        {marker === undefined ? null : <VisuallyHidden>{marker}</VisuallyHidden>}
        {track.present ? null : (
          <span className={styles.tag}>
            <StatusTag tone="outline">{m.fileMissing}</StatusTag>
          </span>
        )}
      </div>
      {/* 宽容器里 display: contents，各单元格直接对齐表头；窄容器里成为标题下的第二行。 */}
      <div className={styles.meta}>
        <div role="cell" title={trackArtistOf(track)}>
          <ArtistNames text={trackArtistOf(track)} refs={trackArtistRefsOf(track)} />
        </div>
        <div role="cell" title={release.album_title}>
          {track.present ? (
            <Link to="/albums/$groupId" params={{ groupId: track.group_id }} search={{ release: release.id }}>
              {release.album_title}
            </Link>
          ) : (
            release.album_title
          )}
        </div>
        {(details ?? [release.year]).map((detail, index) => (
          <div key={index} role="cell" className={styles.detail}>
            {detail}
          </div>
        ))}
      </div>
      <div role="cell" className={styles.actions}>
        {actions}
      </div>
      <div role="cell" className={styles.duration}>
        {track.duration_seconds === null ? (
          <>
            <span aria-hidden="true">{formatDuration(null)}</span>
            <VisuallyHidden>{m.durationUnknown}</VisuallyHidden>
          </>
        ) : (
          formatDuration(track.duration_seconds)
        )}
      </div>
    </div>
  );
}
