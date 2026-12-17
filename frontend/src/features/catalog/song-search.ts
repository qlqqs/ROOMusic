import { parsePageParam } from "../../shared/lib/pagination";
import { parseSearchText } from "./album-search";

/** 歌曲列表的排序：按标题是默认值（不写进 URL），另有按加入时间倒序与按艺人。 */
export type SongSort = "added_at_desc" | "artist";

/**
 * 歌曲列表的 URL 状态：筛选词、排序、页码。默认值（按标题、第 1 页）不写进 URL。
 * 每个字段写成 `T | undefined`：路由把校验结果合并到原始查询串上，不合法的值必须显式返回 undefined。
 */
export type SongSearch = {
  q?: string | undefined;
  sort?: SongSort | undefined;
  page?: number | undefined;
};

/** 路由的 validateSearch：只有 added_at_desc 与 artist 两种排序保留；页码只保留 2 及以上的整数。 */
export function parseSongSearch(search: Record<string, unknown>): SongSearch {
  const sort = search["sort"];
  return {
    q: parseSearchText(search["q"]),
    sort: sort === "added_at_desc" || sort === "artist" ? sort : undefined,
    page: parsePageParam(search["page"]),
  };
}
