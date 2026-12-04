import { Link } from "@tanstack/react-router";
import { Disc3, ExternalLink, ListMusic, Music, User } from "lucide-react";
import type { ReactNode } from "react";
import { useTooltip } from "../../../shared/ui";
import { useStewardHost } from "../context/host";
import { type AnswerReference, type ListedReference, musicBrainzReleaseUrl } from "../references/references";
import { type ReferenceEntry, referenceEntryOf, useReferenceState } from "../references/use-references";
import styles from "./references.module.css";
import { messagesFor } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

// 回答里的站内引用（对话卡片）：句中的引用是带小封面的标签，整段只列对象的列表是卡片。
// 回答还在生成或正在读取时显示同尺寸的占位；对象不存在、看不到或读取失败时按链接文字显示。

const kindNames: Record<AnswerReference["kind"], string> = { get album() { return messagesFor(stewardMessages).kAlbum; }, get release() { return messagesFor(stewardMessages).kRelease; }, get track() { return messagesFor(stewardMessages).kTrack; }, get artist() { return messagesFor(stewardMessages).kArtist; }, get playlist() { return messagesFor(stewardMessages).kPlaylist; }, get external() { return messagesFor(stewardMessages).kExternal; } };

function joined(parts: readonly (string | null | undefined)[]): string {
  return parts.filter((part): part is string => part !== null && part !== undefined && part.trim() !== "").join(" · ");
}

function duration(seconds: number | null): string | null {
  if (seconds === null) return null;
  const total = Math.round(seconds);
  return `${Math.floor(total / 60)}:${String(total % 60).padStart(2, "0")}`;
}

/** 名字与副标题（艺人、年份、格式或版本信息；曲目带时长，歌单带曲目数）。 */
function describe({ kind, entry }: ReferenceEntry): { name: string; meta: string } {
  const m = messagesFor(stewardMessages);
  switch (kind) {
    case "album":
      return { name: entry.title, meta: joined([entry.album_artist, entry.year?.toString(), entry.formats[0], entry.release_count > 1 ? m.refReleases(entry.release_count) : null]) };
    case "release":
      return { name: entry.title, meta: joined([entry.edition, entry.year?.toString(), entry.country, entry.formats[0], m.refTracks(entry.track_count)]) };
    case "track":
      return { name: entry.title, meta: joined([entry.artist, duration(entry.duration_seconds)]) };
    case "artist":
      return { name: entry.name, meta: m.refAlbums(entry.album_count) };
    case "playlist":
      return { name: entry.name, meta: m.refTracks(entry.track_count) };
    case "external":
      return { name: entry.title, meta: joined([entry.artist, entry.date, entry.country, entry.label, entry.track_count > 0 ? m.refTracks(entry.track_count) : null]) };
  }
}

const placeholders: Record<AnswerReference["kind"], ReactNode> = {
  album: <Disc3 aria-hidden="true" />,
  release: <Disc3 aria-hidden="true" />,
  external: <Disc3 aria-hidden="true" />,
  track: <Music aria-hidden="true" />,
  artist: <User aria-hidden="true" />,
  playlist: <ListMusic aria-hidden="true" />,
};

/** 封面或头像：app 给出的图；没有图、还在读取时是按类型的占位图标。艺人是圆形。 */
function Art({ reference, found, size }: { reference: AnswerReference; found: ReferenceEntry | undefined; size: "chip" | "card" }) {
  const { renderArt } = useStewardHost();
  let art: ReactNode = null;
  if (found !== undefined && renderArt !== undefined) {
    const artwork = found.kind === "playlist" ? (found.entry.artworks[0] ?? null) : found.entry.artwork;
    art = renderArt({ kind: reference.kind, id: reference.id, name: describe(found).name, artwork });
  }
  return (
    <span className={styles.art} data-size={size} data-round={reference.kind === "artist" ? "" : undefined} aria-hidden="true">
      {art ?? placeholders[reference.kind]}
    </span>
  );
}

/** 打开对象：专辑页（版本、曲目在专辑页里定位）、艺人页、歌单页；外部发行在新标签页打开 MusicBrainz。 */
function Open({ found, className, label, trigger, children }: { found: ReferenceEntry; className: string | undefined; label: string; trigger?: ReturnType<typeof useTooltip>["triggerProps"]; children: ReactNode }) {
  const common = { className, "aria-label": label, "data-reference": "", ...trigger };
  switch (found.kind) {
    case "album":
      return <Link to="/albums/$groupId" params={{ groupId: found.entry.id }} {...common}>{children}</Link>;
    case "release":
      return <Link to="/albums/$groupId" params={{ groupId: found.entry.group_id }} search={{ release: found.entry.id }} {...common}>{children}</Link>;
    case "track":
      return <Link to="/albums/$groupId" params={{ groupId: found.entry.group_id }} search={{ release: found.entry.release_id, track: found.entry.id }} {...common}>{children}</Link>;
    case "artist":
      return <Link to="/artists/$artistId" params={{ artistId: found.entry.id }} {...common}>{children}</Link>;
    case "playlist":
      return <Link to="/me/playlists/$playlistId" params={{ playlistId: found.entry.id }} {...common}>{children}</Link>;
    case "external":
      return <a href={musicBrainzReleaseUrl(found.entry.mbid)} target="_blank" rel="noreferrer noopener" {...common}>{children}</a>;
  }
}

