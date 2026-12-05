import { ChevronLeft, ChevronRight } from "lucide-react";
import type { ReactNode } from "react";
import { cx } from "../lib/class-names";
import { pageWindow } from "../lib/pagination";
import { useMessages } from "../i18n";
import { uiMessages } from "./messages";
import styles from "./pagination.module.css";
import { VisuallyHidden } from "./visually-hidden";

export type PaginationLinkProps = {
  className: string;
  /** 上一页或下一页：写进链接的 rel，表达页与页之间的关系。页码链接没有。 */
  rel?: "prev" | "next";
  /** 页码链接的读屏名“第 N 页”：链接里只写数字。 */
  "aria-label"?: string;
  children: ReactNode;
};

/**
 * 翻到哪一页：路由页面由调用方生成链接（通常是路由 Link），对话框与卡片内的列表用按钮改本地状态。
 * 路由 Link 要带 activeOptions={{ exact: true }}：默认按查询参数的子集判断“当前”，指向第 1 页（不带 page）的链接会被标成 aria-current。
 */
type Target =
  | { renderLink: (page: number, props: PaginationLinkProps) => ReactNode; onPageChange?: never }
  | { onPageChange: (page: number) => void; renderLink?: never };

/** 总页数已知；或只知道有没有下一页（搜索结果超过 1,000 时末页未知）。 */
type Extent = { pageCount: number; hasMore?: never } | { hasMore: boolean; pageCount?: never };

type PaginationProps = {
  /** 导航的可访问名称，例如“扫描记录分页”：同一页面可能有不止一个分页。 */
  label: string;
  /** 当前页，从 1 起。 */
  page: number;
  /** center：列表下方居中（默认）；end：设置卡片底部与对话框里靠右。 */
  align?: "center" | "end";
} & Target &
  Extent;

/**
 * 页码条：两端是上一页、下一页图标，中间是页码，首尾页常驻、其余收成省略号；当前页金色浅底，带 aria-current="page"。
 * 窄屏只留两个箭头夹着“5 / 20”。只有一页时不渲染；到头的箭头变淡但保留位置，布局不跳动。
 */
export function Pagination(props: PaginationProps) {
  const { label, page, align = "center" } = props;
  const m = useMessages(uiMessages);
  const known = props.pageCount !== undefined;
  const pageCount = props.pageCount ?? 0;
  const hasNext = known ? page < pageCount : props.hasMore === true;
  if (known ? pageCount <= 1 : page <= 1 && !hasNext) return null;

  const items = pageWindow(page, known ? { pageCount } : { hasMore: hasNext });

  const target = (to: number, linkProps: PaginationLinkProps): ReactNode => {
    if (props.renderLink) return props.renderLink(to, linkProps);
    const { className, "aria-label": ariaLabel, children } = linkProps;
    return (
      <button type="button" className={className} aria-label={ariaLabel} onClick={() => props.onPageChange(to)}>
        {children}
      </button>
    );
  };

  const arrow = (direction: "prev" | "next", to: number | null) => {
    const icon = direction === "prev" ? <ChevronLeft size={18} aria-hidden="true" /> : <ChevronRight size={18} aria-hidden="true" />;
    const children = (
      <>
        {icon}
        <VisuallyHidden>{direction === "prev" ? m.previousPage : m.nextPage}</VisuallyHidden>
      </>
    );
    if (to === null) {
      return (
        <span className={cx(styles.cell, styles.unavailable)} aria-disabled="true">
          {children}
        </span>
      );
    }
    return target(to, { className: cx(styles.cell), ...(props.renderLink ? { rel: direction } : {}), children });
  };

  return (
    <nav aria-label={label} className={cx(styles.pagination, align === "end" && styles.end)}>
      <ul className={styles.list}>
        {/* 页码超出末页时，上一页指向末页而不是另一个越界的页。 */}
        <li>{arrow("prev", page > 1 ? (known ? Math.min(page - 1, pageCount) : page - 1) : null)}</li>
        {items.map((item, index) =>
          item === "gap" ? (
            <li key={`gap-${index}`} className={cx(styles.cell, styles.gap)} aria-hidden="true">
              …
            </li>
          ) : item === page ? (
            <li key={item}>
              <span className={cx(styles.cell, styles.current)} aria-current="page">
                <span aria-hidden="true">
                  {item}
                  {known ? <span className={styles.total}> / {pageCount}</span> : null}
                </span>
                <VisuallyHidden>{known ? m.pageOf(item, pageCount) : m.pageN(item)}</VisuallyHidden>
              </span>
            </li>
          ) : (
            <li key={item} className={styles.number}>
              {target(item, { className: cx(styles.cell), "aria-label": m.pageN(item), children: item })}
            </li>
          ),
        )}
        <li>{arrow("next", hasNext ? page + 1 : null)}</li>
      </ul>
    </nav>
  );
}
