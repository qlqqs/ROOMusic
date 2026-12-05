import { Link } from "@tanstack/react-router";
import { History, MoreHorizontal, Trash2 } from "lucide-react";
import { type ReactNode, useEffect, useMemo, useRef, useState } from "react";
import { pageCountOf } from "../../../shared/lib/pagination";
import { formatDateTime, formatRelativeTime } from "../../../shared/lib/time";
import { EmptyState, MenuButton, Page, Pagination, QueryContent, Skeleton, useToast } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import { useArtworkTint } from "../../catalog";
import { CollectionHero, IconCover, SongsHeading, TrackTable, type TrackTableDetail, TrackTableRow } from "../../personal";
import type { HistoryItemDTO } from "../api/decoders";
import { historyTitleOf, playCountRule } from "../format";
import { useClearPlayHistory } from "../hooks/use-clear-play-history";
import { useHistoryTracks } from "../hooks/use-history-tracks";
import { useRemoveHistoryTrack } from "../hooks/use-remove-history-track";
import { ClearHistoryDialog } from "./clear-history-dialog";
import { RemoveTrackDialog } from "./remove-track-dialog";
import styles from "./history-view.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { listeningMessages } from "../messages";

type HistoryViewProps = {
  /** URL 里的页码，从 1 起。 */
  page: number;
  /** 页头的“播放全部”：由 app 组合播放器动作（listening 不导入 player）；trailing（“···”）放在同一行按钮后面。只在有历史时显示。 */
  renderPlayAll: (trailing: ReactNode) => ReactNode;
  /** 一行的播放按钮、心形与“更多”菜单：由 app 组合播放器与收藏动作；requestRemove 打开这里的移除确认。 */
  renderTrackActions: (item: HistoryItemDTO, requestRemove: () => void) => ReactNode;
  /** 包住这一页表格的范围（例如一次读出这一页的收藏状态）：由 app 组合，listening 不知道里面是什么。 */
  renderRowsScope?: ((items: readonly HistoryItemDTO[], children: ReactNode) => ReactNode) | undefined;
};

/** 专辑之后的两列：最近一次播放（相对时间）与播放次数。 */
const historyDetails: readonly TrackTableDetail[] = [
  { id: "played-at", get header() { return messagesFor(listeningMessages).lastPlayed; }, width: "6.5em" },
  { id: "count", get header() { return messagesFor(listeningMessages).plays; }, width: "4em" },
];

/** 最近一次播放：相对时间（“3 分钟前”“昨天”），悬停看到完整的日期与时分。 */
function PlayedAt({ value }: { value: string }) {
  return (
    <time dateTime={value} title={formatDateTime(value)}>
      {formatRelativeTime(value)}
    </time>
  );
}

/**
 * 播放历史：与我喜欢的音乐、歌单同一套页面。页头是最近播放那首的专辑封面压一个时钟（没有封面时金色淡底），背景按封面取色渐变，
 * 下面是头像与用户名、“播放全部”与“···”（清除全部历史）；正文是“歌曲 N”与三页共用的曲目表（播放按钮在序号位置、双击播放、当前曲目音柱），
 * 专辑之后是“最近播放”与播放次数两列，按最近一次播放倒序，没有排序控件。没有历史时是说明计次规则的空状态。
 * 页码来自 URL；超出末页时显示空页并给出返回第一页的链接，不改写地址。
 * 文件缺失的曲目灰色显示并标“文件缺失”，专辑名不做链接（专辑可能已不可见），不能播放但能移除；文件回来后由数据自然恢复。
 * 移除与清除都先确认；成功后焦点回到“歌曲 N”（打开对话框的控件可能已经不在了；清除全部之后是页头的标题），并用顶部提示说明结果。
 */
