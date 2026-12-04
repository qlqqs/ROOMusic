import { Link } from "@tanstack/react-router";
import { Disc3, MicVocal, Music } from "lucide-react";
import type { ReactNode } from "react";
import { StatusTag } from "../../../shared/ui";
import { albumArtistOf, albumMeta, artistMetaText, ArtistMonogram, Cover, trackArtistOf, trackTitleOf } from "../../catalog";
import type { BestMatch } from "../best-match";
import { matchNote } from "../match-note";
import styles from "./best-match-card.module.css";
import { useMessages } from "../../../shared/i18n";
import { searchMessages } from "../messages";

/**
 * “全部”总览左边的最佳匹配：大封面（艺人是圆形头像）、名字、类别图标与概况，右下角一个播放键（由 app 组合）。
 * 名字是链接（艺人页、专辑、曲目所在的专辑并定位到这一首）；专辑的版本数与匹配说明在名字下方。区块对读屏是“最佳匹配”。
 */
export function BestMatchCard({ best, play }: { best: BestMatch; play: ReactNode }) {
  const m = useMessages(searchMessages);
  return (
    <section className={styles.card} aria-label={m.bestMatch}>
      {best.kind === "artist" ? <ArtistBody best={best} /> : best.kind === "album" ? <AlbumBody best={best} /> : <TrackBody best={best} />}
      {play === null ? null : <div className={styles.play}>{play}</div>}
    </section>
  );
}

function Kind({ icon, children }: { icon: ReactNode; children: ReactNode }) {
  return (
    <span className={styles.kind}>
      <span aria-hidden="true">{icon}</span>
      {children}
    </span>
  );
}

function ArtistBody({ best }: { best: Extract<BestMatch, { kind: "artist" }> }) {
  const m = useMessages(searchMessages);
  const { artist } = best.item;
  const meta = artistMetaText(artist);
  const note = matchNote(best.item.match, [artist.name]);
  return (
    <>
      <span className={styles.art}>
        <ArtistMonogram id={artist.id} name={artist.name} image={artist.image} size="fill" />
      </span>
      <h2 className={styles.name}>
        <Link to="/artists/$artistId" params={{ artistId: artist.id }}>
          {artist.name}
        </Link>
      </h2>
      <p className={styles.meta}>
        <Kind icon={<MicVocal size={14} />}>{m.artist}</Kind>
        {meta === "" ? null : <span>{meta}</span>}
      </p>
      {note === null ? null : <p className={styles.note}>{note}</p>}
    </>
  );
}

function AlbumBody({ best }: { best: Extract<BestMatch, { kind: "album" }> }) {
  const m = useMessages(searchMessages);
  const { group, matched_release_id: releaseId } = best.item;
  const release = group.representative;
  const artist = albumArtistOf(release);
  const note = matchNote(best.item.match, [release.album_title, artist]);
  return (
    <>
      <span className={styles.art}>
        <Cover artwork={release.artwork} title={release.album_title} variant="card" />
      </span>
      <h2 className={styles.name}>
        <Link to="/albums/$groupId" params={{ groupId: group.id }} search={{ release: releaseId === release.id ? undefined : releaseId }}>
          {release.album_title}
        </Link>
      </h2>
      <p className={styles.meta}>
        <Kind icon={<Disc3 size={14} />}>{m.album}</Kind>
        <span>{artist}</span>
        <span>{albumMeta(release)}</span>
      </p>
      {note === null && group.release_count <= 1 ? null : (
        <p className={styles.tags}>
          {group.release_count > 1 ? <StatusTag>{m.versions(group.release_count)}</StatusTag> : null}
          {note === null ? null : <span className={styles.noteInline}>{note}</span>}
        </p>
      )}
    </>
  );
}

function TrackBody({ best }: { best: Extract<BestMatch, { kind: "track" }> }) {
  const m = useMessages(searchMessages);
  const { item } = best;
  const title = trackTitleOf(item);
  return (
    <>
      <span className={styles.art}>
        <Cover artwork={item.release.artwork} title={item.release.album_title} variant="card" />
      </span>
      <h2 className={styles.name}>
        <Link to="/albums/$groupId" params={{ groupId: item.group_id }} search={{ release: item.release.id, track: item.track_id }}>
          {title}
        </Link>
      </h2>
      <p className={styles.meta}>
        <Kind icon={<Music size={14} />}>{m.track}</Kind>
        <span>{trackArtistOf(item)}</span>
        <span>{item.release.album_title}</span>
      </p>
    </>
  );
}
