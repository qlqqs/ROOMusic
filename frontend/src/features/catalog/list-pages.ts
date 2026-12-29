import { pageCountOf } from "../../shared/lib/pagination";
import type { BoundedPaginationDTO } from "./api/decoders";

/** 能据此判断页码越界的总页数；没有数据、或总数只是下界（末页未知）时为 undefined。 */
export function knownPageCount(pagination: BoundedPaginationDTO | undefined): number | undefined {
  return pagination?.total_relation === "eq" ? pageCountOf(pagination.total, pagination.page_size) : undefined;
}

/**
 * 页码条的当前页与范围。总数精确时给总页数；只是下界时末页未知，按 has_more 翻页。
 * 末页未知时翻页途中显示的还是上一页的结果，当前页按地址里请求的页码标。
 */
export function pageExtent(pagination: BoundedPaginationDTO, requestedPage: number, isPlaceholderData: boolean): { page: number } & ({ pageCount: number } | { hasMore: boolean }) {
  const pageCount = knownPageCount(pagination);
  if (pageCount !== undefined) return { page: pagination.page, pageCount };
  if (isPlaceholderData) return { page: requestedPage, hasMore: pagination.has_more || requestedPage < pagination.page };
  return { page: pagination.page, hasMore: pagination.has_more };
}
