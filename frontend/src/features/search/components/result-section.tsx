import { ChevronRight } from "lucide-react";
import { type ReactNode, useRef } from "react";
import { formatCount } from "../../../shared/lib/number";
import { Pagination, type PaginationLinkProps, Panel, QueryContent, type QuerySource, Skeleton, VisuallyHidden } from "../../../shared/ui";
import type { SearchPaginationDTO } from "../api/decoders";
import styles from "./result-section.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { type SearchCategory } from "../search-params";
import { searchMessages } from "../messages";

type ResultPage<T> = { items: readonly T[]; pagination: SearchPaginationDTO };
type ResultQuery<T> = QuerySource<ResultPage<T>> & { isPlaceholderData: boolean };

/** 数量：不超过 1,000 时是精确数，超过时显示“1,000+”（接口只探测到第 1,001 个就停）。 */
export function resultTotalText(pagination: Pick<SearchPaginationDTO, "total" | "total_relation">): string {
  return `${formatCount(pagination.total)}${pagination.total_relation === "gte" ? "+" : ""}`;
}

/** 带量词的结果数：“14 张”“1,000+ 首”（英文“14 albums”）。 */
export function resultCountText(pagination: Pick<SearchPaginationDTO, "total" | "total_relation">, kind: SearchCategory): string {
  return messagesFor(searchMessages).countOf(kind, resultTotalText(pagination));
}

type OverviewSectionProps<T> = {
  title: string;
  query: ResultQuery<T>;
  /** 标题行右侧：“全部 N …”（进入这一类）与书架的翻页按钮。 */
  action?: ReactNode;
  /** 首次加载的占位。 */
  loading?: ReactNode;
  children: (items: readonly T[]) => ReactNode;
};

/** “全部”总览里的一块：标题、右侧入口，各自加载、失败与重试（只影响这一块）。 */
export function OverviewSection<T>({ title, query, action, loading, children }: OverviewSectionProps<T>) {
  const m = useMessages(searchMessages);
  return (
    <Panel title={title} action={action}>
      <QueryContent query={query} loading={loading ?? <Skeleton label={m.findingKind(title)} lines={3} />}>
        {({ items }) => (
          <div className={styles.results} aria-busy={query.isPlaceholderData}>
            {children(items)}
          </div>
        )}
      </QueryContent>
    </Panel>
  );
}

/** 区块标题行右侧的“全部 N 首”：进入这一类的完整列表。 */
export function MoreLink({ render, pagination, kind }: { render: (children: ReactNode, className: string) => ReactNode; pagination: SearchPaginationDTO | undefined; kind: SearchCategory }) {
  const m = useMessages(searchMessages);
  if (pagination === undefined) return null;
  return render(
    <>
      {m.allCount(resultCountText(pagination, kind))}
      <ChevronRight size={16} aria-hidden="true" />
    </>,
    styles.more ?? "",
  );
}

type CategorySectionProps<T> = {
  /** 类别名：给读屏的区块标题（看得见的类别在上方的切换里）。 */
  title: string;
  query: ResultQuery<T>;
  /** 地址里请求的页码：翻页途中显示的还是上一页的结果，页码条按它标当前页，不按旧结果。 */
  page: number;
  emptyText: string;
  /** 指向这一类某一页的链接。 */
  renderPageLink: (page: number, props: PaginationLinkProps & { onClick: () => void }) => ReactNode;
  loading?: ReactNode;
  children: (items: readonly T[]) => ReactNode;
};

/**
 * 单个类别的完整列表：首次加载、失败与重试、没有结果、页码超出（给返回第一页的链接）与分页。
 * 翻页时旧结果保持可见并标 aria-busy；点页码链接时把这一块的标题滚到视野顶部并聚焦。
 */
export function CategorySection<T>({ title, query, page, emptyText, renderPageLink, loading, children }: CategorySectionProps<T>) {
  const m = useMessages(searchMessages);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const showTop = () => {
    const heading = headingRef.current;
    if (heading === null) return;
    heading.scrollIntoView({ block: "start" });
    heading.focus({ preventScroll: true });
  };
  return (
    <section className={styles.category}>
      <VisuallyHidden>
        <h2 ref={headingRef} tabIndex={-1} className={styles.anchor}>
          {title}
        </h2>
      </VisuallyHidden>
      <QueryContent query={query} loading={loading ?? <Skeleton label={m.findingKind(title)} lines={5} />}>
        {({ items, pagination }) => {
          if (pagination.total === 0 && items.length === 0 && pagination.page === 1) return <p className={styles.empty}>{emptyText}</p>;
          return (
            <div className={styles.results} aria-busy={query.isPlaceholderData}>
              {items.length === 0 ? (
                <p className={styles.empty}>
                  {m.pageEmpty} {renderPageLink(1, { className: "", rel: "prev", children: m.backToFirstPage, onClick: showTop })}
                </p>
              ) : (
                children(items)
              )}
              <Pagination
                label={m.resultPagination(title)}
                page={query.isPlaceholderData ? page : pagination.page}
                hasMore={query.isPlaceholderData ? pagination.has_more || page < pagination.page : pagination.has_more}
                renderLink={(target, props) => renderPageLink(target, { ...props, onClick: showTop })}
              />
            </div>
          );
        }}
      </QueryContent>
    </section>
  );
}
