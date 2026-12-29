import { formatCount } from "./number";

/** 总数的含义：eq 是精确数；gte 是下界，接口数到第 1,001 个就停，末页未知，翻页只看 has_more。 */
export const TOTAL_RELATIONS = ["eq", "gte"] as const;
type BoundedTotal = { total: number; total_relation: (typeof TOTAL_RELATIONS)[number] };

/** 总数的写法：精确时是原数，只是下界时后面带“+”（“1,000+”）。 */
export function boundedTotalText({ total, total_relation }: BoundedTotal): string {
  return `${formatCount(total)}${total_relation === "gte" ? "+" : ""}`;
}

/** URL 里页码的上限：远超任何真实的页数，只用来挡住荒谬的值，避免把它们发给后端。 */
const MAX_PAGE = 1_000_000;

/**
 * 把 URL 查询串里的页码解析成“要保留在 URL 里的页码”：2 及以上的整数。第 1 页是默认值，不写进 URL；
 * 不合法的值（缺失、0、负数、小数、非数字、过大）一律返回 undefined，调用方据此回到第 1 页。
 * 路由默认把 `?page=3` 解析成数字，也可能留下形如 "03" 的字符串，两种写法都按纯数字处理。
 */
export function parsePageParam(value: unknown): number | undefined {
  const page = typeof value === "string" && /^\d+$/.test(value) ? Number(value) : value;
  return typeof page === "number" && Number.isInteger(page) && page >= 2 && page <= MAX_PAGE ? page : undefined;
}

/** 总页数：没有数据时为 0，不虚构一个空的第 1 页。 */
export function pageCountOf(total: number, pageSize: number): number {
  return total <= 0 || pageSize <= 0 ? 0 : Math.ceil(total / pageSize);
}

/** 页码条上的一项：页码，或收起的一段（省略号）。 */
export type PageWindowItem = number | "gap";

/**
 * 页码条显示哪些页。已知总页数时首尾两页常驻，当前页两侧各留一页，其余收成省略号，总共不超过 7 项；
 * 越界的当前页按末页显示。总页数未知（搜索只知道有没有下一页）时显示当前页往前两页、有下一页再加一页，
 * 前面不是从 1 开始的就补上第 1 页。
 */
export function pageWindow(page: number, extent: { pageCount: number } | { hasMore: boolean }): PageWindowItem[] {
  if ("pageCount" in extent) {
    const count = extent.pageCount;
    const current = Math.min(Math.max(page, 1), count);
    if (count <= 7) return range(1, count);
    if (current <= 4) return [...range(1, 5), "gap", count];
    if (current >= count - 3) return [1, "gap", ...range(count - 4, count)];
    return [1, "gap", current - 1, current, current + 1, "gap", count];
  }
  const start = Math.max(1, page - 2);
  const items: PageWindowItem[] = range(start, extent.hasMore ? page + 1 : page);
  if (start > 2) items.unshift("gap");
  if (start > 1) items.unshift(1);
  return items;
}

function range(from: number, to: number): number[] {
  return Array.from({ length: Math.max(0, to - from + 1) }, (_, index) => from + index);
}
