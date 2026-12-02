import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import type { CatalogStateDTO } from "../../catalog";
import { fetchAlbumResults, fetchArtistResults, fetchTrackResults } from "../api/endpoints";
import { searchKeys } from "../query-keys";
import { adoptNewerCatalogState, keepPreviousInSameEpoch, useSearchEpoch } from "./search-epoch";

/** “全部”总览里每类取第 1 页的几条：曲目在最佳匹配旁列 5 首，专辑与艺人各一排书架。各类的总数也来自这三次查询。 */
export const OVERVIEW_PAGE_SIZE = { artists: 10, albums: 10, tracks: 5 } as const;
/** 单个类别每页几条：艺人与专辑是网格，曲目是表格。 */
export const CATEGORY_PAGE_SIZE = { artists: 24, albums: 24, tracks: 50 } as const;

/**
 * 结果页的一类：每类独立加载、失败与重试，翻页时保留上一页直到新页到达（占位数据，页面标明正在更新）。
 * 各类的查询各自缓存；搜索响应带回更新的目录状态时，结果放进新代次的键下。
 */
function useResultsPage<T extends { catalog_state: CatalogStateDTO }>(
  type: "artists" | "albums" | "tracks",
  q: string,
  page: number,
  pageSize: number,
  fetchPage: (params: { q: string; page: number; pageSize: number; signal: AbortSignal }) => Promise<{ status: number; data: T }>,
  enabled = true,
) {
  const { generation } = useViewerScope();
  const queryClient = useQueryClient();
  const epoch = useSearchEpoch();
  return useQuery({
    queryKey: searchKeys.page(generation, epoch ?? -1, type, q, page, pageSize),
    queryFn: async ({ signal }) => {
      const response = await fetchPage({ q, page, pageSize, signal });
      adoptNewerCatalogState(queryClient, generation, response.data.catalog_state, (next) =>
        queryClient.setQueryData(searchKeys.page(generation, next, type, q, page, pageSize), response),
      );
      return response;
    },
    select: (response) => response.data,
    enabled: enabled && epoch !== undefined,
    placeholderData: keepPreviousInSameEpoch(epoch ?? -1),
  });
}

/** 艺人一类（M5 ⑤）：只在艺人数据就绪时请求（enabled 由调用方按目录状态决定）。 */
export function useArtistResults(q: string, page: number, pageSize: number, enabled: boolean) {
  return useResultsPage("artists", q, page, pageSize, fetchArtistResults, enabled);
}

export function useAlbumResults(q: string, page: number, pageSize: number, enabled = true) {
  return useResultsPage("albums", q, page, pageSize, fetchAlbumResults, enabled);
}

export function useTrackResults(q: string, page: number, pageSize: number, enabled = true) {
  return useResultsPage("tracks", q, page, pageSize, fetchTrackResults, enabled);
}
