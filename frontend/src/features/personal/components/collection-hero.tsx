import { Heart, PencilLine } from "lucide-react";
import { type CSSProperties, type ReactNode, type RefObject, useState } from "react";
import { formatCount } from "../../../shared/lib/number";
import { formatDate } from "../../../shared/lib/time";
import { Avatar, Button } from "../../../shared/ui";
import { type ArtworkDTO, artworkPath } from "../../catalog";
import styles from "./collection-hero.module.css";
import { useMessages } from "../../../shared/i18n";
import { personalMessages } from "../messages";

type CollectionHeroProps = {
  /** 页面的 h1：歌单名或“我喜欢的音乐”。 */
  title: string;
  cover: ReactNode;
  /** 渐变的起始色（封面取色、金色淡色等）；null 时用中性淡色。 */
  tint: string | null;
  /** 有它时标题后面有铅笔按钮“改名”。 */
  onRename?: (() => void) | undefined;
  renameBusy?: boolean;
  owner: string;
  /** 歌单的创建时间（RFC 3339）；我喜欢的音乐没有。 */
  createdAt?: string;
  /** “播放全部”与“···”；没有时为 null（我的收藏）。 */
  actions: ReactNode;
  /** 系统维护的集合（每日推荐）：标题后的锁形标记与替代头像行的说明。 */
  system?: { badge: ReactNode; note: ReactNode } | undefined;
  /** 标题的引用：给了就能由程序聚焦（不进 Tab 顺序），页面里别的焦点目标消失时（清除全部播放历史）把焦点放到这里。 */
  titleRef?: RefObject<HTMLHeadingElement | null>;
};

/**
 * 歌单与我喜欢的音乐的页头：左边封面，右边标题、头像与用户名（歌单加创建日期）、播放全部与“···”。
 * 系统维护的歌单没有改名，头像行换成更新说明。背景从封面主色的淡色渐变到页面底色。容器窄于 560px 时封面缩小，仍是左封面右信息。
 */
export function CollectionHero({ title, cover, tint, onRename, renameBusy = false, owner, createdAt, actions, system, titleRef }: CollectionHeroProps) {
  const m = useMessages(personalMessages);
  return (
    <header className={styles.container}>
      <div className={styles.hero} style={tint === null ? undefined : ({ "--hero-tint": tint } as CSSProperties)}>
        <div className={styles.cover}>{cover}</div>
        <div className={styles.info}>
          <div className={styles.titleRow}>
            <h1 ref={titleRef} tabIndex={titleRef === undefined ? undefined : -1}>{title}</h1>
            {system?.badge}
            {onRename === undefined ? null : <Button variant="icon" icon={<PencilLine size={16} />} label={m.rename} busy={renameBusy} onClick={onRename} />}
          </div>
          {system === undefined ? (
            <p className={styles.owner}>
              <Avatar name={owner} />
              <span className={styles.name}>{owner}</span>
              {createdAt === undefined ? null : <time dateTime={createdAt}>{m.createdOn(formatDate(createdAt))}</time>}
            </p>
          ) : (
            <p className={styles.owner}>{system.note}</p>
          )}
          {actions === null ? null : <div className={styles.actions}>{actions}</div>}
        </div>
      </div>
    </header>
  );
}

/**
 * 我喜欢的音乐的封面：最近收藏的那首曲目的专辑封面铺满，中间一颗白色实心心形；
 * 没有收藏、那张专辑没有封面或封面加载失败时，是金色淡底上一颗金色心形。装饰性的。
 */
export function LikedCover({ artwork }: { artwork: ArtworkDTO | null }) {
  return <IconCover artwork={artwork} icon={<Heart fill="currentColor" strokeWidth={1.5} />} />;
}

/**
 * 集合页的封面（我喜欢的音乐、播放历史）：最近那首曲目的专辑封面铺满，中间压一个白色图标；
 * 没有封面或封面加载失败时，是金色淡底上一个金色图标。装饰性的。
 */
export function IconCover({ artwork, icon }: { artwork: ArtworkDTO | null; icon: ReactNode }) {
  // 换了封面就用新的 key 重新挂载，失败状态不沿用到下一张。
  return <IconCoverImage key={artwork?.resource_id ?? "none"} artwork={artwork} icon={icon} />;
}

function IconCoverImage({ artwork, icon }: { artwork: ArtworkDTO | null; icon: ReactNode }) {
  const [failed, setFailed] = useState(false);
  const photo = artwork !== null && !failed;
  return (
    <div className={styles.iconCover} data-photo={photo ? "" : undefined} aria-hidden="true">
      {photo ? <img className={styles.iconCoverImage} src={artworkPath(artwork.resource_id, 512)} alt="" onError={() => setFailed(true)} /> : null}
      <span className={styles.iconCoverGlyph}>{icon}</span>
    </div>
  );
}

type SongsHeadingProps = {
  headingRef: RefObject<HTMLHeadingElement | null>;
  /** 曲目数；还没读到时只写“歌曲”。 */
  count: number | null;
  /** 旁边的灰色小字（歌单的总时长）；空串不显示。 */
  detail?: string;
};

/** 页头下方的“歌曲 N”：翻页与移除后程序把焦点放在这里，接着 Tab 就是列表上方的提示或第一行。 */
export function SongsHeading({ headingRef, count, detail = "" }: SongsHeadingProps) {
  const m = useMessages(personalMessages);
  return (
    <div className={styles.songs}>
      <h2 ref={headingRef} tabIndex={-1}>
        {m.songs}{count === null ? null : <span className={styles.count}> {formatCount(count)}</span>}
      </h2>
      {detail === "" ? null : <span className={styles.songsDetail}>{detail}</span>}
    </div>
  );
}
