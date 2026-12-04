import { Link } from "@tanstack/react-router";
import { type ReactNode, useMemo } from "react";
import { formatDuration } from "../../../shared/lib/duration";
import { type Column, DataTable, StatusTag, VisuallyHidden } from "../../../shared/ui";
import type { SearchTrackItemDTO } from "../api/decoders";
import { matchNote } from "../match-note";
import { ArtistNames, Cover, trackArtistOf, trackArtistRefsOf, trackTitleOf } from "../../catalog";
import styles from "./track-results.module.css";
import { useMessages } from "../../../shared/i18n";
import { searchMessages } from "../messages";

type TrackResultsProps = {
  items: readonly SearchTrackItemDTO[];
  /** 一行的动作（播放、下一首、加入队列……）：由 app 组合播放器，search 不导入 player。插槽保持同一个函数引用，列定义才不会每次重建。 */
  renderTrackActions: (item: SearchTrackItemDTO) => ReactNode;
};

/**
 * 曲目结果：一首一行（所在发行的小封面与标题、艺人、所在专辑、动作、时长）；宽表里标题、艺人、专辑各占一行、过长省略，窄容器里艺人、专辑与时长合成标题下一行。命中的不是这一行已经显示的文字时（例如作曲者、厂牌、编号），
 * 标题下方一行小字说明匹配到了什么。全局曲目结果只有当前存在的曲目；万一出现缺失的曲目，照历史页的做法标“文件缺失”、专辑名不做链接。
 */
export function TrackResults({ items, renderTrackActions }: TrackResultsProps) {
  const m = useMessages(searchMessages);
  const columns = useMemo(
    (): Column<SearchTrackItemDTO>[] => [
      {
        id: "track",
        header: m.track,
        rowHeader: true,
        truncate: true,
        width: "40%",
        cellTitle: (item) => trackTitleOf(item),
        cell: (item) => {
          const title = trackTitleOf(item);
          const note = matchNote(item.match, [title, trackArtistOf(item), item.release.album_title]);
          return (
            <span className={item.present ? undefined : styles.missing}>
              <span className={styles.thumb}>
                <Cover artwork={item.release.artwork} title={item.release.album_title} variant="thumb" />
              </span>
              <span className={styles.title}>{title}</span>
              {item.present ? null : (
                <span className={styles.tag}>
                  <StatusTag tone="outline">{m.fileMissing}</StatusTag>
                </span>
              )}
              {note === null ? null : <span className={styles.note}>{note}</span>}
            </span>
          );
        },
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
        width: "26%",
        secondary: true,
        cellTitle: (item) => item.release.album_title,
        cell: (item) =>
          item.present ? (
            <Link to="/albums/$groupId" params={{ groupId: item.group_id }} search={{ release: item.release.id }}>
              {item.release.album_title}
            </Link>
          ) : (
            <span className={styles.missing}>{item.release.album_title}</span>
          ),
      },
      {
        id: "actions",
        header: m.actions,
        // 与其他曲目表一致：动作列平时只有悬停才出现的图标，表头不写字，名称只给读屏。
        headerContent: <VisuallyHidden>{m.actions}</VisuallyHidden>,
        hideLabelWhenStacked: true,
        besideRowHeader: true,
        cell: (item) => renderTrackActions(item),
      },
      {
        id: "duration",
        header: m.duration,
        numeric: true,
        secondary: true,
        cell: (item) => <span className={styles.duration}>{formatDuration(item.duration_seconds)}</span>,
      },
    ],
    [renderTrackActions, m],
  );
  return <DataTable caption={m.trackResults} columns={columns} rows={items} rowKey={(item) => item.track_id} contextRows />;
}