export function HistoryView({ page, renderPlayAll, renderTrackActions, renderRowsScope }: HistoryViewProps) {
  const m = useMessages(listeningMessages);
  const history = useHistoryTracks(page);
  // 页头封面取最近播放的那首（第一页第一行）；在第一页时与列表是同一个查询。
  const newest = useHistoryTracks(1);
  const newestArtwork = newest.data?.items[0]?.release.artwork ?? null;
  const tint = useArtworkTint(newestArtwork);
  const { viewer } = useViewerScope();
  const remove = useRemoveHistoryTrack();
  const clear = useClearPlayHistory();
  const [removing, setRemoving] = useState<HistoryItemDTO | null>(null);
  const [clearing, setClearing] = useState(false);
  const toast = useToast();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const titleRef = useRef<HTMLHeadingElement>(null);
  const focusHeadingOnClose = useRef(false);
  const dialogOpen = removing !== null || clearing;

  useEffect(() => {
    // 对话框的清理先把焦点还给打开它的控件；成功后那个控件（被移除的行、“···”里的清除）可能已经消失，这里再把焦点带到“歌曲 N”；
    // 清除全部之后“歌曲 N”也不在了（只剩空状态），焦点落到页头的标题。
    if (!dialogOpen && focusHeadingOnClose.current) {
      focusHeadingOnClose.current = false;
      (headingRef.current ?? titleRef.current)?.focus();
    }
  }, [dialogOpen]);

  // 翻页的链接在表格下方：把结果顶部滚进视野并聚焦“歌曲 N”，接着 Tab 就是第一行（与专辑列表相同）。
  const showResultsTop = () => {
    const heading = headingRef.current;
    if (heading === null) return;
    heading.scrollIntoView({ block: "start" });
    heading.focus({ preventScroll: true });
  };

  const hasHistory = history.data?.has_history === true;
  const total = history.data?.pagination.total ?? null;
  const offset = (page - 1) * (history.data?.pagination.page_size ?? 0);
  const closeRemove = () => setRemoving(null);
  const closeClear = () => setClearing(false);

  const menu = useMemo(
    () => (
      <MenuButton
        iconOnly
        icon={<MoreHorizontal size={16} />}
        label={m.historyActions}
        actions={[{ id: "clear", label: m.clearAll, icon: <Trash2 size={16} />, danger: true, onSelect: () => setClearing(true) }]}
      />
    ),
    [m],
  );

  const table = (items: readonly HistoryItemDTO[]) => (
    <TrackTable label={m.history} details={historyDetails}>
      {items.map((item, index) => (
        <TrackTableRow
          key={item.track_id}
          track={item}
          number={offset + index + 1}
          actions={renderTrackActions(item, () => setRemoving(item))}
          details={[<PlayedAt key="played-at" value={item.last_played_at} />, m.playCount(item.play_count)]}
        />
      ))}
    </TrackTable>
  );

  return (
    <Page
      title={m.history}
      header={
        <CollectionHero
          title={m.history}
          cover={<IconCover artwork={newestArtwork} icon={<History strokeWidth={1.5} />} />}
          tint={newestArtwork === null ? "var(--color-accent-100)" : tint}
          owner={viewer.username}
          titleRef={titleRef}
          actions={!hasHistory ? null : total === 0 ? menu : renderPlayAll(menu)}
        />
      }
    >
      <div className={styles.view}>
        {/* 没有历史时只有空状态，不再显示“歌曲 0”。 */}
        {total === 0 ? null : <SongsHeading headingRef={headingRef} count={total} detail={playCountRule()} />}
        <QueryContent query={history} loading={<Skeleton label={m.loadingHistory} lines={4} />}>
          {(data) => {
            if (data.pagination.total === 0) {
              return (
                <EmptyState icon={<History />} title={m.noHistory} action={<Link to="/albums">{m.goToAlbums}</Link>}>
                  {playCountRule()}
                </EmptyState>
              );
            }
            const pageCount = pageCountOf(data.pagination.total, data.pagination.page_size);
            return (
              <div className={styles.results} aria-busy={history.isPlaceholderData}>
                {data.items.length === 0 ? (
                  <p>
                    {m.noRecordsOnPage}{" "}
                    <Link to="/me/history" search={{}}>
                      {m.backToFirstPage}
                    </Link>
                  </p>
                ) : renderRowsScope === undefined ? (
                  table(data.items)
                ) : (
                  renderRowsScope(data.items, table(data.items))
                )}
                <Pagination
                  label={m.historyPagination}
                  page={data.pagination.page}
                  pageCount={pageCount}
                  renderLink={(target, props) => <Link activeOptions={{ exact: true }} to="/me/history" search={{ page: target > 1 ? target : undefined }} onClick={showResultsTop} {...props} />}
                />
              </div>
            );
          }}
        </QueryContent>
      </div>
      <RemoveTrackDialog
        item={removing}
        state={remove.state}
        onConfirm={() => {
          if (removing === null) return;
          const title = historyTitleOf(removing);
          remove.remove(removing.track_id, {
            onSucceeded: () => {
              toast.show({ tone: "success", message: m.removed(title) });
              focusHeadingOnClose.current = true;
              closeRemove();
            },
          });
        }}
        onCancel={() => {
          remove.dismiss();
          closeRemove();
        }}
      />
      <ClearHistoryDialog
        open={clearing}
        state={clear.state}
        onConfirm={() =>
          clear.clear({
            onSucceeded: () => {
              toast.show({ tone: "success", message: m.cleared });
              focusHeadingOnClose.current = true;
              closeClear();
            },
          })
        }
        onCancel={() => {
          clear.dismiss();
          closeClear();
        }}
      />
    </Page>
  );
}
