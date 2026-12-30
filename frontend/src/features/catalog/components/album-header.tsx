import { Link } from "@tanstack/react-router";
import { TriangleAlert } from "lucide-react";
import { type ReactNode, useMemo, useRef } from "react";
import { BackLink, revealDisclosure, StatusTag, VisuallyHidden } from "../../../shared/ui";
import type { ReleaseDetailDTO, ReleaseSummaryDTO } from "../api/decoders";
import type { AlbumSearch } from "../album-search";
import { albumArtistRefsOf } from "../api/track-summary";
import { formatSpokenDuration } from "../../../shared/lib/duration";
import { useLineStarts } from "../../../shared/lib/use-line-starts";
import { albumArtistOf, type FieldLayers, formatGenres, totalDuration } from "../format";
import styles from "./album-header.module.css";
import { ArtistNames } from "./artist-names";
import { Cover } from "./cover";
import { FieldMarkTag, hasFieldMark } from "./field-mark-tag";
import { EVIDENCE_SECTION_ID } from "./evidence-section";
import { allCueTracks } from "./release-media";
import { sharedTrackCredits, type TrackCreditGroup } from "../track-credits";
import { messagesFor, punct, useMessages } from "../../../shared/i18n";
import { catalogMessages } from "../messages";

type AlbumHeaderProps = {
  /** 选中版本的摘要（来自组详情）：先于曲目到达，所以封面、标题与计数不必等详情。 */
  release: ReleaseSummaryDTO;
  /** 版本详情，到达前为 undefined：流派与总时长要等它。 */
  detail: ReleaseDetailDTO | undefined;
  /** 进入详情之前的列表筛选与页码：“‹ 专辑”据此恢复；没有时回到不带筛选的专辑列表。 */
  list?: AlbumSearch;
  /** 标题很长时降一级字号，完整显示并换行。 */
  compactTitle?: boolean;
  /**
   * 概况下方的操作区（由页面组合：一条操作行，以及它下方的状态与结果提示）；详情到达之前没有。
   * catalog 不知道里面有什么，只负责位置。
   */
  actions?: ReactNode;
  /** 操作区下面的发行标签（多发行专辑的 VersionNav）；只有一个发行时没有。 */
  releases?: ReactNode;
  /** 盖在封面上的管理员入口（更换封面）；由页面给出，catalog 只负责位置。 */
  coverAction?: ReactNode;
};

/** 概况只写值；label 只给读屏。field 是这项对应的字段名，有人工修正时标出“人工修正”。 */
type Fact = { label: string; value: string; field?: string };

/**
 * 年份未知、单碟不写；有一首曲目的时长未知就不写总时长：不拿已知的部分冒充总数。
 * 整张都是 CUE 分轨时在这里写一次（曲目行不再逐行标出）。
 */
function factsOf(release: ReleaseSummaryDTO, detail: ReleaseDetailDTO | undefined): Fact[] {
  const m = messagesFor(catalogMessages);
  const genre = detail === undefined ? "" : formatGenres(detail.genres);
  const duration = detail === undefined ? null : totalDuration(detail.media);
  const cue = detail !== undefined && allCueTracks(detail.media);
  return [
    ...(release.year === null ? [] : [{ label: m.year, value: String(release.year), field: "year" }]),
    ...(genre === "" ? [] : [{ label: m.genre, value: genre, field: "genre" }]),
    ...(release.medium_count > 1 ? [{ label: m.medium, value: m.discs(release.medium_count) }] : []),
    { label: m.track, value: m.tracks(release.track_count) },
    ...(duration === null || duration <= 0 ? [] : [{ label: m.totalDuration, value: formatSpokenDuration(duration) }]),
    ...(cue ? [{ label: m.source, value: m.cueTrack }] : []),
  ];
}

/**
 * 全部曲目共有的署名（“全部曲目 作曲 甲 钢琴 乙”）：页头列一次，曲目行不再重复。艺人就绪时名字是链接。
 * “全部曲目”在窄屏上只给读屏（居中的页头里一行更短）。
 */
