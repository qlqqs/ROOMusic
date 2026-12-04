import { Link } from "@tanstack/react-router";
import { Columns2 } from "lucide-react";
import { useState } from "react";
import { Button } from "../../../shared/ui";
import type { ReleaseSummaryDTO } from "../api/decoders";
import { mediaText, versionLabelOf } from "../format";
import type { AlbumSearch } from "../album-search";
import { DefaultVersionTag } from "./default-version-tag";
import { VersionComparisonDialog } from "./version-comparison-dialog";
import styles from "./version-nav.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { catalogMessages } from "../messages";

type VersionNavProps = {
  groupId: string;
  /** 组的成员版本（最多 100 个），按代表版本规则排序。 */
  releases: readonly ReleaseSummaryDTO[];
  /** 组里全部可见版本的数量，可以大于 releases 的长度。 */
  releaseCount: number;
  /** 代表版本：默认选中，它的链接不带 release 参数。 */
  representativeId: string;
  /** 生效中的默认版本（管理员指定的，它就是第一个版本）；自动选择时为 null，没有任何版本带“默认版本”标签。 */
  defaultReleaseId: string | null;
  /** 从列表带进来的筛选与页码：切换版本时随链接保留，“返回专辑列表”仍然有效。 */
  list: AlbumSearch;
};

/**
 * 版本之间的区别：成员摘要里有的字段（年份、介质类型、介质与曲目数）。摘要不含版本说明与编号，
 * 那些要读详情才有，列表里不为每个版本各发一次请求。
 */
function versionDetail(release: ReleaseSummaryDTO): string {
  const m = messagesFor(catalogMessages);
  const parts: string[] = [];
  if (release.year !== null) parts.push(String(release.year));
  const kind = (release.media_type ?? release.source_type ?? "").trim();
  if (kind !== "") parts.push(mediaText(kind));
  if (release.medium_count > 1) parts.push(m.media(release.medium_count));
  parts.push(m.tracksLong(release.track_count));
  return parts.join(" · ");
}

/**
 * 多版本组的版本导航（调用方只在 release_count > 1 时渲染）：一行标签（chip），放不下时换行，行尾是“对比版本”。
 * 选择写进地址，所以用链接而不是 ARIA 标签页：前进、后退与分享都成立，也不需要方向键的焦点管理。
 * 当前版本的链接带 aria-current（路由按地址自动设置）。“对比版本”（所有登录成员）打开对比对话框；生效中的默认版本带“默认版本”标签。
 * “版本”标题只给读屏（标签本身已经说明是版本），页面的标题层级不变。
 */
export function VersionNav({ groupId, releases, releaseCount, representativeId, defaultReleaseId, list }: VersionNavProps) {
  const m = useMessages(catalogMessages);
  const [comparing, setComparing] = useState(false);
  // 各版本的标题完全相同时标题不提供区分信息，不重复显示。
  const titlesDiffer = new Set(releases.map(versionLabelOf)).size > 1;
  return (
    <nav aria-label={m.releasesNav} className={styles.nav}>
      <h2 className={styles.heading}>{m.releasesNav}</h2>
      <div className={styles.row}>
        <ul className={styles.list}>
          {releases.map((release, index) => (
            <li key={release.id} className={styles.item}>
              <Link
                to="/albums/$groupId"
                params={{ groupId }}
                search={{ release: release.id === representativeId ? undefined : release.id }}
                state={{ albumList: list }}
                activeOptions={{ exact: true }}
                className={styles.link}
              >
                {/* 各段之间的空格让链接的可访问名称读起来是“版本 2 2015 · CD · 12 首曲目”，而不是连成一串。 */}
                <span className={styles.name}>{m.releaseN(index + 1)}</span>{" "}
                {release.id === defaultReleaseId ? (
                  <>
                    <DefaultVersionTag />{" "}
                  </>
                ) : null}
                {titlesDiffer ? (
                  <>
                    <span className={styles.title}>{versionLabelOf(release)}</span>{" "}
                  </>
                ) : null}
                <span className={styles.detail}>{versionDetail(release)}</span>
              </Link>
            </li>
          ))}
        </ul>
        <span className={styles.compare}>
          <Button icon={<Columns2 size={16} />} onClick={() => setComparing(true)}>
            {m.compareReleases}
          </Button>
        </span>
      </div>
      {releaseCount > releases.length ? (
        <p className={styles.note}>
          {m.listedSubset(releaseCount, releases.length)}
        </p>
      ) : null}
      <VersionComparisonDialog open={comparing} groupId={groupId} list={list} onClose={() => setComparing(false)} />
    </nav>
  );
}
