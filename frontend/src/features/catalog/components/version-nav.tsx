import { Link } from "@tanstack/react-router";
import { Bookmark, Columns2 } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import { useLineStarts } from "../../../shared/lib/use-line-starts";
import { Button, useTooltip } from "../../../shared/ui";
import type { ReleaseSummaryDTO } from "../api/decoders";
import type { AlbumSearch } from "../album-search";
import { discsAndTracksText, releaseMediaText } from "../format";
import { labelReleases, type ReleaseLabel } from "../release-label";
import { Cover } from "./cover";
import { VersionComparisonDialog } from "./version-comparison-dialog";
import styles from "./version-nav.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { catalogMessages } from "../messages";

type VersionNavProps = {
  groupId: string;
  /** 组的成员发行（最多 100 个），按代表发行规则排序。 */
  releases: readonly ReleaseSummaryDTO[];
  /** 组里全部可见发行的数量，可以大于 releases 的长度。 */
  releaseCount: number;
  /** 页面正在显示的发行：对比以它为基准。 */
  currentId: string;
  /** 代表发行：默认选中，它的链接不带 release 参数。 */
  representativeId: string;
  /** 生效中的默认发行（管理员指定的，它就是第一个）；自动选择时为 null，没有任何标签带书签。 */
  defaultReleaseId: string | null;
  /** 从列表带进来的筛选与页码：切换发行时随链接保留，“返回专辑列表”仍然有效。 */
  list: AlbumSearch;
};

/**
 * 标签的读屏名与悬停提示：看得见的文字在前，后面是成员摘要里有的介质、碟数与曲目数，默认发行再加“默认发行”。
 * 已经当了区分项的介质、碟曲数不再重复；按区分项逐项比对，不按文字包含（“SACD”里含“CD”，不能因此省掉介质）。
 */
function tagName(label: ReleaseLabel, release: ReleaseSummaryDTO, isDefault: boolean): string {
  const m = messagesFor(catalogMessages);
  const media = releaseMediaText(release);
  const counts = label.parts.includes(discsAndTracksText(release)) ? [] : [release.medium_count > 1 ? m.media(release.medium_count) : "", m.tracksLong(release.track_count)];
  const details = [label.parts.includes(media) ? "" : media, ...counts, isDefault ? m.defaultRelease : ""];
  return [label.name, ...details.filter((part) => part !== "")].join(m.metaJoin);
}

function ReleaseTag({ groupId, release, label, isDefault, representativeId, list }: Pick<VersionNavProps, "groupId" | "representativeId" | "list"> & { release: ReleaseSummaryDTO; label: ReleaseLabel; isDefault: boolean }) {
  const name = tagName(label, release, isDefault);
  const tip = useTooltip(name);
  return (
    <Link
      to="/albums/$groupId"
      params={{ groupId }}
      search={{ release: release.id === representativeId ? undefined : release.id }}
      state={{ albumList: list }}
      activeOptions={{ exact: true }}
      className={styles.link}
      aria-label={name}
      {...tip.triggerProps}
    >
      <Cover artwork={release.artwork} title={release.album_title} variant="thumb" size={24} />
      {label.year === null ? null : <span className={styles.year}>{label.year}</span>}
      {label.year === null || label.detail === null ? null : " "}
      {label.detail === null ? null : <span className={styles.detail}>{label.detail}</span>}
      {isDefault ? <Bookmark className={styles.mark} size={12} aria-hidden="true" /> : null}
      {tip.tooltip}
    </Link>
  );
}

/**
 * 多发行专辑的发行标签（调用方只在 release_count > 1 时渲染，放在页头的操作区下面）：每个标签是小封面、年份与区分它的那一项，放不下时换行，
 * 行尾一道细分隔线之后是“对比”。选择写进地址，所以用链接而不是 ARIA 标签页：前进、后退与分享都成立。
 * 当前发行的链接带 aria-current（路由按地址自动设置）；“对比”（所有登录成员）以当前发行为基准打开对比对话框。
 * “发行”标题只给读屏（标签本身已经说明是发行），页面的标题层级不变。
 */
export function VersionNav({ groupId, releases, releaseCount, currentId, representativeId, defaultReleaseId, list }: VersionNavProps) {
  const m = useMessages(catalogMessages);
  const [comparing, setComparing] = useState(false);
  const labelled = useMemo(() => labelReleases(releases), [releases]);
  const artworks = useMemo(() => new Map(releases.map((release) => [release.id, release.artwork])), [releases]);
  const rowRef = useRef<HTMLDivElement>(null);
  // “对比”换到下一行时不画它前面的分隔线。
  useLineStarts(rowRef, [labelled]);
  return (
    <nav aria-label={m.releasesNav} className={styles.nav}>
      <h2 className={styles.heading}>{m.releasesNav}</h2>
      <div ref={rowRef} className={styles.row}>
        <ul className={styles.list}>
          {labelled.map(({ release, label }) => (
            <li key={release.id} className={styles.item}>
              <ReleaseTag groupId={groupId} release={release} label={label} isDefault={release.id === defaultReleaseId} representativeId={representativeId} list={list} />
            </li>
          ))}
        </ul>
        <span className={styles.compare}>
          <Button icon={<Columns2 size={16} />} aria-label={m.compareReleases} onClick={() => setComparing(true)}>
            {m.compare}
          </Button>
        </span>
      </div>
      {releaseCount > releases.length ? <p className={styles.note}>{m.listedSubset(releaseCount, releases.length)}</p> : null}
      <VersionComparisonDialog
        open={comparing}
        groupId={groupId}
        currentId={currentId}
        representativeId={representativeId}
        artworks={artworks}
        expectedColumns={releases.length}
        list={list}
        onClose={() => setComparing(false)}
      />
    </nav>
  );
}