function SharedCredits({ groups }: { groups: readonly TrackCreditGroup[] }) {
  const m = useMessages(catalogMessages);
  return (
    // 组与组之间只靠留白分开：读屏另有看不见的标点（“全部曲目：作曲：甲；钢琴：乙”），不连成一串。
    <p className={styles.credits}>
      <span className={styles.creditsLead}>{m.allTracks}</span>
      <VisuallyHidden>{punct().colon}</VisuallyHidden>
      {groups.map((group, groupIndex) => (
        <span key={group.key} className={styles.credit}>
          {groupIndex === 0 ? null : <VisuallyHidden>{punct().item}</VisuallyHidden>}
          <span className={styles.creditLabel}>{group.label}</span>
          <VisuallyHidden>{punct().colon}</VisuallyHidden>{" "}
          {group.entries.map((credit, index) => (
            <span key={`${credit.name}:${index}`} className={styles.creditName}>
              {index === 0 ? null : punct().list}
              <ArtistNames text={credit.name} refs={credit.artist_refs} />
            </span>
          ))}
        </span>
      ))}
    </p>
  );
}

/**
 * 专辑详情的页头（经 Page 的 header 插槽替换默认页头，渲染唯一的 h1，文字与页面标题相同）：
 * 标题上方是“‹ 专辑”（读屏名“返回专辑列表”）；封面在左，右侧依次是专辑名、专辑艺人、一行概况、全部曲目共有的署名、操作区与发行标签。
 * 容器窄（手机）时封面放大居中，文字与操作行一起居中。
 * “需要关注”只是提示核对，这里不把它写成错误；旁边的“查看取值来历”展开页面底部的那个区块并滚过去。
 */
const noFilters: AlbumSearch = {};

export function AlbumHeader({ release, detail, list = noFilters, compactTitle = false, actions, releases, coverAction }: AlbumHeaderProps) {
  const m = useMessages(catalogMessages);
  const marks: FieldLayers = detail === undefined ? {} : detail.field_layers;
  const artist = albumArtistOf(release);
  const media = detail?.media;
  const shared = useMemo(() => (media === undefined ? [] : sharedTrackCredits(media).groups), [media]);
  const facts = factsOf(release, detail);
  const factsRef = useRef<HTMLUListElement>(null);
  useLineStarts(factsRef, [release, detail]);
  return (
    <header className={styles.container}>
      <BackLink label={m.album} accessibleName={m.backToAlbums} renderLink={(props) => <Link to="/albums" search={list} {...props} />} />
      <div className={styles.hero}>
        <div className={styles.cover}>
          <Cover artwork={release.artwork} title={release.album_title} variant="detail" />
          {coverAction}
        </div>
        <div className={styles.info}>
          <div className={styles.heading} data-compact={compactTitle ? "" : undefined}>
            {/* 来源图标在标题外面：读屏的标题名只是专辑名，图标另读。h1 行内显示，图标跟在标题末尾、随对齐方式走。 */}
            <div className={styles.titleLine}>
              <h1>{release.album_title}</h1>
              <FieldMarkTag layers={marks} field="album_title" />
            </div>
            {artist === "" ? null : (
              <p className={styles.artist}>
                <ArtistNames text={artist} refs={albumArtistRefsOf(release)} />
                <FieldMarkTag layers={marks} field="album_artist" />
              </p>
            )}
          </div>
          <div className={styles.factsClip}>
            <ul ref={factsRef} className={styles.facts} aria-label={m.overview}>
              {facts.map((fact) => (
                <li key={fact.label}>
                  <VisuallyHidden>{fact.label}{punct().colon}</VisuallyHidden>
                  {fact.value}
                  {fact.field !== undefined && hasFieldMark(marks, fact.field) ? (
                    <span className={styles.factTag}>
                      <FieldMarkTag layers={marks} field={fact.field} />
                    </span>
                  ) : null}
                </li>
              ))}
            </ul>
          </div>
          {shared.length === 0 ? null : <SharedCredits groups={shared} />}
          {actions === undefined ? null : <div className={styles.actions}>{actions}</div>}
          {releases}
          {release.attention_count > 0 ? (
            <p className={styles.attention}>
              <StatusTag tone="outline" icon={<TriangleAlert size={12} />}>
                {m.needsAttention}
              </StatusTag>{" "}
              {/* 直接展开页面底部的“取值来历”并滚过去，不让人自己往下找。 */}
              <button type="button" className={styles.evidenceLink} onClick={() => revealDisclosure(EVIDENCE_SECTION_ID)}>
                {m.viewProvenance}
              </button>
            </p>
          ) : null}
        </div>
      </div>
    </header>
  );
}