/** 读屏名：类型、名字与副标题，例如“专辑 Symphony No. 9，Karajan · 1963”。 */
function accessibleName(found: ReferenceEntry): string {
  const m = messagesFor(stewardMessages);
  const { name, meta } = describe(found);
  return m.refName(kindNames[found.kind], name, meta);
}

/** 对不上的引用：站内对象按链接文字显示；MusicBrainz 发行没有缓存资料时保持普通外链。 */
function Unresolved({ reference, children }: { reference: AnswerReference; children: ReactNode }) {
  if (reference.kind !== "external") return <>{children}</>;
  return (
    <a href={musicBrainzReleaseUrl(reference.id)} target="_blank" rel="noreferrer noopener">
      {children}
    </a>
  );
}

/** 句中的引用：小封面加管家写的名字；悬停时提示对象的完整名字与副标题。 */
export function ReferenceChip({ reference, children }: { reference: AnswerReference; children: ReactNode }) {
  const state = useReferenceState();
  const found = state.phase === "ready" ? referenceEntryOf(state.data, reference) : undefined;
  const tip = useTooltip(found === undefined ? undefined : accessibleName(found));
  if (state.phase === "failed" || (state.phase === "ready" && found === undefined)) return <Unresolved reference={reference}>{children}</Unresolved>;
  if (found === undefined) {
    return (
      <span className={styles.chip} data-pending="">
        <Art reference={reference} found={undefined} size="chip" />
        <span className={styles.chipName}>{children}</span>
      </span>
    );
  }
  return (
    <>
      <Open found={found} className={styles.chip} label={accessibleName(found)} trigger={tip.triggerProps}>
        <Art reference={reference} found={found} size="chip" />
        <span className={styles.chipName}>{children}</span>
        {found.kind === "external" ? <ExternalLink className={styles.chipExternal} aria-hidden="true" /> : null}
      </Open>
      {tip.tooltip}
    </>
  );
}

/** 卡片右侧的播放：专辑、版本、曲目、歌单有，艺人与外部发行没有。 */
function Play({ found }: { found: ReferenceEntry }) {
  const { renderPlay } = useStewardHost();
  if (renderPlay === undefined) return null;
  switch (found.kind) {
    case "album":
      return renderPlay({ kind: "release", releaseId: found.entry.representative_release_id, groupId: found.entry.id, title: found.entry.title });
    case "release":
      return renderPlay({ kind: "release", releaseId: found.entry.id, groupId: found.entry.group_id, title: found.entry.title });
    case "track":
      return renderPlay({ kind: "track", trackId: found.entry.id, title: found.entry.title });
    case "playlist":
      return renderPlay({ kind: "playlist", playlistId: found.entry.id, title: found.entry.name });
    default:
      return null;
  }
}

function Card({ item }: { item: ListedReference }) {
  const state = useReferenceState();
  const found = state.phase === "ready" ? referenceEntryOf(state.data, item.reference) : undefined;
  if (state.phase === "failed" || (state.phase === "ready" && found === undefined)) {
    return (
      <li className={styles.plain}>
        <Unresolved reference={item.reference}>{item.label}</Unresolved>
      </li>
    );
  }
  if (found === undefined) {
    return (
      <li className={styles.card} data-pending="">
        <Art reference={item.reference} found={undefined} size="card" />
        <span className={styles.body}>
          <span className={styles.title}>{item.label}</span>
          <span className={styles.meta} />
        </span>
      </li>
    );
  }
  const { name, meta } = describe(found);
  return (
    <li className={styles.card}>
      <Art reference={item.reference} found={found} size="card" />
      <span className={styles.body}>
        <Open found={found} className={styles.title} label={accessibleName(found)}>
          {name}
        </Open>
        <span className={styles.meta}>{meta}</span>
      </span>
      <span className={styles.trail}>{found.kind === "external" ? <ExternalLink className={styles.external} aria-hidden="true" /> : <Play found={found} />}</span>
    </li>
  );
}

/** 整段只列对象的列表：每项一张卡片（封面、名字、副标题、右侧播放），整张卡点击打开。 */
export function ReferenceCardList({ items, ordered }: { items: readonly ListedReference[]; ordered: boolean }) {
  const children = items.map((item, index) => <Card key={`${item.reference.kind}:${item.reference.id}:${index}`} item={item} />);
  return ordered ? <ol className={styles.cards} data-cards="">{children}</ol> : <ul className={styles.cards} data-cards="">{children}</ul>;
}
