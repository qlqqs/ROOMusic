import type { ReactNode } from "react";
import { useTooltip } from "./tooltip";
import styles from "./link-segments.module.css";

export type LinkSegment = {
  key: string;
  /** 看得见的文字；iconOnly 时只作悬停提示。 */
  label: string;
  /** 数目（已格式化）；还没读到时为 null，不显示。 */
  count?: string | null | undefined;
  icon?: ReactNode;
  /** 只显示图标与数目，文字进悬停提示与读屏名。 */
  iconOnly?: boolean;
  current: boolean;
  /** 数目为 0 等不能选的项：渲染成不可点的文字，不是链接。 */
  disabled?: boolean;
  /** 读屏名，如“字段，5 个版本”。 */
  accessibleName: string;
};

export type LinkSegmentProps = {
  className: string;
  "aria-current": "page" | undefined;
  "aria-label": string;
  children: ReactNode;
};

type LinkSegmentsProps = {
  /** 这一组的名称（nav 的 aria-label）。 */
  label: string;
  /** segments：相连的分段（状态切换）；chips：胶囊（类别筛选），可以只放图标；tabs：页内的标签页（底边细线，当前项金色下划线）。 */
  variant: "segments" | "chips" | "tabs";
  items: readonly LinkSegment[];
  /** 由调用方渲染链接（路由在 feature 里），把 props 原样传给链接。 */
  renderLink: (item: LinkSegment, props: LinkSegmentProps) => ReactNode;
};

function Segment({ item, variant, renderLink }: { item: LinkSegment; variant: LinkSegmentsProps["variant"]; renderLink: LinkSegmentsProps["renderLink"] }) {
  const tip = useTooltip(item.iconOnly ? item.label : undefined);
  const content = (
    <>
      {item.icon === undefined ? null : <span className={styles.icon} aria-hidden="true">{item.icon}</span>}
      {item.iconOnly ? null : <span>{item.label}</span>}
      {item.count === null || item.count === undefined ? null : <span className={styles.count}>{item.count}</span>}
    </>
  );
  const className = `${styles.item ?? ""} ${styles[variant] ?? ""}`;
  if (item.disabled && !item.current) {
    return (
      <span className={className} aria-disabled="true" aria-label={item.accessibleName} role="link" {...tip.triggerProps}>
        {content}
        {tip.tooltip}
      </span>
    );
  }
  return (
    <span className={styles.wrap} {...tip.triggerProps}>
      {renderLink(item, { className, "aria-current": item.current ? "page" : undefined, "aria-label": item.accessibleName, children: content })}
      {tip.tooltip}
    </span>
  );
}

/**
 * 写进地址的筛选（状态、类别）与页内标签页：每项是链接，当前项带 aria-current。segments 是相连的分段控件，chips 是胶囊，可以只放图标与数目，
 * tabs 是带底边的标签页（外部匹配、设置 › 曲库）。
 * 不能选的项（数目为 0）是不可点的文字。链接由调用方渲染，这个组件不依赖路由。
 */
export function LinkSegments({ label, variant, items, renderLink }: LinkSegmentsProps) {
  return (
    <nav aria-label={label} className={variant === "segments" ? styles.segmentGroup : variant === "tabs" ? styles.tabGroup : styles.chipGroup}>
      {items.map((item) => (
        <Segment key={item.key} item={item} variant={variant} renderLink={renderLink} />
      ))}
    </nav>
  );
}
