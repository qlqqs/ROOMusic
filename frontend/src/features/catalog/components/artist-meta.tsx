import { Fragment } from "react";
import type { ArtistSummaryDTO } from "../api/artist-summary";
import styles from "./artist-meta.module.css";
import { useMessages } from "../../../shared/i18n";
import { catalogMessages } from "../messages";

type ArtistMetaProps = {
  artist: Pick<ArtistSummaryDTO, "album_count" | "track_count">;
  className?: string | undefined;
};

/**
 * 艺人的概况：“1 张专辑 · 2 首曲目”。每个数量是不可拆开的一块，窄的时候只在“·”处换行。为 0 的数量不写，什么都没有时不渲染。
 */
export function ArtistMeta({ artist, className }: ArtistMetaProps) {
  const m = useMessages(catalogMessages);
  const parts = [
    artist.album_count === 0 ? null : m.albums(artist.album_count),
    artist.track_count === 0 ? null : m.tracksLong(artist.track_count),
  ].filter((part) => part !== null);
  if (parts.length === 0) return null;
  return (
    <span className={className}>
      {parts.map((part, index) => (
        <Fragment key={part}>
          {index === 0 ? null : " · "}
          <span className={styles.part}>{part}</span>
        </Fragment>
      ))}
    </span>
  );
}
