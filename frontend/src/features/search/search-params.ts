import { parsePageParam } from "../../shared/lib/pagination";
import { MAX_SEARCH_BYTES, parseSearchText } from "../catalog";
import { utf8ByteLength } from "../../shared/lib/bytes";

/** 结果页的类别：缺省是“全部”（总览），其余三类各自显示完整列表并分页。 */
export const searchCategories = ["artists", "albums", "tracks"] as const;
export type SearchCategory = (typeof searchCategories)[number];

/**
 * 搜索结果页的 URL 状态：查询词、类别（缺省为“全部”）与类别里的页码（第 1 页与“全部”都不写进地址）。
 * 每个字段写成 `T | undefined`：路由把校验结果合并到原始查询串上，不合法的值必须显式返回 undefined。
 * 2026-12 以前每栏各有一个页码（artists_page 等），这些旧参数不再解析，出现时被忽略。
 */
export type SearchPageSearch = {
  q?: string | undefined;
  type?: SearchCategory | undefined;
  page?: number | undefined;
};

/** 路由的 validateSearch：查询词去掉首尾空白后非空且不超过 200 字节才保留，类别只认三个值，页码只保留 2 及以上的整数，且只在有类别时保留。 */
export function parseSearchPageSearch(search: Record<string, unknown>): SearchPageSearch {
  const raw = search["type"];
  const type = searchCategories.find((category) => category === raw);
  return {
    q: parseSearchText(search["q"]),
    type,
    page: type === undefined ? undefined : parsePageParam(search["page"]),
  };
}

/** 换查询词时回到“全部”。 */
export function searchPageFor(q: string): SearchPageSearch {
  return { q, type: undefined, page: undefined };
}

export type DraftQuery = { kind: "empty" } | { kind: "too_long" } | { kind: "ready"; q: string };

/** 输入框里的草稿能不能拿去搜：去掉首尾空白后为空、超过 200 字节，或可以搜的文字。 */
export function draftQueryOf(draft: string): DraftQuery {
  const q = draft.trim();
  if (q === "") return { kind: "empty" };
  return utf8ByteLength(q) > MAX_SEARCH_BYTES ? { kind: "too_long" } : { kind: "ready", q };
}
