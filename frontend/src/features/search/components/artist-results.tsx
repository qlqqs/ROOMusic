import { Link } from "@tanstack/react-router";
import type { ReactNode, Ref } from "react";
import { artistMetaText, ArtistMonogram, type ArtistSummaryDTO } from "../../catalog";
import type { SearchArtistItemDTO } from "../api/decoders";
import { matchNote } from "../match-note";
import styles from "./artist-results.module.css";

type ArtistResultsProps = {
  items: readonly SearchArtistItemDTO[];
  /** 列表元素的引用：总览把它交给书架。 */
  listRef?: Ref<HTMLUListElement> | undefined;
  /** 头像右下角的播放键（播放这位艺人的全部曲目，由 app 组合）；不给时没有。 */
  renderPlay?: ((artist: ArtistSummaryDTO) => ReactNode) | undefined;
};

/**
 * 艺人结果：圆形头像（有艺人图片时是图片，没有时是名字缩写）、名字与概况，整张卡片是去艺人页的链接；按别名找到时再写一行“别名：Teresa Teng”。
 * 给了 renderPlay 时头像右下角有播放键（精确指针设备上悬停或聚焦时出现）。
 */
export function ArtistResults({ items, listRef, renderPlay }: ArtistResultsProps) {
  return (
    <ul className={styles.grid} ref={listRef}>
      {items.map((item) => {
        const { artist } = item;
        const meta = artistMetaText(artist);
        const note = matchNote(item.match, [artist.name]);
        return (
          <li key={artist.id} className={styles.item}>
            <Link to="/artists/$artistId" params={{ artistId: artist.id }} className={styles.card}>
              <ArtistMonogram id={artist.id} name={artist.name} image={artist.image} size="fill" />
              <span className={styles.name}>{artist.name}</span>
              {meta === "" ? null : <span className={styles.meta}>{meta}</span>}
              {note === null ? null : <span className={styles.note}>{note}</span>}
            </Link>
            {renderPlay === undefined ? null : <div className={styles.play}>{renderPlay(artist)}</div>}
          </li>
        );
      })}
    </ul>
  );
}
