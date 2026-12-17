import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import { fetchSongPage } from "../api/endpoints";
import { catalogKeys } from "../query-keys";
import type { SongSearch } from "../song-search";

/** 每页的歌曲数；后端上限 100。 */
export const SONG_PAGE_SIZE = 50;

/**
 * 歌曲列表的一页（所有登录用户可读）。翻页、改筛选或排序时保留上一份结果直到新结果到达，
 * 页面可以标明“正在更新”，不闪空；保留的结果是占位数据，不能用来判断页码是否越界。
 */
export function useSongPage(search: SongSearch) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: catalogKeys.songPage(generation, search),
    queryFn: ({ signal }) => fetchSongPage({ q: search.q, sort: search.sort, page: search.page ?? 1, pageSize: SONG_PAGE_SIZE, signal }),
    select: (response) => response.data,
    placeholderData: keepPreviousData,
  });
}
