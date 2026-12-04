import { Link } from "@tanstack/react-router";
import type { ReactNode, Ref } from "react";
import { StatusTag } from "../../../shared/ui";
import { albumArtistOf, albumMeta, Cover, type ReleaseGroupSummaryDTO } from "../../catalog";
import type { SearchAlbumItemDTO } from "../api/decoders";
import { matchNote } from "../match-note";
import styles from "./album-results.module.css";
import { useMessages } from "../../../shared/i18n";
import { searchMessages } from "../messages";

type AlbumResultsProps = {
  items: readonly SearchAlbumItemDTO[];
  /** 列表元素的引用：总览把它交给书架，量是否需要翻页。 */
  listRef?: Ref<HTMLUListElement> | undefined;
  /** 每张卡片封面上的播放键（由 app 组合：search 不导入 player）；不给时没有。 */
  renderPlay?: ((group: ReleaseGroupSummaryDTO) => ReactNode) | undefined;
};

/**
 * 专辑结果：与专辑列表相同的卡片（整张卡片是一个链接，封面是装饰），卡片显示代表版本；命中的是别的版本时，链接直接打开那个版本。
 * 命中的不是标题或艺人时，标题下方一行小字说明匹配到了什么。给了 renderPlay 时封面右下角有播放键（精确指针设备上悬停或聚焦时出现）。
 */
export function AlbumResults({ items, listRef, renderPlay }: AlbumResultsProps) {
  const m = useMessages(searchMessages);
  return (
    <ul className={styles.grid} ref={listRef}>
      {items.map((item) => {
        const release = item.group.representative;
        const artist = albumArtistOf(release);
        const note = matchNote(item.match, [release.album_title, artist]);
        const matched = item.matched_release_id === release.id ? undefined : item.matched_release_id;
        return (
          <li key={item.group.id} className={styles.item}>
            <Link to="/albums/$groupId" params={{ groupId: item.group.id }} search={{ release: matched }} className={styles.card}>
              <Cover artwork={release.artwork} title={release.album_title} variant="card" />
              <span className={styles.title}>{release.album_title}</span> <span className={styles.artist}>{artist}</span>{" "}
              <span className={styles.meta}>{albumMeta(release)}</span>
              {note === null ? null : (
                <>
                  {" "}
                  <span className={styles.note}>{note}</span>
                </>
              )}
              {item.group.release_count > 1 ? (
                <span className={styles.tags}>
                  <StatusTag>{m.versions(item.group.release_count)}</StatusTag>
                </span>
              ) : null}
            </Link>
            {renderPlay === undefined ? null : <div className={styles.play}>{renderPlay(item.group)}</div>}
          </li>
        );
      })}
    </ul>
  );
}
