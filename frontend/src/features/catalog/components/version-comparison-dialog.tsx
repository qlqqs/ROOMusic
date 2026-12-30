import { Link } from "@tanstack/react-router";
import { type CSSProperties, type RefObject, useId, useMemo, useRef } from "react";
import { useMediaQuery } from "../../../shared/lib/use-media-query";
import { DialogBody, DialogHeader, ModalDialog, Notice, QueryContent, Skeleton, useShelf } from "../../../shared/ui";
import type { ArtworkDTO, ReleaseComparisonDTO } from "../api/decoders";
import type { AlbumSearch } from "../album-search";
import { type ComparisonColumn, comparisonModel } from "../comparison";
import { useReleaseComparison } from "../hooks/use-release-comparison";
import { ComparisonGrid, ComparisonStack, SharedFacts } from "./release-comparison";
import styles from "./version-comparison-dialog.module.css";
import { punct, useMessages } from "../../../shared/i18n";
import { catalogMessages } from "../messages";

/** 视口窄于 640px 时逐个发行堆叠：对话框是视口模态，按视口判断（列宽固定，按内容定宽的框作容器会让两个发行时永远是窄版式）。 */
const STACKED = "(max-width: 639px)";

type VersionComparisonDialogProps = {
  open: boolean;
  groupId: string;
  /** 页面正在显示的发行：对比以它为基准，它那一列标“正在查看”。 */
  currentId: string;
  /** 代表发行：它的链接不带 release 参数，与发行标签一致。 */
  representativeId: string;
  /** 各发行的封面（来自组详情的成员摘要）；对比接口不带封面。 */
  artworks: ReadonlyMap<string, ArtworkDTO | null>;
  /** 组详情里的发行数：数据到达之前就按它定对话框的宽度，到达后不跳。 */
  expectedColumns: number;
  /** 从列表带进来的筛选与页码：从“查看此发行”切换时随链接保留，“返回专辑列表”仍然有效。 */
  list: AlbumSearch;
  onClose: () => void;
};

type ContentProps = Omit<VersionComparisonDialogProps, "open"> & {
  titleId: string;
  headingRef: RefObject<HTMLHeadingElement | null>;
};

function ComparisonBody({ comparison, groupId, currentId, representativeId, artworks, list, onClose, stacked, scrollerRef }: Omit<ContentProps, "titleId" | "headingRef" | "expectedColumns"> & { comparison: ReleaseComparisonDTO; stacked: boolean; scrollerRef: (element: HTMLElement | null) => void }) {
  const m = useMessages(catalogMessages);
  const { releases } = comparison;
  const model = useMemo(() => comparisonModel(releases, currentId), [releases, currentId]);
  // 对话框打开期间别人重新扫描、发行只剩一个：没有可以对比的内容，如实说明。
  if (releases.length < 2) {
    return <Notice tone="info" title={m.onlyOneRelease}>{m.onlyOneReleaseHint}</Notice>;
  }
  const renderViewLink = (column: ComparisonColumn, short: boolean) => (
    <Link
      to="/albums/$groupId"
      params={{ groupId }}
      search={{ release: column.id === representativeId ? undefined : column.id }}
      state={{ albumList: list }}
      onClick={onClose}
      className={styles.viewLink}
      aria-label={`${m.viewRelease}${punct().paren(column.label.name)}`}
    >
      {short ? m.viewShort : m.viewRelease}
    </Link>
  );
  const view = { model, defaultReleaseId: comparison.default_release_id, artworks, renderViewLink };
  return (
    <>
      <SharedFacts facts={model.shared} />
      {stacked ? <ComparisonStack {...view} /> : <ComparisonGrid {...view} scrollerRef={scrollerRef} />}
      {comparison.release_count > releases.length ? <p className={styles.note}>{m.comparedSubset(comparison.release_count, releases.length)}</p> : null}
    </>
  );
}

/** 对话框的内容：只在打开时挂载，所以对比数据在打开之后才读取，关闭即丢弃。 */
function ComparisonContent({ titleId, headingRef, expectedColumns, ...props }: ContentProps) {
  const m = useMessages(catalogMessages);
  const comparison = useReleaseComparison(props.groupId);
  const stacked = useMediaQuery(STACKED);
  // 宽屏里发行放不下时，标题行出现“向前 / 向后”，每次翻过大约一屏；堆叠时不需要。
  const shelf = useShelf(m.releasesNav);
  const columns = comparison.data?.releases.length ?? expectedColumns;
  return (
    <>
      <DialogHeader titleId={titleId} title={m.compareReleases} headingRef={headingRef} onClose={props.onClose} actions={stacked ? undefined : shelf.controls} sticky />
      <DialogBody>
        <div className={styles.frame}>
          <div className={styles.content} style={{ "--columns": columns } as CSSProperties}>
            <QueryContent query={comparison} loading={<Skeleton label={m.loadingComparison} lines={6} />}>
              {(data) => <ComparisonBody comparison={data} stacked={stacked} scrollerRef={shelf.ref} {...props} />}
            </QueryContent>
          </div>
        </div>
      </DialogBody>
    </>
  );
}

/**
 * 发行对比对话框（所有登录成员）：每个发行一列，以正在查看的发行为基准，顶部一行写各发行相同的项。
 * 宽度随发行数变化（每列固定宽度），最宽 min(1320px, 视口宽减两侧边距)，放不下时表格在自己的区域里横向滚动；最高 90vh，标题行与“关闭”始终可见。
 * 视口窄于 640px 时逐个发行堆叠。关闭后焦点回到打开它的按钮；“查看此发行”关闭对话框并切换到该发行。
 */
export function VersionComparisonDialog({ open, ...props }: VersionComparisonDialogProps) {
  const titleId = useId();
  // 初始焦点在标题上：内容随加载变化，标题是稳定的落点。
  const headingRef = useRef<HTMLHeadingElement>(null);
  return (
    <ModalDialog open={open} titleId={titleId} initialFocus={headingRef} className={styles.dialog} onRequestClose={props.onClose}>
      <ComparisonContent titleId={titleId} headingRef={headingRef} {...props} />
    </ModalDialog>
  );
}
